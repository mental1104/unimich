import CryptoKit
import Foundation

/// 热循环只读一项/写一项；扫描及界面冷快照不进入这个接口，避免每个检查点遍历完整历史。
nonisolated protocol PhotoBackupWorkStoring: Sendable {
    /// scope为已认证账号；返回按扫描顺序排列的下一项，不隐式claim或恢复暂停项。
    func persistDownloadedCopyBinding(_ binding: MediaDownloadBinding, scope: MediaAccountScope) async throws
    func nextQueuedPhotoBackup(scope: MediaAccountScope) async throws -> PhotoBackupJob?
    /// job必须已经由显式扫描创建，成功落盘后才能进行下一外部副作用。
    func savePhotoBackupJob(_ job: PhotoBackupJob, scope: MediaAccountScope) async throws
    /// 停止当前账号的排队及执行中项目，保留回执，不自动回滚远端上传。
    func pausePhotoBackupWork(scope: MediaAccountScope) async throws
    /// 系统收尾只暂停已领取的未完成任务，不改变其他任务的排队顺序。
    func suspendClaimedPhotoBackups(scope: MediaAccountScope) async throws
}

/// 并发只允许使用持久存储的原子领取；测试或旧端口不实现时保持串行。
nonisolated protocol PhotoBackupClaiming: PhotoBackupWorkStoring {
    func claimNextPhotoBackup(scope: MediaAccountScope, preflight: PhotoBackupPreflightPlan?) async throws -> PhotoBackupJob?
}

extension SQLiteLibraryIndexStore: PhotoBackupClaiming {
    func suspendClaimedPhotoBackups(scope: MediaAccountScope) async throws {
        try recoverPhotoBackupWork(scope: scope)
    }

    func persistDownloadedCopyBinding(_ binding: MediaDownloadBinding, scope: MediaAccountScope) async throws {
        try saveDownloadBinding(binding, scope: scope)
    }
}

extension PhotoBackupWorkStoring {
    func suspendClaimedPhotoBackups(scope: MediaAccountScope) async throws {
        try await pausePhotoBackupWork(scope: scope)
    }

    func persistDownloadedCopyBinding(_: MediaDownloadBinding, scope _: MediaAccountScope) async throws {
        throw LibraryWriteError.unavailable
    }
}

/// 单次前台执行结果只含计数；未知结果和已发送但未确认的资源不会算作成功。
nonisolated struct PhotoBackupRunResult: Sendable {
    var completed = 0
    var duplicates = 0
    var failed = 0
    var skipped = 0
    var review = 0
    var stopped = false
    var sourceRefreshCount = 0
    fileprivate var yieldedToBackground = false
}

/// 串行执行持久队列的一个前台周期；不持有全量历史、不做定时重试，账号发布权由调用者的validateContext决定。
@MainActor final class PhotoBackupWorker {
    private let store: any PhotoBackupWorkStoring
    private let exporter: any PhotoBackupResourceExporting
    private let refreshChangedSources: Bool
    private let uploadWindow: PhotoBackupBackgroundWindow?

    /// store只提供持久检查点，exporter负责重新读取当前源；二者均可由测试提供独立的合成实现。
    init(store: any PhotoBackupWorkStoring, exporter: any PhotoBackupResourceExporting, refreshChangedSources: Bool = false,
         uploadWindow: PhotoBackupBackgroundWindow? = nil)
    {
        self.store = store
        self.exporter = exporter
        self.refreshChangedSources = refreshChangedSources
        self.uploadWindow = uploadWindow
    }

    /// scope/userID固定为本轮认证身份，allowCloud固定为用户此次确认的选择；validateContext在每次await前后检查代际。
    /// preflight为Controller整批核查的完整许可；nil仅保留低层独立Worker测试入口，产品Controller始终提供计划。
    /// progress只发布当前任务及安全计数；调用者仍须检查代际。取消、存储错误或未知上传结果停止后续自动上传。
    func run(scope: MediaAccountScope, userID: String, allowCloud: Bool, client: any PhotoBackupUploading,
             preflight: PhotoBackupPreflightPlan? = nil, concurrency: Int = 1,
             transferProgress: @escaping @MainActor @Sendable (UUID, PhotoBackupTransferProgress) -> Void = { _, _ in },
             resourceSize: @escaping @MainActor @Sendable (UUID, Int64) -> Void = { _, _ in },
             downloadedMatch: @escaping @MainActor (MediaDownloadBinding) -> Void = { _ in },
             validateContext: @escaping @MainActor () throws -> Void,
             progress: @escaping @MainActor (PhotoBackupJob, PhotoBackupRunResult) -> Void) async throws -> PhotoBackupRunResult
    {
        if concurrency > 1, store is any PhotoBackupClaiming {
            return try await runConcurrent(scope: scope, userID: userID, allowCloud: allowCloud, client: client, preflight: preflight,
                                           limit: min(4, concurrency), transferProgress: transferProgress, resourceSize: resourceSize,
                                           downloadedMatch: downloadedMatch, validateContext: validateContext, progress: progress)
        }
        return try await runSerial(scope: scope, userID: userID, allowCloud: allowCloud, client: client, preflight: preflight,
                                   transferProgress: transferProgress, resourceSize: resourceSize, downloadedMatch: downloadedMatch,
                                   validateContext: validateContext, progress: progress)
    }

    private func runSerial(scope: MediaAccountScope, userID: String, allowCloud: Bool, client: any PhotoBackupUploading,
                           preflight: PhotoBackupPreflightPlan?, claimed: Bool = false, oneJob: Bool = false,
                           transferProgress: @escaping @MainActor @Sendable (UUID, PhotoBackupTransferProgress) -> Void,
                           resourceSize: @escaping @MainActor @Sendable (UUID, Int64) -> Void,
                           downloadedMatch: @escaping @MainActor (MediaDownloadBinding) -> Void,
                           validateContext: @escaping @MainActor () throws -> Void,
                           progress: @escaping @MainActor (PhotoBackupJob, PhotoBackupRunResult) -> Void) async throws -> PhotoBackupRunResult
    {
        let downloadedByDigest = Dictionary(grouping: preflight?.downloadOrigins ?? [], by: \.representationChecksum)
        var result = PhotoBackupRunResult()
        result.skipped = claimed ? 0 : preflight?.checkpointedExisting.count ?? 0
        do {
            while true {
                try checkContext(validateContext)
                if uploadWindow?.isDraining == true, try await store.nextQueuedPhotoBackup(scope: scope) == nil {
                    break
                }
                try uploadWindow?.checkAdmission()
                let next: PhotoBackupJob? = if claimed, let claiming = store as? any PhotoBackupClaiming {
                    try await claiming.claimNextPhotoBackup(scope: scope, preflight: preflight)
                } else {
                    try await store.nextQueuedPhotoBackup(scope: scope)
                }
                guard var job = next else { break }
                try checkContext(validateContext)
                try uploadWindow?.checkAdmission()
                if claimed, job.stage == .existing || job.stage == .failed {
                    if job.stage == .existing {
                        result.skipped += 1
                    } else {
                        result.review += 1
                    }
                    progress(job, result)
                    if oneJob {
                        return result
                    }
                    continue
                }
                if !claimed, let preflight, !preflight.allowed.contains(job.source) {
                    // 服务器已有项持久保存为已匹配；不伪造上传回执，未知历史仍待核查，均不进入Exporter。
                    if preflight.existing.contains(job.source) {
                        try job.confirmExistingMatch()
                    } else {
                        job.fail(preflight.serverDeleted.contains(job.source) ? .serverDeleted : .historyNeedsReview)
                    }
                    try await checkpoint(job, scope: scope, validateContext: validateContext)
                    if preflight.existing.contains(job.source) {
                        result.skipped += 1
                    } else {
                        result.review += 1
                    }
                    progress(job, result)
                    continue
                }
                if !claimed {
                    try job.begin()
                }
                try await checkpoint(job, scope: scope, validateContext: validateContext)
                progress(job, result)
                do {
                    try uploadWindow?.checkAdmission()
                    let resources = try await exporter.export(job.source, allowCloud: allowCloud)
                    defer { try? FileManager.default.removeItem(at: resources.directory) }
                    try await resourceSize(job.id, Self.resourceBytes(resources))
                    try checkContext(validateContext)
                    try uploadWindow?.checkAdmission()
                    // 没有云身份时按原始文件查重。成对资源要在第一份上传前全部通过。
                    if let preflight, !preflight.deletedChecksums.isEmpty, preflight.manualReupload != job.id {
                        for file in [resources.primary, resources.motion, resources.jpeg].compactMap({ $0 }) {
                            let digest = try await Self.verifiedDigest(file.exportChecksum, file: file.file)
                            try checkContext(validateContext)
                            if preflight.deletedChecksums.contains(digest) { throw PhotoBackupExportError(reason: .serverDeleted) }
                        }
                    }
                    if !downloadedByDigest.isEmpty, resources.jpeg == nil {
                        let digest = try await Self.verifiedDigest(resources.primary.exportChecksum, file: resources.primary.file)
                        let matches = downloadedByDigest[digest, default: []]
                        if !matches.isEmpty {
                            let motionDigest: String? = if let motion = resources.motion {
                                try await Self.verifiedDigest(motion.exportChecksum, file: motion.file)
                            } else {
                                nil
                            }
                            let compatible = matches.filter { $0.motionChecksum == motionDigest && $0.video == (job.source.kind == .video) }
                            let importHint = MediaDownloadOrigin.importID(in: resources.primary.name)
                            let selected = importHint.flatMap { id in compatible.first { $0.importID == id } }
                                ?? (importHint == nil ? compatible.first : nil)
                            guard let origin = selected,
                                  Set(compatible.map(\.assetID)).count == 1,
                                  compatible.count == matches.count,
                                  origin.ownerID == UUID(uuidString: userID) else { throw LibraryWriteError.malformedResponse }
                            let remote = try await client.asset(origin.assetID.uuidString)
                            try checkContext(validateContext)
                            guard UUID(uuidString: remote.id) == origin.assetID, remote.ownerId == userID,
                                  remote.isTrashed == false, remote.isOffline == false,
                                  remote.checksum == origin.serverChecksum,
                                  remote.type == (origin.video ? "VIDEO" : "IMAGE") else { throw LibraryWriteError.malformedResponse }
                            if let motionID = origin.motionAssetID {
                                guard remote.livePhotoVideoId.flatMap(UUID.init(uuidString:)) == motionID else { throw LibraryWriteError.malformedResponse }
                                let motion = try await client.asset(motionID.uuidString)
                                try checkContext(validateContext)
                                guard motion.ownerId == userID, motion.type == "VIDEO", !motion.isTrashed, motion.isOffline == false,
                                      motion.checksum == origin.serverMotionChecksum else { throw LibraryWriteError.malformedResponse }
                            }
                            var observedOrigin = origin
                            observedOrigin.metadata = preflight?.uploadMetadata[job.source]
                            let binding = MediaDownloadBinding(origin: observedOrigin, photosID: job.source.localID, modifiedAt: job.source.modifiedAt,
                                                               kind: job.source.kind == .video ? "video" : job.source.kind == .livePhoto ? "livePhoto" : "image", cloudPublished: false)
                            try await store.persistDownloadedCopyBinding(binding, scope: scope)
                            try checkContext(validateContext)
                            downloadedMatch(binding)
                            try job.confirmDownloadedCopyMatch()
                            try await checkpoint(job, scope: scope, validateContext: validateContext)
                            result.skipped += 1
                            progress(job, result)
                            if oneJob {
                                return result
                            }
                            continue
                        }
                    }
                    // Known-name imports that fail the exact byte check stay in review; never upload a
                    // renamed/edited derivative merely because its delayed cloud alias is unavailable.
                    if preflight?.downloadedSources.contains(job.source) == true || MediaDownloadOrigin.marker(in: resources.primary.name) {
                        throw PhotoBackupExportError(reason: .unsupportedResources)
                    }
                    let motionSupported = resources.motion == nil || job.source.kind == .livePhoto || job.source.kind == .photo
                    let imagePairSupported = job.source.kind == .rawJPEG || (job.source.kind == .photo && resources.originalImagePair != nil)
                    guard motionSupported, !job.requiresMotion || resources.motion != nil,
                          imagePairSupported == (resources.jpeg != nil), !job.requiresImagePair || resources.jpeg != nil,
                          resources.jpeg == nil || resources.motion == nil
                    else {
                        throw PhotoBackupExportError(reason: .unsupportedResources)
                    }
                    try job.exported(hasOriginalPairedVideo: job.source.kind == .photo && resources.motion != nil,
                                     originalImagePair: job.source.kind == .photo ? resources.originalImagePair : nil)
                    try await checkpoint(job, scope: scope, validateContext: validateContext)
                    progress(job, result)
                    try checkContext(validateContext)
                    if job.requiresImagePair {
                        try await uploadImages(&job, resources: resources, scope: scope, userID: userID, client: client,
                                               metadata: preflight?.uploadMetadata[job.source], validateContext: validateContext,
                                               transferProgress: transferProgress, progress: { progress($0, result) })
                    } else {
                        // 普通原片的字节证明独立于可选云身份；不能因缺cloudID/creationDate跳过fresh校验。
                        var motionChecksum: String?
                        if let motion = resources.motion {
                            let transferID = job.id
                            try uploadWindow?.checkAdmission()
                            let receipt = try await client.reportingUpload(file: motion.file, filename: motion.name, created: resources.created,
                                                                           modified: resources.modified, favorite: false, hidden: true, livePhotoVideoID: nil, progress: { value in Task { @MainActor in transferProgress(transferID, value) } })
                            try checkContext(validateContext)
                            guard let id = UUID(uuidString: receipt.id), ["created", "duplicate"].contains(receipt.status) else {
                                throw LibraryWriteError.malformedResponse
                            }
                            motionChecksum = try await Self.receiptDigest(receipt, client: client, file: motion)
                            try job.recordMotion(id)
                            try await checkpoint(job, scope: scope, validateContext: validateContext)
                            progress(job, result)
                            try checkContext(validateContext)
                        }
                        let transferID = job.id
                        try uploadWindow?.checkAdmission()
                        let primary = try await client.reportingUpload(file: resources.primary.file, filename: resources.primary.name,
                                                                       created: resources.created, modified: resources.modified, favorite: resources.favorite,
                                                                       hidden: false, livePhotoVideoID: job.motionAssetID?.uuidString, progress: { value in Task { @MainActor in transferProgress(transferID, value) } })
                        try checkContext(validateContext)
                        guard let primaryID = UUID(uuidString: primary.id), ["created", "duplicate"].contains(primary.status) else {
                            throw LibraryWriteError.malformedResponse
                        }
                        let originalChecksum = try await Self.receiptDigest(primary, client: client, file: resources.primary)
                        try job.recordPrimary(primaryID, duplicate: primary.status == "duplicate", checksum: originalChecksum)
                        try await checkpoint(job, scope: scope, validateContext: validateContext)
                        progress(job, result)
                        try checkContext(validateContext)
                        // created与duplicate都回读真实主体；部分Live Photo回执永远不能替代最终配对核对。
                        let confirmed = try await client.asset(primaryID.uuidString)
                        try checkContext(validateContext)
                        guard UUID(uuidString: confirmed.id) == primaryID, confirmed.ownerId == userID, !confirmed.isTrashed,
                              confirmed.type == (job.source.kind == .video ? "VIDEO" : "IMAGE"),
                              confirmed.checksum == originalChecksum, confirmed.isOffline == false else { throw LibraryWriteError.malformedResponse }
                        if job.requiresMotion {
                            guard let motionID = job.motionAssetID,
                                  confirmed.livePhotoVideoId.flatMap(UUID.init(uuidString:)) == motionID
                            else {
                                throw PhotoBackupExportError(reason: .livePhotoMismatch)
                            }
                            // 主体关联不代表动态资源当前仍可用；完成前独立fresh回读，保留verifying检查点。
                            let motion = try await client.asset(motionID.uuidString)
                            try checkContext(validateContext)
                            guard UUID(uuidString: motion.id) == motionID, motion.ownerId == userID,
                                  motion.type == "VIDEO", !motion.isTrashed,
                                  motionChecksum == nil || (motion.checksum == motionChecksum && motion.isOffline == false)
                            else {
                                throw LibraryWriteError.malformedResponse
                            }
                            // 既有动态视频可能归档，不强制hidden；两次读取之间仍没有服务端CAS/原子快照。
                        }
                        if let metadata = preflight?.uploadMetadata[job.source] {
                            // 保存来源前必须确认这份实际摘要仍属于当前资产；只有ID回执不能生成byteVerified=true。
                            let checksum = originalChecksum
                            guard confirmed.checksum == checksum, confirmed.isOffline == false else {
                                throw LibraryWriteError.malformedResponse
                            }
                            try await client.recordBackupOrigin(assetID: primaryID, origin: PhotoBackupOrigin(metadata: metadata, checksum: checksum))
                            try checkContext(validateContext)
                        }
                        try job.confirmVerifiedReceipt()
                    }
                    try await checkpoint(job, scope: scope, validateContext: validateContext)
                    result.completed += 1
                    let duplicate = job.requiresImagePair ? job.rawReceipt?.duplicate == true && job.jpegReceipt?.duplicate == true : job.primaryWasDuplicate
                    if duplicate {
                        result.duplicates += 1
                    }
                    progress(job, result)
                } catch {
                    if error is PhotoBackupPersistenceError || error is PhotoBackupBackgroundWindow.Deferred {
                        throw error
                    }
                    // 旧代际即使收到真实成功也不得落盘或发布；新一轮会把中断中的状态恢复为暂停。
                    try checkContext(validateContext)
                    let failure = Self.failure(for: error)
                    // 导出尚未触及上传时可安全刷新 Photos；其余失败保留原有显式核查语义。
                    let refresh = refreshChangedSources && failure == .sourceChanged && job.retireChangedBeforeUpload()
                    if !refresh {
                        job.fail(failure)
                    }
                    try await checkpoint(job, scope: scope, validateContext: validateContext)
                    if refresh {
                        result.sourceRefreshCount += 1
                    } else {
                        result.failed += 1
                    }
                    progress(job, result)
                    if Self.requiresStop(failure) {
                        result.stopped = true
                        if !claimed {
                            try await store.pausePhotoBackupWork(scope: scope)
                        }
                        try checkContext(validateContext)
                        break
                    }
                }
                if oneJob {
                    return result
                }
            }
            return result
        } catch is PhotoBackupBackgroundWindow.Deferred {
            try checkContext(validateContext)
            if !claimed {
                try await store.suspendClaimedPhotoBackups(scope: scope)
            }
            result.yieldedToBackground = true
            result.stopped = true
            return result
        } catch {
            // 用户停止时Task已取消，但仍须保存暂停；代际已变则不能用旧任务暂停新账号/新会话工作。
            if !claimed, (try? validateContext()) != nil {
                try await store.pausePhotoBackupWork(scope: scope)
            }
            throw error
        }
    }

    /// 一个账号仍只有一个运行 owner；槽位共享原子 claim，停止后先等所有子任务退役再统一暂停。
    private func runConcurrent(scope: MediaAccountScope, userID: String, allowCloud: Bool, client: any PhotoBackupUploading,
                               preflight: PhotoBackupPreflightPlan?, limit: Int,
                               transferProgress: @escaping @MainActor @Sendable (UUID, PhotoBackupTransferProgress) -> Void,
                               resourceSize: @escaping @MainActor @Sendable (UUID, Int64) -> Void,
                               downloadedMatch: @escaping @MainActor (MediaDownloadBinding) -> Void,
                               validateContext: @escaping @MainActor () throws -> Void,
                               progress: @escaping @MainActor (PhotoBackupJob, PhotoBackupRunResult) -> Void) async throws -> PhotoBackupRunResult
    {
        let state = PoolState()
        state.result.skipped = preflight?.checkpointedExisting.count ?? 0
        let workers = (0 ..< limit).map { _ in
            Task { @MainActor in
                do {
                    while !state.result.stopped {
                        let part = try await self.runSerial(scope: scope, userID: userID, allowCloud: allowCloud, client: client,
                                                            preflight: preflight, claimed: true, oneJob: true,
                                                            transferProgress: transferProgress, resourceSize: resourceSize,
                                                            downloadedMatch: downloadedMatch, validateContext: validateContext,
                                                            progress: { job, partial in
                                                                var live = state.result
                                                                live.completed += partial.completed; live.duplicates += partial.duplicates
                                                                live.failed += partial.failed; live.skipped += partial.skipped; live.review += partial.review
                                                                live.sourceRefreshCount += partial.sourceRefreshCount
                                                                progress(job, live)
                                                            })
                        state.result.completed += part.completed; state.result.duplicates += part.duplicates
                        state.result.failed += part.failed; state.result.skipped += part.skipped; state.result.review += part.review
                        state.result.sourceRefreshCount += part.sourceRefreshCount
                        if part.yieldedToBackground {
                            // 仅退出当前槽位，给同时在传的原片保留回读与存盘机会。
                            state.result.yieldedToBackground = true
                            return
                        }
                        if part.stopped {
                            state.result.stopped = true
                            state.workers.forEach { $0.cancel() }
                        }
                        if part.completed + part.failed + part.skipped + part.review + part.sourceRefreshCount == 0 {
                            return
                        }
                    }
                } catch {
                    if !state.result.stopped {
                        state.failure = error
                    }
                    state.result.stopped = true
                    state.workers.forEach { $0.cancel() }
                }
            }
        }
        state.workers = workers
        await withTaskCancellationHandler {
            for worker in workers {
                await worker.value
            }
        } onCancel: {
            workers.forEach { $0.cancel() }
        }
        state.workers = []
        if state.result.stopped || Task.isCancelled {
            if (try? validateContext()) != nil {
                try await store.pausePhotoBackupWork(scope: scope)
            }
        } else if state.result.yieldedToBackground {
            try checkContext(validateContext)
            try await store.suspendClaimedPhotoBackups(scope: scope)
            state.result.stopped = true
        }
        try Task.checkCancellation()
        if let failure = state.failure {
            throw failure
        }
        return state.result
    }

    private final class PoolState {
        var result = PhotoBackupRunResult()
        var failure: (any Error)?
        var workers: [Task<Void, Never>] = []
    }

    @concurrent private static func resourceBytes(_ resources: PhotoBackupResources) async throws -> Int64 {
        try [resources.primary, resources.motion, resources.jpeg].compactMap(\.self).reduce(Int64(0)) { total, file in
            let value = try file.file.resourceValues(forKeys: [.fileSizeKey])
            return total + Int64(value.fileSize ?? 0)
        }
    }

    /// RAW/JPEG每份都经完整字节摘要、现有upload内查重及独立fresh确认后落盘；旧UUID绝不跳过当前尝试。
    /// resources来自完整导出，scope/userID/context固定，metadata为已观察的可选云身份；第二份失败保留第一份回执。
    private func uploadImages(_ job: inout PhotoBackupJob, resources: PhotoBackupResources, scope: MediaAccountScope,
                              userID: String, client: any PhotoBackupUploading, metadata: LocalMediaMobileMetadata?,
                              validateContext: @escaping @MainActor () throws -> Void,
                              transferProgress: @escaping @MainActor @Sendable (UUID, PhotoBackupTransferProgress) -> Void,
                              progress: @MainActor (PhotoBackupJob) -> Void) async throws
    {
        guard let pair = job.imagePair, let jpeg = resources.jpeg, resources.motion == nil,
              resources.primary.name == pair.raw.originalFilename, jpeg.name == pair.jpeg.originalFilename
        else {
            throw PhotoBackupExportError(reason: .unsupportedResources)
        }
        for (role, file) in [(PhotoBackupImageRole.raw, resources.primary), (.jpeg, jpeg)] {
            try checkContext(validateContext)
            try uploadWindow?.checkAdmission()
            let transferID = job.id
            let uploaded = try await client.reportingUpload(file: file.file, filename: file.name, created: resources.created,
                                                            modified: resources.modified, favorite: resources.favorite, hidden: false, livePhotoVideoID: nil, progress: { value in Task { @MainActor in transferProgress(transferID, value) } })
            try checkContext(validateContext)
            guard let id = UUID(uuidString: uploaded.id), ["created", "duplicate"].contains(uploaded.status) else {
                throw LibraryWriteError.malformedResponse
            }
            let checksum = try await Self.receiptDigest(uploaded, client: client, file: file)
            let receipt = PhotoBackupImageReceipt(assetID: id, checksum: checksum, duplicate: uploaded.status == "duplicate")
            let asset = try await client.asset(id.uuidString)
            try checkContext(validateContext)
            try Self.verifyImage(asset, receipt: receipt, userID: userID)
            try job.recordImage(receipt, role: role)
            try await checkpoint(job, scope: scope, validateContext: validateContext)
            progress(job)
            try checkContext(validateContext)
        }
        try job.imagesUploaded()
        try await checkpoint(job, scope: scope, validateContext: validateContext)
        progress(job)
        try checkContext(validateContext)
        // 第一份确认后仍可能被回收/删除；整组完成前再分别fresh读取，不能把先前部分确认当成最终快照。
        guard let raw = job.rawReceipt, let jpeg = job.jpegReceipt else { throw LibraryWriteError.malformedResponse }
        for receipt in [raw, jpeg] {
            let asset = try await client.asset(receipt.assetID.uuidString)
            try checkContext(validateContext)
            try Self.verifyImage(asset, receipt: receipt, userID: userID)
        }
        if let metadata {
            try await client.recordBackupOrigin(assetID: raw.assetID, origin: PhotoBackupOrigin(metadata: metadata, checksum: raw.checksum))
            try checkContext(validateContext)
        }
        try job.confirmVerifiedImages()
    }

    /// 独立fresh资产必须精确对应实际文件SHA1、账号及IMAGE身份且明确在线；缺checksum/isOffline也不能确认。
    private static func verifyImage(_ asset: ManagedAsset, receipt: PhotoBackupImageReceipt, userID: String) throws {
        guard UUID(uuidString: asset.id) == receipt.assetID, asset.ownerId == userID, asset.type == "IMAGE", !asset.isTrashed,
              asset.checksum == receipt.checksum, asset.isOffline == false else { throw LibraryWriteError.malformedResponse }
    }

    /// 只有本地计算摘要的真实传输端口可提供字节证据。其他端口不能用远端回执代替本机校验。
    private static func receiptDigest(_ receipt: LibraryMutationClient.UploadResult, client: any PhotoBackupUploading,
                                      file: PhotoBackupResources.File) async throws -> String
    {
        if client is PhotoSyncRetryingUploader || client is LibraryMutationClient {
            guard let digest = receipt.checksum else { throw LibraryWriteError.malformedResponse }
            return digest
        }
        return try await verifiedDigest(file.exportChecksum, file: file.file)
    }

    private static func verifiedDigest(_ checksum: String?, file: URL) async throws -> String {
        if let checksum {
            return checksum
        }
        return try await originalChecksum(file)
    }

    /// 从完整私有临时文件流式SHA1，不占主Actor、不接受空文件；当前Task取消在每块读取前传播。
    @concurrent private static func originalChecksum(_ file: URL) async throws -> String {
        var hash = Insecure.SHA1(); var count: Int64 = 0
        let handle = try FileHandle(forReadingFrom: file); defer { try? handle.close() }
        while true {
            try Task.checkCancellation()
            guard let data = try autoreleasepool(invoking: { try handle.read(upToCount: 1024 * 1024) }), !data.isEmpty else { break }
            hash.update(data: data); count += Int64(data.count)
        }
        guard count > 0 else { throw PhotoBackupExportError(reason: .unsupportedResources) }
        return Data(hash.finalize()).base64EncodedString()
    }

    /// job为当前唯一执行项；存储失败必须逃出循环，不能继续上传或用失败状态覆盖未知持久结果。
    private func checkpoint(_ job: PhotoBackupJob, scope: MediaAccountScope, validateContext: @escaping @MainActor () throws -> Void) async throws {
        try checkContext(validateContext)
        do { try await store.savePhotoBackupJob(job, scope: scope) }
        catch { throw PhotoBackupPersistenceError(underlying: error) }
        try checkContext(validateContext)
    }

    /// validate只验证账号/端点发布权；Task取消另行检查，以便取消清理仍可保存当前账号的暂停状态。
    private func checkContext(_ validate: @MainActor () throws -> Void) throws {
        try Task.checkCancellation()
        try validate()
    }

    /// error仅转为安全分类；不持久化HTTP正文、设备标识或路径。
    private static func failure(for error: any Error) -> PhotoBackupFailure {
        if let error = error as? PhotoBackupExportError {
            return error.reason
        }
        if let error = error as? URLError {
            // 只有短暂连接失败可进入独立同意的网络重核；超时也可能已提交，仍须完整查重，绝不直接重POST。
            switch error.code {
            case .timedOut, .cannotFindHost, .cannotConnectToHost, .dnsLookupFailed, .networkConnectionLost, .notConnectedToInternet:
                return .network
            case .userAuthenticationRequired, .userCancelledAuthentication, .clientCertificateRejected, .clientCertificateRequired:
                return .permission
            default:
                return .unconfirmedResponse
            }
        }
        if let error = error as? LibraryWriteError {
            switch error {
            case .http(401), .http(403): return .permission
            case .unavailable, .changedAccount: return .unavailable
            default: return .unconfirmedResponse
            }
        }
        return .unconfirmedResponse
    }

    /// 本地单项缺失/版本变更/不支持可以继续下一项；网络、权限及未知回执需用户处理后明确恢复。
    private static func requiresStop(_ failure: PhotoBackupFailure) -> Bool {
        switch failure {
        case .sourceMissing, .sourceChanged, .unsupportedResources, .serverDeleted: false
        default: true
        }
    }
}

/// 持久检查点失败与网络/资源失败分开传播；不能再尝试覆盖该任务状态或继续上传下一项。
private nonisolated struct PhotoBackupPersistenceError: Error {
    let underlying: any Error
}

/// 同账号所有前台备份入口共用退役屏障；新窗口/快速切回同账号必须等待旧任务完成取消和暂停落盘。
@MainActor enum PhotoBackupRunCoordinator {
    /// 取消操作与完整退役屏障分开保留；泛型返回值不进入全局字典，完成后及时释放任务捕获。
    private struct Active {
        let id: UUID
        let cancel: @MainActor () -> Void
        let retired: Task<Void, Never>
    }

    private static var active: [String: Active] = [:]

    /// scope绑定持久namespace；operation在前一操作完全退役后执行。调用Task取消必须传递给真实执行Task。
    /// 该屏障也用于恢复/扫描/单项重试，防止它们与正在落盘的上传检查点互相覆盖。
    static func perform<Value: Sendable>(scope: MediaAccountScope, operation: @escaping @MainActor () async throws -> Value) async throws -> Value {
        let namespace = scope.cacheNamespace
        let previous = active[namespace]
        previous?.cancel()
        let id = UUID()
        let task = Task {
            await previous?.retired.value
            try Task.checkCancellation()
            return try await operation()
        }
        let retired = Task { _ = await task.result }
        active[namespace] = .init(id: id, cancel: { task.cancel() }, retired: retired)
        defer {
            if active[namespace]?.id == id {
                active.removeValue(forKey: namespace)
            }
        }
        return try await withTaskCancellationHandler { try await task.value } onCancel: { task.cancel() }
    }
}
