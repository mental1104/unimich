import CryptoKit
import Foundation
import OSLog

/// 账户内已验证展示缩略图的持久缓存；edited-v1文件与旧未编辑缓存分离，源revision仍由服务器负责。
actor LibraryThumbnailCache {
    /// 新上传的旧照片也先准备；排序与文件/解码工作留在工作执行器，不阻塞首屏。
    nonisolated static func newestFirstForWarming(_ assets: [LibraryIndexAssetRecord]) -> [LibraryIndexAssetRecord] {
        assets.sorted {
            let left = max($0.capturedAt, $0.uploadedAt), right = max($1.capturedAt, $1.uploadedAt)
            return left == right ? $0.id < $1.id : left > right
        }
    }

    private nonisolated static let logger = Logger(
        subsystem: Bundle.main.bundleIdentifier ?? "Unimich",
        category: "LibraryThumbnailCache"
    )

    private nonisolated enum RebuildError: LocalizedError {
        case incomplete(cached: Int, eligible: Int)

        var errorDescription: String? {
            switch self {
            case let .incomplete(cached, eligible):
                "Cached \(cached.formatted()) of \(eligible.formatted()) thumbnail and metadata pairs; the existing thumbnail cache was kept."
            }
        }
    }

    nonisolated struct WarmProgress: Equatable, Sendable {
        let processedCount: Int
        let pendingCount: Int
        let cachedCount: Int
        let thumbnailCachedCount: Int
        let metadataCachedCount: Int
        let cachedBytes: Int64
        let eligibleCount: Int
        let failures: [ThumbnailFailure]
        // 有照片关联只影响顺序，不抵扣任何待下载数或作为离线完成证明。
        var deferredThumbnails = 0

        init(
            processedCount: Int,
            pendingCount: Int,
            cachedCount: Int,
            thumbnailCachedCount: Int? = nil,
            metadataCachedCount: Int? = nil,
            cachedBytes: Int64,
            eligibleCount: Int,
            failures: [ThumbnailFailure] = []
        ) {
            self.processedCount = processedCount
            self.pendingCount = pendingCount
            self.cachedCount = cachedCount
            self.thumbnailCachedCount = thumbnailCachedCount ?? cachedCount
            self.metadataCachedCount = metadataCachedCount ?? cachedCount
            self.cachedBytes = cachedBytes
            self.eligibleCount = eligibleCount
            self.failures = failures
        }
    }

    nonisolated struct ThumbnailFailure: Equatable, Sendable {
        let assetID: String
        let kind: LibraryIndexAssetKind
        let capturedAt: Date
        let uploadedAt: Date
        let updatedAt: Date
        let width: Int?
        let height: Int?
        let bucketKey: String
        let requestURL: URL?
        let reason: String

        var diagnosticText: String {
            let dimensions = if let width, let height {
                "\(width)x\(height)"
            } else {
                "unknown"
            }
            return """
            Asset ID: \(assetID)
            Type: \(kind.rawValue)
            Captured: \(capturedAt.ISO8601Format())
            Uploaded: \(uploadedAt.ISO8601Format())
            Updated: \(updatedAt.ISO8601Format())
            Dimensions: \(dimensions)
            Bucket: \(bucketKey)
            Request: \(requestURL?.absoluteString ?? "unavailable")
            Failure: \(reason)
            """
        }
    }

    nonisolated struct AvailableThumbnail: Sendable {
        let assetID: String
        let sourceRevision: String
        let fileURL: URL
    }

    private let rootURL: URL
    private nonisolated static let defaultRootURL: URL = {
        let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        let legacy = caches.appending(path: "RemmichDerivatives", directoryHint: .isDirectory)
        guard let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else { return legacy }
        var directory = support.appending(path: "RemmichDerivatives", directoryHint: .isDirectory)
        do {
            // 同容器目录改名，不扫描/复制整库；失败时继续读取旧资料，绝不清空索引。
            if !FileManager.default.fileExists(atPath: directory.path), FileManager.default.fileExists(atPath: legacy.path) {
                try FileManager.default.moveItem(at: legacy, to: directory)
            }
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            var values = URLResourceValues()
            values.isExcludedFromBackup = true
            try directory.setResourceValues(values)
            return directory
        } catch {
            return legacy
        }
    }()

    private let store: any LibraryIndexStoring
    private let assetDetails: (any AssetDetailReading)?
    private let transfers: LibraryTransferQueue?

    private struct TransferContext: Sendable {
        let queue: LibraryTransferQueue
        let scope: MediaAccountScope
        let endpoint: URL
        let accessToken: String
    }

    init(
        store: any LibraryIndexStoring,
        rootURL: URL? = nil,
        assetDetails: (any AssetDetailReading)? = nil,
        transfers: LibraryTransferQueue? = nil
    ) {
        self.store = store
        self.assetDetails = assetDetails
        self.transfers = transfers
        self.rootURL = rootURL ?? Self.defaultRootURL
    }

    typealias AutomaticPacing = @MainActor @Sendable (_ afterBatch: Bool) async throws -> Void

    typealias LinkedPhotos = @MainActor @Sendable ([LibraryIndexAssetRecord]) -> Set<String>
    typealias ThumbnailPublication = @MainActor @Sendable ([AvailableThumbnail]) -> Void

    /// assets为当前索引资产，scope隔离账户，endpoint/accessToken为已验证下载通道，progress报告已完成图/元数据对。
    /// 返回本轮统计；旧展示语义的文件不算完成，但不会隐式删除旧文件或修改原片。
    func warm(
        assets: [LibraryIndexAssetRecord],
        scope: MediaAccountScope,
        endpoint: URL,
        accessToken: String,
        automaticPacing: AutomaticPacing? = nil,
        page: TimelineIndexOpeningWindow? = nil,
        thumbnailsOnly: Bool = false,
        publish: ThumbnailPublication? = nil,
        linkedPhotos: LinkedPhotos? = nil,
        batchCheckpoint: (@Sendable (String?) async -> Void)? = nil,
        progress: (@Sendable (WarmProgress) async -> Void)? = nil
    ) async throws -> WarmProgress {
        try Task.checkCancellation()
        let directory = rootURL
            .appending(path: scope.cacheNamespace, directoryHint: .isDirectory)
            .appending(path: MediaDerivative.thumbnail.rawValue, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let existing: [LibraryIndexDerivativeRecord] = if let page {
            page.thumbnails.filter {
                FileManager.default.fileExists(atPath: rootURL.appending(path: scope.cacheNamespace).appending(path: $0.relativeFileKey).path)
            }
        } else {
            try await store.derivativeRecords(scope: scope)
        }
        let eligibleIDs = Set(assets.map(\.id))
        let detailSource = assetDetails
        let transfer = transfers.map { TransferContext(queue: $0, scope: scope, endpoint: endpoint, accessToken: accessToken) }
        let currentExisting = Self.matchingThumbnails(existing, assets: assets)
        var thumbnailIDs = Set(currentExisting.map(\.assetID))
        var metadataIDs = if assetDetails == nil {
            eligibleIDs
        } else if page != nil, let database = store as? SQLiteLibraryIndexStore {
            try await database.detailIDs(scope: scope, assetIDs: Array(eligibleIDs))
        } else {
            try await store.cachedAssetDetailIDs(scope: scope)
        }
        try Task.checkCancellation()
        let candidates = assets.filter {
            !thumbnailIDs.contains($0.id) || (!thumbnailsOnly && !metadataIDs.contains($0.id))
        }
        // 只查当前页确实缺图的 ID。查询只读内存中的系统照片目录，不触发 PhotoKit 或网络请求。
        let linked = if thumbnailsOnly, !candidates.isEmpty, let linkedPhotos {
            await linkedPhotos(candidates)
        } else {
            Set<String>()
        }
        try Task.checkCancellation()
        let pending = Self.newestFirstForWarming(candidates.filter { !linked.contains($0.id) })
        let existingBytes = currentExisting.reduce(Int64(0)) { $0 + $1.byteCount }
        var processedCount = 0
        var successfulBytes: Int64 = 0
        var failures: [ThumbnailFailure] = []
        var newlyStored: [LibraryIndexDerivativeRecord] = []
        var lastCheckpoint = ContinuousClock.now
        var lastProgressAt = Date.distantPast
        // 每秒上报进度只需累计新入库的 ID，避免反复扫描整个图库。
        var cachedCount = thumbnailIDs.intersection(metadataIDs).count
        var metadataCachedCount = metadataIDs.intersection(eligibleIDs).count
        var currentProgress = WarmProgress(
            processedCount: 0,
            pendingCount: pending.count,
            cachedCount: cachedCount,
            thumbnailCachedCount: thumbnailIDs.count,
            metadataCachedCount: metadataCachedCount,
            cachedBytes: existingBytes,
            eligibleCount: assets.count,
            failures: []
        )
        await progress?(currentProgress)
        try Task.checkCancellation()
        lastProgressAt = Date()

        try await withThrowingTaskGroup(of: AssetCacheResult.self) { group in
            // 自动缓存不滚动补队列。先提交本批回执，再检查浏览状态，避免等待时仍有新下载。
            let imageBatch = thumbnailsOnly && automaticPacing != nil
            let batchSize = imageBatch ? LibraryTransferQueue.httpConnectionsPerHost : 4
            let windowSize = automaticPacing == nil ? LibraryTransferQueue.cacheLookAheadAssets : batchSize
            // 持久队列已并发下载，保留两个文件处理任务。直连时才由任务组负责填满连接。
            let workers = imageBatch && transfers == nil ? batchSize : 2
            var writes: [LibraryIndexDerivativeRecord] = []
            var iterator = pending.makeIterator()
            var remaining: [LibraryIndexAssetRecord] = []
            for _ in 0 ..< windowSize {
                if let asset = iterator.next() {
                    remaining.append(asset)
                }
            }
            if !remaining.isEmpty {
                try await automaticPacing?(false)
            }
            let refillInterval = min(16, windowSize / 2)
            var lastPrefetchedCount = -refillInterval
            var nextBackgroundWindow = 0
            var inFlight = 0
            let owner = LibraryTransferOwner(scope: scope, endpoint: endpoint, accessToken: accessToken)
            while !remaining.isEmpty || inFlight > 0 {
                try Task.checkCancellation()
                var receiptRevision: UInt64 = 0
                var readyIDs: Set<String>?
                if let transfers, !remaining.isEmpty {
                    let window = remaining
                    let readyMetadata = thumbnailsOnly ? eligibleIDs : metadataIDs
                    if processedCount - lastPrefetchedCount >= refillInterval || inFlight == 0 {
                        var backgroundImages: ArraySlice<LibraryIndexAssetRecord> = []
                        if imageBatch, inFlight == 0, processedCount == nextBackgroundWindow {
                            backgroundImages = pending.dropFirst(processedCount).prefix(LibraryTransferQueue.backgroundThumbnailWindow)
                            nextBackgroundWindow += LibraryTransferQueue.backgroundThumbnailWindow
                        }
                        await transfers.prefetchCache(window, scope: scope, endpoint: endpoint,
                                                      thumbnailIDs: thumbnailIDs, metadataIDs: readyMetadata,
                                                      backgroundImages: backgroundImages)
                        lastPrefetchedCount = processedCount
                    }
                    let readiness = try await transfers.readyCacheAssets(window, owner: owner,
                                                                         thumbnailIDs: thumbnailIDs, metadataIDs: readyMetadata)
                    readyIDs = readiness.ids
                    receiptRevision = readiness.revision
                }
                while inFlight < workers, let index = remaining.firstIndex(where: { readyIDs?.contains($0.id) ?? true }) {
                    let asset = remaining.remove(at: index)
                    let needsThumbnail = !thumbnailIDs.contains(asset.id)
                    let needsMetadata = !thumbnailsOnly && !metadataIDs.contains(asset.id)
                    group.addTask(priority: .utility) {
                        try await Self.cache(asset, needsThumbnail: needsThumbnail, needsMetadata: needsMetadata,
                                             endpoint: endpoint, accessToken: accessToken, directory: directory,
                                             assetDetails: detailSource, transfer: transfer)
                    }
                    inFlight += 1
                }
                if inFlight == 0, let transfers, !remaining.isEmpty {
                    try await transfers.waitForDelivery(after: receiptRevision, owner: owner)
                    continue
                }
                guard let result = try await group.next() else { break }
                try Task.checkCancellation()
                inFlight -= 1
                if automaticPacing == nil, let asset = iterator.next() {
                    remaining.append(asset)
                }
                if let record = result.thumbnailRecord { writes.append(record) }
                let batchFinished = inFlight == 0 && remaining.isEmpty
                // 缩略图一批只提交一次。即使最后一项失败，也要落库成功项，再释放对应回执。
                if !writes.isEmpty, !imageBatch || batchFinished {
                    try await store.upsert(derivatives: writes, scope: scope)
                    try Task.checkCancellation()
                    for record in writes {
                        if thumbnailIDs.insert(record.assetID).inserted, metadataIDs.contains(record.assetID) {
                            cachedCount += 1
                        }
                        if publish != nil { newlyStored.append(record) }
                        successfulBytes += record.byteCount
                    }
                    if thumbnailsOnly {
                        await transfers?.finishCacheAssets(writes.map(\.assetID), namespace: scope.cacheNamespace, thumbnailsOnly: true)
                    }
                    writes.removeAll(keepingCapacity: true)
                }
                if let detail = result.assetDetail {
                    try await store.upsert(assetDetail: detail, scope: scope)
                    try Task.checkCancellation()
                    if metadataIDs.insert(detail.id).inserted {
                        if eligibleIDs.contains(detail.id) {
                            metadataCachedCount += 1
                        }
                        if thumbnailIDs.contains(detail.id) {
                            cachedCount += 1
                        }
                    }
                }
                if !thumbnailsOnly, let id = result.thumbnailRecord?.assetID ?? result.assetDetail?.id,
                   thumbnailIDs.contains(id), detailSource == nil || metadataIDs.contains(id)
                {
                    await transfers?.finishCacheAssets([id], namespace: scope.cacheNamespace)
                }
                failures.append(contentsOf: result.failures)
                processedCount += 1
                if let publish, batchFinished, !newlyStored.isEmpty {
                    await publish(Self.projectIndexedThumbnails(records: newlyStored, scope: scope, rootURL: rootURL))
                    newlyStored.removeAll(keepingCapacity: true)
                }
                if let automaticPacing, batchFinished, processedCount < pending.count {
                    // 仅在事务及回执处理结束后保存。首批即记，此后限频。断点只是下一轮起点，
                    // 新上传优先级可能与索引顺序不同，仍由整轮回绕核对遗漏项和失败项。
                    if imageBatch, let batchCheckpoint,
                       processedCount == batchSize || lastCheckpoint.duration(to: .now) >= .seconds(5) {
                        await batchCheckpoint(pending[processedCount - 1].id)
                        lastCheckpoint = .now
                    }
                    try await automaticPacing(true)
                    for _ in 0 ..< windowSize {
                        guard let asset = iterator.next() else { break }
                        remaining.append(asset)
                    }
                }
                let now = Date()
                guard processedCount == pending.count || now.timeIntervalSince(lastProgressAt) >= 1 else { continue }
                if let publish, !newlyStored.isEmpty {
                    await publish(Self.projectIndexedThumbnails(records: newlyStored, scope: scope, rootURL: rootURL))
                    newlyStored.removeAll(keepingCapacity: true)
                }
                currentProgress = .init(
                    processedCount: processedCount,
                    pendingCount: pending.count,
                    cachedCount: cachedCount,
                    thumbnailCachedCount: thumbnailIDs.count,
                    metadataCachedCount: metadataCachedCount,
                    cachedBytes: existingBytes + successfulBytes,
                    eligibleCount: assets.count,
                    failures: failures
                )
                await progress?(currentProgress)
                lastProgressAt = now
            }
        }
        try Task.checkCancellation()
        currentProgress.deferredThumbnails = candidates.count - pending.count
        return currentProgress
    }

    /// 断点只决定起读位置，不能作为完成证明。到达末尾再核对起点之前的页。
    func warmPages(database: SQLiteLibraryIndexStore, scope: MediaAccountScope, generation: Int64,
                   total: Int, endpoint: URL, accessToken: String, resumeAfter: String?,
                   thumbnailsOnly: Bool = false, automaticPacing: @escaping AutomaticPacing,
                   publish: ThumbnailPublication? = nil,
                   linkedPhotos: LinkedPhotos? = nil,
                   priorityIDs: (@MainActor @Sendable () async -> [String])? = nil,
                   checkpoint: @escaping @Sendable (String?) async -> Void,
                   progress: @escaping @Sendable (WarmProgress) async -> Void) async throws -> WarmProgress
    {
        var cursor = resumeAfter
        var wrapped = false
        var scanned = 0, deferred = 0
        var paired = 0, thumbnails = 0, details = 0, processed = 0
        var bytes: Int64 = 0
        var failures: [ThumbnailFailure] = []
        var lastProgress = Date.distantPast
        while scanned < total {
            try await automaticPacing(false)
            try Task.checkCancellation()
            // 在全库分页之间插入最近浏览页。使用同一传输队列和版本检查，不推进全库游标或重复计数。
            if thumbnailsOnly, let priorityIDs {
                let ids = await priorityIDs()
                try Task.checkCancellation()
                if !ids.isEmpty, let window = try await database.albumCoverWindow(scope: scope, assetIDs: ids),
                   window.generation == generation, !window.assets.isEmpty {
                    _ = try await warm(assets: window.assets, scope: scope, endpoint: endpoint, accessToken: accessToken,
                                       automaticPacing: automaticPacing, page: window, thumbnailsOnly: true, publish: publish)
                    try Task.checkCancellation()
                }
            }
            let page = try await database.cachePage(scope: scope, generation: generation, afterID: cursor)
            guard !page.assets.isEmpty else {
                guard !wrapped, resumeAfter != nil else { throw LibraryIndexWindowError.inconsistentPage }
                cursor = nil
                wrapped = true
                continue
            }
            let assets = Array(page.assets.prefix(total - scanned))
            let result = try await warm(assets: assets, scope: scope, endpoint: endpoint, accessToken: accessToken,
                                        automaticPacing: automaticPacing, page: page, thumbnailsOnly: thumbnailsOnly, publish: publish,
                                        linkedPhotos: linkedPhotos, batchCheckpoint: checkpoint)
            { [processed, scanned, paired, thumbnails, details, bytes] partial in
                guard partial.processedCount > 0, partial.processedCount < partial.pendingCount else { return }
                await progress(.init(processedCount: processed + partial.processedCount,
                                     pendingCount: processed + partial.pendingCount + total - scanned - assets.count,
                                     cachedCount: paired + partial.cachedCount, thumbnailCachedCount: thumbnails + partial.thumbnailCachedCount,
                                     metadataCachedCount: details + partial.metadataCachedCount, cachedBytes: bytes + partial.cachedBytes,
                                     eligibleCount: total, failures: partial.failures))
            }
            try Task.checkCancellation()
            scanned += assets.count
            deferred += result.deferredThumbnails
            paired += result.cachedCount
            thumbnails += result.thumbnailCachedCount
            details += result.metadataCachedCount
            processed += result.processedCount
            bytes += result.cachedBytes
            failures.append(contentsOf: result.failures)
            cursor = assets.last?.id
            // 断点只记录遍历位置。失败项留在缺口中，绕回时重试，避免单项错误阻塞后续页。
            await checkpoint(cursor)
            if scanned == total || Date().timeIntervalSince(lastProgress) >= 1 {
                await progress(.init(processedCount: processed, pendingCount: processed + total - scanned,
                                     cachedCount: paired, thumbnailCachedCount: thumbnails, metadataCachedCount: details,
                                     cachedBytes: bytes, eligibleCount: total, failures: failures))
                lastProgress = Date()
            }
            if scanned < total {
                if result.processedCount == 0 {
                    await Task.yield()
                } else {
                    try await automaticPacing(true)
                }
            }
        }
        guard try await database.syncState(scope: scope).acceptedGeneration == generation else { throw CancellationError() }
        await checkpoint(nil)
        var result = WarmProgress(processedCount: processed, pendingCount: processed, cachedCount: paired,
                                  thumbnailCachedCount: thumbnails, metadataCachedCount: details,
                                  cachedBytes: bytes, eligibleCount: total, failures: failures)
        result.deferredThumbnails = deferred
        return result
    }

    private enum LibraryIndexWindowError: Error { case inconsistentPage }

    private nonisolated static func matchingThumbnails(_ records: [LibraryIndexDerivativeRecord],
                                                       assets: [LibraryIndexAssetRecord]) -> [LibraryIndexDerivativeRecord]
    {
        let revisions = Dictionary(assets.lazy.map { ($0.id, $0.updatedAt) }, uniquingKeysWith: max)
        return records.filter { record in
            guard record.derivative == .thumbnail, record.isVerified, let date = revisions[record.assetID] else { return false }
            return record.sourceRevision == date.ISO8601Format()
                && URL(filePath: record.relativeFileKey).lastPathComponent == displayThumbnailFilename(assetID: record.assetID, updatedAt: date)
        }
    }

    func cachedProgress(
        assets: [LibraryIndexAssetRecord],
        scope: MediaAccountScope
    ) async throws -> WarmProgress {
        let existing = try await store.derivativeRecords(scope: scope)
        let metadataIDs = assetDetails == nil
            ? nil
            : try await store.cachedAssetDetailIDs(scope: scope)
        return Self.cachedProgress(
            assets: assets,
            derivatives: existing,
            metadataIDs: metadataIDs
        )
    }

    /// assets/derivatives来自同账号已接受索引，metadataIDs可缺省；只把新展示语义的匹配版本计入完成。
    nonisolated static func cachedProgress(
        assets: [LibraryIndexAssetRecord],
        derivatives: [LibraryIndexDerivativeRecord],
        metadataIDs: Set<String>? = nil
    ) -> WarmProgress {
        let currentExisting = matchingThumbnails(derivatives, assets: assets)
        let thumbnailIDs = Set(currentExisting.map(\.assetID))
        let currentMetadataIDs = metadataIDs.map { $0.intersection(Set(assets.map(\.id))) }
            ?? thumbnailIDs
        return .init(
            processedCount: 0,
            pendingCount: assets.count - thumbnailIDs.intersection(currentMetadataIDs).count,
            cachedCount: thumbnailIDs.intersection(currentMetadataIDs).count,
            thumbnailCachedCount: thumbnailIDs.count,
            metadataCachedCount: currentMetadataIDs.count,
            cachedBytes: currentExisting.reduce(Int64(0)) { $0 + $1.byteCount },
            eligibleCount: assets.count,
            failures: []
        )
    }

    func rebuild(
        assets: [LibraryIndexAssetRecord],
        scope: MediaAccountScope,
        endpoint: URL,
        accessToken: String,
        progress: (@Sendable (WarmProgress) async -> Void)? = nil
    ) async throws -> WarmProgress {
        try Task.checkCancellation()
        let assets = Self.newestFirstForWarming(assets)
        let scopeDirectory = rootURL
            .appending(path: scope.cacheNamespace, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: scopeDirectory, withIntermediateDirectories: true)
        let stagingDirectory = scopeDirectory.appending(
            path: ".thumbnail-rebuild-\(UUID().uuidString)",
            directoryHint: .isDirectory
        )
        try FileManager.default.createDirectory(at: stagingDirectory, withIntermediateDirectories: true)
        defer {
            if FileManager.default.fileExists(atPath: stagingDirectory.path) {
                try? FileManager.default.removeItem(at: stagingDirectory)
            }
        }

        var records: [LibraryIndexDerivativeRecord] = []
        records.reserveCapacity(assets.count)
        var thumbnailIDs: Set<String> = []
        var metadataIDs: Set<String> = []
        var processedCount = 0
        var cachedBytes: Int64 = 0
        var failures: [ThumbnailFailure] = []
        var lastProgressAt = Date.distantPast
        var currentProgress = WarmProgress(
            processedCount: 0,
            pendingCount: assets.count,
            cachedCount: 0,
            thumbnailCachedCount: 0,
            metadataCachedCount: 0,
            cachedBytes: 0,
            eligibleCount: assets.count,
            failures: []
        )
        await progress?(currentProgress)
        lastProgressAt = Date()

        let detailSource = assetDetails
        let transfer = transfers.map { TransferContext(queue: $0, scope: scope, endpoint: endpoint, accessToken: accessToken) }
        await transfers?.prefetchCache(Array(assets.prefix(LibraryTransferQueue.cacheLookAheadAssets)), scope: scope, endpoint: endpoint,
                                       thumbnailIDs: thumbnailIDs, metadataIDs: metadataIDs)
        try await withThrowingTaskGroup(of: AssetCacheResult.self) { group in
            var iterator = assets.makeIterator()
            for _ in 0 ..< 2 {
                if let asset = iterator.next() {
                    group.addTask(priority: .utility) {
                        try await Self.cache(
                            asset,
                            needsThumbnail: true,
                            needsMetadata: detailSource != nil,
                            endpoint: endpoint,
                            accessToken: accessToken,
                            directory: stagingDirectory,
                            assetDetails: detailSource,
                            transfer: transfer
                        )
                    }
                }
            }
            while let result = try await group.next() {
                try Task.checkCancellation()
                if let record = result.thumbnailRecord {
                    records.append(record)
                    thumbnailIDs.insert(record.assetID)
                    cachedBytes += record.byteCount
                }
                if let detail = result.assetDetail {
                    try await store.upsert(assetDetail: detail, scope: scope)
                    try Task.checkCancellation()
                    metadataIDs.insert(detail.id)
                }
                failures.append(contentsOf: result.failures)
                processedCount += 1
                let pairedCount = detailSource == nil
                    ? records.count
                    : thumbnailIDs.intersection(metadataIDs).count
                if processedCount.isMultiple(of: 16) {
                    await transfers?.prefetchCache(Array(assets.dropFirst(processedCount).prefix(LibraryTransferQueue.cacheLookAheadAssets)), scope: scope, endpoint: endpoint,
                                                   thumbnailIDs: thumbnailIDs, metadataIDs: metadataIDs)
                }
                currentProgress = .init(
                    processedCount: processedCount,
                    pendingCount: assets.count,
                    cachedCount: pairedCount,
                    thumbnailCachedCount: records.count,
                    metadataCachedCount: detailSource == nil ? records.count : metadataIDs.count,
                    cachedBytes: cachedBytes,
                    eligibleCount: assets.count,
                    failures: failures
                )
                let now = Date()
                if processedCount == assets.count || now.timeIntervalSince(lastProgressAt) >= 1 {
                    await progress?(currentProgress)
                    lastProgressAt = now
                }
                if let asset = iterator.next() {
                    group.addTask(priority: .utility) {
                        try await Self.cache(
                            asset,
                            needsThumbnail: true,
                            needsMetadata: detailSource != nil,
                            endpoint: endpoint,
                            accessToken: accessToken,
                            directory: stagingDirectory,
                            assetDetails: detailSource,
                            transfer: transfer
                        )
                    }
                }
            }
        }

        try Task.checkCancellation()
        guard currentProgress.cachedCount == assets.count else {
            throw RebuildError.incomplete(
                cached: currentProgress.cachedCount,
                eligible: assets.count
            )
        }
        try await promoteRebuiltThumbnails(
            records,
            scope: scope,
            stagingDirectory: stagingDirectory,
            scopeDirectory: scopeDirectory
        )
        await transfers?.finishCachePass(namespace: scope.cacheNamespace)
        return currentProgress
    }

    func reconcile(scope: MediaAccountScope) async throws {
        let records = try await store.derivativeRecords(scope: scope)
        let missingKinds = Set(records.compactMap { record -> MediaDerivative? in
            let fileURL = rootURL
                .appending(path: scope.cacheNamespace, directoryHint: .isDirectory)
                .appending(path: record.relativeFileKey)
            return FileManager.default.fileExists(atPath: fileURL.path) ? nil : record.derivative
        })
        if !missingKinds.isEmpty {
            try await store.clearDerivatives(scope: scope, kinds: missingKinds)
        }
    }

    func clearThumbnails(scope: MediaAccountScope) async throws {
        let directory = rootURL
            .appending(path: scope.cacheNamespace, directoryHint: .isDirectory)
            .appending(path: MediaDerivative.thumbnail.rawValue, directoryHint: .isDirectory)
        if FileManager.default.fileExists(atPath: directory.path) {
            try FileManager.default.removeItem(at: directory)
        }
        try await store.clearDerivatives(scope: scope, kinds: [.thumbnail])
        try await store.clearAssetDetails(scope: scope)
    }

    func removeAccount(
        namespace: String,
        progress: (@Sendable (Double) async -> Void)? = nil
    ) async throws {
        let directory = rootURL.appending(path: namespace, directoryHint: .isDirectory)
        let manager = FileManager.default
        guard let progress else {
            if manager.fileExists(atPath: directory.path) {
                try manager.removeItem(at: directory)
            }
            return
        }
        guard manager.fileExists(atPath: directory.path) else {
            await progress(1)
            return
        }
        var enumerationError: Error?
        guard let enumerator = manager.enumerator(at: directory, includingPropertiesForKeys: [], errorHandler: { _, error in
            enumerationError = error
            return false
        }) else {
            throw CocoaError(.fileReadUnknown, userInfo: [NSFilePathErrorKey: directory.path])
        }
        let entries = enumerator.allObjects.compactMap { $0 as? URL }
        if let enumerationError {
            throw enumerationError
        }
        let total = entries.count + 1
        await progress(0)
        // Enumerators visit parents before descendants; remove in reverse order
        // so each completed entry represents actual removal, including directories.
        for (index, url) in entries.reversed().enumerated() {
            try manager.removeItem(at: url)
            if (index + 1).isMultiple(of: 64) {
                await progress(Double(index + 1) / Double(total))
            }
        }
        try manager.removeItem(at: directory)
        await progress(1)
    }

    func availableThumbnails(scope: MediaAccountScope) async throws -> [AvailableThumbnail] {
        let records = try await store.derivativeRecords(scope: scope)
        return availableThumbnails(records: records, scope: scope)
    }

    func availableThumbnails(
        from snapshot: LibraryIndexSnapshot,
        scope: MediaAccountScope
    ) -> [AvailableThumbnail] {
        availableThumbnails(records: snapshot.derivatives, scope: scope)
    }

    /// records/scope限定当前账户；返回模式版本有效且文件实际存在的展示缩略图，不采用旧未编辑记录。
    private func availableThumbnails(records: [LibraryIndexDerivativeRecord], scope: MediaAccountScope) -> [AvailableThumbnail] {
        let startedAt = ContinuousClock.now
        let thumbnailDirectory = rootURL
            .appending(path: scope.cacheNamespace, directoryHint: .isDirectory)
            .appending(path: MediaDerivative.thumbnail.rawValue, directoryHint: .isDirectory)
        let availableFilenames = Set(
            (try? FileManager.default.contentsOfDirectory(
                at: thumbnailDirectory,
                includingPropertiesForKeys: nil,
                options: [.skipsHiddenFiles]
            ))?.map(\.lastPathComponent) ?? []
        )
        let thumbnails: [AvailableThumbnail] = records.compactMap { record in
            guard Self.isEditedDisplayRecord(record) else { return nil }
            let filename = URL(filePath: record.relativeFileKey).lastPathComponent
            guard availableFilenames.contains(filename) else { return nil }
            return .init(
                assetID: record.assetID,
                sourceRevision: record.sourceRevision,
                fileURL: thumbnailDirectory.appending(path: filename)
            )
        }
        let components = startedAt.duration(to: .now).components
        let elapsedMilliseconds = Int(components.seconds) * 1000
            + Int(components.attoseconds / 1_000_000_000_000_000)
        Self.logger.info(
            "Available thumbnail manifest scanned records=\(records.count) files=\(availableFilenames.count) available=\(thumbnails.count) elapsedMs=\(elapsedMilliseconds)"
        )
        return thumbnails
    }

    func indexedThumbnails(
        from snapshot: LibraryIndexSnapshot,
        scope: MediaAccountScope
    ) -> [AvailableThumbnail] {
        indexedThumbnails(records: snapshot.derivatives, scope: scope)
    }

    func indexedThumbnails(records: [LibraryIndexDerivativeRecord], scope: MediaAccountScope) -> [AvailableThumbnail] {
        let startedAt = ContinuousClock.now
        let thumbnails = Self.projectIndexedThumbnails(records: records, scope: scope, rootURL: rootURL)
        let components = startedAt.duration(to: .now).components
        let elapsedMilliseconds = Int(components.seconds) * 1000
            + Int(components.attoseconds / 1_000_000_000_000_000)
        Self.logger.info(
            "Indexed thumbnail manifest projected records=\(records.count) candidates=\(thumbnails.count) elapsedMs=\(elapsedMilliseconds)"
        )
        return thumbnails
    }

    /// records/scope来自同一账户，rootURL可注入隔离目录；仅投影新展示语义的已验证路径，不扫描文件或联网。
    nonisolated static func projectIndexedThumbnails(records: [LibraryIndexDerivativeRecord], scope: MediaAccountScope,
                                                     rootURL: URL? = nil) -> [AvailableThumbnail]
    {
        let scopeDirectory = (rootURL ?? defaultRootURL).appending(
            path: scope.cacheNamespace,
            directoryHint: .isDirectory
        )
        return records.compactMap { record in
            guard Self.isEditedDisplayRecord(record) else { return nil }
            return .init(
                assetID: record.assetID,
                sourceRevision: record.sourceRevision,
                fileURL: scopeDirectory.appending(path: record.relativeFileKey)
            )
        }
    }

    private func promoteRebuiltThumbnails(
        _ records: [LibraryIndexDerivativeRecord],
        scope: MediaAccountScope,
        stagingDirectory: URL,
        scopeDirectory: URL
    ) async throws {
        let activeDirectory = scopeDirectory.appending(
            path: MediaDerivative.thumbnail.rawValue,
            directoryHint: .isDirectory
        )
        let backupDirectory = scopeDirectory.appending(
            path: ".thumbnail-backup-\(UUID().uuidString)",
            directoryHint: .isDirectory
        )
        let hadActiveDirectory = FileManager.default.fileExists(atPath: activeDirectory.path)
        if hadActiveDirectory {
            try FileManager.default.moveItem(at: activeDirectory, to: backupDirectory)
        }
        do {
            try FileManager.default.moveItem(at: stagingDirectory, to: activeDirectory)
            try await store.replace(derivatives: records, kind: .thumbnail, scope: scope)
        } catch {
            if FileManager.default.fileExists(atPath: activeDirectory.path) {
                try? FileManager.default.removeItem(at: activeDirectory)
            }
            if hadActiveDirectory,
               FileManager.default.fileExists(atPath: backupDirectory.path)
            {
                try? FileManager.default.moveItem(at: backupDirectory, to: activeDirectory)
            }
            throw error
        }
        if FileManager.default.fileExists(atPath: backupDirectory.path) {
            try? FileManager.default.removeItem(at: backupDirectory)
        }
    }

    private nonisolated enum DownloadResult: Sendable {
        case success(LibraryIndexDerivativeRecord)
        case failure(ThumbnailFailure)
    }

    private nonisolated enum MetadataResult: Sendable {
        case success(AssetDetail)
        case failure(ThumbnailFailure)
        case skipped
    }

    private nonisolated struct AssetCacheResult: Sendable {
        let thumbnailRecord: LibraryIndexDerivativeRecord?
        let assetDetail: AssetDetail?
        let failures: [ThumbnailFailure]
    }

    private nonisolated static func cache(
        _ asset: LibraryIndexAssetRecord,
        needsThumbnail: Bool,
        needsMetadata: Bool,
        endpoint: URL,
        accessToken: String,
        directory: URL,
        assetDetails: (any AssetDetailReading)?,
        transfer: TransferContext? = nil
    ) async throws -> AssetCacheResult {
        async let thumbnailResult = cacheThumbnail(
            asset,
            needed: needsThumbnail,
            endpoint: endpoint,
            accessToken: accessToken,
            directory: directory,
            transfer: transfer
        )
        async let metadataResult = cacheMetadata(
            asset,
            needed: needsMetadata,
            assetDetails: assetDetails
        )
        let (thumbnail, metadata) = try await (thumbnailResult, metadataResult)

        var thumbnailRecord: LibraryIndexDerivativeRecord?
        var assetDetail: AssetDetail?
        var failures: [ThumbnailFailure] = []
        if let thumbnail {
            switch thumbnail {
            case let .success(record):
                thumbnailRecord = record
            case let .failure(failure):
                failures.append(failure)
            }
        }
        switch metadata {
        case let .success(detail):
            assetDetail = detail
        case let .failure(failure):
            failures.append(failure)
        case .skipped:
            break
        }
        return .init(
            thumbnailRecord: thumbnailRecord,
            assetDetail: assetDetail,
            failures: failures
        )
    }

    private nonisolated static func cacheThumbnail(
        _ asset: LibraryIndexAssetRecord,
        needed: Bool,
        endpoint: URL,
        accessToken: String,
        directory: URL,
        transfer: TransferContext? = nil
    ) async throws -> DownloadResult? {
        guard needed else { return nil }
        do {
            return try await download(asset, endpoint, accessToken, directory, transfer: transfer)
        } catch is CancellationError {
            throw CancellationError()
        } catch {
            return .failure(thumbnailFailure(
                asset: asset,
                requestURL: nil,
                reason: "thumbnail-\(error.localizedDescription)"
            ))
        }
    }

    private nonisolated static func cacheMetadata(
        _ asset: LibraryIndexAssetRecord,
        needed: Bool,
        assetDetails: (any AssetDetailReading)?
    ) async throws -> MetadataResult {
        guard needed, let assetDetails else { return .skipped }
        do {
            let detail = try await assetDetails.assetDetail(id: asset.id)
            return .success(detail)
        } catch is CancellationError {
            throw CancellationError()
        } catch {
            logger.error(
                "Asset metadata unavailable asset=\(asset.id.prefix(8), privacy: .public) error=\(error.localizedDescription, privacy: .public)"
            )
            return .failure(thumbnailFailure(
                asset: asset,
                requestURL: nil,
                reason: "metadata-\(error.localizedDescription)"
            ))
        }
    }

    /// asset决定源revision，endpoint/accessToken为已验证通道，directory保存派生图；transfer缺省走原有HTTP通道。
    /// 返回新edited展示记录或可见失败；取消传播，不覆盖服务器原片。
    private nonisolated static func download(
        _ asset: LibraryIndexAssetRecord,
        _ endpoint: URL,
        _ accessToken: String,
        _ directory: URL,
        transfer: TransferContext? = nil
    ) async throws -> DownloadResult {
        try Task.checkCancellation()
        guard let url = displayThumbnailURL(assetID: asset.id, endpoint: endpoint) else {
            logger.error(
                "Thumbnail unavailable asset=\(asset.id.prefix(8), privacy: .public) reason=invalid-url"
            )
            return .failure(thumbnailFailure(asset: asset, requestURL: nil, reason: "invalid-url"))
        }
        var request = URLRequest(url: url)
        request.setValue("Bearer \(accessToken)", forHTTPHeaderField: "Authorization")
        let data: Data
        let response: URLResponse
        if let transfer {
            let result = try await transfer.queue.thumbnailData(for: request, scope: transfer.scope,
                                                                endpoint: transfer.endpoint, accessToken: transfer.accessToken,
                                                                updatedAt: asset.updatedAt)
            data = result.data
            response = result.response
        } else {
            (data, response) = try await URLSession.shared.data(for: request, delegate: LibraryMutationClient.NoRedirect())
        }
        guard let response = response as? HTTPURLResponse else {
            logger.error(
                "Thumbnail unavailable asset=\(asset.id.prefix(8), privacy: .public) reason=non-http-response"
            )
            return .failure(thumbnailFailure(asset: asset, requestURL: url, reason: "non-http-response"))
        }
        guard (200 ..< 300).contains(response.statusCode) else {
            logger.error(
                "Thumbnail unavailable asset=\(asset.id.prefix(8), privacy: .public) reason=http-status status=\(response.statusCode)"
            )
            return .failure(
                thumbnailFailure(
                    asset: asset,
                    requestURL: url,
                    reason: "http-status-\(response.statusCode)"
                )
            )
        }
        guard !data.isEmpty else {
            logger.error(
                "Thumbnail unavailable asset=\(asset.id.prefix(8), privacy: .public) reason=empty-response"
            )
            return .failure(thumbnailFailure(asset: asset, requestURL: url, reason: "empty-response"))
        }
        try Task.checkCancellation()
        // 同一源revision也可能已被旧客户端以edited=false缓存；新文件名标记请求语义，旧文件保留但不冒充新展示。
        let filename = displayThumbnailFilename(assetID: asset.id, updatedAt: asset.updatedAt)
        let fileURL = directory.appending(path: filename)
        try data.write(to: fileURL, options: .atomic)
        let digest = SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
        let now = Date()
        return .success(.init(
            assetID: asset.id,
            derivative: .thumbnail,
            pixelSize: nil,
            sourceRevision: asset.updatedAt.ISO8601Format(),
            relativeFileKey: "\(MediaDerivative.thumbnail.rawValue)/\(filename)",
            byteCount: Int64(data.count),
            digest: digest,
            isVerified: true,
            lastAccessedAt: now,
            completedAt: now
        ))
    }

    private nonisolated static func thumbnailFailure(
        asset: LibraryIndexAssetRecord,
        requestURL: URL?,
        reason: String
    ) -> ThumbnailFailure {
        .init(
            assetID: asset.id,
            kind: asset.kind,
            capturedAt: asset.capturedAt,
            uploadedAt: asset.uploadedAt,
            updatedAt: asset.updatedAt,
            width: asset.width,
            height: asset.height,
            bucketKey: asset.bucketKey,
            requestURL: requestURL,
            reason: reason
        )
    }

    private nonisolated static func stableRevision(_ date: Date) -> String {
        String(Int64(date.timeIntervalSince1970 * 1000))
    }

    /// assetID为索引资产标识，endpoint为已验证API根；缓存下载及预取共享同一官方edited展示URL。
    /// 这里只构造URL，鉴权、持久队列路由和取消仍由既有调用链负责。
    nonisolated static func displayThumbnailURL(assetID: String, endpoint: URL) -> URL? {
        var components = URLComponents(url: endpoint.appending(path: "assets/\(assetID)/thumbnail"), resolvingAgainstBaseURL: false)
        components?.queryItems = [.init(name: "size", value: "thumbnail"), .init(name: "edited", value: "true")]
        return components?.url
    }

    /// assetID/updatedAt固定新展示文件名；毫秒版本防止同一秒内任务完成后仍把中间派生图算作最新。
    /// sourceRevision本身仍保留既有ISO契约，文件名额外提供精确匹配，旧文件不会被删除。
    nonisolated static func displayThumbnailFilename(assetID: String, updatedAt: Date) -> String {
        "edited-v1-\(assetID)-\(stableRevision(updatedAt)).bin"
    }

    /// updatedAt为当前服务端版本；传输日志另保留精确标识，不能仅凭省略小数的ISO重放旧响应。
    nonisolated static func displayThumbnailVersion(updatedAt: Date) -> String {
        "edited-v1|\(updatedAt.timeIntervalSinceReferenceDate)"
    }

    /// record必须是新语义下的已验证缩略图；旧文件/SQL记录不删除，只在后续正常warm/rebuild时替换。
    /// 文件名版本不改变sourceRevision，时间线仍用真实服务器updatedAt对齐资源。
    private nonisolated static func isEditedDisplayRecord(_ record: LibraryIndexDerivativeRecord) -> Bool {
        record.derivative == .thumbnail && record.isVerified
            && URL(filePath: record.relativeFileKey).lastPathComponent.hasPrefix("edited-v1-")
    }
}
