import Foundation
import Testing
@testable import Unimich

@Suite("Offline saved backup progress")
@MainActor struct PhotoBackupOfflineProgressTests {
    @Test func disconnectedAccountRestoresSavedProgressWithoutQueueingWork() async throws {
        let root = FileManager.default.temporaryDirectory.appending(path: "OfflineBackup-\(UUID())")
        defer { try? FileManager.default.removeItem(at: root) }
        let session = try AccountSession(apiURL: #require(URL(string: "https://offline.example.invalid/api")), accessToken: "synthetic",
                                         userID: "11111111-1111-4111-8111-111111111111", userEmail: "synthetic@example.invalid", name: "Synthetic", isAdmin: false,
                                         serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil))
        let scope = MediaAccountScope(session: session)
        let store = SQLiteLibraryIndexStore(databaseURL: root.appending(path: "index.sqlite"))
        try await store.prepare(scope: scope)
        var journal = PhotoBackupJournal(namespace: scope.cacheNamespace)
        try journal.enqueue([.init(localID: "matched", modifiedAt: Date(timeIntervalSince1970: 100), kind: .photo),
                             .init(localID: "pending", modifiedAt: Date(timeIntervalSince1970: 100), kind: .photo)])
        let first = journal.jobs[0].id, second = journal.jobs[1].id
        try journal.update(first) { try $0.confirmExistingMatch() }
        try journal.update(second) { $0.pause() }
        try await store.savePhotoBackups(journal, scope: scope)
        let manager = LibraryManagementController()
        manager.configure(session: session, endpoint: nil)
        let controller = PhotoBackupController(store: store, observeAutomaticPhotos: false)
        await controller.load(using: manager)
        #expect(manager.client == nil && manager.backupScope == nil)
        #expect(controller.jobs.map(\.stage) == [.existing, .paused])
        #expect(controller.unattemptedSummary.matched == 1 && !controller.running)
        let saved = try await store.loadPhotoBackups(scope: scope)
        #expect(saved.jobs.map(\.id) == journal.jobs.map(\.id) && saved.jobs.map(\.stage) == [.existing, .paused])
    }
}

@Suite("Persistent upload scheduling")
@MainActor struct PhotoBackupTransferSchedulingTests {
    @Test func oldTransferSettingsDecodeWithoutExpandingNetworkConsent() throws {
        let old = Data(#"{"concurrentUploads":2,"nativeBackgroundEnabled":true}"#.utf8)
        let settings = try JSONDecoder().decode(PhotoBackupTransferSettings.self, from: old)
        #expect(settings.concurrentUploads == 2 && settings.nativeBackgroundEnabled && settings.wifiOnly == nil)
        let restored = try JSONDecoder().decode(PhotoBackupTransferSettings.self, from: JSONEncoder().encode(PhotoBackupTransferSettings(concurrentUploads: 3, wifiOnly: true)))
        #expect(restored.wifiOnly == true && restored.concurrentUploads == 3)
    }

    @Test func atomicClaimsAreUniqueAndReorderingPreservesActiveReceipts() async throws {
        let root = URL.temporaryDirectory.appending(path: "TransferScheduling-\(UUID())")
        defer { try? FileManager.default.removeItem(at: root) }
        let session = try AccountSession(apiURL: #require(URL(string: "https://schedule.invalid/api")), accessToken: "synthetic", userID: "owner", userEmail: "synthetic@example.invalid", name: "Synthetic", isAdmin: false, serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil))
        let scope = MediaAccountScope(session: session)
        let store = SQLiteLibraryIndexStore(databaseURL: root.appending(path: "index.sqlite"))
        try await store.prepare(scope: scope)
        var journal = PhotoBackupJournal(namespace: scope.cacheNamespace)
        try journal.enqueue((0 ..< 8).map { .init(localID: "source-\($0)", modifiedAt: .distantPast, kind: .photo) })
        try await store.savePhotoBackups(journal, scope: scope)
        async let a = store.claimNextPhotoBackup(scope: scope, preflight: nil)
        async let b = store.claimNextPhotoBackup(scope: scope, preflight: nil)
        async let c = store.claimNextPhotoBackup(scope: scope, preflight: nil)
        let claimed = try await [a, b, c].compactMap(\.self)
        #expect(Set(claimed.map(\.id)).count == 3 && claimed.allSatisfy { $0.attempts == 1 && $0.stage == .exporting })
        let waiting = Array(journal.jobs.dropFirst(3).reversed().map(\.id))
        try await store.reorderPhotoBackupWaiting(waiting, scope: scope)
        let restored = try await store.loadPhotoBackups(scope: scope)
        #expect(Array(restored.jobs.suffix(5).map(\.id)) == waiting)
        #expect(Array(restored.jobs.prefix(3).map(\.id)) == Array(journal.jobs.prefix(3).map(\.id)))
        #expect(restored.jobs.prefix(3).allSatisfy { $0.stage == .exporting && $0.attempts == 1 })
        let next = try #require(await store.claimNextPhotoBackup(scope: scope, preflight: nil))
        #expect(next.id == waiting.first)
        await #expect(throws: PhotoBackupStateError.invalidTransition) { try await store.reorderPhotoBackupWaiting(waiting, scope: scope) }
        let afterRejected = try await store.loadPhotoBackups(scope: scope)
        #expect(afterRejected.jobs.map(\.id) == restored.jobs.map(\.id))
    }

    @Test func claimDoesNotReadOriginalsOrIncreaseAttemptsForReviewAndExisting() async throws {
        let root = URL.temporaryDirectory.appending(path: "TransferReview-\(UUID())")
        defer { try? FileManager.default.removeItem(at: root) }
        let session = try AccountSession(apiURL: #require(URL(string: "https://review.invalid/api")), accessToken: "synthetic", userID: "owner", userEmail: "synthetic@example.invalid", name: "Synthetic", isAdmin: false, serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil))
        let scope = MediaAccountScope(session: session), store = SQLiteLibraryIndexStore(databaseURL: root.appending(path: "index.sqlite"))
        try await store.prepare(scope: scope)
        var journal = PhotoBackupJournal(namespace: scope.cacheNamespace)
        try journal.enqueue([.init(localID: "existing", modifiedAt: nil, kind: .photo), .init(localID: "review", modifiedAt: nil, kind: .photo)])
        try await store.savePhotoBackups(journal, scope: scope)
        let plan = PhotoBackupPreflightPlan(allowed: [], existing: [journal.jobs[0].source], review: [journal.jobs[1].source])
        let existing = try #require(await store.claimNextPhotoBackup(scope: scope, preflight: plan))
        let review = try #require(await store.claimNextPhotoBackup(scope: scope, preflight: plan))
        #expect(existing.stage == .existing && existing.attempts == 0 && existing.primaryAssetID == nil)
        #expect(review.stage == .failed && review.failure == .historyNeedsReview && review.attempts == 0)
        #expect(try await store.claimNextPhotoBackup(scope: scope, preflight: plan) == nil)
        let defaults = try await store.photoBackupTransferSettings(scope: scope)
        #expect(defaults.concurrentUploads == 1 && !defaults.nativeBackgroundEnabled)
        try await store.savePhotoBackupTransferSettings(.init(concurrentUploads: 3, nativeBackgroundEnabled: true), scope: scope)
        #expect(try await store.photoBackupTransferSettings(scope: scope) == .init(concurrentUploads: 3, nativeBackgroundEnabled: true))
        await #expect(throws: PhotoBackupStateError.invalidJournal) { try await store.savePhotoBackupTransferSettings(.init(concurrentUploads: 0), scope: scope) }
    }
}
