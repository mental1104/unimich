import Foundation
import Observation
import Synchronization
import Testing
@testable import Unimich

@Suite("Live backup queue presentation")
@MainActor struct PhotoBackupQueuePresentationTests {
    @Test func liveSectionsExcludeHistoryAndByteUpdatesDoNotInvalidateOtherRows() throws {
        let scope = queueScope("filtered-owner"), queue = PhotoBackupQueuePresentation()
        var history = (0 ..< 10000).map { PhotoBackupJob(source: .init(localID: "history-\($0)", modifiedAt: nil, kind: .photo)) }
        for index in history.indices {
            try history[index].confirmExistingMatch()
        }
        let waiting = PhotoBackupJob(source: .init(localID: "waiting", modifiedAt: nil, kind: .photo))
        var active = PhotoBackupJob(source: .init(localID: "active", modifiedAt: nil, kind: .photo))
        try active.begin(); try active.exported()
        var failed = PhotoBackupJob(source: .init(localID: "failed", modifiedAt: nil, kind: .photo)); failed.fail(.network)
        queue.restore(history + [waiting, active, failed], scope: scope)
        #expect(queue.materializedItemCount == 0)
        #expect(queue.activeItems.map(\.id) == [active.id] && queue.waitingItems.map(\.id) == [waiting.id] && queue.failedItems.map(\.id) == [failed.id])
        #expect(queue.materializedItemCount == 3)
        let revision = queue.revision
        queue.reportTransfer(.init(sent: 10, expected: 100), id: active.id, scope: scope)
        #expect(queue.activeItems[0].transfer?.sent == 10 && queue.revision == revision)
        queue.reportTransfer(.init(sent: 90, expected: 100), id: active.id, scope: queueScope("wrong-owner"))
        #expect(queue.activeItems[0].transfer?.sent == 10)
        try active.recordPrimary(UUID(), duplicate: false); try active.confirmVerifiedReceipt()
        queue.update(active, scope: scope)
        queue.reportTransfer(.init(sent: 100, expected: 100), id: active.id, scope: scope)
        #expect(queue.activeCount == 0 && queue.materializedItemCount == 3 && queue.failedItems[0].job.failure == .network)
    }

    @Test func snapshotRetainsLatestCheckpointAndRejectsCancellation() async throws {
        let scope = queueScope("snapshot-owner")
        let jobs = (0 ..< 1024).map {
            PhotoBackupJob(source: .init(localID: "snapshot-\($0)", modifiedAt: .distantPast, kind: .photo))
        }
        let queue = PhotoBackupQueuePresentation()
        queue.restore(jobs, scope: scope)
        var changed = jobs[900]
        try changed.begin()
        queue.update(changed, scope: scope)
        let snapshot = try #require(await queue.snapshotJobs())
        #expect(snapshot.count == jobs.count && snapshot[900].id == changed.id && snapshot[900].stage == changed.stage)
        #expect(snapshot[0].id == jobs[0].id && snapshot[0].stage == jobs[0].stage)
        let cancelled = Task { await queue.snapshotJobs() }
        cancelled.cancel()
        #expect(await cancelled.value == nil)
        queue.retire()
        #expect(await queue.snapshotJobs()?.isEmpty == true)
    }

    @Test func snapshotCannotCombineRetiredRowsWithAnotherAccount() async {
        let queue = PhotoBackupQueuePresentation()
        let jobs = (0 ..< 4096).map {
            PhotoBackupJob(source: .init(localID: "old-\($0)", modifiedAt: .distantPast, kind: .photo))
        }
        queue.restore(jobs, scope: queueScope("old-snapshot"))
        let reading = Task { await queue.snapshotJobs() }
        let replacing = Task {
            queue.retire()
            queue.restore([], scope: queueScope("new-snapshot"))
        }
        let result = await reading.value
        await replacing.value
        // 调度可以在替换前或后开始读取；只允许一份完整旧快照、空新快照或失效结果。
        #expect(result == nil || result?.map(\.id) == jobs.map(\.id) || result?.isEmpty == true)
        #expect(await queue.snapshotJobs()?.isEmpty == true)
    }

    @Test func restoreAndGallerySnapshotsDoNotMaterializeQueueRows() async throws {
        let scope = queueScope("lazy-snapshot-owner")
        let jobs = (0 ..< 5000).map {
            PhotoBackupJob(source: .init(localID: "lazy-\($0)", modifiedAt: .distantPast, kind: .photo))
        }
        let queue = PhotoBackupQueuePresentation()
        await queue.restore(PhotoBackupQueuePresentation.prepareRestoration(jobs), scope: scope)
        #expect(queue.total == 5000 && queue.pending == 5000 && queue.materializedItemCount == 0)
        var changed = jobs[4000]
        try changed.begin(); queue.update(changed, scope: scope)
        #expect(queue.job(localID: changed.source.localID)?.stage == .exporting)
        let snapshot = try #require(await queue.snapshotJobs())
        #expect(snapshot.count == 5000 && snapshot[4000].stage == .exporting)
        #expect(queue.materializedItemCount == 0)
        let rows = queue.items
        #expect(rows.count == 5000 && rows[4000].job.stage == .exporting)
        #expect(queue.materializedItemCount == 5000 && queue.items[4000] === rows[4000])
        try changed.exported(); queue.update(changed, scope: scope)
        #expect(queue.items[4000] === rows[4000] && rows[4000].job.stage == .uploadingPrimary)
    }

    @Test func olderTaskCheckpointCannotReplaceLatestLocalVersionLookup() throws {
        let scope = queueScope("versioned-queue-owner")
        var old = PhotoBackupJob(source: .init(localID: "same-device", modifiedAt: .distantPast, kind: .photo))
        let new = PhotoBackupJob(source: .init(localID: "same-device", modifiedAt: .distantFuture, kind: .photo))
        let queue = PhotoBackupQueuePresentation()
        queue.restore([new, old], scope: scope)
        try old.begin(); queue.update(old, scope: scope)
        #expect(queue.job(localID: "same-device")?.id == new.id)
        #expect(queue.materializedItemCount == 0)
        #expect(queue.items[1].job.stage == .exporting)
        #expect(queue.job(localID: "same-device")?.id == new.id)
    }

    @Test func checkpointUpdatesOnlyItsExistingRowAndKeepsCompletedItemsVisible() async throws {
        let scope = queueScope("synthetic-owner")
        let first = PhotoBackupJob(source: .init(localID: "synthetic-first", modifiedAt: .distantPast, kind: .photo))
        var second = PhotoBackupJob(source: .init(localID: "synthetic-second", modifiedAt: .distantPast, kind: .photo))
        let queue = PhotoBackupQueuePresentation()
        queue.restore([first, second], scope: scope)
        let a = queue.items[0], b = queue.items[1]
        let unrelatedChanges = Mutex(0)
        withObservationTracking { _ = a.job.stage } onChange: { unrelatedChanges.withLock { $0 += 1 } }
        try second.begin(); queue.update(second, scope: scope)
        #expect(queue.items[0] === a && queue.items[1] === b)
        #expect(unrelatedChanges.withLock { $0 } == 0 && a.job.stage == .queued)
        #expect(b.job.stage == .exporting && queue.currentJobID == second.id && queue.currentStage == .exporting)
        try second.exported(); queue.update(second, scope: scope)
        #expect(queue.currentStage == .uploadingPrimary && queue.pending == 2 && queue.completed == 0)
        try second.recordPrimary(UUID(), duplicate: false)
        queue.update(second, scope: scope)
        try second.confirmVerifiedReceipt(); queue.update(second, scope: scope)
        #expect(queue.items.count == 2 && queue.items[1] === b && b.job.stage == .completed)
        #expect(queue.currentJobID == nil && queue.currentStage == nil && queue.pending == 1 && queue.completed == 1)
        await queue.restore(PhotoBackupQueuePresentation.prepareRestoration([first, second]), scope: scope)
        #expect(queue.items[0] === a && queue.items[1] === b && queue.completed == 1)
    }

    @Test func retiredAccountOrUnknownCheckpointCannotCreateOrChangeRows() throws {
        let a = queueScope("owner-a")
        let b = queueScope("owner-b")
        var original = PhotoBackupJob(source: .init(localID: "synthetic-source", modifiedAt: .distantPast, kind: .video))
        let queue = PhotoBackupQueuePresentation()
        queue.restore([original], scope: a)
        let oldRow = queue.items[0]
        queue.retainAccount(a)
        #expect(queue.items[0] === oldRow)
        queue.retainAccount(b)
        #expect(queue.items.isEmpty && queue.accountScope == nil && queue.pending == 0)
        var stale = original
        try stale.begin(); queue.update(stale, scope: a)
        #expect(queue.items.isEmpty && oldRow.job.stage == .queued)
        queue.restore([original], scope: b)
        let newRow = queue.items[0]
        #expect(newRow !== oldRow)
        try original.begin()
        queue.update(original, scope: a)
        #expect(newRow.job.stage == .queued && queue.currentJobID == nil)
        var unknown = PhotoBackupJob(source: original.source)
        try unknown.begin(); queue.update(unknown, scope: b)
        #expect(queue.items.count == 1 && newRow.job.stage == .queued)
        queue.update(original, scope: b)
        #expect(newRow.job.stage == .exporting && oldRow.job.stage == .queued)
        queue.restore([], scope: b)
        queue.update(original, scope: b)
        #expect(queue.items.isEmpty && queue.total == 0 && queue.pending == 0 && queue.currentJobID == nil)
    }
}

@MainActor private func queueScope(_ owner: String) -> MediaAccountScope {
    .init(session: .init(apiURL: URL(string: "https://queue.invalid/api")!, accessToken: "synthetic",
                         userID: owner, userEmail: "synthetic@example.invalid", name: "Synthetic", isAdmin: false,
                         serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil)))
}

extension PhotoBackupQueuePresentationTests {
    @Test func previewLimitsRowsWithoutTruncatingPendingTasks() throws {
        let scope = queueScope("preview"), queue = PhotoBackupQueuePresentation()
        var jobs = (0 ..< 5000).map {
            PhotoBackupJob(source: .init(localID: "preview-\($0)", modifiedAt: nil, kind: .photo))
        }
        try jobs[4000].begin()
        jobs[3].fail(.network)
        jobs[5].pause()
        try jobs[4].confirmExistingMatch()
        queue.restore(jobs, scope: scope)
        #expect(queue.confirmedUploads == 0)
        #expect(queue.count(in: .active) == 1)
        #expect(queue.count(in: .waiting) == 4997)
        #expect(queue.count(in: .failed) == 1)
        #expect(queue.count(in: .all) == queue.pending)
        let preview = queue.orderedIDs(in: .all, limit: 5)
        #expect(preview == [4000, 0, 1, 2, 5].map { jobs[$0].id })
        #expect(queue.orderedIDs(in: .failed, limit: 5) == [jobs[3].id])
        #expect(queue.orderedIDs(in: .all).last == jobs.last?.id)
        #expect(queue.orderedIDs(in: .all, limit: 0).isEmpty)
        #expect(queue.materializedItemCount == 0)
        #expect(queue.item(id: preview[0], scope: queueScope("other")) == nil)
        let rows = preview.compactMap { queue.item(id: $0, scope: scope) }
        #expect(rows.map(\.id) == preview && queue.materializedItemCount == 5)
        let reverse = Array(queue.waitingIDsInOrder.reversed())
        queue.applyWaitingOrder(reverse, scope: scope)
        #expect(queue.orderedIDs(in: .all, limit: 2) == [jobs[4000].id, jobs[4999].id])
        try jobs[4000].exported()
        try jobs[4000].recordPrimary(UUID(), duplicate: false)
        try jobs[4000].confirmVerifiedReceipt()
        queue.update(jobs[4000], scope: scope)
        #expect(queue.confirmedUploads == 1)
        #expect(queue.orderedIDs(in: .all, limit: 5) == Array(reverse.prefix(5)))
        queue.retire()
        #expect(queue.orderedIDs(in: .all).isEmpty && queue.item(id: preview[0], scope: scope) == nil)
    }
}
