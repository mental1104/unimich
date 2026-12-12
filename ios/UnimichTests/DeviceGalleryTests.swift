import Foundation
import Testing
@testable import Unimich

/// 合成元数据覆盖设备优先展示与跨上传合并；测试不读取真实照片、不访问服务器。
@Suite("Device-first unified gallery")
struct DeviceGalleryTests {
    private let date = Date(timeIntervalSince1970: 1_800_000_000)
    private let remoteID = "10000000-0000-0000-0000-000000000001"

    /// 当前本机照片在没有任何远端目录和网络时仍进入主图库。
    @Test func deviceOnlyPhotoIsVisibleWithoutRemoteCatalog() throws {
        let local = asset("photos-local|camera")
        let merged = try DeviceGalleryMerge.snapshot(remote: snapshot([]), device: [local])
        #expect(Array(merged.assetsByBucket.values.joined()).map(\.id) == [local.id])
        #expect(merged.summaries.reduce(0) { $0 + $1.assetCount } == 1)
    }

    /// 合并只替换 API 身份；展示 ID、拍摄日期、网格位置不随上传完成变化。
    @Test func uploadedPhotoMergesWithRemoteAndKeepsPresentationIdentity() throws {
        var local = asset("photos-local|camera")
        local.deviceIdentity?.remoteID = remoteID
        let cloud = asset(remoteID, local: false)
        let merged = try DeviceGalleryMerge.snapshot(remote: snapshot([cloud]), device: [local])
        let all = merged.assetsByBucket.values.flatMap(\.self)
        #expect(all.count == 1)
        let result = try #require(all.first)
        #expect(result.id == cloud.id)
        #expect(result.presentationID == local.presentationID)
        #expect(result.captureLocalDate == local.captureLocalDate)
        let before = TimelineSemanticCatalog(assets: [local])
        let after = TimelineSemanticCatalog(assets: all)
        let size = CGSize(width: 390, height: 844)
        let oldProjection = TimelineSemanticProjection.complete(catalog: before, scale: .square, size: size, isPhone: true, dark: false)
        let newProjection = TimelineSemanticProjection.complete(catalog: after, scale: .square, size: size, isPhone: true, dark: false)
        #expect(oldProjection.items.map(\.id) == newProjection.items.map(\.id))
        #expect(after.assetIndexes[local.id] == after.assetIndexes[cloud.id])
    }

    /// 已上传但远端增量尚未到达时，本机条目不能被回执移除。
    @Test func receiptBeforeRemotePublicationDoesNotHidePhoto() throws {
        var local = asset("photos-local|camera")
        local.deviceIdentity?.remoteID = remoteID
        let merged = try DeviceGalleryMerge.snapshot(remote: snapshot([]), device: [local])
        #expect(Array(merged.assetsByBucket.values.joined()).first?.id == local.id)
    }

    /// 远端编辑版本与原显示关联不符时，两份不同内容不得被静默折叠。
    @Test func sameMillisecondFromDifferentDateDecodersMergesIntoOneRow() throws {
        let value = "2030-02-03T04:05:06.716Z"
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let timelineVersion = try #require(formatter.date(from: value))
        let detailVersion = try Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(value)
        var local = asset("photos-local|camera")
        local.deviceIdentity?.remoteID = remoteID
        local.deviceIdentity?.remoteDisplayRevision = detailVersion
        let base = asset(remoteID, local: false)
        let cloud = TimelineAssetSummary(id: base.id, ownerID: base.ownerID, capturedAt: base.capturedAt,
                                         uploadedAt: base.uploadedAt, localOffsetHours: 0, mediaKind: .image,
                                         durationMilliseconds: nil, aspectRatio: 1, isFavorite: false, visibility: .timeline,
                                         livePhotoVideoID: nil, projectionType: nil, thumbhash: nil, thumbnailRevision: timelineVersion)
        let merged = try DeviceGalleryMerge.snapshot(remote: snapshot([cloud]), device: [local])
        let all = Array(merged.assetsByBucket.values.joined())
        #expect(all.count == 1)
        #expect(all.first?.id == remoteID)
        #expect(all.first?.presentationID == local.presentationID)
        let state = GallerySyncState.presentation(identity: local.deviceIdentity, job: nil,
                                                  remoteID: remoteID, remoteRevision: timelineVersion,
                                                  remoteOnlyConfirmed: false, enabled: false, connected: false,
                                                  active: true, isExecuting: false)
        #expect(state == .both && !state.showsBadge)
    }

    @Test func millisecondRevisionComparisonDoesNotMergeRealChanges() throws {
        let first = try Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse("2030-02-03T04:05:06.716Z")
        let next = try Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse("2030-02-03T04:05:06.717Z")
        #expect(!RemoteDisplayRevision.matches(first, next))
        #expect(!RemoteDisplayRevision.matches(first, first.addingTimeInterval(0.001)))
        #expect(RemoteDisplayRevision.matches(first, Date(timeIntervalSince1970: first.timeIntervalSince1970)))
        let recovered = try JSONDecoder().decode(Date.self, from: JSONEncoder().encode(first))
        #expect(RemoteDisplayRevision.matches(first, recovered))
    }

    /// 远端编辑版本与原显示关联不符时，两份不同内容不得被静默折叠。
    @Test func mismatchedRemoteDisplayVersionIsNotCollapsed() throws {
        var local = asset("photos-local|camera")
        local.deviceIdentity?.remoteID = remoteID
        local.deviceIdentity?.remoteDisplayRevision = date.addingTimeInterval(-1)
        let merged = try DeviceGalleryMerge.snapshot(remote: snapshot([asset(remoteID, local: false)]), device: [local])
        #expect(Array(merged.assetsByBucket.values.joined()).count == 2)
    }

    /// Photos 权限撤销只移除设备来源，远端目录和既有资产仍可展示。
    @Test func permissionRevocationRetainsRemoteOnlyAssets() throws {
        let cloud = asset(remoteID, local: false)
        let merged = try DeviceGalleryMerge.snapshot(remote: snapshot([cloud]), device: [])
        #expect(Array(merged.assetsByBucket.values.joined()).map(\.id) == [remoteID])
        #expect(Array(merged.assetsByBucket.values.joined()).first?.deviceIdentity == nil)
    }

    /// 一个远端资产同时关联两个本机对象时，不能制造重复 UI 身份或丢掉第二个设备对象。
    @Test func ambiguousLocalCopiesNeverDuplicateRemoteRowIdentity() throws {
        var a = asset("photos-local|a"), b = asset("photos-local|b")
        a.deviceIdentity?.remoteID = remoteID; b.deviceIdentity?.remoteID = remoteID
        let merged = try DeviceGalleryMerge.snapshot(remote: snapshot([asset(remoteID, local: false)]), device: [a, b])
        let all = merged.assetsByBucket.values.flatMap(\.self)
        #expect(all.count == 2)
        #expect(Set(all.map(\.id)).count == 2)
        #expect(Set(all.map(\.presentationID)).count == 2)
    }

    /// 旧缓存不含新增可选字段时仍可解码；不会凭空制造本机身份。
    @Test func oldRemotePayloadRemainsDecodable() throws {
        let original = asset(remoteID, local: false)
        let data = try JSONEncoder().encode(original)
        let decoded = try JSONDecoder().decode(TimelineAssetSummary.self, from: data)
        #expect(decoded.deviceIdentity == nil && decoded.id == remoteID)
    }

    /// id 为合成时间线身份，local 控制是否附设备身份；所有日期和大小均为测试值。
    private func asset(_ id: String, local: Bool = true) -> TimelineAssetSummary {
        var asset = TimelineAssetSummary(id: id, ownerID: "synthetic", capturedAt: date, uploadedAt: date,
                                         localOffsetHours: 8, mediaKind: .image, durationMilliseconds: nil,
                                         aspectRatio: 1.5, isFavorite: false, visibility: .timeline,
                                         livePhotoVideoID: nil, projectionType: nil, thumbhash: nil, thumbnailRevision: date)
        if local {
            asset.deviceIdentity = .init(localID: String(id.dropFirst("photos-local|".count)), modifiedAt: date)
        }
        return asset
    }

    /// assets 构造已接受的远端快照；空数组代表首次启动尚无服务器目录。
    private func snapshot(_ assets: [TimelineAssetSummary]) -> TimelineBootstrapSnapshot {
        let bucket = TimelineBucketID(rawValue: "2027-01-01")
        return .init(generation: 1, summaries: assets.isEmpty ? [] : [.init(id: bucket, assetCount: assets.count)],
                     assetsByBucket: assets.isEmpty ? [:] : [bucket: assets], groupedCatalogs: .init(), isComplete: true)
    }
}

/// 同步图标由真实任务阶段与完整回执推导，不把存在关系当作上传完成。
@Suite("Gallery sync status")
struct GallerySyncStateTests {
    @Test func unschedulableWorkIsPausedAndNeverAddedToWaitingCount() {
        let counts = ["pending": 3, "paused": 7, "uploading": 2, "failed": 1, "synced": 20]
        let paused = GallerySyncState.liveCounts(counts, isExecuting: false, canSchedule: false)
        #expect(paused["pending"] == 0 && paused["paused"] == 12 && paused["uploading"] == 0)
        #expect(paused["failed"] == 1 && paused["synced"] == 20)
        let resumed = GallerySyncState.liveCounts(counts, isExecuting: true, activeCount: 2, canSchedule: true)
        #expect(resumed["pending"] == 3 && resumed["paused"] == 7 && resumed["uploading"] == 2)
    }

    @Test func savedInflightStagesAreNotLiveUploads() throws {
        let counts = ["uploading": 723, "pending": 4, "paused": 8, "failed": 2, "synced": 90]
        let idle = GallerySyncState.liveCounts(counts, isExecuting: false)
        #expect(idle["uploading"] == 0 && idle["pending"] == 727)
        #expect(idle["failed"] == 2 && idle["synced"] == 90 && idle["paused"] == 8)
        let live = GallerySyncState.liveCounts(counts, isExecuting: true)
        #expect(live["uploading"] == 1 && live["pending"] == 726)
        var saved = job
        try saved.begin()
        #expect(GallerySyncState.resolve(identity: identity, job: saved, enabled: false, connected: true,
                                         active: true, isExecuting: false) == .paused)
        #expect(GallerySyncState.resolve(identity: identity, job: saved, enabled: true, connected: true,
                                         active: true, isExecuting: false) == .pending)
    }

    private let date = Date(timeIntervalSince1970: 1_800_000_000)
    private var identity: DeviceGalleryIdentity {
        .init(localID: "synthetic-camera", modifiedAt: date)
    }

    private var job: PhotoBackupJob {
        .init(source: .init(localID: identity.localID, modifiedAt: date, kind: .photo))
    }

    /// 未开启/离线时展示暂停；恢复条件后显示待同步，照片可见性独立于这些条件。
    @Test func pendingAndPausedReflectSchedulingConditions() {
        #expect(resolve(nil) == .pending)
        #expect(GallerySyncState.resolve(identity: identity, job: nil, enabled: false, connected: true, active: true) == .paused)
        #expect(GallerySyncState.resolve(identity: identity, job: job, enabled: true, connected: false, active: true) == .paused)
    }

    /// 从准备、上传、校验到完成逐阶段变更；只有最后一步且具有摘要回执才能标记已同步。
    @Test func realReceiptIsRequiredForSyncedState() throws {
        var job = job
        try job.begin(); #expect(resolve(job) == .uploading(.exporting))
        try job.exported(); #expect(resolve(job) == .uploading(.uploadingPrimary))
        try job.recordPrimary(UUID(), duplicate: false, checksum: Data(repeating: 1, count: 20).base64EncodedString())
        #expect(resolve(job) == .uploading(.verifying))
        try job.confirmVerifiedReceipt(); #expect(resolve(job) == .synced)
    }

    /// 历史 completed 若缺少原片摘要，仍不能充当完整同步证明。
    @Test func legacyCompletionWithoutChecksumIsNotSynced() throws {
        var job = job
        try job.begin(); try job.exported(); try job.recordPrimary(UUID(), duplicate: false)
        try job.confirmVerifiedReceipt()
        #expect(resolve(job) == .linked)
    }

    /// 只读匹配或 existing 队列记录不伪造原片上传回执。
    @Test func matchingIsSeparateFromCompletedBackup() throws {
        var job = job; try job.confirmExistingMatch()
        #expect(resolve(job) == .linked)
        var linked = identity; linked.remoteID = UUID().uuidString
        #expect(GallerySyncState.resolve(identity: linked, job: nil, enabled: true, connected: true, active: true) == .linked)
    }

    /// 同一照片修改后必须重新核对；旧版本完成回执不能覆盖新版本的待同步状态。
    @Test func editedSourceRejectsOldReceipt() throws {
        var job = job
        try job.begin(); try job.exported(); try job.recordPrimary(UUID(), duplicate: false, checksum: Data(repeating: 1, count: 20).base64EncodedString())
        try job.confirmVerifiedReceipt()
        let changed = DeviceGalleryIdentity(localID: identity.localID, modifiedAt: date.addingTimeInterval(1))
        #expect(GallerySyncState.resolve(identity: changed, job: job, enabled: true, connected: true, active: true) == .pending)
    }

    /// 失败保留可展示原因；暂停和远端独有项目各有明确状态。
    @Test func failuresAndRemoteOnlyAreExplicit() throws {
        var job = job; try job.begin(); job.fail(.network)
        #expect(resolve(job) == .failed(.network))
        var paused = self.job; paused.pause(); #expect(resolve(paused) == .paused)
        #expect(GallerySyncState.resolve(identity: nil, job: job, enabled: true, connected: true, active: true) == .remoteOnly)
    }

    /// job 可为当前队列记录或 nil；采用允许运行的固定条件以只测试任务本身的语义。
    private func resolve(_ job: PhotoBackupJob?) -> GallerySyncState {
        GallerySyncState.resolve(identity: identity, job: job, enabled: true, connected: true, active: true)
    }
}

/// 验证实际时间线存储的异步发布和换号取消，不只测试纯合并函数。
@Suite("Confirmed gallery presence")
struct GalleryPresenceTests {
    let date = Date(timeIntervalSince1970: 1_800_000_000)
    let remote = UUID(uuidString: "10000000-0000-0000-0000-000000000001")!

    var identity: DeviceGalleryIdentity {
        .init(localID: "synthetic-current", modifiedAt: date, remoteID: remote.uuidString, remoteDisplayRevision: date)
    }

    @Test(arguments: [false, true]) func confirmedPresenceSurvivesOfflineAndDisabledUpload(online: Bool) {
        let state = presentation(identity, online: online)
        #expect(state == .both && !state.showsBadge)
    }

    @Test func coldDecodedEvidenceDoesNotFlashChecking() throws {
        let saved = try JSONEncoder().encode(identity)
        let restored = try JSONDecoder().decode(DeviceGalleryIdentity.self, from: saved)
        #expect(presentation(restored, online: false) == .both)
    }

    @Test func coalescedGalleryUpdatesRespectInvalidationAndLaterEvidence() throws {
        let link = LocalMediaAssociation(remoteID: remote, remoteRevision: date,
                                         localIdentity: .init(localIdentifier: identity.localID, modificationDate: date, mediaKind: .image),
                                         checksum: Data(repeating: 1, count: 20).base64EncodedString(), source: .checksum, displayRevision: date)
        let revoke = DeviceGalleryController.AssociationChange(links: [link], invalidated: [remote])
        let restore = DeviceGalleryController.AssociationChange(links: [link], invalidated: [])
        #expect(try DeviceGalleryController.mergedAssociations([link], changes: [restore, revoke]).isEmpty)
        #expect(try DeviceGalleryController.mergedAssociations([], changes: [revoke, restore, restore]) == [link])
    }

    @Test @MainActor func earlyEmptyRestoreCannotEraseOpeningEvidenceAndSignOutRetiresIt() {
        let gallery = DeviceGalleryController()
        let scope = MediaAccountScope(session: .fixture)
        gallery.configure(scope)
        gallery.update(jobs: [], associations: [], scope: scope)
        let link = LocalMediaAssociation(remoteID: remote, remoteRevision: date,
                                         localIdentity: .init(localIdentifier: identity.localID, modificationDate: date, mediaKind: .image),
                                         checksum: Data(repeating: 1, count: 20).base64EncodedString(), source: .checksum, displayRevision: date)
        gallery.restoreOpeningAssociations([link], scope: scope)
        #expect(gallery.identity(assetID: remote.uuidString) == identity)
        gallery.update(jobs: [], associations: [], scope: scope)
        #expect(gallery.identity(assetID: remote.uuidString) == identity)
        gallery.update(jobs: [], associations: nil, scope: scope, invalidatedRemoteIDs: [remote])
        #expect(gallery.identity(assetID: remote.uuidString) == nil)
        gallery.restoreOpeningAssociations([link], scope: scope)
        gallery.configure(nil)
        #expect(gallery.identity(assetID: remote.uuidString) == nil)
        gallery.restoreOpeningAssociations([link], scope: scope)
        #expect(gallery.identity(assetID: remote.uuidString) == nil)
    }

    @Test func changedRemoteVersionRevokesBlankBadge() {
        let state = presentation(identity, revision: date.addingTimeInterval(1))
        #expect(state == .checking && state.showsBadge)
    }

    @Test func newerRemoteTimestampCannotShadowCurrentLocalVersion() {
        func link(localVersion: Date, remoteVersion: Date) -> LocalMediaAssociation {
            .init(remoteID: remote, remoteRevision: remoteVersion,
                  localIdentity: .init(localIdentifier: identity.localID, modificationDate: localVersion, mediaKind: .image),
                  checksum: Data(repeating: 1, count: 20).base64EncodedString(), source: .checksum, displayRevision: date)
        }
        let current = link(localVersion: date, remoteVersion: date)
        let old = link(localVersion: date.addingTimeInterval(-1), remoteVersion: date.addingTimeInterval(1))
        #expect(DeviceGalleryIdentity.currentAssociation([old, current], modifiedAt: date) == current)
        #expect(DeviceGalleryIdentity.currentAssociation([old], modifiedAt: date) == nil)
    }

    @Test func bareAssociationAndIncompleteInventoryNeverClaimBothOrRemoteOnly() {
        var bare = identity; bare.remoteDisplayRevision = nil
        #expect(presentation(bare) == .checking)
        #expect(presentation(nil) == .checking)
        #expect(presentation(nil, absent: true) == .remoteOnly)
        #expect(GallerySyncState.remoteOnly.showsBadge)
        #expect(GallerySyncState.linked.showsBadge)
    }

    @Test func failedAndExecutingWorkRemainVisible() throws {
        var job = PhotoBackupJob(source: .init(localID: identity.localID, modifiedAt: date, kind: .photo))
        try job.begin()
        #expect(presentation(identity, job: job) == .uploading(.exporting))
        job.fail(.network)
        #expect(presentation(identity, job: job) == .failed(.network))
    }

    @Test func boundedPersistedLookupRestoresOnlyRequestedAccountAndAsset() async throws {
        let root = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let scope = MediaAccountScope(session: .fixture)
        let url = root.appending(path: "catalog.sqlite")
        let store = SQLiteLibraryIndexStore(databaseURL: url)
        try await store.prepare(scope: scope)
        let link = LocalMediaAssociation(remoteID: remote, remoteRevision: date,
                                         localIdentity: .init(localIdentifier: identity.localID, modificationDate: date, mediaKind: .image),
                                         checksum: Data(repeating: 1, count: 20).base64EncodedString(), source: .checksum, displayRevision: date)
        try await store.cachePhotoSyncAssociations([link], scope: scope)
        let cold = SQLiteLibraryIndexStore(databaseURL: url)
        #expect(try await cold.loadPhotoSyncAssociations(scope: scope, remoteIDs: [remote]) == [link])
        #expect(try await cold.loadPhotoSyncAssociations(scope: scope, remoteIDs: [UUID()]).isEmpty)
        #expect(try await cold.loadPhotoSyncAssociations(scope: scope, remoteIDs: []).isEmpty)
    }

    private func presentation(_ identity: DeviceGalleryIdentity?, job: PhotoBackupJob? = nil, online: Bool = true,
                              revision: Date? = nil, absent: Bool = false) -> GallerySyncState
    {
        GallerySyncState.presentation(identity: identity, job: job, remoteID: remote.uuidString,
                                      remoteRevision: revision ?? date, remoteOnlyConfirmed: absent,
                                      enabled: false, connected: online, active: true, isExecuting: online)
    }
}

/// 验证实际时间线存储的异步发布和换号取消，不只测试纯合并函数。
@Suite("Unified gallery publication")
@MainActor struct DeviceGalleryPublicationTests {
    /// 本机目录进入后，晚到远端快照不能移除未上传照片；撤权只移除设备部分。
    @Test func remoteRefreshAndPermissionChangePublishAtomically() async throws {
        let store = PhotosTimelineStore(reader: PreviewTimelineReader(mode: .empty))
        let local = fixture(id: "photos-local|synthetic-camera", device: true)
        let remote = fixture(id: "10000000-0000-0000-0000-000000000002", device: false)
        store.updateDeviceAssets([local])
        try await wait { store.semanticAssetsSnapshot().count == 1 }
        #expect(store.semanticAssetsSnapshot().first?.id == local.id)
        #expect(store.serverBucketSummaries.isEmpty)
        let bucket = TimelineBucketID(rawValue: "2027-01-01")
        store.bootstrap(.init(generation: 4, summaries: [.init(id: bucket, assetCount: 1)],
                              assetsByBucket: [bucket: [remote]], groupedCatalogs: .init(), isComplete: true))
        try await wait { store.semanticAssetsSnapshot().count == 2 }
        #expect(Set(store.semanticAssetsSnapshot().map(\.id)) == [local.id, remote.id])
        #expect(store.serverBucketSummaries.reduce(0) { $0 + $1.assetCount } == 1)
        store.updateDeviceAssets([])
        try await wait { store.semanticAssetsSnapshot().count == 1 }
        #expect(store.semanticAssetsSnapshot().first?.id == remote.id)
    }

    /// 同一接受快照发布后，查看器/场景使用的驻留分页必须已经可用，不能等待另一轮主线程重建。
    @Test func mergedDevicePublicationIncludesReadyResidency() async throws {
        let store = PhotosTimelineStore(reader: PreviewTimelineReader(mode: .empty))
        let assets = (0 ..< 5000).map { fixture(id: "photos-local|residency-\($0)", device: true) }
        store.updateDeviceAssets(assets)
        try await wait { store.semanticAssetsSnapshot().count == assets.count }
        #expect(await store.semanticAssetsSnapshotAsync() == store.semanticAssetsSnapshot())
        let middle = assets[2500].id
        let plan = store.residencyPlan(visibleAssetIDs: [middle])
        #expect(!plan.newestAssets.isEmpty)
        #expect(plan.viewportAssets.contains { $0.id == middle })
        store.reset()
        #expect(store.residencyPlan(visibleAssetIDs: [middle]).viewportAssets.isEmpty)
    }

    /// 大型远端快照在本机目录尚未恢复时也异步发布，并保留跨上传稳定锚点。
    @Test func largeRemotePublicationPreservesAnchorAndPreparedResidency() async throws {
        let store = PhotosTimelineStore(reader: PreviewTimelineReader(mode: .empty))
        var assets = (0 ..< 5000).map { fixture(id: "remote-residency-\($0)", device: false) }
        assets[2500].deviceIdentity = .init(localID: "stable-middle", modifiedAt: assets[2500].thumbnailRevision)
        let target = assets[2500], bucket = TimelineBucketID(rawValue: "2027-01-01")
        store.bootstrap(.init(generation: 1, summaries: [.init(id: bucket, assetCount: 1)],
                              assetsByBucket: [bucket: [target]], groupedCatalogs: .init(), isComplete: true))
        store.updateVisibleAnchor(.init(bucketID: bucket, assetID: target.presentationID))
        let snapshot = TimelineBootstrapSnapshot(generation: 2, summaries: [.init(id: bucket, assetCount: assets.count)],
                                                 assetsByBucket: [bucket: assets], groupedCatalogs: .init(), isComplete: true)
        store.bootstrap(snapshot)
        #expect(store.semanticAssetsSnapshot().count == 1)
        store.promoteBootstrapGroupedCatalogs(snapshot)
        try await wait { store.semanticAssetsSnapshot().count == assets.count }
        #expect(store.visibleAnchor?.assetID == target.presentationID)
        #expect(!store.isOpeningWindow)
        #expect(store.residencyPlan(visibleAssetIDs: [target.id]).viewportAssets.contains { $0.id == target.id })
        store.reset()
    }

    /// 单张缩放期间保留已接受画面，返回时只发布最新设备与远端输入，不重放中间目录。
    @Test func viewerDefersCatalogReplacementUntilReturn() async throws {
        let store = PhotosTimelineStore(reader: PreviewTimelineReader(mode: .empty))
        let bucket = TimelineBucketID(rawValue: "2027-01-01")
        func remote(_ id: String, generation: Int64) -> TimelineBootstrapSnapshot {
            .init(generation: generation, summaries: [.init(id: bucket, assetCount: 1)],
                  assetsByBucket: [bucket: [fixture(id: id, device: false)]], groupedCatalogs: .init(), isComplete: true)
        }
        store.bootstrap(remote("old-remote", generation: 1))
        store.updateDeviceAssets([fixture(id: "photos-local|old-device", device: true)])
        try await wait { store.semanticAssetsSnapshot().count == 2 }
        let revision = store.semanticContentRevision
        store.setCatalogPublicationDeferred(true)
        for index in 0 ..< 8 {
            store.updateDeviceAssets([fixture(id: "photos-local|deferred-\(index)", device: true)])
        }
        store.bootstrap(remote("new-remote", generation: 2))
        try await Task.sleep(for: .milliseconds(100))
        #expect(Set(store.semanticAssetsSnapshot().map(\.id)) == ["old-remote", "photos-local|old-device"])
        #expect(store.semanticContentRevision == revision)
        store.setCatalogPublicationDeferred(false)
        try await wait { Set(store.semanticAssetsSnapshot().map(\.id)) == ["new-remote", "photos-local|deferred-7"] }
        #expect(!store.isOpeningWindow)
        #expect(store.residencyPlan(visibleAssetIDs: ["photos-local|deferred-7"]).viewportAssets.contains { $0.id == "photos-local|deferred-7" })
        store.reset()
    }

    /// 查看器不会延后权限撤销；reset 后解除延后也不能复活旧账号正在合并的数据。
    @Test func viewerDeferralDoesNotDelayRevocationOrReviveResetCatalog() async throws {
        let store = PhotosTimelineStore(reader: PreviewTimelineReader(mode: .empty))
        let remote = fixture(id: "remote-retained", device: false), bucket = TimelineBucketID(rawValue: "2027-01-01")
        store.bootstrap(.init(generation: 1, summaries: [.init(id: bucket, assetCount: 1)],
                              assetsByBucket: [bucket: [remote]], groupedCatalogs: .init(), isComplete: true))
        store.updateDeviceAssets([fixture(id: "photos-local|visible", device: true)])
        try await wait { store.semanticAssetsSnapshot().count == 2 }
        store.updateDeviceAssets((0 ..< 5000).map { fixture(id: "photos-local|pending-\($0)", device: true) })
        store.setCatalogPublicationDeferred(true)
        store.updateDeviceAssets([])
        #expect(store.semanticAssetsSnapshot().map(\.id) == [remote.id])
        store.reset()
        store.setCatalogPublicationDeferred(false)
        try await Task.sleep(for: .milliseconds(100))
        #expect(store.semanticAssetsSnapshot().isEmpty && store.loadState == .idle)
    }

    /// reset 必须撤销已排队的目录合并，旧账号结果不能在新账号空图库中重新出现。
    @Test func resetRejectsLateDevicePublication() async throws {
        let store = PhotosTimelineStore(reader: PreviewTimelineReader(mode: .empty))
        store.updateDeviceAssets([fixture(id: "photos-local|old-account", device: true)])
        store.reset()
        try await Task.sleep(for: .milliseconds(150))
        #expect(store.semanticAssetsSnapshot().isEmpty)
        #expect(store.loadState == .idle)
    }

    /// 连续目录请求合并为最新输入；发布中的撤权即使尚无远端索引也必须同步清空。
    @Test func burstUpdatesKeepLatestAndRevocationCancelsPendingPublication() async throws {
        let store = PhotosTimelineStore(reader: PreviewTimelineReader(mode: .empty))
        for index in 0 ..< 32 {
            store.updateDeviceAssets([fixture(id: "photos-local|burst-\(index)", device: true)])
        }
        try await wait { store.semanticAssetsSnapshot().first?.id == "photos-local|burst-31" }
        store.updateDeviceAssets([fixture(id: "photos-local|late", device: true)])
        store.updateDeviceAssets([])
        #expect(store.semanticAssetsSnapshot().isEmpty)
        try await Task.sleep(for: .milliseconds(150))
        #expect(store.semanticAssetsSnapshot().isEmpty)
    }

    /// id/device 只构造合成元数据，用于真实 store 的异步发布。
    private func fixture(id: String, device: Bool) -> TimelineAssetSummary {
        let date = Date(timeIntervalSince1970: 1_800_000_000)
        var asset = TimelineAssetSummary(id: id, ownerID: "synthetic", capturedAt: date, uploadedAt: date,
                                         localOffsetHours: 0, mediaKind: .image, durationMilliseconds: nil,
                                         aspectRatio: 1, isFavorite: false, visibility: .timeline,
                                         livePhotoVideoID: nil, projectionType: nil, thumbhash: nil, thumbnailRevision: date)
        if device {
            asset.deviceIdentity = .init(localID: String(id.dropFirst("photos-local|".count)), modifiedAt: date)
        }
        return asset
    }

    /// predicate 在 MainActor 检查已发布状态；两秒内未满足则记录失败，避免无界等待。
    private func wait(_ predicate: () -> Bool) async throws {
        for _ in 0 ..< 100 {
            if predicate() {
                return
            }
            try await Task.sleep(for: .milliseconds(20))
        }
        #expect(predicate())
    }
}
