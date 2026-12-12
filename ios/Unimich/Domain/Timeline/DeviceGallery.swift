import Foundation

/// 主图库中的设备身份与已验证远端关联；展示关联不代表原片已完整备份。
nonisolated struct DeviceGalleryIdentity: Codable, Hashable, Sendable {
    let localID: String
    let modifiedAt: Date?
    var remoteID: String?
    var remoteDisplayRevision: Date?

    var presentationID: String {
        "photos-local|" + localID
    }

    static func currentAssociation(_ links: [LocalMediaAssociation], modifiedAt: Date?) -> LocalMediaAssociation? {
        links.filter { $0.localIdentity.modificationDate == modifiedAt }.max { $0.remoteRevision < $1.remoteRevision }
    }
}

/// 图库同步状态只投影已有队列，不创建任务，也不把显示匹配提升为成功回执。
nonisolated enum GallerySyncState: Equatable, Sendable {
    case pending, uploading(PhotoBackupJob.Stage), synced, paused, failed(PhotoBackupFailure?)
    case remoteOnly, linked, both, checking, needsReview

    var title: String {
        switch self {
        case .pending: "Waiting to sync"
        case .uploading(.exporting): "Preparing upload"
        case .uploading(.verifying): "Verifying backup"
        case .uploading: "Syncing"
        case .synced: "Synced"
        case .paused: "Sync paused"
        case .failed: "Sync failed"
        case .remoteOnly: "Only in Immich"
        case .linked: "In Immich; backup not confirmed"
        case .both: "On device and in Immich"
        case .checking: "Checking photo status"
        case .needsReview: "Photo match needs review"
        }
    }

    var symbol: String {
        switch self {
        case .pending: "icloud.and.arrow.up"
        case .uploading: "arrow.triangle.2.circlepath"
        case .synced: "checkmark.icloud"
        case .paused: "pause.circle"
        case .failed: "exclamationmark.icloud"
        case .remoteOnly, .linked: "icloud"
        case .both: "checkmark.icloud"
        case .checking: "ellipsis"
        case .needsReview: "exclamationmark.triangle"
        }
    }

    var showsBadge: Bool {
        switch self {
        case .synced, .both: false
        default: true
        }
    }

    /// 存在关系与完整原片备份分开。已接受的同版本关联跨离线/重启有效，调度条件不撤销事实。
    static func presentation(identity: DeviceGalleryIdentity?, job: PhotoBackupJob?,
                             remoteID: String?, remoteRevision: Date?, remoteOnlyConfirmed: Bool,
                             enabled: Bool, connected: Bool, active: Bool, isExecuting: Bool) -> Self
    {
        let state = resolve(identity: identity, job: job, enabled: enabled, connected: connected,
                            active: active, isExecuting: isExecuting)
        if case .uploading = state {
            return state
        }
        if case .failed = state {
            return state
        }
        guard let identity else { return remoteOnlyConfirmed ? .remoteOnly : .checking }
        let sameRemote = remoteID == nil || identity.remoteID?.lowercased() == remoteID?.lowercased()
        let changedRemote: Bool = if let remoteRevision, let linkedRevision = identity.remoteDisplayRevision {
            !RemoteDisplayRevision.matches(linkedRevision, remoteRevision)
        } else {
            false
        }
        if sameRemote, !changedRemote, identity.remoteID != nil, identity.remoteDisplayRevision != nil {
            return .both
        }
        // 完整回读的当前版本回执本身是云端存在证据；已发现展示版本变化则必须撤销旧结论。
        if state == .synced, sameRemote, !changedRemote {
            return .synced
        }
        guard let job, job.source.localID == identity.localID, job.source.modifiedAt == identity.modifiedAt else {
            return .checking
        }
        switch state {
        case .linked, .synced: return .checking
        default: return state
        }
    }

    /// job 只接受当前本机版本；enabled/connected/active 表示调度条件，不授予上传许可。
    /// completed 必须满足完整回执不变量；existing 和裸关联只返回 linked。
    static func resolve(identity: DeviceGalleryIdentity?, job: PhotoBackupJob?, enabled: Bool,
                        connected: Bool, active: Bool, isExecuting: Bool = true) -> Self
    {
        guard let identity else { return .remoteOnly }
        guard let job, job.source.localID == identity.localID, job.source.modifiedAt == identity.modifiedAt else {
            return identity.remoteID != nil ? .linked : (enabled && connected && active ? .pending : .paused)
        }
        switch job.stage {
        case .completed:
            let hasReceipt = job.requiresImagePair
                ? job.rawReceipt != nil && job.jpegReceipt != nil
                : job.primaryAssetID != nil && job.primaryChecksum != nil && (!job.requiresMotion || job.motionAssetID != nil)
            return hasReceipt && (try? job.validate()) != nil ? .synced : .linked
        case .existing: return .linked
        case .failed: return .failed(job.failure)
        case .paused, .cancelled: return .paused
        case .queued: return enabled && connected && active ? .pending : .paused
        default:
            if isExecuting, active, connected {
                return .uploading(job.stage)
            }
            return enabled && connected && active ? .pending : .paused
        }
    }

    /// 持久阶段不等于在途任务；当前串行备份工作者最多处理一项，其余保留为待处理。
    static func liveCounts(_ saved: [String: Int], isExecuting: Bool, activeCount: Int = 1,
                           canSchedule: Bool = true) -> [String: Int]
    {
        var result = saved
        let savedUploading = max(0, saved["uploading", default: 0])
        let uploading = isExecuting ? min(max(0, activeCount), savedUploading) : 0
        result["uploading"] = uploading
        result["pending", default: 0] += savedUploading - uploading
        // 自动同步关闭、离线或不在前台时，尚未执行的项目属于暂停，不能暗示即将上传。
        if !canSchedule {
            result["paused", default: 0] += result["pending", default: 0]
            result["pending"] = 0
        }
        return result
    }
}

/// 合并已接受的远端索引与当前授权设备目录；无网络、数据库或照片资源读取。
nonisolated enum DeviceGalleryMerge {
    /// device 包含本机照片的稳定身份；只在已验证远端 ID 和展示版本相符时折叠为一项。
    /// 返回可原子发布的完整分桶快照，失败/取消由调用方保留上一份已发布结果。
    static func snapshot(remote: TimelineBootstrapSnapshot, device: [TimelineAssetSummary]) throws -> TimelineBootstrapSnapshot {
        var remoteByID: [String: TimelineAssetSummary] = [:]
        for asset in remote.assetsByBucket.values.joined() {
            remoteByID[asset.id.lowercased()] = asset
        }
        var claimed = Set<String>()
        var assets: [TimelineAssetSummary] = []
        for local in device.sorted(by: { $0.presentationID < $1.presentationID }) {
            try Task.checkCancellation()
            guard let identity = local.deviceIdentity else { continue }
            let remoteID = identity.remoteID?.lowercased()
            if let remoteID, let cloud = remoteByID[remoteID], !claimed.contains(remoteID),
               identity.remoteDisplayRevision.map({ RemoteDisplayRevision.matches($0, cloud.thumbnailRevision) }) ?? true
            {
                // API 身份沿用服务器 UUID；UI 身份、拍摄排序和本机来源仍属于原照片。
                var merged = cloud
                merged.deviceIdentity = identity
                merged.deviceCaptureDate = local.capturedAt
                merged.deviceOffsetHours = local.localOffsetHours
                assets.append(merged)
                claimed.insert(remoteID)
            } else {
                assets.append(local)
            }
        }
        assets.append(contentsOf: remoteByID.values.filter { !claimed.contains($0.id.lowercased()) })
        var buckets: [TimelineBucketID: [TimelineAssetSummary]] = [:]
        for asset in assets {
            try Task.checkCancellation()
            let day = TimelineCaptureDay(capturedAt: asset.timelineLocalDate)
            let bucket = TimelineBucketID(rawValue: String(format: "%04d-%02d-01", day.year, day.month))
            buckets[bucket, default: []].append(asset)
        }
        for key in buckets.keys {
            buckets[key]?.sort { $1.isOrdered(before: $0) }
        }
        let summaries = buckets.map { TimelineBucketSummary(id: $0.key, assetCount: $0.value.count) }
            .sorted { $0.id.rawValue > $1.id.rawValue }
        var groups = TimelineGroupedCatalogCache()
        groups.replaceSummaryCatalogs(with: summaries)
        groups = try TimelineCompleteGroupedCatalogBuilder.build(summaries: summaries, assetsByBucket: buckets, baseCatalogs: groups)
        return .init(generation: remote.generation, summaries: summaries, assetsByBucket: buckets,
                     groupedCatalogs: groups, isComplete: remote.isComplete)
    }
}
