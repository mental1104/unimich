import Foundation
import Observation
import Photos
import Synchronization
import Testing
import UIKit
@testable import Unimich

/// 真实 Controller/Coordinator/SQLite/Worker 的隔离回归；仅注入合成 Photos、文件和 HTTP，不访问用户图库。
@Suite("Native foreground original backup")
@MainActor struct PhotoBackupNativeAutomaticTests {
    @Test(.timeLimit(.minutes(1)))
    func queuePausePersistsAcrossLaunchAndBlocksSystemBackupUntilResumed() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            await f.controller.setTransferSettings(.init(nativeBackgroundEnabled: true), using: f.manager)
            await f.controller.setForegroundQueuePaused(true, using: f.manager)
            let stored = try await f.store.photoBackupTransferSettings(scope: f.scope)
            #expect(stored.queuePaused == true && stored.nativeBackgroundEnabled)
            #expect(f.controller.nativeForegroundBackupEnabled && !f.controller.hasBackgroundBackupConsent)
            let cold = f.makeController()
            await cold.load(using: f.manager)
            #expect(cold.foregroundQueuePaused)
            #expect(try await !cold.refreshBackgroundConsent(using: f.manager))
            #expect(cold.runSystemBackground(using: f.manager) == nil)
            f.port.assets.append(nativeAutomaticAsset("waiting-until-resumed", at: 2))
            await f.track(cold.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true))?.value
            await f.track(cold.automaticLibraryChanged())?.value
            #expect(f.port.scans == 0 && f.exporter.observations.isEmpty && !cold.keepingScreenAwake)
            await cold.setForegroundQueuePaused(false, using: f.manager)
            await cold.waitForCurrentWork()
            #expect(!cold.foregroundQueuePaused && cold.hasBackgroundBackupConsent)
            #expect(try await f.store.photoBackupTransferSettings(scope: f.scope).queuePaused == nil)
            #expect(try await f.journal().jobs.first { $0.source.localID == "waiting-until-resumed" }?.stage == .completed)
            #expect(f.server.counts == [1, 1, 1, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: ["allowed", "disabled", "revoked", "expired", "account"])
    func backgroundTransitionOnlyDrainsAnAuthorizedInFlightPOST(_ event: String) async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let clock = NativeUploadTime()
            let cold = f.makeController(uploadWindow: clock.window())
            await cold.load(using: f.manager)
            await cold.setTransferSettings(.init(nativeBackgroundEnabled: event != "disabled"), using: f.manager)
            let gate = NativeAutomaticConsentGate()
            f.server.uploadReplyGate.withLock { $0 = gate }
            defer { gate.release() }
            f.port.assets.append(nativeAutomaticAsset("transfer", at: 2))
            let work = try #require(f.track(cold.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true)))
            let monitor = Task { await work.value; gate.operationFinished() }
            defer { monitor.cancel() }
            try #require(await gate.waitForEntry())
            #expect(cold.keepingScreenAwake && !cold.hasSystemUpload)
            let retirement = cold.automaticConditionsChanged(using: f.manager, scope: f.scope, active: false)
            #expect(!cold.keepingScreenAwake)
            #expect(cold.hasSystemUpload == (event != "disabled"))
            if event == "expired" {
                clock.expire?()
            } else if event == "revoked" {
                await cold.setTransferSettings(.init(nativeBackgroundEnabled: false), using: f.manager)
                #expect(!cold.hasBackgroundBackupConsent)
            } else if event == "account" {
                f.manager.configure(session: f.otherAccount, endpoint: f.endpoint)
                _ = f.track(cold.automaticConditionsChanged(using: f.manager, scope: f.manager.backupScope, active: false))
            }
            gate.release()
            await work.value
            await retirement?.value
            #expect(!cold.hasSystemUpload && !cold.keepingScreenAwake)
            #expect(clock.ended == (event == "disabled" ? 0 : 1))
            let job = try #require(await f.journal().jobs.first { $0.source.localID == "transfer" })
            if event == "allowed" {
                #expect(job.stage == .completed && job.primaryChecksum == nativeAutomaticDigest)
                #expect(f.server.counts == [1, 1, 1, 0])
            } else {
                #expect(job.stage != .completed && job.stage != .failed && job.primaryAssetID == nil)
                #expect(f.server.counts == [1, 1, 0, 0])
                if event != "account" {
                    #expect(job.stage == .paused && job.failure == .interrupted)
                }
            }
        }
    }

    @Test func insertionPrecedesOldQueueEvenWithPopulatedBaseline() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let state = await BackupTransferBaseline(file: f.store.databaseFiles(scope: f.scope).catalog.appendingPathExtension("transfer"))
            try state.save(.populated)
            let legacy = nativeAutomaticAsset("legacy", at: 2)
            let fresh = nativeAutomaticAsset("fresh", at: 3)
            f.port.assets += [legacy, fresh]
            var journal = try await f.journal()
            try journal.applyNativeAutomaticLibraryScan(.plan(f.port.assets), insertedIDs: ["fresh"])
            try await f.store.savePhotoBackups(journal, scope: f.scope)
            await f.activate()?.value
            #expect(f.exporter.observations.map(\.localID) == ["fresh", "legacy"])
            // 两份合成导出字节相同，旧项应命中新增项，只有一次实际上传。
            #expect(f.server.counts == [1, 1, 2, 0])
            #expect(f.server.direct.withLock { $0 } == 1)
        }
    }

    @Test func changedInterruptedLiveUsesFreshReceiptsAndRetiresAtomically() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let initial = try await f.journal()
            let current = PhotoBackupSource(localID: "pair", modifiedAt: Date(timeIntervalSince1970: 3), kind: .livePhoto)
            let scan = try PhotoBackupLibraryScan.plan([.init(source: current, capturedAt: nil)])
            var partial = PhotoBackupJob(source: .init(localID: "pair", modifiedAt: Date(timeIntervalSince1970: 2), kind: .livePhoto))
            try partial.begin(); try partial.exported(); try partial.recordMotion(UUID()); partial.pause()
            var journal = PhotoBackupJournal(header: initial.header, jobs: [partial])
            var cancelled = partial
            cancelled.cancel()
            var blocked = PhotoBackupJournal(header: initial.header, jobs: [cancelled])
            #expect(blocked.planInterruptedLiveReplacements(scan).isEmpty)
            let ids = journal.planInterruptedLiveReplacements(scan)
            var replacement = try #require(journal.jobs.last)
            #expect(ids == [replacement.id] && replacement.source == current && replacement.motionAssetID == nil)
            try await f.store.savePhotoBackups(journal, scope: f.scope)
            try replacement.begin(); try replacement.exported(); try replacement.recordMotion(UUID())
            try replacement.recordPrimary(UUID(), duplicate: false, checksum: nativeAutomaticDigest)
            try await f.store.savePhotoBackupJob(replacement, scope: f.scope)
            #expect(try await f.journal().jobs.first == partial)
            try replacement.confirmVerifiedReceipt()
            try await f.store.savePhotoBackupJob(replacement, scope: f.scope)
            let saved = try await f.journal()
            #expect(saved.jobs.first?.stage == .cancelled && saved.jobs.first?.failure == .sourceChanged)
            #expect(saved.jobs.first?.motionAssetID == partial.motionAssetID && saved.jobs.last == replacement)
        }
    }

    @Test func emptyLibrarySkipsPreflightAndPersists() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            f.server.initialCount.withLock { $0 = 0 }
            f.port.assets.append(nativeAutomaticAsset("empty-first", at: 2))
            await f.activate()?.value
            #expect(f.server.counts == [0, 1, 1, 0])
            #expect(f.server.direct.withLock { $0 } == 1)
            let file = await f.store.databaseFiles(scope: f.scope).catalog.appendingPathExtension("transfer")
            let phase = try BackupTransferBaseline(file: file).phase()
            let excluded = try file.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup
            #expect(phase == .incremental)
            #expect(excluded == true)
        }
    }

    @Test(arguments: [true, false])
    func interruptedBaselineSurvivesReopen(populated: Bool) async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let file = await f.store.databaseFiles(scope: f.scope).catalog.appendingPathExtension("transfer")
            let state = BackupTransferBaseline(file: file)
            try state.save(populated ? .populated : .empty)
            var paused = PhotoBackupRunResult()
            paused.stopped = true
            try await state.finish(f.journal(), result: paused)
            #expect(try BackupTransferBaseline(file: file).phase() == (populated ? .populated : .empty))
            f.server.initialCount.withLock { $0 = populated ? 0 : 1 }
            f.port.assets.append(nativeAutomaticAsset("resumed", at: 2))
            await f.activate()?.value
            #expect(f.server.statisticsReads.withLock { $0 } == 0)
            #expect(f.server.counts == [populated ? 1 : 0, 1, 1, 0])
            #expect(try state.phase() == .incremental)
            try FileManager.default.removeItem(at: file)
            f.server.initialCount.withLock { $0 = 1 }
            f.port.assets.append(nativeAutomaticAsset("reinstalled", at: 3))
            await f.request()?.value
            #expect(f.server.statisticsReads.withLock { $0 } == 1)
            #expect(f.server.counts == [populated ? 2 : 1, 1, 2, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func mediaBackupRestoresFromSessionIndex() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let media = MediaLibraryController(management: f.manager, libraryIndexStore: f.store)
            await media.photoBackups.load(using: f.manager)
            #expect(media.photoBackups.nativeForegroundBackupEnabled)
        }
    }

    @Test(.timeLimit(.minutes(3)))
    func nativeWindowPreservesHistoryAndRollsBackStaleWrites() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let initial = try await f.journal()
            let terminal = try #require(initial.jobs.first)
            var cancelled = PhotoBackupJob(source: nativeAutomaticAsset("blocked", at: 4).source)
            cancelled.cancel()
            var old = PhotoBackupJob(source: nativeAutomaticAsset("already", at: 5).source)
            try old.confirmExistingMatch()
            let seed = PhotoBackupJournal(header: initial.header, jobs: [terminal, cancelled, old])
            try await f.store.savePhotoBackups(seed, scope: f.scope)
            let empty = try await f.store.backupWindow(scope: f.scope, native: true)
            #expect(empty.incremental && empty.journal.jobs.isEmpty)
            #expect(empty.history == ["completed": 1, "existing": 1, "cancelled": 1])
            let history = try await f.store.nativeHistory(["already", "blocked"], scope: f.scope)
            #expect(Set(history.map(\.id)) == [old.id, cancelled.id])
            let fresh = nativeAutomaticAsset("fresh", at: 6).source
            let added = try await f.store.admitNativeInsertions([fresh], scope: f.scope)
            let saved = try await f.store.backupWindow(scope: f.scope, native: true)
            #expect(saved.journal.jobs == added && added.count == 1)
            var planned = saved.journal
            try planned.applyNativeAutomaticLibraryScan(.plan([.init(source: fresh, capturedAt: nil)]))
            let cursor = PhotoBackupNativeCheckpoint(namespace: f.scope.cacheNamespace, token: Data([1]), candidates: [fresh], libraryCount: 4)
            try await f.store.commitNativeWindow(planned, original: saved, checkpoint: cursor, scope: f.scope)
            let queued = try #require(planned.jobs.first)
            try await f.store.checkpointPhotoBackupMatches([queued], scope: f.scope)
            let next = PhotoBackupNativeCheckpoint(namespace: f.scope.cacheNamespace, token: Data([2]), candidates: [], libraryCount: 4)
            var rejected = false
            do { try await f.store.commitNativeWindow(planned, original: saved, checkpoint: next, scope: f.scope) }
            catch PhotoBackupStateError.invalidTransition { rejected = true }
            #expect(rejected)
            #expect(try await f.store.loadPhotoBackupNativeCheckpoint(scope: f.scope) == cursor)
            let cold = try await f.store.backupWindow(scope: f.scope, native: true)
            #expect(cold.journal.jobs.isEmpty && cold.history["existing"] == 2)
            let full = try await f.journal()
            #expect(Array(full.jobs.prefix(3)) == seed.jobs && full.jobs.last?.stage == .existing)
            let display = f.controller.queue
            let restored = await PhotoBackupQueuePresentation.prepareRestoration(cold.journal.jobs)
            display.restore(restored, scope: f.scope, history: cold.history)
            #expect(display.completed == 3 && display.total == 4 && display.pending == 0)
            display.rememberHistory(history, scope: f.scope)
            #expect(display.job(localID: "already") == old && display.waitingItems.isEmpty)
            display.retire()
            #expect(display.job(localID: "already") == nil)
        }
    }

    @Test(.timeLimit(.minutes(3)))
    func nativeQueueReadsOnlyPendingRows() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let seed = try await f.journal()
            let count = 10000
            var jobs = seed.jobs
            for i in 0 ..< count {
                var job = PhotoBackupJob(source: nativeAutomaticAsset("history-\(i)", at: 1).source)
                try job.confirmExistingMatch()
                jobs.append(job)
            }
            let fresh = nativeAutomaticAsset("incoming", at: 7).source
            jobs.append(PhotoBackupJob(source: fresh))
            try await f.store.savePhotoBackups(.init(header: seed.header, jobs: jobs), scope: f.scope)
            let slice = try await f.store.backupWindow(scope: f.scope, native: true)
            #expect(slice.journal.jobs.map(\.source) == [fresh])
            #expect(slice.history["existing"] == count)
            let one = try await f.store.nativeHistory(["history-500"], scope: f.scope)
            #expect(one == [jobs[501]])
            let next = PhotoBackupJob(source: nativeAutomaticAsset("late", at: 8).source)
            let plan = PhotoBackupJournal(header: slice.journal.header, jobs: slice.journal.jobs + [next])
            let cursor = PhotoBackupNativeCheckpoint(namespace: f.scope.cacheNamespace, token: Data([3]), candidates: [fresh, next.source], libraryCount: jobs.count + 1)
            try await f.store.commitNativeWindow(plan, original: slice, checkpoint: cursor, scope: f.scope)
            let newer = try await f.store.backupWindow(scope: f.scope, native: true)
            #expect(newer.journal.jobs == plan.jobs && newer.history == slice.history)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func immediateAdmissionRequiresConsentAndDoesNotGrantUpload() async throws {
        try await withNativeAutomatic { f in
            let item = nativeAutomaticAsset("new-phone", at: 200)
            let sources = [item.source]
            let disabled = try await f.store.admitNativeInsertions(sources, scope: f.scope)
            #expect(disabled.isEmpty)
            await f.controller.setNativeForegroundBackupEnabled(true, using: f.manager)
            let previous = try await f.journal()
            let accepted = try await f.store.admitNativeInsertions(sources, scope: f.scope)
            let queue = f.controller.queue
            queue.appendNativeWaiting(accepted, scope: f.scope)
            queue.appendNativeWaiting(accepted, scope: f.scope)
            #expect(queue.waitingItems.count == 1 && queue.pending == 1)
            #expect(accepted.first?.stage == .paused && accepted.first?.attempts == 0)
            let repeated = try await f.store.admitNativeInsertions(sources + previous.jobs.map(\.source), scope: f.scope)
            #expect(repeated.isEmpty)
            let claimed = try await f.store.claimNextPhotoBackup(scope: f.scope, preflight: nil)
            #expect(claimed == nil)
            let saved = try await f.journal()
            #expect(saved.jobs == previous.jobs + accepted)
            f.port.assets.append(item)
            await f.activate()?.value
            let final = try await f.journal()
            #expect(final.jobs.last?.stage == .completed && final.jobs.last?.id == accepted.first?.id)
            #expect(f.exporter.observations.count == 1)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func automaticPreflightRechecksBeforeFirstExport() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            f.port.assets.append(nativeAutomaticAsset("retry-before-upload", at: 300))
            f.port.preflightFailures = 1
            await f.activate()?.value
            #expect(f.exporter.observations.isEmpty)
            for _ in 0 ..< 100 {
                if !f.exporter.observations.isEmpty, !f.controller.running {
                    break
                }
                try await Task.sleep(for: .milliseconds(100))
            }
            let saved = try await f.journal()
            #expect(saved.jobs.last?.stage == .completed)
            #expect(f.exporter.observations.count == 1 && f.port.scans == 2)
        }
    }

    /// 模拟扫描之后跨端编辑到达：旧版本未上传即退役，重扫后的当前版本正常查重、上传、回读。
    @Test(.timeLimit(.minutes(1)), arguments: [false, true])
    func sourceChangeBeforeUploadRefreshesTheCurrentVersionOnce(_ changesVersion: Bool) async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let original = nativeAutomaticAsset("changing-photo", at: 10)
            let current = nativeAutomaticAsset("changing-photo", at: changesVersion ? 20 : 10)
            f.port.assets.append(original)
            var changed = false
            f.exporter.beforeExport = { source in
                if source.localID == original.source.localID, !changed {
                    changed = true
                    f.port.assets = [f.port.assets[0], current]
                    throw PhotoBackupExportError(reason: .sourceChanged)
                }
            }
            await f.activate()?.value
            let saved = try await f.journal()
            let latest = try #require(saved.jobs.first { $0.source == current.source })
            #expect(latest.stage == .completed, "failure=\(String(describing: latest.failure)); status=\(f.controller.status); requests=\(f.server.counts)")
            #expect(f.port.scans == 2 && f.exporter.observations.count == 2)
            #expect(saved.jobs.allSatisfy { $0.stage != .failed })
            #expect(f.server.counts == [1, 1, 1, 0])
            if changesVersion {
                #expect(saved.jobs.contains { $0.source == original.source && $0.stage == .cancelled })
            } else {
                #expect(latest.attempts == 2)
            }
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func repeatedSourceChangesStopRefreshingAndNeverUploadUnverifiedResources() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let source = nativeAutomaticAsset("unstable-photo", at: 10)
            f.port.assets.append(source)
            f.exporter.beforeExport = { _ in throw PhotoBackupExportError(reason: .sourceChanged) }
            await f.activate()?.value
            let latest = try #require(await f.journal().jobs.first { $0.source == source.source })
            #expect(latest.stage == .failed && latest.failure == .sourceChanged && latest.attempts == 2)
            #expect(f.port.scans == 2 && f.exporter.observations.count == 2)
            #expect(f.server.counts == [0, 0, 0, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func losingWiFiDuringExportPersistsPauseWithoutCreatingAnUploadFailure() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            try await f.store.savePhotoBackupTransferSettings(.init(wifiOnly: true), scope: f.scope)
            f.controller.uploadNetworkChanged(wifiAvailable: true)
            f.port.assets.append(nativeAutomaticAsset("wifi-interrupted-source", at: 10))
            f.exporter.hold = true
            let work = try #require(f.activate())
            try #require(await f.exporter.waitUntilHeld())
            f.controller.uploadNetworkChanged(wifiAvailable: false)
            f.exporter.release()
            await work.value
            let job = try #require(await f.journal().jobs.first { $0.source.localID == "wifi-interrupted-source" })
            #expect(job.stage == .paused && job.failure == .interrupted && job.attempts == 1)
            #expect(f.controller.waitingForUploadWiFi && f.controller.nativeForegroundBackupEnabled)
            #expect(f.server.counts == [0, 0, 0, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func wifiOnlyWaitsWithoutOriginalReadsAndResumesWithCellularTransportDisabled() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            try await f.store.savePhotoBackupTransferSettings(.init(wifiOnly: true), scope: f.scope)
            f.port.assets.append(nativeAutomaticAsset("wifi-only-source", at: 10))
            f.controller.uploadNetworkChanged(wifiAvailable: false)
            await f.activate()?.value
            #expect(f.controller.waitingForUploadWiFi && f.controller.nativeForegroundBackupEnabled)
            #expect(f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            f.controller.uploadNetworkChanged(wifiAvailable: true)
            await f.request()?.value
            await f.controller.waitForCurrentWork()
            #expect(!f.controller.waitingForUploadWiFi && f.exporter.observations.count == 1)
            #expect(f.server.uploadAllowsCellular == false)
            #expect(try await f.journal().jobs.first { $0.source.localID == "wifi-only-source" }?.stage == .completed)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func nativeBackgroundNeedsIndependentConsentAndUsesTheSameVerifiedWorker() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            #expect(try await !f.controller.refreshBackgroundConsent(using: f.manager))
            #expect(f.controller.runSystemBackground(using: f.manager) == nil)
            try await f.store.savePhotoBackupTransferSettings(.init(concurrentUploads: 1, nativeBackgroundEnabled: true), scope: f.scope)
            #expect(try await f.controller.refreshBackgroundConsent(using: f.manager))
            f.port.assets = [nativeAutomaticAsset("background-source", at: 10)]
            let work = try #require(f.controller.runSystemBackground(using: f.manager))
            await work.value
            #expect(f.controller.backgroundLastResult == true)
            #expect(f.exporter.observations.count == 1 && f.server.counts == [1, 1, 1, 0])
            #expect(try await f.journal().jobs.filter { $0.source.localID == "background-source" }.first?.stage == .completed)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func firstNativeEnableSavesBeforeAnyLibraryPreparationAndPreservesJobs() async throws {
        try await withNativeAutomatic(legacy: true) { f in
            var old = try await f.journal()
            let selection = try PhotoBackupAlbumSelection(included: ["legacy-only"], excluded: [])
            try old.applyAlbumScan(selection.scan([.init(id: "legacy-only", assets: [nativeAutomaticAsset("retained-before-native", at: 3)])]), allowCloud: false)
            try await f.store.savePhotoBackups(old, scope: f.scope)
            await f.controller.load(using: f.manager)
            try #require(f.controller.requiresSelectionScan && old.jobs.count == 1)
            let before = try old.jobs.map(nativeAutomaticPayload)
            await f.controller.setNativeForegroundBackupEnabled(true, using: f.manager)
            let saved = try await f.journal()
            #expect(saved.scanSource == .nativeLibrary && saved.nativeForegroundBackupEnabled == true)
            #expect(f.controller.nativeForegroundBackupEnabled && !f.controller.requiresSelectionScan)
            #expect(try saved.jobs.map(nativeAutomaticPayload) == before)
            #expect(f.port.scans == 0 && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            await f.activate()?.value
            #expect(f.port.scans == 1)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func anEmptyAccountCanSaveNativeConsentWithoutAnInitialScan() async throws {
        try await withNativeAutomatic { f in
            f.manager.configure(session: f.otherAccount, endpoint: nil)
            // 与登录后的账户准备一致；设置路径不能自行复活不存在或已移除的账户库。
            try await f.store.prepare(scope: MediaAccountScope(session: f.otherAccount))
            await f.controller.load(using: f.manager)
            try #require(f.controller.requiresSelectionScan && f.controller.jobs.isEmpty)
            await f.controller.setNativeForegroundBackupEnabled(true, using: f.manager)
            let saved = try await f.store.loadPhotoBackups(scope: MediaAccountScope(session: f.otherAccount))
            #expect(saved.nativeForegroundBackupEnabled == true && saved.scanSource == .nativeLibrary && saved.jobs.isEmpty)
            #expect(f.controller.nativeForegroundBackupEnabled && f.port.scans == 0)
            #expect(f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            let original = try await f.journal()
            #expect(original.nativeForegroundBackupEnabled != true)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func offlineEnablePersistsConsentWithoutScanningOrUploading() async throws {
        try await withNativeAutomatic { f in
            let scans = f.port.scans
            f.manager.configure(session: f.account, endpoint: nil)
            await f.track(f.controller.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true))?.value
            await f.controller.setNativeForegroundBackupEnabled(true, using: f.manager)
            let saved = try await f.journal()
            #expect(saved.nativeForegroundBackupEnabled == true && f.controller.nativeForegroundBackupEnabled)
            #expect(f.manager.client == nil && f.port.scans == scans)
            #expect(f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            let cold = f.makeController()
            await cold.load(using: f.manager)
            #expect(cold.nativeForegroundBackupEnabled)
            await f.track(cold.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true))?.value
            #expect(f.port.scans == scans && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func idleNativeCyclesDoNotFeedTheirOwnManagementRevisionBackIntoTheScheduler() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let before = f.manager.revision
            let payloads = try await f.journal().jobs.map(nativeAutomaticPayload)
            await f.activate()?.value
            #expect(f.manager.revision == before)
            #expect(!f.controller.running)
            await f.request()?.value
            #expect(f.manager.revision == before)
            #expect(!f.controller.running)
            #expect(f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            #expect(try await f.journal().jobs.map(nativeAutomaticPayload) == payloads)
        }
    }

    /// 云端管理 revision 不能充当 Photos 事件；真实目录变化入口仍须启动一次新项目上传。
    @Test(.timeLimit(.minutes(1)))
    func managementRefreshDoesNotManufactureANativeSourceChange() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            await f.activate()?.value
            let scans = f.port.scans
            f.port.assets.append(nativeAutomaticAsset("awaiting-photos-event", at: 2))
            f.manager.publishChanges(ifGeneration: f.manager.generation)
            #expect(f.controller.automaticManagementChanged() == nil)
            #expect(f.port.scans == scans && f.exporter.observations.isEmpty)
            await f.request()?.value
            #expect(f.port.scans == scans + 1)
            #expect(f.exporter.observations.map(\.localID) == ["awaiting-photos-event"])
            let saved = try await f.journal()
            #expect(saved.jobs.allSatisfy { $0.stage == .completed })
        }
    }

    @Test
    func nativeHistoryDeltaRetainsUnchangedWorkAndReceiptsWithoutAnInventoryRead() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            var journal = try await f.journal()
            let receipt = try nativeAutomaticPayload(#require(journal.jobs.first))
            let old = nativeAutomaticAsset("edited", at: 2).source
            let removed = nativeAutomaticAsset("removed", at: 3).source
            let unchanged = nativeAutomaticAsset("unchanged", at: 4).source
            let initial = try PhotoBackupLibraryScan.plan([old, removed, unchanged].map { .init(source: $0, capturedAt: nil) })
            try journal.applyNativeAutomaticLibraryScan(initial)
            let before = PhotoBackupNativeCheckpoint(namespace: f.scope.cacheNamespace, token: Data([1]),
                                                     candidates: [old, removed, unchanged], libraryCount: 4)
            let edited = nativeAutomaticAsset("edited", at: 5).source
            let added = nativeAutomaticAsset("added", at: 6).source
            let after = try before.applying(affectedIDs: ["edited", "removed", "added"], replacements: [edited, added],
                                            token: Data([2]), libraryCount: 4)
            try journal.applyNativeAutomaticLibraryScan(after.scan())
            #expect(journal.jobs.first { $0.source == removed }?.stage == .paused)
            #expect(journal.jobs.first { $0.source == old }?.stage == .paused)
            #expect(journal.jobs.first { $0.source == unchanged }?.stage == .queued)
            #expect(journal.jobs.first { $0.source == edited }?.stage == .queued)
            #expect(journal.jobs.first { $0.source == added }?.stage == .queued)
            #expect(try nativeAutomaticPayload(#require(journal.jobs.first)) == receipt)
            #expect(f.port.scans == 0 && f.exporter.observations.isEmpty)
            let empty = try after.applying(affectedIDs: [], replacements: [], token: Data([3]), libraryCount: 4)
            #expect(empty.candidates == after.candidates)
        }
    }

    @Test
    func nativeHistoryCursorCannotAdvanceWhenQueueCommitFails() async throws {
        try await withNativeAutomatic { f in
            let journal = try await f.journal()
            let source = try #require(journal.jobs.first?.source)
            let cursor = PhotoBackupNativeCheckpoint(namespace: f.scope.cacheNamespace, token: Data([1]),
                                                     candidates: [source], libraryCount: 1)
            try await f.store.savePhotoBackups(journal, scope: f.scope, nativeCheckpoint: cursor)
            let before = try journal.jobs.map(nativeAutomaticPayload)
            let invalid = try PhotoBackupJournal(header: journal.header, jobs: journal.jobs + [#require(journal.jobs.first)])
            var rejected = false
            do {
                let advanced = PhotoBackupNativeCheckpoint(namespace: f.scope.cacheNamespace, token: Data([2]),
                                                           candidates: [], libraryCount: 1)
                try await f.store.savePhotoBackups(invalid, scope: f.scope, nativeCheckpoint: advanced)
            } catch { rejected = true }
            #expect(rejected)
            #expect(try await f.store.loadPhotoBackupNativeCheckpoint(scope: f.scope) == cursor)
            #expect(try await f.journal().jobs.map(nativeAutomaticPayload) == before)
            try await f.store.savePhotoBackupJob(#require(journal.jobs.first), scope: f.scope)
            #expect(try await f.store.loadPhotoBackupNativeCheckpoint(scope: f.scope) == cursor)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func explicitVisibleStartReconcilesAnInactiveLifecycleWithoutAnotherConfirmation() async throws {
        try await withNativeAutomatic { f in
            f.port.assets.append(nativeAutomaticAsset("explicit-visible-start", at: 2))
            // Fixture is deliberately attached to an inactive lifecycle, like a returning sheet.
            let requested = await f.controller.startNativeForegroundBackup(using: f.manager, foregroundIsActive: true)
            let task = try #require(requested)
            await f.track(task)?.value
            let cold = try await f.journal()
            #expect(cold.nativeForegroundBackupEnabled == true)
            #expect(cold.jobs.first { $0.source.localID == "explicit-visible-start" }?.stage == .completed)
            #expect(f.port.scans == 1 && f.exporter.observations.count == 1)
        }
    }

    /// 手动首轮只扫一次；导出期间到达的新照片事件必须保留，并在首轮后恰好续扫一次。
    @Test(.timeLimit(.minutes(1)))
    func photosEventDuringManualUploadRunsOneFollowingCycle() async throws {
        try await withNativeAutomatic { f in
            f.port.assets.append(nativeAutomaticAsset("manual-held", at: 2))
            f.exporter.hold = true
            let requested = await f.controller.startNativeForegroundBackup(using: f.manager, foregroundIsActive: true)
            let manual = try #require(f.track(requested))
            try #require(await f.exporter.waitUntilHeld())
            #expect(f.port.scans == 1)
            f.port.assets.append(nativeAutomaticAsset("arrived-during-manual", at: 3))
            #expect(f.controller.automaticLibraryChanged() == nil)
            f.exporter.hold = false
            f.exporter.release()
            await manual.value
            // 条件未变化时只返回已有自动任务，不人为创建第二个事件。
            let pending = f.controller.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true)
            await f.track(pending)?.value
            let saved = try await f.journal()
            #expect(f.port.scans == 2)
            #expect(saved.jobs.allSatisfy { $0.stage == .completed })
            #expect(f.exporter.observations.map(\.localID) == ["manual-held", "arrived-during-manual"])
            #expect(f.server.counts == [1, 2, 2, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func anExplicitlyInactiveStartCannotBorrowAnOlderActiveLifecycle() async throws {
        try await withNativeAutomatic { f in
            let diagnostics = f.root.appending(path: "manual-rejection.json")
            let cold = f.makeController(diagnosticsURL: diagnostics)
            await cold.load(using: f.manager)
            await f.track(cold.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true))?.value
            let before = cold.status
            #expect(await cold.startNativeForegroundBackup(using: f.manager, foregroundIsActive: false) == nil)
            let saved = try await f.journal()
            #expect(saved.nativeForegroundBackupEnabled != true && cold.status != before)
            #expect(f.port.scans == 0 && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            let values = try #require(JSONSerialization.jsonObject(with: Data(contentsOf: diagnostics)) as? [String: Any])
            #expect(values["phase"] as? String == "backupStartRejected" && values["startReason"] as? String == "inactive")
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: [false, true])
    func manualStartSavesOnlyTheCloudDraftThenScansOnce(_ oldCloud: Bool) async throws {
        try await withNativeAutomatic(cloud: oldCloud) { f in
            let beforeJournal = try await f.journal()
            let original = try #require(beforeJournal.jobs.first)
            let before = try nativeAutomaticPayload(original)
            f.port.assets.append(nativeAutomaticAsset("cloud-draft-direct-start", at: 2))
            f.controller.allowCloud = !oldCloud
            try #require(f.controller.requiresSelectionScan)
            let requested = await f.controller.startNativeForegroundBackup(using: f.manager, foregroundIsActive: true)
            let task = try #require(requested)
            await f.track(task)?.value
            let saved = try await f.journal()
            #expect(saved.allowCloud == !oldCloud && saved.nativeForegroundBackupEnabled == true)
            #expect(!f.controller.requiresSelectionScan && !f.controller.preparingNativeSources)
            #expect(f.port.scans == 1 && f.exporter.observations.map(\.allowCloud) == [!oldCloud])
            let retained = try #require(saved.jobs.first { $0.id == original.id })
            #expect(try nativeAutomaticPayload(retained) == before)
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: [false, true])
    func cloudHeaderUpdatesPreserveEveryJobAndConsent(_ cloud: Bool) async throws {
        try await withNativeAutomatic(cloud: cloud) { f in
            var journal = try await f.journal()
            let failed = nativeAutomaticAsset("keep-failed", at: 2).source
            let paused = nativeAutomaticAsset("keep-paused", at: 3).source
            // 原生队列通过全库扫描追加，不能调用仅面向旧相簿模式的 enqueue。
            try journal.applyLibraryScan(PhotoBackupLibraryScan.plan((journal.jobs.map(\.source) + [failed, paused]).map {
                .init(source: $0, capturedAt: .distantPast)
            }), allowCloud: cloud)
            let failedID = try #require(journal.jobs.first { $0.source == failed }?.id)
            let pausedID = try #require(journal.jobs.first { $0.source == paused }?.id)
            try journal.update(failedID) { $0.fail(.network) }
            try journal.update(pausedID) { $0.pause() }
            try await f.store.savePhotoBackups(journal, scope: f.scope)
            let before = try journal.jobs.map(nativeAutomaticPayload)
            try await f.store.updatePhotoBackupAutomationSettings(scope: f.scope, nativeAllowCloud: !cloud)
            let saved = try await f.journal()
            #expect(saved.allowCloud == !cloud && saved.nativeForegroundBackupEnabled == journal.nativeForegroundBackupEnabled)
            #expect(try saved.jobs.map(nativeAutomaticPayload) == before)
            #expect(saved.foregroundAutomaticEnabled == journal.foregroundAutomaticEnabled
                && saved.backgroundAutomaticEnabled == journal.backgroundAutomaticEnabled)
            var rejected = false
            do { try await f.store.updatePhotoBackupAutomationSettings(scope: MediaAccountScope(session: f.otherAccount), nativeAllowCloud: true) }
            catch { rejected = true }
            let stillCurrent = try await f.journal()
            #expect(rejected && stillCurrent.allowCloud == !cloud)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func aLegacyHeaderCannotAcceptTheNativeCloudShortcut() async throws {
        try await withNativeAutomatic(legacy: true) { f in
            let before = try await f.journal()
            var rejected = false
            do { try await f.store.updatePhotoBackupAutomationSettings(scope: f.scope, nativeAllowCloud: true) }
            catch { rejected = true }
            let saved = try await f.journal()
            #expect(rejected && saved.scanSource == before.scanSource && saved.scanSource != .nativeLibrary && saved.allowCloud == before.allowCloud)
            #expect(saved.foregroundAutomaticEnabled == before.foregroundAutomaticEnabled)
            #expect(try saved.jobs.map(nativeAutomaticPayload) == before.jobs.map(nativeAutomaticPayload))
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: [false, true])
    func productionProgressPortPublishesCountsAndRejectsAnInvalidInventory(_ invalid: Bool) async throws {
        try await withNativeAutomatic { f in
            let before = try await f.journal()
            let witness = NativeManualScanWitness()
            let values = (0 ..< 128).map { nativeAutomaticAsset("progress-\($0)", at: Double($0 + 2)) }
            let controller = PhotoBackupController(store: f.store, exporter: f.exporter,
                                                   authorizationStatus: { f.port.authorization }, observeAutomaticPhotos: false,
                                                   scanSource: .nativeLibrary, progressiveLibraryScanner: { validate, progress in
                                                       for done in [0, 64, invalid ? 129 : 128] {
                                                           try validate(); try await progress(done, 128)
                                                           if let owner = witness.controller {
                                                               witness.observedDone.append(owner.nativeScanDone)
                                                               #expect(owner.preparingNativeSources && owner.nativeScanTotal == 128)
                                                               #expect(owner.progressFraction == Double(done) / 128)
                                                           }
                                                       }
                                                       return values
                                                   })
            witness.controller = controller
            await controller.load(using: f.manager)
            let requested = controller.scanLibrary(using: f.manager)
            let task = try #require(requested)
            await task.value
            let after = try await f.journal()
            #expect(witness.observedDone == (invalid ? [0, 64] : [0, 64, 128]))
            #expect(!controller.running && !controller.preparingNativeSources)
            #expect(f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            if invalid {
                #expect(try after.jobs.map(nativeAutomaticPayload) == before.jobs.map(nativeAutomaticPayload))
            } else {
                #expect(after.jobs.count == before.jobs.count + values.count)
            }
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: [false, true])
    func preparingQueuePersistsPauseAndDefersMatchedVersionsWithoutReadingOriginals(_ cloud: Bool) async throws {
        try await withNativeAutomatic(enabled: true, cloud: cloud) { f in
            let before = try await f.journal()
            try #require(before.nativeForegroundBackupEnabled == true && f.port.scans == 0)
            let baseline = try #require(before.jobs.first { $0.source.localID == "baseline" })
            let baselineBytes = try nativeAutomaticPayload(baseline)
            let matched = nativeAutomaticAsset("display-matched", at: 2)
            f.port.assets += [matched, nativeAutomaticAsset("needs-original-check", at: 3)]
            f.port.displayEvidence[matched.source.localID] = nativeAutomaticDisplayEvidence(matched.source)
            let task = try #require(await f.controller.prepareQueue(using: f.manager))
            await f.track(task)?.value
            let prepared = try await f.journal()
            #expect(prepared.nativeForegroundBackupEnabled == false && !f.controller.nativeForegroundBackupEnabled)
            #expect(prepared.allowCloud == cloud && !f.controller.requiresSelectionScan)
            #expect(prepared.jobs.count == 2 && !prepared.jobs.contains { $0.source.localID == matched.source.localID })
            let candidate = try #require(prepared.jobs.first { $0.source.localID == "needs-original-check" })
            #expect(candidate.stage == .queued && candidate.attempts == 0 && candidate.primaryAssetID == nil && candidate.motionAssetID == nil)
            let retained = try #require(prepared.jobs.first { $0.id == baseline.id })
            #expect(try nativeAutomaticPayload(retained) == baselineBytes)
            #expect(f.port.evidenceReads > 0 && f.port.scans == 1 && f.port.albumReads == 0)
            let scans = f.port.scans
            await f.activate()?.value
            await f.request()?.value
            await f.track(f.controller.networkRouteValidated(using: f.manager, scope: f.scope, eventID: UUID()))?.value
            #expect(f.port.scans == scans && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: [false, true])
    func preparingNativeQueueWithCloudDraftStillPersistsPauseAndPreservesTheDraft(_ savedCloud: Bool) async throws {
        try await withNativeAutomatic(enabled: true, cloud: savedCloud) { f in
            let before = try await f.journal()
            try #require(before.version == 5 && before.nativeForegroundBackupEnabled == true)
            f.port.assets.append(nativeAutomaticAsset("cloud-draft-candidate", at: 2))
            let draft = !savedCloud
            f.controller.allowCloud = draft
            try #require(f.controller.requiresSelectionScan && f.controller.nativeForegroundBackupEnabled && f.port.scans == 0)
            let task = try #require(await f.controller.prepareQueue(using: f.manager))
            await f.track(task)?.value
            let prepared = try await f.journal()
            #expect(prepared.version == 5 && prepared.nativeForegroundBackupEnabled == false)
            #expect(prepared.allowCloud == draft && f.controller.allowCloud == draft && !f.controller.requiresSelectionScan)
            let candidate = try #require(prepared.jobs.first { $0.source.localID == "cloud-draft-candidate" })
            #expect(candidate.stage == .queued && candidate.attempts == 0)
            await f.activate()?.value
            await f.request()?.value
            await f.track(f.controller.networkRouteValidated(using: f.manager, scope: f.scope, eventID: UUID()))?.value
            let cold = f.makeController()
            await cold.load(using: f.manager)
            await f.track(cold.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true))?.value
            #expect(!cold.nativeForegroundBackupEnabled && cold.allowCloud == draft)
            #expect(f.port.scans == 1 && f.port.albumReads == 0 && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func preparingLegacyQueueCannotPromoteAlbumAutomaticConsent() async throws {
        try await withNativeAutomatic(cloud: true, legacy: true) { f in
            let before = try await f.journal()
            try #require(before.foregroundAutomaticEnabled == true && f.controller.requiresSelectionScan)
            await f.activate()?.value
            let task = try #require(await f.controller.prepareQueue(using: f.manager))
            await f.track(task)?.value
            let prepared = try await f.journal()
            #expect(prepared.version == 4 && prepared.scanSource == .nativeLibrary && prepared.nativeForegroundBackupEnabled != true)
            #expect(prepared.allowCloud && prepared.foregroundAutomaticEnabled != true && prepared.backgroundAutomaticEnabled != true
                && prepared.foregroundNetworkRecoveryEnabled != true)
            #expect(!prepared.jobs.isEmpty && prepared.jobs.allSatisfy { $0.stage == .queued && $0.attempts == 0 })
            #expect(!f.controller.requiresSelectionScan && !f.controller.nativeForegroundBackupEnabled)
            await f.request()?.value
            #expect(f.port.scans == 1 && f.port.albumReads == 0 && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: ["cancel", "account"])
    func retiredQueuePreparationCannotAddCandidatesOrStartOriginals(_ reason: String) async throws {
        try await withNativeAutomatic(enabled: true, cloud: true) { f in
            let before = try await f.journal()
            let baseline = try #require(before.jobs.first)
            let baselineBytes = try nativeAutomaticPayload(baseline)
            f.port.assets.append(nativeAutomaticAsset("late-prepared-candidate", at: 2))
            let gate = NativeAutomaticConsentGate()
            f.port.beforeScanReturn = { await gate.hold() }
            defer { gate.release(); f.port.beforeScanReturn = nil }
            let task = try #require(await f.controller.prepareQueue(using: f.manager))
            _ = f.track(task)
            _ = f.track(Task { await task.value; gate.operationFinished() })
            try #require(await gate.waitForEntry())
            if reason == "cancel" {
                task.cancel()
            } else {
                f.manager.configure(session: f.otherAccount, endpoint: f.endpoint)
            }
            gate.release(); await task.value
            let saved = try await f.journal()
            #expect(saved.nativeForegroundBackupEnabled == false && saved.allowCloud)
            #expect(saved.jobs.count == before.jobs.count && !saved.jobs.contains { $0.source.localID == "late-prepared-candidate" })
            let retained = try #require(saved.jobs.first { $0.id == baseline.id })
            #expect(try nativeAutomaticPayload(retained) == baselineBytes)
            #expect(f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            if reason == "account" {
                let other = try await f.store.loadPhotoBackups(scope: MediaAccountScope(session: f.otherAccount))
                #expect(other.jobs.isEmpty && other.nativeForegroundBackupEnabled != true)
            } else {
                let scans = f.port.scans
                await f.activate()?.value; await f.request()?.value
                #expect(f.port.scans == scans && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            }
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: [false, true])
    func defaultOffAndLegacyConsentNeverAuthorizeNativeOriginals(_ legacy: Bool) async throws {
        try await withNativeAutomatic(legacy: legacy) { f in
            f.port.assets.append(nativeAutomaticAsset("not-authorized", at: 2))
            await f.activate()?.value
            await f.request()?.value
            await f.track(f.controller.networkRouteValidated(using: f.manager, scope: f.scope, eventID: UUID()))?.value
            let cold = try await f.journal()
            #expect(cold.nativeForegroundBackupEnabled != true && !f.controller.nativeForegroundBackupEnabled)
            #expect(f.port.scans == 0 && f.port.albumReads == 0 && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            #expect(f.controller.runSystemBackground(using: f.manager) == nil)
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: [false, true])
    func explicitNativeStartPersistsSeparateConsentAndOriginalCloudChoice(_ cloud: Bool) async throws {
        try await withNativeAutomatic(cloud: cloud) { f in
            f.port.assets.append(nativeAutomaticAsset("manual-first", at: 2))
            await f.activate()?.value
            let requested = await f.controller.startNativeForegroundBackup(using: f.manager)
            let task = try #require(requested)
            await f.track(task)?.value
            let cold = try await f.journal()
            #expect(cold.version == 5 && cold.nativeForegroundBackupEnabled == true && cold.allowCloud == cloud)
            #expect(cold.foregroundAutomaticEnabled != true && cold.backgroundAutomaticEnabled != true && cold.foregroundNetworkRecoveryEnabled != true)
            #expect(cold.jobs.first { $0.source.localID == "manual-first" }?.stage == .completed)
            #expect(f.exporter.observations.map(\.allowCloud) == [cloud] && f.server.counts == [1, 1, 1, 0])
            #expect(f.controller.runSystemBackground(using: f.manager) == nil)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func photosEventsUploadNewItemsAndChecksumDeduplicateWithoutReplayingCompleted() async throws {
        try await withNativeAutomatic(enabled: true, cloud: true) { f in
            let initial = try await f.journal()
            let baseline = try #require(initial.jobs.first { $0.source.localID == "baseline" })
            let before = try nativeAutomaticPayload(baseline)
            f.port.assets.append(nativeAutomaticAsset("new-one", at: 2))
            await f.activate()?.value
            #expect(f.server.counts == [1, 1, 1, 0] && f.exporter.observations.map(\.localID) == ["new-one"])
            await f.request()?.value
            #expect(f.server.counts == [1, 1, 1, 0] && f.exporter.observations.count == 1)
            f.port.assets.append(nativeAutomaticAsset("new-two-same-bytes", at: 3))
            await f.request()?.value
            let cold = try await f.journal()
            #expect(f.server.counts == [1, 2, 2, 0] && f.exporter.observations.count == 2)
            #expect(cold.jobs.allSatisfy { $0.stage == .completed } && f.exporter.observations.allSatisfy { $0.stage == .exporting && $0.allowCloud })
            #expect(f.server.statisticsReads.withLock { $0 } == 1)
            #expect(f.server.direct.withLock { $0 } == 1)
            #expect(cold.jobs.last { $0.source.localID == "new-two-same-bytes" }?.primaryWasDuplicate == true)
            let retained = try #require(cold.jobs.first { $0.source.localID == "baseline" })
            #expect(try nativeAutomaticPayload(retained) == before)
            #expect(f.exporter.directories.allSatisfy { !FileManager.default.fileExists(atPath: $0.path) })
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func coldForegroundRestoresOnlyTheSavedNativeConsent() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            f.port.assets.append(nativeAutomaticAsset("arrived-while-closed", at: 2))
            let cold = f.makeController()
            await cold.load(using: f.manager)
            await f.track(cold.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true))?.value
            let saved = try await f.journal()
            #expect(cold.nativeForegroundBackupEnabled && saved.nativeForegroundBackupEnabled == true)
            #expect(saved.jobs.first { $0.source.localID == "arrived-while-closed" }?.stage == .completed)
            #expect(f.server.counts == [1, 1, 1, 0] && f.exporter.observations.count == 1)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func backgroundDuringConsentPersistenceCannotStartOriginalsUntilForeground() async throws {
        try await withNativeAutomatic { f in
            await f.activate()?.value
            f.port.assets.append(nativeAutomaticAsset("consent-background-race", at: 2))
            let gate = NativeAutomaticConsentGate()
            defer { gate.release() }
            let blocker = Task<Void, Never> {
                _ = try? await PhotoBackupRunCoordinator.perform(scope: f.scope) { await gate.hold() }
                gate.operationFinished()
            }
            _ = f.track(blocker)
            try #require(await gate.waitForEntry())
            withObservationTracking { _ = f.controller.configuringAutomatic } onChange: {
                Task { @MainActor in gate.consentStarted(f.controller.configuringAutomatic) }
            }
            let start = Task<Void, Never> {
                let work = await f.controller.startNativeForegroundBackup(using: f.manager)
                await f.track(work)?.value
                gate.startFinished()
            }
            _ = f.track(start)
            try #require(await gate.waitForConsent())
            let inactive = f.controller.automaticConditionsChanged(using: f.manager, scope: f.scope, active: false)
            gate.release()
            await blocker.value; await start.value; await f.track(inactive)?.value
            let saved = try await f.journal()
            #expect(saved.nativeForegroundBackupEnabled == true && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
            await f.activate()?.value
            #expect(f.server.counts == [1, 1, 1, 0] && f.exporter.observations.map(\.localID) == ["consent-background-race"])
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func offlinePausePersistsBeforeConnectionReturns() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            await f.activate()?.value
            let beforeScans = f.port.scans
            f.manager.configure(session: f.account, endpoint: nil)
            await f.track(f.controller.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true))?.value
            await f.controller.setNativeForegroundBackupEnabled(false, using: f.manager)
            let paused = try await f.journal()
            #expect(paused.nativeForegroundBackupEnabled == false && !f.controller.nativeForegroundBackupEnabled)
            f.port.assets.append(nativeAutomaticAsset("arrived-after-offline-pause", at: 2))
            f.manager.configure(session: f.account, endpoint: f.endpoint)
            await f.activate()?.value
            await f.track(f.controller.networkRouteValidated(using: f.manager, scope: f.scope, eventID: UUID()))?.value
            #expect(f.server.counts == [0, 0, 0, 0] && f.exporter.observations.isEmpty && f.port.scans == beforeScans)
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func explicitPausePersistsAndBlocksPhotosNetworkAndColdForegroundRestart() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            await f.activate()?.value
            await f.controller.setNativeForegroundBackupEnabled(false, using: f.manager)
            f.port.assets.append(nativeAutomaticAsset("after-explicit-pause", at: 2))
            let before = f.server.counts, scans = f.port.scans
            await f.request()?.value
            await f.track(f.controller.networkRouteValidated(using: f.manager, scope: f.scope, eventID: UUID()))?.value
            let cold = f.makeController()
            await cold.load(using: f.manager)
            await f.track(cold.automaticConditionsChanged(using: f.manager, scope: f.scope, active: true))?.value
            let saved = try await f.journal()
            #expect(saved.nativeForegroundBackupEnabled == false && !cold.nativeForegroundBackupEnabled)
            #expect(f.server.counts == before && f.port.scans == scans && f.exporter.observations.isEmpty)
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: ["background", "permission", "account"])
    func lateResourcesCannotCompleteAfterLifecycleOrAuthorizationRetirement(_ reason: String) async throws {
        try await withNativeAutomatic(enabled: true) { f in
            f.port.assets.append(nativeAutomaticAsset("held-original", at: 2))
            f.exporter.hold = true
            let first = try #require(f.activate())
            try #require(await f.exporter.waitUntilHeld())
            let retirement: Task<Void, Never>?
            if reason == "background" {
                retirement = f.controller.automaticConditionsChanged(using: f.manager, scope: f.scope, active: false)
            } else if reason == "permission" {
                f.port.authorization = .denied
                retirement = nil
            } else {
                let other = f.otherAccount
                f.manager.configure(session: other, endpoint: f.endpoint)
                retirement = f.controller.automaticConditionsChanged(using: f.manager, scope: MediaAccountScope(session: other), active: true)
            }
            f.exporter.release()
            await f.track(retirement)?.value
            await first.value
            let saved = try await f.journal()
            let held = try #require(saved.jobs.first { $0.source.localID == "held-original" })
            #expect(held.stage != .completed && held.attempts == 1 && held.primaryAssetID == nil && held.primaryChecksum == nil)
            #expect(f.server.counts == [0, 0, 0, 0] && f.exporter.observations.count == 1)
            if reason == "account" {
                let other = try await SQLiteLibraryIndexStore(databaseURL: f.database).loadPhotoBackups(scope: MediaAccountScope(session: f.otherAccount))
                #expect(other.nativeForegroundBackupEnabled != true && other.jobs.isEmpty)
            }
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func nativeRecoveryNeverRequeuesFailedCancelledOrUnconfirmedOriginals() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            let names = ["failed", "cancelled", "receipt", "safe-unattempted"]
            f.port.assets += names.enumerated().map { nativeAutomaticAsset($0.element, at: Double($0.offset + 2)) }
            var saved = try await f.journal()
            try saved.applyLibraryScan(PhotoBackupLibraryScan.plan(f.port.assets), allowCloud: saved.allowCloud)
            for job in saved.jobs where names.contains(job.source.localID) {
                try saved.update(job.id) { value in
                    switch value.source.localID {
                    case "failed": try value.begin(); value.fail(.network)
                    case "cancelled": value.cancel()
                    case "receipt":
                        try value.begin(); try value.exported(); try value.recordPrimary(UUID(), duplicate: false, checksum: nativeAutomaticDigest); value.pause()
                    default: value.pause()
                    }
                }
            }
            try await f.store.savePhotoBackups(saved, scope: f.scope)
            await f.activate()?.value
            await f.track(f.controller.networkRouteValidated(using: f.manager, scope: f.scope, eventID: UUID()))?.value
            let cold = try await f.journal()
            #expect(cold.jobs.first { $0.source.localID == "failed" }?.stage == .failed)
            #expect(cold.jobs.first { $0.source.localID == "cancelled" }?.stage == .cancelled)
            let receipt = try #require(cold.jobs.first { $0.source.localID == "receipt" })
            #expect(receipt.stage == .paused && receipt.primaryAssetID != nil && receipt.primaryChecksum == nativeAutomaticDigest && receipt.attempts == 1)
            #expect(cold.jobs.first { $0.source.localID == "safe-unattempted" }?.stage == .completed)
            #expect(f.exporter.observations.map(\.localID) == ["safe-unattempted"] && f.server.counts == [1, 1, 1, 0])
        }
    }

    @Test(.timeLimit(.minutes(1)))
    func enabledRuleWaitsForExistingPhotosPermissionWithoutScanning() async throws {
        try await withNativeAutomatic(enabled: true) { f in
            f.port.authorization = .denied
            f.port.assets.append(nativeAutomaticAsset("permission-wait", at: 2))
            await f.activate()?.value
            await f.request()?.value
            #expect(f.port.scans == 0 && f.port.albumReads == 0 && f.exporter.observations.isEmpty && f.server.counts == [0, 0, 0, 0])
        }
    }
}

@MainActor private func withNativeAutomatic(enabled: Bool = false, cloud: Bool = false, legacy: Bool = false,
                                            _ body: @MainActor (NativeAutomaticFixture) async throws -> Void) async throws
{
    let f = try await NativeAutomaticFixture(cloud: cloud, legacy: legacy)
    do {
        if enabled {
            await f.controller.setNativeForegroundBackupEnabled(true, using: f.manager)
        }
        try await body(f)
        await f.close()
    } catch { await f.close(); throw error }
}

private nonisolated let nativeAutomaticDigest = "qZk+NkcGgWq6PiVxeFDCbJzQ2J0="
private nonisolated let nativeAutomaticHex = "a9993e364706816aba3e25717850c26c9cd0d89d"
private nonisolated let nativeAutomaticRemote = "22222222-2222-4222-8222-222222222222"

private nonisolated func nativeAutomaticAsset(_ id: String, at time: TimeInterval) -> PhotoBackupScannedAsset {
    .init(source: .init(localID: id, modifiedAt: Date(timeIntervalSince1970: time), kind: .photo), capturedAt: Date(timeIntervalSince1970: time))
}

private nonisolated func nativeAutomaticPayload(_ job: PhotoBackupJob) throws -> Data {
    let encoder = JSONEncoder(); encoder.outputFormatting = [.sortedKeys]; return try encoder.encode(job)
}

private nonisolated func nativeAutomaticDisplayEvidence(_ source: PhotoBackupSource) -> PhotoBackupDisplayAliasEvidence {
    let identity = LocalPhotoIdentity(localIdentifier: source.localID, modificationDate: source.modifiedAt, mediaKind: .image)
    let association = LocalMediaAssociation(remoteID: UUID(), remoteRevision: Date(timeIntervalSince1970: 20),
                                            localIdentity: identity, checksum: nativeAutomaticDigest, source: .exactCloudIdentity)
    let work = LocalPhotoDisplayLocalWork(localID: source.localID, cloudID: "synthetic:matched-cloud-id", identityVersion: "synthetic-current-version",
                                          evidenceHash: "synthetic-accepted-evidence", result: .matched, reason: .matched)
    return .init(association: association, work: work)
}

@MainActor private final class NativeAutomaticPhotos {
    var preflightFailures = 0
    var authorization: PHAuthorizationStatus = .authorized
    var assets = [nativeAutomaticAsset("baseline", at: 1)]
    private(set) var scans = 0
    var albumReads = 0
    var displayEvidence: [String: PhotoBackupDisplayAliasEvidence] = [:]
    private(set) var evidenceReads = 0
    var beforeScanReturn: (@MainActor () async throws -> Void)?
    func scan(_ validate: @escaping @MainActor @Sendable () throws -> Void) async throws -> [PhotoBackupScannedAsset] {
        scans += 1; try Task.checkCancellation(); try validate()
        try await beforeScanReturn?()
        try Task.checkCancellation(); try validate()
        return assets
    }

    func evidence(_ ids: [String]) -> [PhotoBackupDisplayAliasEvidence] {
        evidenceReads += 1
        return ids.compactMap { displayEvidence[$0] }
    }
}

@MainActor private final class NativeAutomaticPreflight: PhotoBackupPreflighting {
    let port: NativeAutomaticPhotos
    init(port: NativeAutomaticPhotos) {
        self.port = port
    }

    func plan(jobs: [PhotoBackupJob], scope _: MediaAccountScope, client _: any PhotoBackupContinuityQuerying, verificationIDs _: Set<UUID>,
              progress: @MainActor (Int, Int) -> Void, validateContext: @MainActor () throws -> Void) async throws -> PhotoBackupPreflightPlan
    {
        try Task.checkCancellation(); try validateContext()
        if port.preflightFailures > 0 {
            port.preflightFailures -= 1
            throw LocalMediaMetadataError.sourceChanged
        }
        progress(jobs.count, jobs.count)
        return .init(allowed: Set(jobs.map(\.source)), existing: [], review: [])
    }
}

@MainActor private final class NativeAutomaticFixture {
    let root: URL
    let database: URL
    let endpoint: URL
    let scope: MediaAccountScope
    let account: AccountSession
    let otherAccount: AccountSession
    let store: SQLiteLibraryIndexStore
    let manager: LibraryManagementController
    let controller: PhotoBackupController
    let port: NativeAutomaticPhotos
    let exporter: NativeAutomaticExporter
    let server: NativeAutomaticServer
    private var controllers: [PhotoBackupController]
    private var tasks: [Task<Void, Never>] = []
    private var observers: [Task<Void, Never>] = []

    init(cloud: Bool, legacy: Bool) async throws {
        let root = FileManager.default.temporaryDirectory.appending(path: "NativeAutomatic-" + UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        self.root = root
        let database = root.appending(path: "index.sqlite"), endpoint = URL(string: "https://native-auto-" + UUID().uuidString.lowercased() + ".invalid/api")!
        self.database = database; self.endpoint = endpoint
        let account = nativeAutomaticAccount(endpoint: endpoint), scope = MediaAccountScope(session: account)
        self.scope = scope; self.account = account; otherAccount = nativeAutomaticAccount(endpoint: endpoint)
        let store = SQLiteLibraryIndexStore(databaseURL: database), port = NativeAutomaticPhotos()
        self.store = store; self.port = port
        let exporter = NativeAutomaticExporter(root: root.appending(path: "exports"), store: store, scope: scope)
        self.exporter = exporter
        let server = NativeAutomaticServer(endpoint: endpoint, ownerID: account.userID)
        self.server = server; NativeAutomaticProtocol.install(server, host: endpoint.host!)
        let manager = LibraryManagementController(configurationFactory: {
            let configuration = URLSessionConfiguration.ephemeral; configuration.protocolClasses = [NativeAutomaticProtocol.self]; return configuration
        })
        self.manager = manager
        let controller = Self.controller(store: store, port: port, exporter: exporter)
        self.controller = controller; controllers = [controller]
        manager.configure(session: account, endpoint: endpoint)
        try await store.prepare(scope: scope)
        var journal = PhotoBackupJournal(namespace: scope.cacheNamespace)
        if legacy {
            let selection = try PhotoBackupAlbumSelection(included: ["legacy-only"], excluded: [])
            try journal.applyAlbumScan(selection.scan([.init(id: "legacy-only", assets: [])]), allowCloud: cloud)
            try journal.setForegroundAutomaticEnabled(true)
        } else {
            try journal.applyLibraryScan(PhotoBackupLibraryScan.plan(port.assets), allowCloud: cloud)
            let id = try #require(journal.jobs.first?.id)
            try journal.update(id) { value in
                try value.begin(); try value.exported(); try value.recordPrimary(UUID(), duplicate: false, checksum: nativeAutomaticDigest); try value.confirmVerifiedReceipt()
            }
        }
        try await store.savePhotoBackups(journal, scope: scope)
        await controller.load(using: manager)
        await controller.automaticConditionsChanged(using: manager, scope: scope, active: false)?.value
    }

    private static func controller(store: SQLiteLibraryIndexStore, port: NativeAutomaticPhotos, exporter: NativeAutomaticExporter,
                                   diagnosticsURL: URL? = nil, uploadWindow: PhotoBackupBackgroundWindow = .init()) -> PhotoBackupController
    {
        .init(store: store, exporter: exporter, albumLoader: {
            port.albumReads += 1; Issue.record("Native backup must not request album permission or selection"); throw LibraryWriteError.unavailable
        }, authorizationStatus: { port.authorization }, observeAutomaticPhotos: false, preflight: NativeAutomaticPreflight(port: port),
        scanSource: .nativeLibrary, libraryScanner: { validate in try await port.scan(validate) }, candidateEvidence: { ids, _ in port.evidence(ids) },
        diagnosticsURL: diagnosticsURL, uploadWindow: uploadWindow)
    }

    func makeController(diagnosticsURL: URL? = nil, uploadWindow: PhotoBackupBackgroundWindow = .init()) -> PhotoBackupController {
        let value = Self.controller(store: SQLiteLibraryIndexStore(databaseURL: database), port: port, exporter: exporter,
                                    diagnosticsURL: diagnosticsURL, uploadWindow: uploadWindow)
        controllers.append(value); return value
    }

    func activate() -> Task<Void, Never>? {
        track(controller.automaticConditionsChanged(using: manager, scope: scope, active: true))
    }

    func request() -> Task<Void, Never>? {
        track(controller.automaticLibraryChanged())
    }

    func track(_ task: Task<Void, Never>?) -> Task<Void, Never>? {
        guard let task else { return nil }
        tasks.append(task)
        observers.append(Task { [exporter] in await task.value; exporter.finished() })
        return task
    }

    func journal() async throws -> PhotoBackupJournal {
        try await SQLiteLibraryIndexStore(databaseURL: database).loadPhotoBackups(scope: scope)
    }

    func close() async {
        let retirements = controllers.map { $0.automaticConditionsChanged(using: manager, scope: manager.backupScope, active: false) }
        controllers.forEach { $0.cancel() }; tasks.forEach { $0.cancel() }; exporter.release(); exporter.finished()
        for task in retirements {
            await task?.value
        }
        for task in tasks {
            await task.value
        }
        for task in observers {
            await task.value
        }
        for value in controllers {
            await value.waitForCurrentWork()
        }
        exporter.beforeExport = nil
        manager.configure(session: nil, endpoint: nil)
        NativeAutomaticProtocol.remove(host: endpoint.host!)
        try? FileManager.default.removeItem(at: root)
    }
}

private nonisolated func nativeAutomaticAccount(endpoint: URL) -> AccountSession {
    .init(apiURL: endpoint, accessToken: "native-automatic-fixture", userID: UUID().uuidString.lowercased(), userEmail: "synthetic@example.invalid", name: "Synthetic", isAdmin: false,
          serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil))
}

@MainActor private final class NativeAutomaticExporter: PhotoBackupResourceExporting {
    struct Observation { let localID: String; let stage: PhotoBackupJob.Stage; let allowCloud: Bool }
    let root: URL
    let store: SQLiteLibraryIndexStore
    let scope: MediaAccountScope
    var hold = false
    var beforeExport: ((PhotoBackupSource) throws -> Void)?
    private(set) var observations: [Observation] = []
    private(set) var directories: [URL] = []
    private var gate: CheckedContinuation<Void, Never>?
    private var held = false
    private var ended = false
    private var waiters: [CheckedContinuation<Bool, Never>] = []
    init(root: URL, store: SQLiteLibraryIndexStore, scope: MediaAccountScope) {
        self.root = root; self.store = store; self.scope = scope
    }

    func export(_ source: PhotoBackupSource, allowCloud: Bool) async throws -> PhotoBackupResources {
        let saved = try await store.loadPhotoBackups(scope: scope)
        let job = try #require(saved.jobs.first { $0.source == source })
        observations.append(.init(localID: source.localID, stage: job.stage, allowCloud: allowCloud))
        try beforeExport?(source)
        if hold {
            await withCheckedContinuation { continuation in
                gate = continuation; held = true
                let pending = waiters; waiters = []; pending.forEach { $0.resume(returning: true) }
            }
        }
        // Deliberately returns a late synthetic resource after cancellation; the real Worker must reject it.
        let directory = root.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        directories.append(directory)
        let file = directory.appending(path: "synthetic.jpg"); try Data("abc".utf8).write(to: file)
        return .init(directory: directory, primary: .init(file: file, name: "synthetic.jpg"), motion: nil,
                     created: Date(timeIntervalSince1970: 100), modified: source.modifiedAt ?? Date(timeIntervalSince1970: 100), favorite: false)
    }

    func waitUntilHeld() async -> Bool {
        if held {
            return true
        }; if ended {
            return false
        }
        return await withCheckedContinuation { waiters.append($0) }
    }

    func release() {
        gate?.resume(); gate = nil
    }

    func finished() {
        ended = true
        let pending = waiters; waiters = []; pending.forEach { $0.resume(returning: false) }
    }
}

/// Holds the real account coordinator while the explicit consent setter is waiting to persist.
@MainActor private final class NativeUploadTime {
    var expire: PhotoBackupBackgroundWindow.Expiry?
    var ended = 0

    func window() -> PhotoBackupBackgroundWindow {
        PhotoBackupBackgroundWindow(requestTime: { expiration in
            self.expire = expiration
            return .init(rawValue: 23)
        }, endTime: { _ in self.ended += 1 })
    }
}

@MainActor private final class NativeAutomaticConsentGate {
    private enum Event: Hashable { case entry, consent }
    private var results: [Event: Bool] = [:]
    private var waiters: [Event: [CheckedContinuation<Bool, Never>]] = [:]
    private var continuation: CheckedContinuation<Void, Never>?
    private var released = false
    func hold() async {
        if released {
            return
        }
        await withCheckedContinuation { value in continuation = value; publish(.entry, true) }
    }

    func waitForEntry() async -> Bool {
        await wait(.entry)
    }

    func waitForConsent() async -> Bool {
        await wait(.consent)
    }

    func consentStarted(_ value: Bool) {
        publish(.consent, value)
    }

    func startFinished() {
        publish(.consent, false)
    }

    func operationFinished() {
        publish(.entry, false)
    }

    func release() {
        released = true; continuation?.resume(); continuation = nil
    }

    private func wait(_ event: Event) async -> Bool {
        if let value = results[event] {
            return value
        }
        return await withCheckedContinuation { waiters[event, default: []].append($0) }
    }

    private func publish(_ event: Event, _ value: Bool) {
        guard results[event] == nil else { return }
        results[event] = value
        let pending = waiters.removeValue(forKey: event) ?? []; pending.forEach { $0.resume(returning: value) }
    }
}

/// 合成原生备份服务端；锁内保存上传和同步确认状态，计数依次为查重、上传、fresh 读取和意外路由。
private final nonisolated class NativeAutomaticServer: Sendable {
    let endpoint: URL
    let ownerID: String
    /// 所有 HTTP 回调共享的锁内状态；确认后 GET 必须回读同一同步检查点。
    private struct State: Sendable { var counts = [0, 0, 0, 0]; var uploaded = false; var metadataAcknowledged = false; var uploadAllowsCellular: Bool? }
    private let state = Mutex(State())
    var counts: [Int] {
        state.withLock { $0.counts }
    }

    let initialCount = Mutex(1)
    let uploadReplyGate = Mutex<NativeAutomaticConsentGate?>(nil)
    let statisticsReads = Mutex(0)
    let direct = Mutex(0)
    var uploadAllowsCellular: Bool? {
        state.withLock { $0.uploadAllowsCellular }
    }

    init(endpoint: URL, ownerID: String) {
        self.endpoint = endpoint; self.ownerID = ownerID
    }

    /// request 仅接受本夹具账号的固定路由；返回状态码及响应字节，其他路径/正文形状一律抛错。
    func reply(_ request: URLRequest) throws -> (Int, Data) {
        guard request.value(forHTTPHeaderField: "Authorization") == "Bearer native-automatic-fixture", let url = request.url else { throw URLError(.userAuthenticationRequired) }
        // 合成旧后端明确不支持内容证明；能力探测不计入原片查重、上传和回读。
        if request.httpMethod == "GET", url == endpoint.appending(path: "fork/content/capabilities") {
            return (404, Data())
        }
        // 注入的旧预检仍由控制器补充完整下载来源快照；只返回无来源的完整合成同步流。
        if request.httpMethod == "GET", url == endpoint.appending(path: "sync/ack") {
            // 与真实服务端一致回读已确认的完成游标，不能每次假装远端没有检查点。
            let acknowledged = state.withLock { $0.metadataAcknowledged }
            let acks = acknowledged ? [["type": "SyncCompleteV1", "ack": "SyncCompleteV1|11111111-1111-4111-8111-111111111111"]] : []
            return try (200, JSONSerialization.data(withJSONObject: acks))
        }
        if request.httpMethod == "POST", url == endpoint.appending(path: "sync/stream") {
            return (200, Data((#"{"type":"SyncCompleteV1","data":{},"ack":"SyncCompleteV1|11111111-1111-4111-8111-111111111111"}"# + "\n").utf8))
        }
        if request.httpMethod == "POST", url == endpoint.appending(path: "sync/ack") {
            let object = try JSONSerialization.jsonObject(with: Self.body(request)) as? [String: [String]]
            guard object == ["acks": ["SyncCompleteV1|11111111-1111-4111-8111-111111111111"]] else { throw URLError(.cannotDecodeContentData) }
            state.withLock { $0.metadataAcknowledged = true }
            return (204, Data())
        }
        if request.httpMethod == "GET", url == endpoint.appending(path: "assets/statistics") {
            statisticsReads.withLock { $0 += 1 }
            return try (200, JSONSerialization.data(withJSONObject: ["total": initialCount.withLock { $0 }]))
        }
        if request.httpMethod == "POST", url == endpoint.appending(path: "assets/bulk-upload-check") {
            struct Check: Decodable { struct Item: Decodable { let id: String; let checksum: String }; let assets: [Item] }
            let value = try JSONDecoder().decode(Check.self, from: Self.body(request)), item = try #require(value.assets.first)
            guard value.assets.count == 1, UUID(uuidString: item.id) != nil, item.checksum == nativeAutomaticHex else { throw URLError(.cannotDecodeContentData) }
            let duplicate = state.withLock { $0.counts[0] += 1; return $0.uploaded }
            let result: [String: Any] = duplicate
                ? ["id": item.id, "action": "reject", "assetId": nativeAutomaticRemote, "isTrashed": false]
                : ["id": item.id, "action": "accept"]
            return try (200, JSONSerialization.data(withJSONObject: ["results": [result]]))
        }
        if request.httpMethod == "POST", url == endpoint.appending(path: "assets") {
            if request.value(forHTTPHeaderField: "x-immich-checksum") == nil {
                guard request.value(forHTTPHeaderField: "X-Unimich-SHA256") == nil else { throw URLError(.badServerResponse) }
                direct.withLock { $0 += 1 }
            } else {
                guard request.value(forHTTPHeaderField: "x-immich-checksum") == nativeAutomaticHex,
                      request.value(forHTTPHeaderField: "X-Unimich-SHA256") == "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" else { throw URLError(.badServerResponse) }
            }
            guard request.value(forHTTPHeaderField: "Content-Type")?.hasPrefix("multipart/form-data; boundary=") == true else { throw URLError(.cannotDecodeContentData) }
            let duplicate = state.withLock { value in
                let previous = value.uploaded
                value.counts[1] += 1; value.uploaded = true; value.uploadAllowsCellular = request.allowsCellularAccess
                return previous
            }
            return try (duplicate ? 200 : 201, JSONSerialization.data(withJSONObject: ["id": nativeAutomaticRemote, "status": duplicate ? "duplicate" : "created"]))
        }
        if request.httpMethod == "GET", url == endpoint.appending(path: "assets/" + nativeAutomaticRemote) {
            state.withLock { $0.counts[2] += 1 }
            let asset: [String: Any] = ["id": nativeAutomaticRemote, "ownerId": ownerID, "isFavorite": false, "visibility": "timeline", "isTrashed": false,
                                        "isOffline": false, "isEdited": false, "type": "IMAGE", "originalFileName": "synthetic.jpg", "checksum": nativeAutomaticDigest,
                                        "livePhotoVideoId": NSNull(), "exifInfo": NSNull()]
            return try (200, JSONSerialization.data(withJSONObject: asset))
        }
        state.withLock { $0.counts[3] += 1 }
        throw URLError(.unsupportedURL)
    }

    private static func body(_ request: URLRequest) throws -> Data {
        if let data = request.httpBody {
            return data
        }
        guard let input = request.httpBodyStream else { throw URLError(.cannotDecodeRawData) }
        input.open(); defer { input.close() }
        var data = Data(), buffer = [UInt8](repeating: 0, count: 1024)
        while true {
            let count = input.read(&buffer, maxLength: buffer.count)
            guard count >= 0 else { throw URLError(.cannotDecodeRawData) }
            if count == 0 {
                return data
            }
            data.append(contentsOf: buffer.prefix(count)); guard data.count <= 65536 else { throw URLError(.dataLengthExceedsMaximum) }
        }
    }
}

private final nonisolated class NativeAutomaticProtocol: URLProtocol, @unchecked Sendable {
    private static let servers = Mutex<[String: NativeAutomaticServer]>([:])
    private let stopped = Mutex(false)
    static func install(_ server: NativeAutomaticServer, host: String) {
        servers.withLock { $0[host] = server }
    }

    static func remove(host: String) {
        _ = servers.withLock { $0.removeValue(forKey: host) }
    }

    override class func canInit(with _: URLRequest) -> Bool {
        true
    }

    override class func canonicalRequest(for request: URLRequest) -> URLRequest {
        request
    }

    override func startLoading() {
        do {
            guard let url = request.url, let server = Self.servers.withLock({ $0[url.host ?? ""] }) else { throw URLError(.badURL) }
            let (status, data) = try server.reply(request)
            if request.httpMethod == "POST", url == server.endpoint.appending(path: "assets"),
               let gate = server.uploadReplyGate.withLock({ $0 })
            {
                let pending = PendingReply(responder: self, gate: gate, url: url, status: status, data: data)
                Task { await pending.deliver() }
                return
            }
            respond(url: url, status: status, data: data)
        } catch {
            if !stopped.withLock({ $0 }) {
                client?.urlProtocol(self, didFailWithError: error)
            }
        }
    }

    private nonisolated struct PendingReply: Sendable {
        let responder: NativeAutomaticProtocol
        let gate: NativeAutomaticConsentGate
        let url: URL
        let status: Int
        let data: Data

        @MainActor func deliver() async {
            await gate.hold()
            responder.respond(url: url, status: status, data: data)
        }
    }

    private func respond(url: URL, status: Int, data: Data) {
        let mime = url.path.hasSuffix("/sync/stream") ? "application/jsonlines+json" : "application/json"
        guard !stopped.withLock({ $0 }), let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: ["Content-Type": mime]) else { return }
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: data)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {
        stopped.withLock { $0 = true }
    }
}

@MainActor private final class NativeManualScanWitness {
    weak var controller: PhotoBackupController?
    var observedDone: [Int] = []
}
