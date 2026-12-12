import Foundation
import Observation
import Photos

/// 当前账号的设备照片目录。只读 PhotoKit 元数据和现有备份回执；照片显示与上传开关独立。
@MainActor @Observable final class DeviceGalleryController {
    let library = SavedPhotosLibrary(allPhotos: true)
    private(set) var scope: MediaAccountScope?
    private(set) var revision = 0
    private(set) var syncCounts: [String: Int] = [:]
    @ObservationIgnored var didChange: (([TimelineAssetSummary]) -> Void)?
    @ObservationIgnored private var task: Task<Void, Never>?
    @ObservationIgnored private var epoch = UUID()
    @ObservationIgnored private var summaries: [String: TimelineAssetSummary] = [:]
    @ObservationIgnored private var remoteAliases: [String: DeviceGalleryIdentity] = [:]
    @ObservationIgnored private var jobs: [PhotoBackupJob] = []
    @ObservationIgnored private var associations: [LocalMediaAssociation] = []
    nonisolated struct AssociationChange: Sendable {
        let links: [LocalMediaAssociation]
        let invalidated: Set<UUID>
    }

    @ObservationIgnored private var pendingChanges: [AssociationChange] = []
    @ObservationIgnored private var states: [String: GallerySyncState] = [:]
    @ObservationIgnored private var checkpoints: [String: PhotoBackupJob] = [:]
    @ObservationIgnored private var openingAliases: [String: DeviceGalleryIdentity] = [:]
    @ObservationIgnored private var remoteVersions: [String: Date] = [:]
    @ObservationIgnored private var remoteCatalogTask: Task<Void, Never>?
    @ObservationIgnored private var remoteCatalogEpoch = UUID()

    /// 注册元数据发布回调；不弹权限框，授权由图库显式入口触发。
    init() {
        library.catalogDidChange = { [weak self] in self?.rebuild() }
    }

    /// next 为当前已保存账号；nil 同步撤销旧账号目录、观察器与迟到发布。
    func configure(_ next: MediaAccountScope?) {
        guard scope != next else { return }
        scope = next; epoch = UUID(); task?.cancel(); task = nil
        summaries = [:]; remoteAliases = [:]; jobs = []; associations = []; pendingChanges = []
        states = [:]; syncCounts = [:]; checkpoints = [:]
        openingAliases = [:]
        remoteVersions = [:]
        remoteCatalogTask?.cancel(); remoteCatalogEpoch = UUID()
        library.reset()
        revision &+= 1
        didChange?([])
        guard let next else { return }
        library.configure(.init(scope: next, journal: nil))
        library.startObserving()
        Task { [weak self] in
            guard let self, scope == next else { return }
            await library.loadIfNeeded(priority: .utility)
        }
    }

    /// jobs 来自同账号持久队列；associations 为完整有效目录，nil 在索引准备期间保留上一份已接受关联。
    func update(jobs: [PhotoBackupJob], associations: [LocalMediaAssociation]?, scope: MediaAccountScope,
                invalidatedRemoteIDs: Set<UUID> = [])
    {
        guard self.scope == scope else { return }
        self.jobs = jobs
        if associations?.isEmpty == false || !invalidatedRemoteIDs.isEmpty {
            pendingChanges.append(.init(links: associations ?? [], invalidated: invalidatedRemoteIDs))
        }
        for id in invalidatedRemoteIDs {
            openingAliases[id.uuidString.lowercased()] = nil
        }
        // 完整任务索引已在 build 的后台遍历中构造；这里只保存构建期间到达的窄检查点。
        checkpoints.removeAll(keepingCapacity: true)
        rebuild()
    }

    /// job 是已落盘的单项状态；只修改当前目录内同版本照片的计数，不重建图库或读取照片。
    func checkpoint(_ job: PhotoBackupJob) {
        if let current = checkpoints[job.source.localID],
           (current.source.modifiedAt ?? .distantPast) > (job.source.modifiedAt ?? .distantPast)
        {
            return
        }
        checkpoints[job.source.localID] = job
        guard let identity = summaries["photos-local|" + job.source.localID]?.deviceIdentity,
              identity.modifiedAt == job.source.modifiedAt else { return }
        let state = GallerySyncState.resolve(identity: identity, job: job, enabled: true, connected: true, active: true)
        guard states[identity.localID] != state else { return }
        if let old = states[identity.localID] {
            syncCounts[Self.countKey(old), default: 0] -= 1
        }
        states[identity.localID] = state
        syncCounts[Self.countKey(state), default: 0] += 1
    }

    /// 将细分任务阶段映射为汇总键；linked 保留独立计数，不能并入 synced。
    private nonisolated static func countKey(_ state: GallerySyncState) -> String {
        switch state {
        case .pending: "pending"
        case .paused: "paused"
        case .uploading: "uploading"
        case .failed: "failed"
        case .synced: "synced"
        case .linked: "linked"
        case .remoteOnly: "remote"
        case .both: "linked"
        case .checking: "checking"
        case .needsReview: "review"
        }
    }

    /// 返回当前授权目录中的本机对象；远端媒体仍通过原有新鲜证据管线，不能由旧回执绕过编辑核查。
    func item(assetID: String, revision: Date? = nil) -> SavedPhoto? {
        guard scope != nil else { return nil }
        let status = PHPhotoLibrary.authorizationStatus(for: .readWrite)
        guard status == .authorized || status == .limited, library.hasCurrentAuthorization else { return nil }
        if assetID.hasPrefix("photos-local|") {
            guard let item = library.item(timelineID: assetID),
                  revision == nil || revision == (item.revision ?? item.addedAt ?? .distantPast) else { return nil }
            return item
        }
        return nil
    }

    /// id 为任一图库身份；只查内存，不读取资源或发起网络请求。
    func identity(assetID: String) -> DeviceGalleryIdentity? {
        _ = revision
        if let identity = summaries[assetID]?.deviceIdentity ?? remoteAliases[assetID.lowercased()] {
            return identity
        }
        guard let saved = openingAliases[assetID.lowercased()] else { return nil }
        if let current = summaries[saved.presentationID]?.deviceIdentity {
            return current.modifiedAt == saved.modifiedAt ? saved : nil
        }
        return library.hasCompleteInventory ? nil : saved
    }

    /// 只接受实际发布的远端正向版本变化；部分目录缺项不构成删除证据。
    func observeRemoteAssets(_ assets: [TimelineAssetSummary]) {
        var changed = false
        for asset in assets where !asset.isDeviceOnly {
            let id = asset.id.lowercased()
            if remoteVersions[id] != asset.thumbnailRevision {
                remoteVersions[id] = asset.thumbnailRevision
                changed = true
            }
        }
        if changed {
            revision &+= 1
        }
    }

    func remoteRevision(for identity: DeviceGalleryIdentity) -> Date? {
        _ = revision
        return identity.remoteID.flatMap { remoteVersions[$0.lowercased()] }
    }

    /// 完整目录的版本索引在后台构造；主线程只原子替换，不逐项遍历大型图库。
    func observeRemoteCatalog(_ snapshot: TimelineBootstrapSnapshot) {
        remoteCatalogTask?.cancel()
        let epoch = UUID(); remoteCatalogEpoch = epoch
        remoteCatalogTask = Task { [weak self] in
            let operation = Task.detached(priority: .utility) {
                var versions: [String: Date] = [:]
                for asset in snapshot.assetsByBucket.values.joined() {
                    try Task.checkCancellation()
                    versions[asset.id.lowercased()] = asset.thumbnailRevision
                }
                return versions
            }
            do {
                let versions = try await withTaskCancellationHandler { try await operation.value } onCancel: { operation.cancel() }
                guard let self, !Task.isCancelled, remoteCatalogEpoch == epoch else { return }
                remoteVersions = versions
                revision &+= 1
            } catch { /* 取消/账号退役不发布部分版本目录。 */ }
        }
    }

    /// 首屏只读恢复已有版本证据；PhotoKit 当前版本已由调用方批量核对，不等待网络或全库扫描。
    func restoreOpeningAssociations(_ links: [LocalMediaAssociation], scope: MediaAccountScope) {
        guard self.scope == scope, !links.isEmpty else { return }
        for link in links {
            openingAliases[link.remoteID.uuidString.lowercased()] = .init(
                localID: link.localIdentity.localIdentifier, modifiedAt: link.localIdentity.modificationDate,
                remoteID: link.remoteID.uuidString.lowercased(), remoteDisplayRevision: link.displayRevision ?? link.remoteRevision
            )
        }
        pendingChanges.append(.init(links: links, invalidated: []))
        rebuild()
        revision &+= 1
    }

    /// 按到达顺序合并，空页保留已有证据，同批撤销优先。旧构建取消时由下一轮重新消费。
    nonisolated static func mergedAssociations(_ saved: [LocalMediaAssociation], changes: [AssociationChange]) throws -> [LocalMediaAssociation] {
        guard !changes.isEmpty else { return saved }
        var links: [UUID: LocalMediaAssociation] = [:]
        links.reserveCapacity(saved.count)
        for link in saved {
            links[link.remoteID] = link
        }
        for change in changes {
            try Task.checkCancellation()
            for link in change.links {
                links[link.remoteID] = link
            }
            for id in change.invalidated {
                links.removeValue(forKey: id)
            }
        }
        try Task.checkCancellation()
        return Array(links.values)
    }

    /// 在后台构建元数据投影；epoch 只接受最新目录和账号，取消不会发布半份图库。
    private func rebuild() {
        guard let scope else { return }
        task?.cancel()
        let epoch = UUID(); self.epoch = epoch
        let items = library.items, jobs = jobs, saved = associations, changes = pendingChanges, previousSummaries = summaries
        task = Task { [weak self] in
            // 合并同一批 PhotoKit/队列通知，避免每份回执都重新枚举全量元数据。
            do { try await Task.sleep(for: .milliseconds(100)) } catch { return }
            let operation = Task.detached(priority: .utility) {
                let merged = try Self.mergedAssociations(saved, changes: changes)
                let result = try Self.build(items: items, jobs: jobs, associations: merged, ownerID: scope.userID)
                return (result, result.0 != previousSummaries ? Array(result.0.values) : nil, merged)
            }
            do {
                let (result, changed, merged) = try await withTaskCancellationHandler { try await operation.value } onCancel: { operation.cancel() }
                guard let self, !Task.isCancelled, self.epoch == epoch, self.scope == scope else { return }
                associations = merged; pendingChanges = []
                summaries = result.0; remoteAliases = result.1
                states = result.2; syncCounts = result.3
                // 只重放构建期间的队列检查点，全量设备计数已在后台完成。
                for job in checkpoints.values {
                    checkpoint(job)
                }
                revision &+= 1
                if let changed {
                    didChange?(changed)
                }
            } catch { /* 被更新目录或账号替代的结果不能发布。 */ }
        }
    }

    /// items 为 PhotoKit 的不可变枚举；仅采用同一修改版本的关联与已保存任务，返回本机 ID 和远端别名索引。
    private nonisolated static func build(items: [SavedPhoto], jobs: [PhotoBackupJob], associations: [LocalMediaAssociation],
                                          ownerID: String) throws -> ([String: TimelineAssetSummary], [String: DeviceGalleryIdentity], [String: GallerySyncState], [String: Int])
    {
        let jobsByID = Dictionary(jobs.map { ($0.source.localID, $0) }, uniquingKeysWith: { older, newer in
            (older.source.modifiedAt ?? .distantPast) > (newer.source.modifiedAt ?? .distantPast) ? older : newer
        })
        let links = Dictionary(grouping: associations, by: { $0.localIdentity.localIdentifier })
        var summaries: [String: TimelineAssetSummary] = [:]
        var aliases: [String: DeviceGalleryIdentity] = [:]
        var states: [String: GallerySyncState] = [:]
        var counts: [String: Int] = [:]
        for item in items {
            try Task.checkCancellation()
            var identity = DeviceGalleryIdentity(localID: item.id, modifiedAt: item.revision)
            // 先按当前本机版本筛选，避免另一旧版本的较新远端时间盖掉有效关联。
            if let link = DeviceGalleryIdentity.currentAssociation(links[item.id] ?? [], modifiedAt: item.revision) {
                identity.remoteID = link.remoteID.uuidString.lowercased()
                identity.remoteDisplayRevision = link.displayRevision ?? link.remoteRevision
            }
            if let job = jobsByID[item.id], job.source.modifiedAt == item.revision,
               job.stage == .completed, (try? job.validate()) != nil, identity.remoteID == nil
            {
                // 这里仅提供折叠身份；完整原片证明仍由 GallerySyncState 单独判定。
                identity.remoteID = (job.primaryAssetID ?? job.jpegReceipt?.assetID)?.uuidString.lowercased()
                identity.remoteDisplayRevision = nil
            }
            let base = item.timelineSummary
            var summary = TimelineAssetSummary(id: base.id, ownerID: ownerID, capturedAt: base.capturedAt,
                                               uploadedAt: base.uploadedAt, localOffsetHours: base.localOffsetHours,
                                               mediaKind: base.mediaKind, durationMilliseconds: base.durationMilliseconds,
                                               aspectRatio: base.aspectRatio, isFavorite: base.isFavorite, visibility: .timeline,
                                               livePhotoVideoID: base.livePhotoVideoID, projectionType: nil, thumbhash: nil,
                                               thumbnailRevision: base.thumbnailRevision)
            summary.deviceIdentity = identity
            summaries[summary.id] = summary
            let state = GallerySyncState.resolve(identity: identity, job: jobsByID[item.id], enabled: true, connected: true, active: true)
            states[item.id] = state; counts[countKey(state), default: 0] += 1
            if let remoteID = identity.remoteID {
                aliases[remoteID] = identity
            }
        }
        return (summaries, aliases, states, counts)
    }
}

/// 设备照片详情直接读公开元数据；远端照片保留原有缓存和服务器读取，不以照片 ID 猜测 API UUID。
struct DeviceGalleryDetailReader: AssetDetailReading {
    let gallery: DeviceGalleryController
    let remote: any AssetDetailReading

    /// id 是时间线身份；本机项目不读取原片字节，返回值不含未经核实的文件大小。
    func assetDetail(id: String) async throws -> AssetDetail {
        if id.hasPrefix("photos-local|") {
            return try await MainActor.run {
                guard let item = gallery.item(assetID: id) else { throw SavedPhotosMediaError.unavailable }
                let asset = item.asset
                return AssetDetail(id: id, capturedAt: item.captureLocalDate, originalFileName: item.isVideo ? "Video" : "Photo",
                                   originalMimeType: nil, width: asset.pixelWidth, height: asset.pixelHeight, description: nil,
                                   cameraMake: nil, cameraModel: nil, lensModel: nil, fileSizeBytes: nil, iso: nil, focalLength: nil,
                                   aperture: nil, exposureTime: nil, latitude: asset.location?.coordinate.latitude,
                                   longitude: asset.location?.coordinate.longitude, city: nil, state: nil, country: nil)
            }
        }
        return try await remote.assetDetail(id: id)
    }

    /// 本机 ID 无持久详情缓存；远端仍由已有账号缓存处理。
    func cachedAssetDetail(id: String) async -> AssetDetail? {
        if id.hasPrefix("photos-local|") {
            return try? await assetDetail(id: id)
        }
        return await remote.cachedAssetDetail(id: id)
    }
}
