import Foundation
import Observation
import OSLog
import UIKit

@MainActor
@Observable
final class LibraryIndexController {
    private let liveTimelineSource: any TimelineReading
    @ObservationIgnored private var serverDiscoveryInFlight = false
    @ObservationIgnored private var lastDiscoverySignature: [String: Int] = [:]
    @ObservationIgnored private var lastDiscoveryScope: MediaAccountScope?
    @ObservationIgnored private var lastDiscoveryRefreshAt = Date.distantPast
    private nonisolated static let logger = Logger(
        subsystem: Bundle.main.bundleIdentifier ?? "Unimich",
        category: "LibraryIndex"
    )

    enum Status: Equatable {
        case idle
        case indexing
        case paused
        case upToDate
        case failed(String)
    }

    enum ThumbnailWarmingStatus: Equatable {
        case off
        case waiting
        case warming
        case paused
        case upToDate
        case failed(String)
    }

    private enum IndexOperation: String {
        case sync = "Sync"
        case rebuild = "Rebuild"
    }

    private struct DeferredBootstrapPublication {
        let bootstrap: LibraryTimelineBootstrap
        let scope: MediaAccountScope
    }

    private(set) var status: Status = .idle
    /// 仅完整accepted代际的持久伙伴作用域证明；与管理页fresh服务器偏好分别比较，不以sync请求当成功。
    private(set) var acceptedPartnerTimelinePolicy: PartnerTimelinePolicy?
    private(set) var indexedAssetCount = 0
    private(set) var indexedPhotoCount = 0
    private(set) var indexedVideoCount = 0
    private(set) var expectedAssetCount = 0
    private(set) var startedAt: Date?
    private(set) var completedElapsed: TimeInterval?
    private(set) var lastUpdatedAt: Date?
    private(set) var indexFailedAt: Date?
    private(set) var storageReport = LibraryIndexStorageReport(
        metadataBytes: 0,
        derivativeBytes: 0,
        derivativeCount: 0,
        downloadBytes: 0,
        downloadCount: 0,
        originalBytes: 0,
        playbackBytes: 0
    )
    private(set) var storedAccounts: [StoredLibraryAccount] = []
    private(set) var isDeletingStoredAccount = false
    private(set) var storedAccountDeletionProgress = 0.0
    private(set) var thumbnailWarmingEnabled = false
    private(set) var thumbnailWarmingPaused = false
    private(set) var placeCachingEnabled = false
    private(set) var placeCachingPaused = false
    private(set) var thumbnailWarmingStatus: ThumbnailWarmingStatus = .off
    private(set) var thumbnailWarmingCachedCount = 0
    private(set) var thumbnailWarmingThumbnailCount = 0
    private(set) var thumbnailWarmingMetadataCount = 0
    private(set) var thumbnailWarmingCachedBytes: Int64 = 0
    private(set) var thumbnailWarmingEligibleCount = 0
    private(set) var thumbnailWarmingProcessedCount = 0
    private(set) var thumbnailWarmingPendingCount = 0
    private(set) var thumbnailWarmingStartedAt: Date?
    private(set) var thumbnailWarmingCompletedElapsed: TimeInterval?
    private(set) var thumbnailWarmingLastUpdatedAt: Date?
    private(set) var thumbnailWarmingFailedAt: Date?
    private(set) var thumbnailWarmingWaitingReason: LibraryCacheWaitReason?
    private(set) var thumbnailWarmingThermalState: ProcessInfo.ThermalState?
    private(set) var thumbnailWarmingFailures: [LibraryThumbnailCache.ThumbnailFailure] = []
    @ObservationIgnored
    var acceptedWindowDidChange: ((LibraryIndexMediaScope, TimelineBootstrapSnapshot) -> Void)?
    @ObservationIgnored
    var acceptedBootstrapDidChange: ((LibraryTimelineBootstrap) -> Void)?
    @ObservationIgnored
    var acceptedGroupedCatalogsDidChange: ((LibraryTimelineBootstrap) -> Void)?

    private let store: SQLiteLibraryIndexStore
    let albumIndex: AlbumIndexController
    let collections: LibraryCollectionIndexController
    private let synchronizer: LibraryIndexSynchronizer
    private let thumbnailCache: LibraryThumbnailCache
    private let transfers: LibraryTransferQueue?
    private let locations: AssetLocationStore?
    private var placeTask: Task<Void, Never>?
    private(set) var placesAreRunning = false
    var placeProgress: PlaceCacheProgress {
        locations?.progress ?? .init()
    }

    var automaticPlacesAllowed: Bool {
        locations?.automaticCachingAllowed == true
    }

    var placeStorageError: String? {
        locations?.lastStorageError
    }

    var placeCacheRun: PlaceCacheRun {
        locations?.cacheRun ?? .init()
    }

    var placeCacheWaitingReason: LibraryCacheWaitReason? {
        resourceConditions().waitReason
    }

    var placeCacheMetadataReady: Bool {
        indexedAssetCount > 0 && thumbnailWarmingMetadataCount >= indexedAssetCount
            && (status == .upToDate || status == .paused)
    }

    var placeFailureDiagnostics: String? {
        guard placeProgress.failed > 0 || placeStorageError != nil else { return nil }
        return """
        Remmich place cache failure
        Instance: \(locations?.preferences.endpoint ?? "unavailable")
        Completed: \(placeProgress.resolved)/\(placeProgress.eligible) assets
        Pending: \(placeProgress.pending); failed: \(placeProgress.failed)
        \(placeStorageError ?? "")
        \(placeProgress.diagnostics.joined(separator: "\n"))
        """
    }

    private weak var media: MediaLibraryController?
    private var scope: MediaAccountScope?
    private var sessionRevision: UInt64 = 0
    private var endpoint: URL?
    private var accessToken: String?
    private var task: Task<Void, Never>?
    private var pendingMetadataDates: [String: AssetMetadataDateProjection] = [:]
    @ObservationIgnored private weak var metadataDateManager: LibraryManagementController?
    private var pendingPartnerTimelineRefresh = false
    private var pendingAssetIDs = Set<String>()
    private var pendingAssetMonths = Set<String>()
    private var pendingAssetRefresh = false
    private let verifiesPartnerTimelinePolicy: Bool
    private var bootstrapCatalogTask: Task<Void, Never>?
    private var localMaintenanceTask: Task<Void, Never>?
    private var warmingTask: Task<Void, Never>?
    private var lastPublishedAt = Date.distantPast
    private var runID: UInt64 = 0
    private var warmingRunID: UInt64 = 0
    #if DEBUG
        private var lastWarmingLoggedMilestone = -1
        private var lastWarmingLoggedAt = Date.distantPast
    #endif
    private var warmingProcessedOffset = 0
    private var lastLiveStorageReportAt = Date.distantPast
    private var cacheStorageMeasuredAt = Date.distantPast
    private var indexStorageMeasuredAt = Date.distantPast
    private var indexStorageRefreshID: UUID?
    private var indexStorageRefreshPending = false
    private var preparedCacheGeneration: Int64?
    private var lastPublishedBootstrapGeneration: Int64?
    @ObservationIgnored private var timelineWindows: [LibraryIndexMediaScope: TimelineIndexOpeningWindow] = [:]
    @ObservationIgnored private var exhaustedWindows: Set<LibraryIndexMediaScope> = []
    @ObservationIgnored private var timelinePublicationDeferred = false
    @ObservationIgnored private var deferredBootstrapPublication: DeferredBootstrapPublication?
    private var indexOperation = IndexOperation.sync
    private var indexPaused = false
    private var historyWaitingForResources = false
    private var indexContinuationPending = false
    private let preferences: UserDefaults
    private var lastSuccessfulSyncAt: Date?
    private var backgroundRefreshOnly = false
    private var completedIndexRunID: UInt64?
    private let resourceConditions: () -> LibraryCacheResourceConditions
    private struct ThumbnailRequest {
        let manual: Bool
        let rebuild: Bool
    }

    private var pendingThumbnailRequest: ThumbnailRequest?
    private var activeThumbnailRequest: ThumbnailRequest?

    init(
        source: any TimelineReading,
        collectionSource: ImmichTimelineRepository? = nil,
        store: SQLiteLibraryIndexStore = .init(),
        media: MediaLibraryController? = nil,
        assetDetails: (any AssetDetailReading)? = nil,
        locations: AssetLocationStore? = nil,
        transfers: LibraryTransferQueue? = nil,
        cacheRootURL: URL? = nil,
        resourceConditions: @escaping () -> LibraryCacheResourceConditions = { .current },
        preferences: UserDefaults = .standard,
        failureReporter: LibraryIndexFailureReporter? = nil
    ) {
        liveTimelineSource = source
        self.store = store
        self.transfers = transfers
        self.locations = locations
        self.media = media
        self.resourceConditions = resourceConditions
        self.preferences = preferences
        verifiesPartnerTimelinePolicy = source is any PartnerTimelinePolicyReading
        albumIndex = AlbumIndexController(source: source as? any AlbumReading & TimelineReading,
                                          store: store, transfers: transfers, preferences: preferences)
        collections = LibraryCollectionIndexController(source: collectionSource, store: store, defaults: preferences) { [weak media] in
            guard let media, media.galleryIsActive else { return false }
            return Self.shouldYieldToBrowsing(thermal: resourceConditions().thermalState, visibleDemand: media.thumbnailEngine.visibleDemand,
                                              idleSeconds: CACurrentMediaTime() - media.lastTimelineMovement)
        }
        synchronizer = LibraryIndexSynchronizer(source: source, store: store, failureReporter: failureReporter)
        thumbnailCache = LibraryThumbnailCache(store: store, rootURL: cacheRootURL, assetDetails: assetDetails, transfers: transfers)
        thumbnailWarmingStatus = if thumbnailWarmingEnabled {
            thumbnailWarmingPaused ? .paused : .waiting
        } else {
            .off
        }
        albumIndex.sharedMonthsChanged = { [weak self] account, months in
            guard let self, scope == account else { return }
            assetsChanged(ids: [], months: months)
        }
        collections.resourceConditions = resourceConditions
        albumIndex.resourceConditions = resourceConditions
        collections.localSearch = media?.localSearch
        media?.localSearch.albumEdits = media?.management.albumEdits
        albumIndex.localSearch = media?.localSearch
        // 封面属于目录同步，复用已验证的展示图，不触发逐张详情下载。
        // 目录封面不能与全库缓存同时消费同一条后台传输回执。
        let coverCache = LibraryThumbnailCache(store: store, rootURL: cacheRootURL)
        albumIndex.syncCovers = { [weak self] account, ids in
            guard let self, self.scope == account, let endpoint = self.endpoint, let token = self.accessToken,
                  !self.thumbnailWarmingPaused, self.resourceConditions().waitReason == nil else { return }
            let revision = self.sessionRevision
            guard let window = try? await store.albumCoverWindow(scope: account, assetIDs: ids) else { return }
            _ = try? await coverCache.warm(assets: window.assets, scope: account, endpoint: endpoint, accessToken: token,
                                          automaticPacing: { [weak self] _ in
                try Task.checkCancellation()
                guard let self, self.scope == account, self.sessionRevision == revision, !self.thumbnailWarmingPaused,
                      self.resourceConditions().waitReason == nil, self.endpoint == endpoint, self.accessToken == token else { throw CancellationError() }
                while let media = self.media, media.galleryIsActive,
                      Self.shouldYieldToBrowsing(thermal: self.resourceConditions().thermalState,
                                                 visibleDemand: media.thumbnailEngine.visibleDemand,
                                                 idleSeconds: CACurrentMediaTime() - media.lastTimelineMovement) {
                    try await Task.sleep(for: .milliseconds(300))
                    guard self.scope == account, self.sessionRevision == revision, !self.thumbnailWarmingPaused,
                          self.resourceConditions().waitReason == nil, self.endpoint == endpoint, self.accessToken == token else { throw CancellationError() }
                }
            }, page: window, publish: { [weak self] files in
                guard let self, self.scope == account, self.sessionRevision == revision, !Task.isCancelled else { return }
                self.media?.registerWarmedThumbnails(files, replacing: false)
            })
        }
        locations?.preferencesDidChange = { [weak self] in self?.refreshPlaces() }
    }

    var fractionCompleted: Double {
        guard expectedAssetCount > 0 else { return 0 }
        return min(1, max(0, Double(indexedAssetCount) / Double(expectedAssetCount)))
    }

    var hasDeferredTimelinePublication: Bool {
        deferredBootstrapPublication != nil
    }

    var hasActiveSyncWork: Bool {
        task != nil || warmingTask != nil || albumIndex.isRunning || collections.isRunning
    }

    var hasAutomaticSyncWork: Bool {
        !indexPaused || albumIndex.automaticWorkEnabled || (thumbnailWarmingEnabled && !thumbnailWarmingPaused)
            || collections.automaticWorkEnabled
            || (!placeCachingPaused && (placeCachingEnabled || scope.map { hasManualPlaceCacheIntent(namespace: $0.cacheNamespace) } == true))
    }

    var hasAutomaticIndexWork: Bool {
        !indexPaused || albumIndex.automaticWorkEnabled
    }

    func setBackgroundRefreshOnly(_ enabled: Bool) {
        backgroundRefreshOnly = enabled
        if enabled {
            collections.suspend()
            stopPlaceWork(preservingTransfers: true)
        }
        if enabled, warmingTask != nil {
            pendingThumbnailRequest = activeThumbnailRequest
            cancelThumbnailWarming(reason: "refresh-only")
        }
    }

    /// Restore only the state needed by a headless background launch.
    func restoreBackgroundState(session: AccountSession, includeCacheState: Bool = true) async throws {
        preparedCacheGeneration = nil
        let nextScope = MediaAccountScope(session: session)
        adoptScope(nextScope)
        let revision = sessionRevision
        try await store.prepare(scope: nextScope)
        await albumIndex.restore()
        let savedState = try await store.syncState(scope: nextScope)
        let snapshot = try await store.snapshot(scope: nextScope)
        try Task.checkCancellation()
        guard scope == nextScope, sessionRevision == revision, !hasActiveSyncWork else { return }
        lastSuccessfulSyncAt = preferences.object(forKey: successKey(nextScope)) as? Date
        indexPaused = savedState.isPaused
        status = indexPaused ? .paused : .idle
        guard let snapshot else { return }
        indexedAssetCount = snapshot.syncState.indexedAssetCount
        expectedAssetCount = snapshot.syncState.expectedAssetCount ?? snapshot.assets.count
        lastUpdatedAt = snapshot.syncState.lastIndexSyncAt
        thumbnailWarmingLastUpdatedAt = snapshot.syncState.lastCacheSyncAt
        indexPaused = snapshot.syncState.isPaused
        if let intent = preferences.string(forKey: "library-transfer-cache-intent-\(nextScope.cacheNamespace)") {
            pendingThumbnailRequest = ThumbnailRequest(manual: true, rebuild: intent == "rebuild")
        }
        status = indexPaused ? .paused : .upToDate
        guard includeCacheState else { return }
        let progress = try await thumbnailCache.cachedProgress(assets: snapshot.assets, scope: nextScope)
        try Task.checkCancellation()
        guard scope == nextScope, sessionRevision == revision else { return }
        applyThumbnailWarmingProgress(progress)
        restoreCacheStatus(progress)
    }

    /// Join the existing run, including its separately owned thumbnail task.
    func finishBackgroundSync(kind: LibraryBackgroundSyncKind = .processing) async -> Bool {
        await finishSyncWork(kind: kind, discoverIndex: true, resumeIndex: false)
    }

    func configureTransferContinuation(session: AccountSession, endpoint: URL) -> Bool {
        guard scope == MediaAccountScope(session: session) else { return false }
        self.endpoint = endpoint
        accessToken = session.accessToken
        return true
    }

    func finishTransferReconciliation(resumeIndex: Bool) async -> Bool {
        await finishSyncWork(kind: .processing, discoverIndex: false, resumeIndex: resumeIndex || indexContinuationPending)
    }

    private func finishSyncWork(kind: LibraryBackgroundSyncKind, discoverIndex: Bool, resumeIndex: Bool) async -> Bool {
        let expectedScope = scope
        if kind == .processing {
            // Import delivered place responses alongside index/image work, even
            // when the short background delivery window ends before they finish.
            refreshPlaces()
        }
        if !indexPaused, task == nil, (discoverIndex && status != .upToDate) || resumeIndex {
            run(fullReconciliation: false)
        }
        await task?.value
        guard !Task.isCancelled, scope == expectedScope else { return false }
        albumIndex.start()
        let albumsComplete = await albumIndex.finish()
        // 等待相簿触发的补读，以及在并发索引结束后合并启动的下一轮。
        while let task, !Task.isCancelled, scope == expectedScope { await task.value }
        if kind == .refresh {
            return !Task.isCancelled && scope == expectedScope
                && (indexPaused || status == .upToDate || completedIndexRunID == runID) && albumsComplete
        }
        guard !Task.isCancelled, scope == expectedScope, indexPaused || status == .upToDate else { return false }
        if discoverIndex {
            collections.start()
        }
        if thumbnailWarmingEnabled || pendingThumbnailRequest?.manual == true, !thumbnailWarmingPaused, warmingTask == nil,
           thumbnailWarmingCachedCount < indexedAssetCount
        {
            let request = pendingThumbnailRequest
            warmThumbnails(manual: request?.manual ?? false, rebuild: request?.rebuild ?? false)
        }
        await warmingTask?.value
        refreshPlaces()
        await placeTask?.value
        let collectionsComplete = discoverIndex ? await collections.finish() : true
        guard !Task.isCancelled, scope == expectedScope else { return false }
        let ordinaryComplete = (!thumbnailWarmingEnabled && pendingThumbnailRequest == nil) || thumbnailWarmingPaused || thumbnailWarmingStatus == .upToDate
            || thumbnailWarmingCachedCount == indexedAssetCount
        let manualPlaceIntent = scope.map { hasManualPlaceCacheIntent(namespace: $0.cacheNamespace) } ?? false
        let placesComplete = !automaticPlacesAllowed || !(placeCachingEnabled || manualPlaceIntent) || placeCachingPaused
            || (placeProgress.pending == 0 && placeProgress.failed == 0 && placeStorageError == nil)
        return ordinaryComplete && placesComplete && albumsComplete && collectionsComplete
    }

    func setTimelinePublicationDeferred(_ deferred: Bool) {
        guard timelinePublicationDeferred != deferred else { return }
        timelinePublicationDeferred = deferred
        guard !deferred, let publication = deferredBootstrapPublication else { return }
        deferredBootstrapPublication = nil
        guard publication.scope == scope else {
            Self.logger.info("Discarded deferred timeline publication reason=session-changed")
            return
        }
        publishAcceptedBootstrap(publication.bootstrap, scope: publication.scope)
    }

    var elapsed: TimeInterval? {
        elapsed(at: Date())
    }

    var estimatedRemaining: TimeInterval? {
        estimatedRemaining(at: Date())
    }

    var thumbnailWarmingFractionCompleted: Double {
        guard thumbnailWarmingEligibleCount > 0 else { return 0 }
        return min(
            1,
            max(0, Double(thumbnailWarmingCachedCount) / Double(thumbnailWarmingEligibleCount))
        )
    }

    var indexFailureDiagnostics: String? {
        guard case let .failed(message) = status else { return nil }
        let failedAt = indexFailedAt?.ISO8601Format() ?? "unknown"
        let elapsed = completedElapsed.map { String(format: "%.3f seconds", $0) } ?? "unknown"
        let endpoint = endpoint?.absoluteString ?? "unavailable"
        return """
        Remmich library index failure
        Operation: \(indexOperation.rawValue)
        Failed at: \(failedAt)
        Elapsed: \(elapsed)
        Endpoint: \(endpoint)
        Progress: \(indexedAssetCount)/\(expectedAssetCount) assets
        Photos: \(indexedPhotoCount)
        Videos: \(indexedVideoCount)
        Failure: \(message)
        """
    }

    var thumbnailFailureDiagnostics: String? {
        let message: String
        if case let .failed(failure) = thumbnailWarmingStatus {
            message = failure
        } else if placeProgress.failed > 0 {
            message = "\(placeProgress.failed) place lookups failed"
        } else if let placeStorageError {
            message = placeStorageError
        } else {
            return nil
        }
        let failedAt = thumbnailWarmingFailedAt?.ISO8601Format() ?? "unknown"
        let endpoint = endpoint?.absoluteString ?? "unavailable"
        let heading = """
        Remmich offline asset cache failure
        Failed at: \(failedAt)
        Endpoint: \(endpoint)
        Progress: \(thumbnailWarmingCachedCount)/\(thumbnailWarmingEligibleCount) thumbnail and metadata pairs
        Thumbnails: \(thumbnailWarmingThumbnailCount)
        Metadata: \(thumbnailWarmingMetadataCount)
        Places: \(placeProgress.resolved)/\(placeProgress.eligible); pending=\(placeProgress.pending); failed=\(placeProgress.failed)
        Failure: \(message)
        """
        return ([heading] + thumbnailWarmingFailures.enumerated().map { index, failure in
            """

            Failure \(index + 1)
            \(failure.diagnosticText)
            """
        } + placeProgress.diagnostics).joined(separator: "\n")
    }

    func elapsed(at date: Date) -> TimeInterval? {
        if status == .indexing, let startedAt {
            return date.timeIntervalSince(startedAt)
        }
        return completedElapsed
    }

    func estimatedRemaining(at date: Date) -> TimeInterval? {
        guard let elapsed = elapsed(at: date),
              indexedAssetCount > 0,
              expectedAssetCount > indexedAssetCount
        else {
            return nil
        }
        return elapsed * Double(expectedAssetCount - indexedAssetCount) / Double(indexedAssetCount)
    }

    func thumbnailWarmingElapsed(at date: Date) -> TimeInterval? {
        if thumbnailWarmingStatus == .warming, let thumbnailWarmingStartedAt {
            return date.timeIntervalSince(thumbnailWarmingStartedAt)
        }
        return thumbnailWarmingCompletedElapsed
    }

    func thumbnailWarmingEstimatedRemaining(at date: Date) -> TimeInterval? {
        guard let elapsed = thumbnailWarmingElapsed(at: date),
              thumbnailWarmingProcessedCount > 0,
              thumbnailWarmingPendingCount > thumbnailWarmingProcessedCount
        else {
            return nil
        }
        return elapsed
            * Double(thumbnailWarmingPendingCount - thumbnailWarmingProcessedCount)
            / Double(thumbnailWarmingProcessedCount)
    }

    func prepareOpeningTimeline(session: AccountSession, limit: Int,
                                mediaScope: LibraryIndexMediaScope = .photos) async -> TimelineBootstrapSnapshot?
    {
        let nextScope = MediaAccountScope(session: session)
        adoptScope(nextScope)
        let revision = sessionRevision
        let window: TimelineIndexOpeningWindow
        do {
            guard let cached = try await store.openingTimelineWindow(scope: nextScope, limit: limit, mediaScope: mediaScope) else {
                return nil
            }
            window = cached
        } catch {
            return nil
        }
        let revisions = Dictionary(uniqueKeysWithValues: window.assets.map { ($0.id, $0.updatedAt.ISO8601Format()) })
        let records = window.thumbnails.filter { revisions[$0.assetID] == $0.sourceRevision }
        // Photos/standard image-pipeline caches are independent of the managed-download
        // manifest. Publish the accepted bounded window without requiring that manifest;
        // the normal thumbnail source policy still controls each actual image request.
        #if DEBUG
            if media != nil {
                StartupReadinessTrace.record("openingWindowRead")
            }
        #endif
        let thumbnails = await thumbnailCache.indexedThumbnails(records: records, scope: nextScope)
        guard !Task.isCancelled, scope == nextScope, sessionRevision == revision,
              lastPublishedBootstrapGeneration == nil,
              !timelineWindows.values.contains(where: { $0.generation > window.generation })
        else {
            return nil
        }
        timelineWindows[mediaScope] = window
        exhaustedWindows.remove(mediaScope)
        if mediaScope == .photos {
            lastSuccessfulSyncAt = preferences.object(forKey: successKey(nextScope)) as? Date
            if let intent = preferences.string(forKey: "library-transfer-cache-intent-\(nextScope.cacheNamespace)") {
                pendingThumbnailRequest = ThumbnailRequest(manual: true, rebuild: intent == "rebuild")
            }
        }
        let snapshot = LibraryTimelineBootstrapBuilder.buildOpeningTimeline(from: window)
        #if DEBUG
            if media != nil {
                StartupReadinessTrace.record("openingWindowPublished")
            }
        #endif
        if !thumbnails.isEmpty {
            media?.registerWarmedThumbnails(thumbnails, replacing: mediaScope == .photos)
        }
        return snapshot
    }

    func restoreOpeningState(session: AccountSession) async {
        let expected = MediaAccountScope(session: session)
        let revision = sessionRevision
        guard scope == expected else { return }
        await albumIndex.restore()
        guard scope == expected, sessionRevision == revision, !Task.isCancelled,
              let state = try? await store.openingStatus(scope: expected),
              scope == expected, sessionRevision == revision, !Task.isCancelled, !hasActiveSyncWork else { return }
        indexPaused = state.paused
        if indexPaused {
            status = .paused
        }
        lastUpdatedAt = state.lastIndex
        thumbnailWarmingLastUpdatedAt = state.lastCache
    }

    func extendOpeningTimeline(session: AccountSession, mediaScope: LibraryIndexMediaScope) async -> TimelineBootstrapSnapshot? {
        let expected = MediaAccountScope(session: session)
        let revision = sessionRevision
        guard scope == expected, !exhaustedWindows.contains(mediaScope),
              let current = timelineWindows[mediaScope], let cursor = current.assets.last?.id else { return nil }
        do {
            let next = try await store.openingTimelineWindow(scope: expected, limit: 240, mediaScope: mediaScope,
                                                             afterID: cursor, expectedGeneration: current.generation)
            guard sessionRevision == revision, scope == expected, !Task.isCancelled,
                  timelineWindows[mediaScope]?.generation == current.generation,
                  timelineWindows[mediaScope]?.assets.last?.id == cursor else { return nil }
            guard let next else {
                exhaustedWindows.insert(mediaScope)
                return nil
            }
            let revisions = Dictionary(uniqueKeysWithValues: next.assets.map { ($0.id, $0.updatedAt.ISO8601Format()) })
            let records = next.thumbnails.filter { revisions[$0.assetID] == $0.sourceRevision }
            let thumbnails = await thumbnailCache.indexedThumbnails(records: records, scope: expected)
            let combined = TimelineIndexOpeningWindow(generation: current.generation, assets: current.assets + next.assets, thumbnails: [])
            let snapshot = await Task.detached(priority: .userInitiated) {
                LibraryTimelineBootstrapBuilder.buildOpeningTimeline(from: combined)
            }.value
            guard sessionRevision == revision, scope == expected, !Task.isCancelled,
                  timelineWindows[mediaScope]?.generation == current.generation,
                  timelineWindows[mediaScope]?.assets.last?.id == cursor else { return nil }
            timelineWindows[mediaScope] = combined
            if next.assets.count < 240 {
                exhaustedWindows.insert(mediaScope)
            }
            media?.registerWarmedThumbnails(thumbnails, replacing: false)
            return snapshot
        } catch {
            if !(error is CancellationError) {
                Self.logger.error("Timeline page read failed")
            }
            return nil
        }
    }

    func bootstrap(session: AccountSession, completesOpeningWindow: Bool = false) async -> LibraryTimelineBootstrap? {
        let nextScope = MediaAccountScope(session: session)
        adoptScope(nextScope)
        let revision = sessionRevision
        if let intent = preferences.string(forKey: "library-transfer-cache-intent-\(nextScope.cacheNamespace)") {
            pendingThumbnailRequest = ThumbnailRequest(manual: true, rebuild: intent == "rebuild")
        }
        let bootstrapStartedAt = ContinuousClock.now
        Self.logger.info("Library bootstrap started")
        do {
            try await store.prepare(scope: nextScope)
            await albumIndex.restore()
            Self.logger.info(
                "Library bootstrap store prepared elapsedMs=\(Self.elapsedMilliseconds(since: bootstrapStartedAt))"
            )
            let savedState = try await store.syncState(scope: nextScope)
            guard !Task.isCancelled, scope == nextScope, sessionRevision == revision else { return nil }
            if !hasActiveSyncWork {
                indexPaused = savedState.isPaused
                thumbnailWarmingLastUpdatedAt = savedState.lastCacheSyncAt
                if indexPaused {
                    status = .paused
                }
            }
            guard let snapshot = try await store.snapshot(scope: nextScope) else {
                let report = try await store.storageReport(scope: nextScope)
                guard !Task.isCancelled, scope == nextScope, sessionRevision == revision else { return nil }
                storageReport = report
                Self.logger.info("Library bootstrap unavailable reason=no-accepted-generation")
                return nil
            }
            let snapshotLoadedAt = ContinuousClock.now
            Self.logger.info(
                "Library bootstrap snapshot loaded generation=\(snapshot.generation) assets=\(snapshot.assets.count) derivatives=\(snapshot.derivatives.count) elapsedMs=\(Self.elapsedMilliseconds(since: bootstrapStartedAt))"
            )
            async let storageReportTask = store.storageReport(snapshot: snapshot, scope: nextScope)
            async let thumbnailsTask = thumbnailCache.indexedThumbnails(
                from: snapshot,
                scope: nextScope
            )
            async let bootstrapTask = Task.detached(priority: completesOpeningWindow ? .utility : .userInitiated) {
                // 大目录的统计和投影一起准备，不能在恢复后的滚动期间占用主线程扫描。
                var photos = 0, videos = 0
                for asset in snapshot.assets {
                    if asset.kind == .image {
                        photos += 1
                    } else if asset.kind == .video {
                        videos += 1
                    }
                }
                return (timeline: LibraryTimelineBootstrapBuilder.buildInitial(from: snapshot), photos: photos, videos: videos)
            }.value
            let (restoredStorageReport, thumbnails, preparedBootstrap) = try await (
                storageReportTask,
                thumbnailsTask,
                bootstrapTask
            )
            let bootstrap = preparedBootstrap.timeline
            guard !Task.isCancelled, scope == nextScope, sessionRevision == revision else {
                Self.logger.info("Library bootstrap discarded reason=scope-changed")
                return nil
            }
            let cachedProgress = try await thumbnailCache.cachedProgress(
                assets: snapshot.assets,
                scope: nextScope
            )
            guard !Task.isCancelled, scope == nextScope, sessionRevision == revision else { return nil }
            if timelineWindows.values.contains(where: { $0.generation > snapshot.generation }) {
                return nil
            }
            if let published = lastPublishedBootstrapGeneration, snapshot.generation < published {
                return nil
            }
            storageReport = restoredStorageReport
            lastSuccessfulSyncAt = preferences.object(forKey: successKey(nextScope)) as? Date
            if !hasActiveSyncWork {
                indexedAssetCount = snapshot.syncState.indexedAssetCount
                indexedPhotoCount = preparedBootstrap.photos
                indexedVideoCount = preparedBootstrap.videos
                expectedAssetCount = snapshot.syncState.expectedAssetCount ?? snapshot.assets.count
                lastUpdatedAt = snapshot.syncState.lastIndexSyncAt
                thumbnailWarmingLastUpdatedAt = snapshot.syncState.lastCacheSyncAt
                indexPaused = snapshot.syncState.isPaused
                status = indexPaused ? .paused : .upToDate
                applyThumbnailWarmingProgress(cachedProgress)
                restoreCacheStatus(cachedProgress)
                saveDisplaySummary()
            }
            Self.logger.info(
                "Library bootstrap derivatives and projection ready thumbnails=\(thumbnails.count) cachedBytes=\(cachedProgress.cachedBytes) metadataBytes=\(restoredStorageReport.metadataBytes) stageMs=\(Self.elapsedMilliseconds(since: snapshotLoadedAt)) totalMs=\(Self.elapsedMilliseconds(since: bootstrapStartedAt))"
            )
            media?.registerWarmedThumbnails(thumbnails)
            if completesOpeningWindow {
                stageAcceptedBootstrap(bootstrap, scope: nextScope)
            } else {
                lastPublishedBootstrapGeneration = snapshot.generation
            }
            scheduleLocalStorageMaintenance(scope: nextScope)
            Self.logger.info(
                "Library bootstrap loaded generation=\(snapshot.generation) assets=\(snapshot.assets.count) thumbnails=\(thumbnails.count) complete=\(bootstrap.photos.isComplete) elapsedMs=\(Self.elapsedMilliseconds(since: bootstrapStartedAt))"
            )
            return bootstrap
        } catch {
            Self.logger.error(
                "Library bootstrap failed error=\(Self.message(for: error), privacy: .public)"
            )
            return nil
        }
    }

    func completeBootstrapGroupedCatalogs(_ initial: LibraryTimelineBootstrap) {
        guard let scope else { return }
        completeGroupedCatalogs(from: initial, scope: scope)
    }

    private nonisolated static func elapsedMilliseconds(
        since start: ContinuousClock.Instant
    ) -> Int {
        let components = start.duration(to: .now).components
        return Int(components.seconds) * 1000
            + Int(components.attoseconds / 1_000_000_000_000_000)
    }

    private func startAutomaticDirectories() {
        albumIndex.start()
        if !backgroundRefreshOnly { collections.start() }
    }

    func start(session: AccountSession, endpoint: URL, automatic: Bool = false) {
        let nextScope = MediaAccountScope(session: session)
        adoptScope(nextScope)
        if let manager = media?.management, manager.savedAccountScope == nextScope { manager.albumEdits.resume(manager) }
        let timelineWorkActive = task != nil || warmingTask != nil
        if scope == nextScope, self.endpoint == endpoint, accessToken == session.accessToken, timelineWorkActive {
            startAutomaticDirectories()
            return
        }
        if scope == nextScope, !timelineWorkActive, automatic, status == .upToDate,
           !LibrarySyncPolicy.needsAutomaticSync(lastSuccess: lastSuccessfulSyncAt)
        {
            self.endpoint = endpoint
            accessToken = session.accessToken
            startAutomaticDirectories()
            if !backgroundRefreshOnly, thumbnailWarmingEnabled || pendingThumbnailRequest?.manual == true, !thumbnailWarmingPaused,
               thumbnailWarmingCachedCount < indexedAssetCount
            {
                let request = pendingThumbnailRequest
                warmThumbnails(manual: request?.manual ?? false, rebuild: request?.rebuild ?? false)
            }
            return
        }
        suspend(cancelBootstrapCatalogs: scope != nextScope)
        self.endpoint = endpoint
        accessToken = session.accessToken
        if timelineWindows[.photos] == nil {
            refreshStoredAccounts()
        }
        run(fullReconciliation: false)
        startAutomaticDirectories()
    }

    func pause() {
        guard let scope, status == .indexing || historyWaitingForResources else { return }
        historyWaitingForResources = false
        indexPaused = true
        media?.cancelProfileSync()
        runID &+= 1
        completedElapsed = startedAt.map { Date().timeIntervalSince($0) }
        task?.cancel()
        task = nil
        status = .paused
        Task { await transfers?.setEnabled(false, lane: "index", namespace: scope.cacheNamespace) }
        Task { try? await store.setPaused(true, scope: scope) }
    }

    func resume() {
        requestIndexSync(fullReconciliation: false)
    }

    func retry() {
        requestIndexSync(fullReconciliation: false)
    }

    /// 合并正在同步时到达的资产通知，不恢复用户暂停的索引。
    func assetsChanged(ids: Set<String>, months: Set<String>) {
        guard !indexPaused, scope != nil, endpoint != nil else { return }
        pendingAssetIDs.formUnion(ids)
        pendingAssetMonths.formUnion(months)
        pendingAssetRefresh = true
        run(fullReconciliation: false, restartTransferPass: true)
    }

    /// 一个入口刷新浏览索引。同步不改变相册访问权限或自动备份开关。
    var canSyncBrowsingData: Bool { scope != nil && endpoint != nil }

    func syncBrowsingData() {
        guard scope != nil, endpoint != nil else { return }
        if !indexPaused { syncNow() }
        albumIndex.start(automatic: false)
        collections.start(automatic: false)
    }

    func syncNow() {
        requestIndexSync(fullReconciliation: false)
    }

    /// 前台只读取轻量月摘要；新增/删除触发原索引及发布链，不等待图片预热，不下载原片。
    /// 不恢复用户暂停；失败至少隔一分钟重试，同计数替换沿用五分钟核验。
    func discoverServerUpdates(visibleSummaries: [TimelineBucketSummary]) async {
        guard let scope, let endpoint, !indexPaused, task == nil, !serverDiscoveryInFlight else { return }
        let owner = runID, token = accessToken
        serverDiscoveryInFlight = true
        defer { serverDiscoveryInFlight = false }
        do {
            let reader: any TimelineReading = if let provider = liveTimelineSource as? any ManagementTimelineProviding {
                try await provider.managementTimelineReader()
            } else {
                liveTimelineSource
            }
            let summaries = try await reader.bucketSummaries(query: .init())
            try Task.checkCancellation()
            guard self.scope == scope, self.endpoint == endpoint, accessToken == token,
                  runID == owner, task == nil, !indexPaused,
                  Set(summaries.map(\.id)).count == summaries.count else { return }
            let remote = Dictionary(uniqueKeysWithValues: summaries.map { ($0.id.rawValue, $0.assetCount) })
            var visible = Dictionary(visibleSummaries.map { ($0.id.rawValue, $0.assetCount) }, uniquingKeysWith: { _, last in last })
            if let window = timelineWindows[.photos],
               let counts = try await store.acceptedMonthCounts(scope: scope, generation: window.generation)
            {
                guard self.scope == scope, self.endpoint == endpoint, runID == owner, task == nil, !indexPaused else { return }
                visible = counts
            }
            guard remote != visible || LibrarySyncPolicy.needsAutomaticSync(lastSuccess: lastSuccessfulSyncAt) else { return }
            let now = Date()
            guard lastDiscoveryScope != scope || remote != lastDiscoverySignature || now.timeIntervalSince(lastDiscoveryRefreshAt) >= 60 else { return }
            lastDiscoveryScope = scope
            lastDiscoverySignature = remote
            lastDiscoveryRefreshAt = now
            // 清退旧GET重放，再复用唯一索引worker；预热不是元数据写入锁。
            run(fullReconciliation: false, restartTransferPass: true)
        } catch { /* 保留当前页面和索引，下一次前台摘要检查重试；不改变备份队列。 */ }
    }

    /// metadataDates为当前管理账号已核对的日期投影；活跃同步只接管需求，完成后补一轮，不丢旧月同桶刷新。
    /// partnerTimelineRefresh只调度有限的读取核对，默认false保留原调用；持久policy凭据承担重启恢复，不重发PUT。
    /// manager只验证账号/路由生命周期，索引仍由既有source/store与单一run写入，不建立第二个索引worker。
    func syncNow(metadataDates: [AssetMetadataDateProjection], partnerTimelineRefresh: Bool = false, manager: LibraryManagementController) {
        if let scope, manager.backupScope == scope, manager.client?.apiURL == endpoint {
            albumIndex.start(refreshDirectory: true)
            if partnerTimelineRefresh { pendingPartnerTimelineRefresh = true }
        }
        guard !metadataDates.isEmpty else { syncNow(); return }
        guard let scope, manager.backupScope == scope, manager.client?.apiURL == endpoint else { return }
        let current = metadataDates.filter {
            $0.accountGeneration == manager.generation && $0.ownerID.lowercased() == manager.client?.userID.lowercased()
                && $0.visibility == "timeline"
        }
        guard !current.isEmpty else { return }
        metadataDateManager = manager
        for projection in current {
            pendingMetadataDates[projection.assetID.lowercased()] = projection
        }
        requestIndexSync(fullReconciliation: false)
    }

    /// 只重新读取照片元数据，绝不重发伙伴PUT；已有run先退出，再消费这一份有限的待核对请求。
    func retryPartnerTimelineRead() {
        pendingPartnerTimelineRefresh = true; requestIndexSync(fullReconciliation: false)
    }

    /// 管理页冷打开只恢复同namespace/accepted代际凭据，不做网络写；数据缺失或损坏保持尚未确认。
    func refreshPartnerTimelinePolicyStatus() async {
        // 在途run由自身accept发布；旧冷读取不能在其完成后用较早snapshot覆盖新状态。
        guard task == nil else { return }
        guard let scope else { acceptedPartnerTimelinePolicy = nil; return }
        let revision = sessionRevision; let expectedRun = runID
        let state = try? await store.syncState(scope: scope)
        let certificate = try? await store.loadPartnerTimelineCertificate(scope: scope)
        guard self.scope == scope, sessionRevision == revision, runID == expectedRun, task == nil, !Task.isCancelled else { return }
        acceptedPartnerTimelinePolicy = if let state, let certificate,
                                           certificate.matches(generation: state.acceptedGeneration, policy: certificate.policy, scope: scope)
        {
            certificate.policy
        } else {
            nil
        }
    }

    func fullSyncAndVerify() {
        requestIndexSync(fullReconciliation: true)
    }

    private func requestIndexSync(fullReconciliation: Bool) {
        guard let scope else { return }
        guard indexPaused || status == .paused else {
            run(fullReconciliation: fullReconciliation, restartTransferPass: true)
            return
        }
        let resumedElapsed = fullReconciliation ? nil : completedElapsed
        Task {
            do {
                try await store.setPaused(false, scope: scope)
                guard self.scope == scope else { return }
                indexPaused = false
                run(fullReconciliation: fullReconciliation, restartTransferPass: true, resumedElapsed: resumedElapsed)
            } catch {
                guard self.scope == scope else { return }
                status = .failed("Couldn’t resume indexing. \(Self.message(for: error))")
                indexFailedAt = Date()
            }
        }
    }

    func setThumbnailWarmingEnabled(_ enabled: Bool) {
        setPlaceCacheEnabled(enabled)
        setAssetCacheEnabled(enabled)
    }

    func setAssetCacheEnabled(_ enabled: Bool) {
        thumbnailWarmingEnabled = enabled
        thumbnailWarmingPaused = false
        saveCachePreferences()
        if enabled {
            thumbnailWarmingStatus = .waiting
            warmThumbnails()
        } else {
            pendingThumbnailRequest = nil
            activeThumbnailRequest = nil
            thumbnailWarmingWaitingReason = nil
            cancelThumbnailWarming(reason: "disabled")
            if let scope {
                preferences.removeObject(forKey: "library-transfer-cache-intent-\(scope.cacheNamespace)")
            }
            if let scope {
                Task { await transfers?.setAssetCacheEnabled(false, namespace: scope.cacheNamespace) }
            }
            thumbnailWarmingThermalState = nil
            thumbnailWarmingStatus = .off
        }
    }

    func syncThumbnailCache() {
        syncPlaceCache()
        syncAssetCache()
    }

    func syncAssetCache() {
        var rebuild = pendingThumbnailRequest?.rebuild ?? false
        var resetTransfers = false
        if case .failed = thumbnailWarmingStatus {
            resetTransfers = true
            rebuild = activeThumbnailRequest?.rebuild ?? rebuild
        }
        resumeThumbnailWarming()
        warmThumbnails(manual: true, rebuild: rebuild, resetTransfers: resetTransfers)
    }

    func pauseThumbnailCache() {
        guard thumbnailWarmingStatus == .warming || thumbnailWarmingStatus == .waiting || placesAreRunning else { return }
        pausePlaceCache()
        pauseAssetCache(force: true)
    }

    func pauseAssetCache() {
        pauseAssetCache(force: false)
    }

    private func pauseAssetCache(force: Bool) {
        guard force || thumbnailWarmingStatus == .warming || thumbnailWarmingStatus == .waiting else { return }
        if activeThumbnailRequest != nil, let thumbnailWarmingStartedAt {
            pendingThumbnailRequest = activeThumbnailRequest
            thumbnailWarmingCompletedElapsed = Date().timeIntervalSince(thumbnailWarmingStartedAt)
        }
        warmingRunID &+= 1
        thumbnailWarmingWaitingReason = nil
        warmingTask?.cancel()
        warmingTask = nil
        thumbnailWarmingThermalState = nil
        thumbnailWarmingPaused = true
        saveCachePreferences()
        thumbnailWarmingStatus = .paused
        if let scope {
            Task { await transfers?.setAssetCacheEnabled(false, namespace: scope.cacheNamespace) }
        }
        traceCache("paused")
        Self.logger.info("Offline asset caching paused")
    }

    func setPlaceCacheEnabled(_ enabled: Bool) {
        placeCachingEnabled = enabled
        placeCachingPaused = false
        saveCachePreferences()
        if enabled {
            refreshPlaces()
        } else {
            stopPlaceWork()
            if let scope {
                preferences.removeObject(forKey: "library-transfer-place-intent-\(scope.cacheNamespace)")
                Task { await transfers?.setEnabled(false, lane: "places", namespace: scope.cacheNamespace) }
            }
        }
    }

    func syncPlaceCache() {
        guard let scope else { return }
        stopPlaceWork()
        placeCachingPaused = false
        preferences.set(true, forKey: "library-transfer-place-intent-\(scope.cacheNamespace)")
        saveCachePreferences()
        refreshPlaces(manual: true, retryFailed: true)
    }

    func pausePlaceCache() {
        stopPlaceWork()
        placeCachingPaused = true
        saveCachePreferences()
        if let scope {
            Task { await transfers?.setEnabled(false, lane: "places", namespace: scope.cacheNamespace) }
        }
    }

    func rebuildThumbnailCache() {
        guard let scope else { return }
        stopPlaceWork()
        cancelThumbnailWarming(reason: "rebuild")
        resumeThumbnailWarming()
        placeCachingPaused = false
        preferences.set(true, forKey: "library-transfer-place-intent-\(scope.cacheNamespace)")
        saveCachePreferences()
        let preparingRun = warmingRunID
        Task {
            await locations?.prepareCacheRebuild()
            guard self.scope == scope, warmingRunID == preparingRun, !thumbnailWarmingPaused else { return }
            warmThumbnails(manual: true, rebuild: true, resetTransfers: true)
            refreshPlaces(manual: true, retryFailed: true)
        }
    }

    func clearThumbnails() {
        stopPlaceWork()
        preparedCacheGeneration = nil
        pendingThumbnailRequest = nil
        activeThumbnailRequest = nil
        thumbnailWarmingWaitingReason = nil
        thumbnailWarmingEnabled = false
        thumbnailWarmingPaused = false
        placeCachingEnabled = false
        placeCachingPaused = false
        saveCachePreferences()
        cancelThumbnailWarming(reason: "clear-thumbnails")
        thumbnailWarmingThermalState = nil
        thumbnailWarmingStatus = .off
        guard let scope else { return }
        let clearingRun = warmingRunID
        Task {
            await transfers?.setEnabled(false, lane: "cache", namespace: scope.cacheNamespace)
            preferences.removeObject(forKey: "library-transfer-cache-intent-\(scope.cacheNamespace)")
            preferences.removeObject(forKey: "library-transfer-place-intent-\(scope.cacheNamespace)")
            preferences.removeObject(forKey: "library-cache-cursor-\(scope.cacheNamespace)")
            preferences.removeObject(forKey: "library-thumbnail-inclusive-" + scope.cacheNamespace)
            preferences.removeObject(forKey: "library-thumbnail-cursor-\(scope.cacheNamespace)")
            try? await thumbnailCache.clearThumbnails(scope: scope)
            await locations?.reloadProgress()
            try? await store.setLastCacheSyncAt(nil, scope: scope)
            guard self.scope == scope, warmingRunID == clearingRun else { return }
            media?.clearRegisteredWarmedThumbnails()
            let report = try? await store.storageReport(scope: scope)
            guard self.scope == scope, warmingRunID == clearingRun else { return }
            if let report {
                storageReport = report
            }
            thumbnailWarmingCachedCount = 0
            thumbnailWarmingThumbnailCount = 0
            thumbnailWarmingMetadataCount = 0
            thumbnailWarmingCachedBytes = 0
            thumbnailWarmingEligibleCount = 0
            thumbnailWarmingProcessedCount = 0
            thumbnailWarmingPendingCount = 0
            thumbnailWarmingStartedAt = nil
            thumbnailWarmingCompletedElapsed = nil
            thumbnailWarmingFailures = []
            thumbnailWarmingLastUpdatedAt = nil
            thumbnailWarmingFailedAt = nil
            thumbnailWarmingStatus = .off
            await refreshCacheStorageStatistics(force: true)
        }
    }

    func refreshStoredAccounts() {
        Task {
            storedAccounts = await (try? store.storedAccounts()) ?? storedAccounts
        }
    }

    func cachePreferences(namespace: String) -> AccountCachePreferences {
        AccountCachePreferences.load(from: preferences, namespace: namespace)
    }

    func hasManualCacheIntent(namespace: String) -> Bool {
        preferences.string(forKey: "library-transfer-cache-intent-\(namespace)") != nil
    }

    func hasManualPlaceCacheIntent(namespace: String) -> Bool {
        preferences.bool(forKey: "library-transfer-place-intent-\(namespace)")
    }

    func refreshIndexStorageStatistics(force: Bool = true) async {
        guard let expectedScope = scope else { return }
        if indexStorageRefreshID != nil {
            indexStorageRefreshPending = indexStorageRefreshPending || force
            return
        }
        guard force || Date().timeIntervalSince(indexStorageMeasuredAt) >= 15 else { return }
        let request = UUID()
        indexStorageRefreshID = request
        indexStorageMeasuredAt = .now
        defer {
            if indexStorageRefreshID == request {
                indexStorageRefreshID = nil
                if indexStorageRefreshPending {
                    indexStorageRefreshPending = false
                    Task { await self.refreshIndexStorageStatistics() }
                }
            }
        }
        let revision = sessionRevision
        guard let report = try? await store.indexStorageReport(scope: expectedScope, refresh: true),
              !Task.isCancelled, scope == expectedScope, sessionRevision == revision else { return }
        storageReport.metadataBytes = report.metadataBytes
        storageReport.cacheMetadataBytes = report.cacheMetadataBytes
        storageReport.featureStorage = report.featureStorage
        albumIndex.applyStorageStatistics(report.featureStorage["albums"], scope: expectedScope)
    }

    /// Refresh optional table attribution outside rendering, at most every 15 seconds.
    func refreshCacheStorageStatistics(force: Bool = false) async {
        guard let expectedScope = scope else { return }
        let refresh = force || Date().timeIntervalSince(cacheStorageMeasuredAt) >= 15
        guard refresh else { return }
        cacheStorageMeasuredAt = .now
        guard let report = try? await store.cacheStorageReport(scope: expectedScope, refresh: true),
              !Task.isCancelled, scope == expectedScope else { return }
        storageReport.cacheMetadataBytes = report.cacheMetadataBytes
        storageReport.featureStorage = report.featureStorage
    }

    /// Reconcile committed state when the visible app returns from suspension.
    func refreshStatistics() async {
        guard let expectedScope = scope else { return }
        await locations?.reloadProgress()
        refreshPlaces()
        let expectedRun = warmingRunID
        let report = try? await store.storageReport(scope: expectedScope)
        let accounts = try? await store.storedAccounts()
        guard !Task.isCancelled, scope == expectedScope, warmingRunID == expectedRun else { return }
        if let report {
            storageReport = report
        }
        if let accounts {
            storedAccounts = accounts
        }
        guard warmingTask == nil,
              let snapshot = try? await store.snapshot(scope: expectedScope),
              let progress = try? await thumbnailCache.cachedProgress(assets: snapshot.assets, scope: expectedScope),
              !Task.isCancelled, scope == expectedScope, warmingRunID == expectedRun, warmingTask == nil else { return }
        applyThumbnailWarmingProgress(progress)
    }

    func deleteCurrentAccountData() async {
        guard let scope else { return }
        suspend()
        albumIndex.removePreferences(namespace: scope.cacheNamespace)
        collections.removePreferences(namespace: scope.cacheNamespace)
        albumIndex.clear()
        albumIndex.configure(scope: scope)
        preparedCacheGeneration = nil
        deferredBootstrapPublication = nil
        preferences.removeObject(forKey: successKey(scope))
        lastSuccessfulSyncAt = nil
        do {
            await transfers?.invalidate(namespace: scope.cacheNamespace)
            preferences.removeObject(forKey: LibraryIndexSummaryCache.key(namespace: scope.cacheNamespace))
            preferences.removeObject(forKey: "library-transfer-cache-intent-\(scope.cacheNamespace)")
            preferences.removeObject(forKey: "library-transfer-place-intent-\(scope.cacheNamespace)")
            try await thumbnailCache.removeAccount(namespace: scope.cacheNamespace)
            try await store.removeAccount(namespace: scope.cacheNamespace)
            AccountCachePreferences.remove(from: preferences, namespace: scope.cacheNamespace)
            AssetLocationStore.remove(defaults: preferences, namespace: scope.cacheNamespace)
            await media?.removeProfileImageCache(namespace: scope.cacheNamespace)
            let accounts = try await store.storedAccounts()
            storedAccounts = accounts
            guard self.scope == scope else { return }
            media?.clearRegisteredWarmedThumbnails()
            let retainedEndpoint = endpoint
            let retainedToken = accessToken
            adoptScope(scope, reset: true)
            endpoint = retainedEndpoint
            accessToken = retainedToken
            Self.logger.info(
                "Removed current account library data scope=\(scope.cacheNamespace.prefix(8), privacy: .private)"
            )
        } catch {
            Self.logger.error(
                "Failed to remove current account library data error=\(Self.message(for: error), privacy: .public)"
            )
        }
    }

    func deleteStoredAccount(namespace: String) async {
        guard !isDeletingStoredAccount else { return }
        preferences.removeObject(forKey: LibraryIndexSummaryCache.key(namespace: namespace))
        albumIndex.removePreferences(namespace: namespace)
        collections.removePreferences(namespace: namespace)
        preferences.removeObject(forKey: "library-index-last-success-\(namespace)")
        preferences.removeObject(forKey: "library-transfer-cache-intent-\(namespace)")
        preferences.removeObject(forKey: "library-transfer-place-intent-\(namespace)")
        AccountCachePreferences.remove(from: preferences, namespace: namespace)
        AssetLocationStore.remove(defaults: preferences, namespace: namespace)
        guard namespace != scope?.cacheNamespace else {
            await deleteCurrentAccountData()
            return
        }
        storedAccountDeletionProgress = 0
        isDeletingStoredAccount = true
        defer { isDeletingStoredAccount = false }
        do {
            await transfers?.invalidate(namespace: namespace)
            try await thumbnailCache.removeAccount(namespace: namespace) { [weak self] fraction in
                await self?.updateStoredAccountDeletionProgress(fraction)
            }
            try await store.removeAccount(namespace: namespace)
            storedAccountDeletionProgress = 0.97
            await media?.removeProfileImageCache(namespace: namespace)
            storedAccounts = try await store.storedAccounts()
            storedAccountDeletionProgress = 1
            Self.logger.info(
                "Removed retained account library data scope=\(namespace.prefix(8), privacy: .private)"
            )
        } catch {
            Self.logger.error(
                "Failed to remove retained account library data error=\(Self.message(for: error), privacy: .public)"
            )
        }
    }

    private func updateStoredAccountDeletionProgress(_ fraction: Double) {
        // Reserve the final part for database compaction and profile-cache cleanup.
        storedAccountDeletionProgress = min(1, max(0, fraction)) * 0.9
    }

    func suspend() {
        suspend(cancelBootstrapCatalogs: true)
    }

    /// 停止当前网络run及日期意图；cancelBootstrapCatalogs为true时也取消分组构建，保留已接受数据供离线使用。
    private func suspend(cancelBootstrapCatalogs: Bool) {
        historyWaitingForResources = false
        media?.cancelProfileSync()
        albumIndex.suspend()
        collections.suspend()
        stopPlaceWork(preservingTransfers: true)
        if status == .indexing {
            indexContinuationPending = true
            completedElapsed = startedAt.map { Date().timeIntervalSince($0) }
        }
        runID &+= 1
        // 路由/账号/显式暂停网络工作退休旧日期意图；用户可从元数据页重新核对，不能移到新上下文。
        pendingMetadataDates.removeAll()
        pendingPartnerTimelineRefresh = false
        pendingAssetRefresh = false
        pendingAssetIDs.removeAll()
        pendingAssetMonths.removeAll()
        metadataDateManager = nil
        task?.cancel()
        task = nil
        localMaintenanceTask?.cancel()
        localMaintenanceTask = nil
        if cancelBootstrapCatalogs {
            bootstrapCatalogTask?.cancel()
            bootstrapCatalogTask = nil
        }
        cancelThumbnailWarming(reason: "suspended")
        if status == .indexing {
            status = .idle
        }
    }

    private func scheduleLocalStorageMaintenance(scope expectedScope: MediaAccountScope) {
        localMaintenanceTask?.cancel()
        localMaintenanceTask = Task(priority: .utility) { [weak self] in
            guard let self else { return }
            do {
                guard let maintenance = try await store.finishMaintenanceIfNeeded(
                          scope: expectedScope
                      ),
                      !Task.isCancelled,
                      scope == expectedScope
                else {
                    localMaintenanceTask = nil
                    return
                }
                let report = try await store.storageReport(scope: expectedScope)
                guard !Task.isCancelled, scope == expectedScope else { return }
                storageReport = report
                Self.logger.info(
                    "Library index offline maintenance finished removedGenerations=\(maintenance.removedGenerations) removedAssets=\(maintenance.removedAssetRows) removedGroups=\(maintenance.removedGroupRows) bytesBefore=\(maintenance.metadataBytesBefore) bytesAfter=\(maintenance.metadataBytesAfter)"
                )
            } catch {
                guard !Task.isCancelled else { return }
                Self.logger.error(
                    "Library index offline maintenance failed error=\(Self.message(for: error), privacy: .public)"
                )
            }
            localMaintenanceTask = nil
        }
    }

    func clearSession() {
        timelineWindows.removeAll()
        exhaustedWindows.removeAll()
        sessionRevision &+= 1
        suspend()
        acceptedPartnerTimelinePolicy = nil
        albumIndex.clear()
        collections.clear()
        backgroundRefreshOnly = false
        completedIndexRunID = nil
        indexPaused = false
        pendingThumbnailRequest = nil
        activeThumbnailRequest = nil
        thumbnailWarmingWaitingReason = nil
        indexContinuationPending = false
        deferredBootstrapPublication = nil
        scope = nil
        storageReport = .empty
        lastSuccessfulSyncAt = nil
        lastPublishedAt = .distantPast
        endpoint = nil
        accessToken = nil
        status = .idle
        indexedAssetCount = 0
        indexedPhotoCount = 0
        indexedVideoCount = 0
        expectedAssetCount = 0
        startedAt = nil
        completedElapsed = nil
        lastUpdatedAt = nil
        indexFailedAt = nil
        thumbnailWarmingCachedCount = 0
        thumbnailWarmingThumbnailCount = 0
        thumbnailWarmingMetadataCount = 0
        thumbnailWarmingCachedBytes = 0
        thumbnailWarmingEligibleCount = 0
        thumbnailWarmingProcessedCount = 0
        thumbnailWarmingPendingCount = 0
        thumbnailWarmingStartedAt = nil
        warmingProcessedOffset = 0
        preparedCacheGeneration = nil
        thumbnailWarmingCompletedElapsed = nil
        thumbnailWarmingFailures = []
        thumbnailWarmingLastUpdatedAt = nil
        thumbnailWarmingFailedAt = nil
        thumbnailWarmingEnabled = false
        thumbnailWarmingPaused = false
        placeCachingEnabled = false
        placeCachingPaused = false
        cacheStorageMeasuredAt = .distantPast
        indexStorageMeasuredAt = .distantPast
        indexStorageRefreshID = nil
        indexStorageRefreshPending = false
        thumbnailWarmingThermalState = nil
        thumbnailWarmingStatus = .off
        lastPublishedBootstrapGeneration = nil
        timelinePublicationDeferred = false
        deferredBootstrapPublication = nil
    }

    private func adoptScope(_ nextScope: MediaAccountScope, reset: Bool = false) {
        guard reset || scope != nextScope else { return }
        let refreshOnly = backgroundRefreshOnly
        clearSession()
        backgroundRefreshOnly = refreshOnly
        scope = nextScope
        if let summary = LibraryIndexSummaryCache.load(from: preferences, namespace: nextScope.cacheNamespace) {
            indexedAssetCount = summary.indexed
            indexedPhotoCount = summary.photos
            indexedVideoCount = summary.videos
            expectedAssetCount = summary.expected
            lastUpdatedAt = summary.updatedAt
            #if DEBUG
                LiveDeviceAcceptanceProbe.current?.cacheRestored(namespace: nextScope.cacheNamespace, count: summary.indexed)
            #endif
        }
        albumIndex.configure(scope: nextScope)
        collections.configure(scope: nextScope)
        // 删除本地账户数据后的运行时复位不能立即重新启用缓存或重建迁移偏好。
        let settings = reset ? AccountCachePreferences.load(from: preferences, scope: nextScope)
            : AccountCachePreferences.adoptingThumbnailRetention(from: preferences, scope: nextScope)
        thumbnailWarmingEnabled = settings.enabled
        thumbnailWarmingPaused = settings.paused
        placeCachingEnabled = settings.effectivePlacesEnabled
        placeCachingPaused = settings.effectivePlacesPaused
        if settings.placesEnabled == nil, hasManualCacheIntent(namespace: nextScope.cacheNamespace) {
            preferences.set(true, forKey: "library-transfer-place-intent-\(nextScope.cacheNamespace)")
        }
        if settings.placesEnabled == nil || settings.placesPaused == nil {
            saveCachePreferences()
        }
        if let intent = preferences.string(forKey: "library-transfer-cache-intent-\(nextScope.cacheNamespace)") {
            pendingThumbnailRequest = ThumbnailRequest(manual: true, rebuild: intent == "rebuild")
        }
        let requested = settings.enabled || pendingThumbnailRequest?.manual == true
        thumbnailWarmingStatus = requested ? (settings.paused ? .paused : .waiting) : .off
        lastSuccessfulSyncAt = preferences.object(forKey: successKey(nextScope)) as? Date
    }

    private func saveCachePreferences() {
        guard let scope else { return }
        AccountCachePreferences(enabled: thumbnailWarmingEnabled, paused: thumbnailWarmingPaused,
                                placesEnabled: placeCachingEnabled, placesPaused: placeCachingPaused)
            .save(to: preferences, scope: scope)
    }

    private func restoreCacheStatus(_ progress: LibraryThumbnailCache.WarmProgress) {
        let requested = thumbnailWarmingEnabled || pendingThumbnailRequest?.manual == true
        thumbnailWarmingStatus = !requested ? .off : thumbnailWarmingPaused ? .paused
            : progress.cachedCount == progress.eligibleCount ? .upToDate : .waiting
        if !thumbnailWarmingPaused, pendingThumbnailRequest?.manual == true, pendingThumbnailRequest?.rebuild == false,
           progress.cachedCount == progress.eligibleCount, let scope
        {
            // Restore can verify that ordinary asset work is already fulfilled
            // without starting its worker. Places retains its separate intent.
            preferences.removeObject(forKey: "library-transfer-cache-intent-\(scope.cacheNamespace)")
            pendingThumbnailRequest = nil
        }
    }

    private func completeGroupedCatalogs(
        from initial: LibraryTimelineBootstrap,
        scope expectedScope: MediaAccountScope
    ) {
        bootstrapCatalogTask?.cancel()
        guard acceptedGroupedCatalogsDidChange != nil else { return }
        let expectedGeneration = initial.photos.generation
        bootstrapCatalogTask = Task { [weak self] in
            let worker = Task.detached(priority: .utility) {
                LibraryTimelineBootstrapBuilder.complete(initial)
            }
            let completed = await withTaskCancellationHandler {
                await worker.value
            } onCancel: {
                worker.cancel()
            }
            guard let self,
                  !Task.isCancelled,
                  scope == expectedScope,
                  lastPublishedBootstrapGeneration == expectedGeneration
            else { return }
            acceptedGroupedCatalogsDidChange?(completed)
            bootstrapCatalogTask = nil
            Self.logger.info(
                "Library bootstrap grouped catalogs promoted generation=\(expectedGeneration)"
            )
        }
    }

    /// 启动唯一run并接管本轮日期/伙伴核对；fullReconciliation/restartTransferPass保留原重建/传输重启语义。
    /// resumedElapsed沿用暂停前计时；在途新增需求仅补一轮，已消费失败不自动循环，伙伴持久凭据供下次重读恢复。
    private func run(fullReconciliation: Bool, restartTransferPass: Bool = false, resumedElapsed: TimeInterval? = nil) {
        guard let scope, task == nil, !indexPaused else { return }
        historyWaitingForResources = false
        let metadataDates = Array(pendingMetadataDates.values)
        pendingMetadataDates.removeAll()
        pendingPartnerTimelineRefresh = false
        let changedIDs = pendingAssetIDs, changedMonths = pendingAssetMonths
        pendingAssetRefresh = false
        pendingAssetIDs.removeAll()
        pendingAssetMonths.removeAll()
        let dateManager = metadataDateManager
        let dateEndpoint = endpoint
        let resetTransfers = restartTransferPass || fullReconciliation
        let continuesRun = indexContinuationPending && !resetTransfers
        indexContinuationPending = false
        let refreshOnly = backgroundRefreshOnly && !fullReconciliation
        // An interrupted or failed new attempt must remain eligible for retry,
        // including after relaunching with an older accepted generation.
        lastSuccessfulSyncAt = nil
        preferences.removeObject(forKey: successKey(scope))
        runID &+= 1
        let currentRunID = runID
        let validateDateContext: (@Sendable () async throws -> Void)? = if metadataDates.isEmpty {
            if verifiesPartnerTimelinePolicy {
                { [weak self] in
                    guard let self else { throw CancellationError() }
                    try await requirePartnerTimelineContext(scope: scope, endpoint: dateEndpoint, run: currentRunID)
                }
            } else {
                nil
            }
        } else {
            { [weak self, weak dateManager] in
                guard let self else { throw CancellationError() }
                try await requireMetadataDateContext(scope: scope, endpoint: dateEndpoint, run: currentRunID,
                                                     manager: dateManager, projections: metadataDates)
            }
        }
        if let resumedElapsed {
            startedAt = Date().addingTimeInterval(-resumedElapsed)
        } else if !continuesRun {
            startedAt = Date()
        }
        completedElapsed = nil
        indexFailedAt = nil
        indexOperation = fullReconciliation ? .rebuild : .sync
        lastPublishedAt = .distantPast
        if fullReconciliation {
            indexedAssetCount = 0
            indexedPhotoCount = 0
            indexedVideoCount = 0
        }
        status = .indexing
        let runStartedAt = startedAt ?? Date()
        Self.logger.info(
            "Library index started operation=\(fullReconciliation ? "rebuild" : "sync", privacy: .public) scope=\(scope.cacheNamespace.prefix(8), privacy: .private)"
        )
        let synchronizer = synchronizer
        task = Task { [weak self] in
            guard let self else { return }
            do {
                guard currentRunID == runID, !Task.isCancelled else { return }
                let savedState = try await store.syncState(scope: scope)
                guard currentRunID == runID, !Task.isCancelled else { return }
                if savedState.isPaused {
                    indexPaused = true
                    status = .paused
                    task = nil
                    return
                }
                if !refreshOnly, let dateEndpoint {
                    media?.syncProfileImage(for: scope, endpoint: dateEndpoint)
                }
                if resetTransfers {
                    await transfers?.finishIndexPass(namespace: scope.cacheNamespace)
                }
                await transfers?.beginIndexRun(namespace: scope.cacheNamespace)
                await transfers?.setEnabled(true, lane: "index", namespace: scope.cacheNamespace)
                guard currentRunID == runID, !Task.isCancelled else { return }
                let progress: @Sendable (LibraryIndexProgress) async -> Void = { [weak self] progress in
                    await self?.publish(progress, expectedRunID: currentRunID)
                }
                let openingState = timelineWindows[.photos]?.generation == savedState.acceptedGeneration ? savedState : nil
                var result = if fullReconciliation {
                    try await synchronizer.fullSyncAndVerify(scope: scope, dateProjections: metadataDates,
                                                             validateContext: validateDateContext, progress: progress)
                } else {
                    try await synchronizer.synchronizeRecent(scope: scope, recentOnly: refreshOnly, openingState: openingState,
                                                             dateProjections: metadataDates,
                                                             changedIDs: changedIDs, changedMonths: changedMonths,
                                                             validateContext: validateDateContext, progress: progress)
                }
                try await validateDateContext?()
                guard currentRunID == runID else { return }
                publish(result, force: false)
                var keepsWindow = result.preservesOpeningWindow(generation: timelineWindows[.photos]?.generation)
                if result.updatedOpeningIndex, let base = openingState?.acceptedGeneration {
                    publish(result, force: true)
                    keepsWindow = await refreshOpeningWindows(from: base, to: result.generation, scope: scope, owner: currentRunID)
                    guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                }
                if !keepsWindow {
                    // 最新月份已原子accept后立即交付页面，不等待历史、统计、压缩和图片预热。
                    if let snapshot = try? await store.snapshot(scope: scope) {
                        guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                        await publishAcceptedBootstrapIfNeeded(snapshot, scope: scope, runID: currentRunID)
                    }
                    while result.hasMoreHistory, !pendingAssetRefresh, result.deferredBucketReadCount == 0, !Task.isCancelled, !refreshOnly {
                        // 近期照片已可浏览。温度升高时在持久检查点之间退让，不中断事务。
                        if resourceConditions().thermalState == .fair {
                            try await Task.sleep(for: .seconds(2))
                        }
                        await Task.yield()
                        guard currentRunID == runID, !Task.isCancelled else { return }
                        guard !pendingAssetRefresh else { break }
                        if resourceConditions().waitReason != nil, pendingMetadataDates.isEmpty, !pendingPartnerTimelineRefresh {
                            publish(result, force: true)
                            completedElapsed = Date().timeIntervalSince(runStartedAt)
                            historyWaitingForResources = true
                            indexContinuationPending = true
                            status = .idle
                            task = nil
                            return
                        }
                        result = try await synchronizer.resumeHistorical(scope: scope, progress: progress)
                        try await validateDateContext?()
                        guard currentRunID == runID else { return }
                        publish(result, force: false)
                    }
                    guard currentRunID == runID else { return }
                    if !refreshOnly, !pendingAssetRefresh {
                        _ = try await store.finishMaintenanceIfNeeded(scope: scope)
                        guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                        publish(result, force: true)
                        let report = try await store.storageReport(scope: scope)
                        guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                        storageReport = report
                        let accounts = try await store.storedAccounts()
                        guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                        storedAccounts = accounts
                        try? await thumbnailCache.reconcile(scope: scope)
                        guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                    }
                    if let snapshot = try? await store.snapshot(scope: scope) {
                        guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                        if !refreshOnly, let progress = try? await thumbnailCache.cachedProgress(
                            assets: snapshot.assets,
                            scope: scope
                        ) {
                            guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                            applyThumbnailWarmingProgress(progress)
                        }
                        await publishAcceptedBootstrapIfNeeded(
                            snapshot,
                            scope: scope,
                            runID: currentRunID
                        )
                    }
                    guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                    if !refreshOnly, let thumbnails = try? await thumbnailCache.availableThumbnails(scope: scope) {
                        guard currentRunID == runID, self.scope == scope, !Task.isCancelled else { return }
                        media?.registerWarmedThumbnails(thumbnails)
                    }
                    guard currentRunID == runID, !Task.isCancelled else { return }
                }
                if !backgroundRefreshOnly, thumbnailWarmingEnabled || pendingThumbnailRequest != nil {
                    let request = pendingThumbnailRequest
                    warmThumbnails(manual: request?.manual ?? false, rebuild: request?.rebuild ?? false)
                }
                let completedAt = Date()
                await recordIndexSync(at: completedAt, scope: scope, refreshStatistics: !keepsWindow)
                if result.isComplete {
                    await transfers?.finishIndexPass(namespace: scope.cacheNamespace)
                }
                guard currentRunID == runID, !Task.isCancelled else { return }
                // Publish readiness only after the final asynchronous work so
                // a new sync cannot be rejected by the previous run's task.
                task = nil
                completedElapsed = Date().timeIntervalSince(runStartedAt)
                completedIndexRunID = currentRunID
                if result.isComplete {
                    lastSuccessfulSyncAt = completedAt
                    preferences.set(completedAt, forKey: successKey(scope))
                }
                if result.deferredBucketReadCount > 0 {
                    status = .failed(Self.message(for: PartnerTimelinePolicyError.incompleteMonths))
                    indexFailedAt = completedAt
                } else {
                    status = result.isComplete ? .upToDate : .idle
                    indexFailedAt = nil
                }
                let metadataBytes = storageReport.metadataBytes
                Self.logger.info(
                    "Library index completed generation=\(result.generation) indexed=\(result.indexedAssetCount) expected=\(result.expectedAssetCount) elapsedMs=\(Self.elapsedMilliseconds(since: runStartedAt)) metadataBytes=\(metadataBytes)"
                )
            } catch is CancellationError {
                if currentRunID == runID {
                    completedElapsed = Date().timeIntervalSince(runStartedAt)
                }
                if currentRunID == runID, status == .indexing {
                    status = .idle
                }
                Self.logger.info(
                    "Library index cancelled elapsedMs=\(Self.elapsedMilliseconds(since: runStartedAt))"
                )
            } catch {
                if currentRunID == runID {
                    let failedAt = Date()
                    completedElapsed = Date().timeIntervalSince(runStartedAt)
                    status = .failed(Self.message(for: error))
                    indexFailedAt = failedAt
                    await recordIndexSync(at: failedAt, scope: scope)
                }
                Self.logger.error(
                    "Library index failed elapsedMs=\(Self.elapsedMilliseconds(since: runStartedAt)) error=\(Self.message(for: error), privacy: .public)"
                )
            }
            if currentRunID == runID {
                task = nil
                // 活跃run期间的新日期/伙伴需求尚未消费，完成/失败后只补这一轮；失败的已消费需求不自动重试。
                if !pendingMetadataDates.isEmpty || pendingPartnerTimelineRefresh || pendingAssetRefresh, !indexPaused {
                    run(fullReconciliation: false, restartTransferPass: true)
                }
            }
        }
    }

    /// 日期同步每个异步边界核对run/namespace/路由与管理账号代际；旧账号或仅端点切换都不能发布旧意图。
    private func requireMetadataDateContext(scope expectedScope: MediaAccountScope, endpoint expectedEndpoint: URL?, run expectedRun: UInt64,
                                            manager: LibraryManagementController?, projections: [AssetMetadataDateProjection]) throws
    {
        try Task.checkCancellation()
        guard runID == expectedRun, scope == expectedScope, endpoint == expectedEndpoint,
              let manager, manager.backupScope == expectedScope, manager.client?.apiURL == expectedEndpoint,
              projections.allSatisfy({ $0.accountGeneration == manager.generation }) else { throw CancellationError() }
    }

    /// 后台也无需Media管理器；仅原唯一run/namespace/路由及Task有效时可暂存证书并accept目录。
    private func requirePartnerTimelineContext(scope expectedScope: MediaAccountScope, endpoint expectedEndpoint: URL?, run expectedRun: UInt64) throws {
        try Task.checkCancellation()
        guard runID == expectedRun, scope == expectedScope, endpoint == expectedEndpoint else { throw CancellationError() }
    }

    /// 只更新已打开的分页，不将局部目录作为整库交给设备相册。翻页与同步并发时拒绝旧代际游标。
    private func refreshOpeningWindows(from base: Int64, to generation: Int64, scope expected: MediaAccountScope, owner: UInt64) async -> Bool {
        guard let publish = acceptedWindowDidChange, timelineWindows[.photos] != nil,
              !timelinePublicationDeferred, deferredBootstrapPublication == nil, lastPublishedBootstrapGeneration == nil else { return false }
        let previous = timelineWindows
        var windows = [LibraryIndexMediaScope: TimelineIndexOpeningWindow]()
        var snapshots = [LibraryIndexMediaScope: TimelineBootstrapSnapshot]()
        var records = [String: LibraryIndexDerivativeRecord]()
        for (kind, old) in previous {
            guard old.generation == base else { return false }
            var rows = [LibraryIndexAssetRecord]()
            while rows.count < old.assets.count {
                guard !Task.isCancelled, owner == runID, scope == expected else { return false }
                do {
                    guard let page = try await store.openingTimelineWindow(scope: expected, limit: old.assets.count - rows.count,
                                                                           mediaScope: kind, afterID: rows.last?.id,
                                                                           expectedGeneration: generation) else { break }
                    let revisions = Dictionary(uniqueKeysWithValues: page.assets.map { ($0.id, $0.updatedAt.ISO8601Format()) })
                    for record in page.thumbnails where revisions[record.assetID] == record.sourceRevision {
                        records[record.assetID] = record
                    }
                    rows += page.assets
                } catch { return false }
            }
            guard !rows.isEmpty else { return false }
            let window = TimelineIndexOpeningWindow(generation: generation, assets: rows, thumbnails: [])
            windows[kind] = window
            snapshots[kind] = await Task.detached(priority: .utility) {
                LibraryTimelineBootstrapBuilder.buildOpeningTimeline(from: window)
            }.value
        }
        let thumbnails = await thumbnailCache.indexedThumbnails(records: Array(records.values), scope: expected)
        guard !Task.isCancelled, owner == runID, scope == expected, lastPublishedBootstrapGeneration == nil,
              !timelinePublicationDeferred, deferredBootstrapPublication == nil, previous.count == timelineWindows.count,
              previous.allSatisfy({ kind, old in
                  timelineWindows[kind]?.generation == base && timelineWindows[kind]?.assets.count == old.assets.count
              }) else { return false }
        if activeThumbnailRequest?.manual == false, warmingTask != nil {
            cancelThumbnailWarming(reason: "index-changed")
        }
        if !thumbnails.isEmpty {
            media?.registerWarmedThumbnails(thumbnails, replacing: false)
        }
        timelineWindows = windows
        exhaustedWindows.removeAll()
        for (kind, snapshot) in snapshots {
            publish(kind, snapshot)
        }
        return true
    }

    private func publishAcceptedBootstrapIfNeeded(
        _ snapshot: LibraryIndexSnapshot,
        scope expectedScope: MediaAccountScope,
        runID expectedRunID: UInt64
    ) async {
        guard snapshot.generation != lastPublishedBootstrapGeneration,
              snapshot.generation != deferredBootstrapPublication?.bootstrap.photos.generation,
              acceptedBootstrapDidChange != nil
        else { return }

        let worker = Task.detached(priority: .utility) {
            LibraryTimelineBootstrapBuilder.buildInitial(from: snapshot)
        }
        let bootstrap = await withTaskCancellationHandler {
            await worker.value
        } onCancel: {
            worker.cancel()
        }
        guard expectedRunID == runID,
              scope == expectedScope,
              !Task.isCancelled,
              snapshot.generation != lastPublishedBootstrapGeneration
        else { return }

        stageAcceptedBootstrap(bootstrap, scope: expectedScope)
    }

    private func stageAcceptedBootstrap(_ bootstrap: LibraryTimelineBootstrap, scope expectedScope: MediaAccountScope) {
        if timelinePublicationDeferred {
            if let deferredBootstrapPublication, deferredBootstrapPublication.scope == expectedScope,
               deferredBootstrapPublication.bootstrap.photos.generation > bootstrap.photos.generation
            {
                return
            }
            deferredBootstrapPublication = .init(
                bootstrap: bootstrap,
                scope: expectedScope
            )
            Self.logger.info(
                "Accepted library bootstrap deferred generation=\(bootstrap.photos.generation) reason=viewer-presented"
            )
            return
        }
        publishAcceptedBootstrap(bootstrap, scope: expectedScope)
    }

    private func publishAcceptedBootstrap(
        _ bootstrap: LibraryTimelineBootstrap,
        scope expectedScope: MediaAccountScope
    ) {
        let generation = bootstrap.photos.generation
        if let published = lastPublishedBootstrapGeneration, generation <= published {
            return
        }
        timelineWindows.removeAll()
        exhaustedWindows.removeAll()
        lastPublishedBootstrapGeneration = generation
        acceptedBootstrapDidChange?(bootstrap)
        completeGroupedCatalogs(from: bootstrap, scope: expectedScope)
        Self.logger.info(
            "Accepted library bootstrap republished generation=\(generation) photos=\(bootstrap.photos.assetsByBucket.values.reduce(0) { $0 + $1.count }) videos=\(bootstrap.videos.assetsByBucket.values.reduce(0) { $0 + $1.count })"
        )
    }

    func resourceConditionsChanged(isAppActive: Bool) {
        guard isAppActive else { return }
        if historyWaitingForResources, !backgroundRefreshOnly, !indexPaused, endpoint != nil,
           resourceConditions().waitReason == nil {
            run(fullReconciliation: false)
        }
        albumIndex.resourceConditionsChanged()
        if !backgroundRefreshOnly { collections.resourceConditionsChanged() }
        if resourceConditions().waitReason != nil {
            stopPlaceWork()
        } else {
            refreshPlaces()
        }
        guard !thumbnailWarmingPaused, thumbnailWarmingStatus == .warming || thumbnailWarmingStatus == .waiting else { return }
        let conditions = resourceConditions()
        if let reason = conditions.waitReason {
            if thumbnailWarmingStatus == .warming {
                pendingThumbnailRequest = activeThumbnailRequest
                cancelThumbnailWarming(reason: "resource-conditions")
            }
            thumbnailWarmingStatus = .waiting
            thumbnailWarmingWaitingReason = reason
            thumbnailWarmingThermalState = reason == .lowPowerMode ? nil : conditions.thermalState
            traceCache(reason.rawValue)
        } else if thumbnailWarmingStatus == .waiting {
            let request = pendingThumbnailRequest
            warmThumbnails(manual: request?.manual ?? false, rebuild: request?.rebuild ?? false)
        }
    }

    private var placeRunID = UUID()

    private func stopPlaceWork(preservingTransfers: Bool = false) {
        locations?.stopCacheWorkTiming(preservingTransfers: preservingTransfers)
        placeRunID = UUID()
        placeTask?.cancel()
        placeTask = nil
        placesAreRunning = false
    }

    private func refreshPlaces(manual: Bool = false, retryFailed: Bool = false, onlyIfNeeded: Bool = false) {
        guard let locations, let scope, scope.cacheNamespace == locations.namespace,
              !backgroundRefreshOnly, placeTask == nil,
              placeCachingEnabled || manual || hasManualPlaceCacheIntent(namespace: scope.cacheNamespace), !placeCachingPaused,
              resourceConditions().waitReason == nil else { return }
        let checkForWork = onlyIfNeeded && !manual && !retryFailed && !hasManualPlaceCacheIntent(namespace: scope.cacheNamespace)
        let run = UUID()
        placeRunID = run
        placesAreRunning = !checkForWork && locations.automaticCachingAllowed
        placeTask = Task { [weak self] in
            guard let self, placeRunID == run, self.scope == scope, !Task.isCancelled else { return }
            let completionAllowed: @MainActor () -> Bool = { [weak self] in self?.placeCacheMetadataReady == true }
            if checkForWork {
                let settingsRevision = locations.revision
                let idleRevision = await locations.idleCacheRevision(completionAllowed: completionAllowed)
                guard placeRunID == run, self.scope == scope, !Task.isCancelled else { return }
                if let idleRevision, idleRevision == locations.cachedMetadataRevision, settingsRevision == locations.revision {
                    placeTask = nil
                    return
                }
                placesAreRunning = locations.automaticCachingAllowed
            }
            await transfers?.setEnabled(true, lane: "places", namespace: scope.cacheNamespace)
            guard placeRunID == run, self.scope == scope, !Task.isCancelled, !placeCachingPaused else { return }
            var resetFailures = retryFailed
            while !Task.isCancelled {
                let checkedRevision = await locations.refreshCachedPlaces(retryFailed: resetFailures, completionAllowed: completionAllowed) { [weak self] in
                    guard let self else { return false }
                    return placeRunID == run && self.scope == scope && !placeCachingPaused
                        && resourceConditions().waitReason == nil
                }
                resetFailures = false
                guard placeRunID == run, self.scope == scope else { return }
                guard !placeCachingPaused, resourceConditions().waitReason == nil,
                      locations.automaticCachingAllowed, locations.lastStorageError == nil,
                      let checkedRevision, checkedRevision != locations.cachedMetadataRevision else { break }
            }
            guard placeRunID == run else { return }
            placeTask = nil
            placesAreRunning = false
            if !locations.automaticCachingAllowed || (placeCacheMetadataReady && locations.progress.pending == 0
                && locations.progress.failed == 0 && locations.lastStorageError == nil)
            {
                preferences.removeObject(forKey: "library-transfer-place-intent-\(scope.cacheNamespace)")
            }
            if let report = try? await store.storageReport(scope: scope), self.scope == scope {
                storageReport = report
            }
        }
    }

    nonisolated static func shouldYieldToBrowsing(thermal: ProcessInfo.ThermalState, visibleDemand: Int, idleSeconds: TimeInterval) -> Bool {
        visibleDemand > 0 || idleSeconds < (thermal == .nominal ? 2 : 6)
    }

    /// 缩略图每批最多六项，详情仍为四项。未知电源按电池处理，轻微升温时按原速率限流。
    nonisolated static func automaticCacheDelay(externalPower: Bool, thermal: ProcessInfo.ThermalState,
                                                visibleDemand: Int, idleSeconds: TimeInterval, afterBatch: Bool,
                                                foregroundSeconds: TimeInterval = 0, thumbnailsOnly: Bool = false) -> Duration
    {
        if shouldYieldToBrowsing(thermal: thermal, visibleDemand: visibleDemand, idleSeconds: idleSeconds) {
            return .seconds(2)
        }
        guard afterBatch else { return .zero }
        if thumbnailsOnly {
            if thermal == .nominal {
                return externalPower ? .zero : .milliseconds(40)
            }
            return !externalPower && min(foregroundSeconds, idleSeconds) >= 30 ? .milliseconds(7500) : .seconds(3)
        }
        // 首批预热与近期滑动沿用原节奏。前台长时间静置且未接电时降低远端补齐频率。
        if !externalPower, min(foregroundSeconds, idleSeconds) >= 30 {
            return thermal == .nominal ? .seconds(3) : .seconds(5)
        }
        guard thermal == .nominal else { return .seconds(2) }
        return externalPower ? .milliseconds(250) : .seconds(1)
    }

    @ObservationIgnored private var lastCacheDiagnostic = ""
    @ObservationIgnored private var lastCacheSample = Date.distantPast

    // 仅在状态变化或已有进度回调中更新一个本机快照。无轮询、网络、账号或媒体标识。
    private func traceCache(_ stage: String) {
        let now = Date()
        if stage == lastCacheDiagnostic, now.timeIntervalSince(lastCacheSample) < 30 { return }
        lastCacheSample = now
        lastCacheDiagnostic = stage
        let conditions = resourceConditions()
        let sample: [String: Any] = [
            "stage": stage, "at": now, "thermal": conditions.thermalState.rawValue,
            "lowPower": conditions.lowPowerMode, "foreground": UIApplication.shared.applicationState == .active,
            "visible": media?.thumbnailEngine.visibleDemand ?? 0, "processed": thumbnailWarmingProcessedCount,
        ]
        preferences.set(sample, forKey: "thumbnail-sync-state")
        #if DEBUG
            if ProcessInfo.processInfo.arguments.contains("-thumbnail-sync-diagnostics") {
                preferences.set(["stage": stage, "at": now, "images": thumbnailWarmingThumbnailCount,
                                 "metadata": thumbnailWarmingMetadataCount, "total": indexedAssetCount] as [String: Any],
                                forKey: "thumbnail-sync-debug")
            }
        #endif
    }

    private func waitForAutomaticCache(run: UInt64, afterBatch: Bool, thumbnailsOnly: Bool = false) async throws {
        var needsInterval = afterBatch
        while true {
            try Task.checkCancellation()
            guard warmingRunID == run else { throw CancellationError() }
            let conditions = resourceConditions()
            if conditions.waitReason != nil {
                resourceConditionsChanged(isAppActive: true)
                throw CancellationError()
            }
            let power = UIDevice.current.batteryState
            let foregroundSeconds = if media?.galleryIsActive == true, timelineWindows[.photos] != nil, let thumbnailWarmingStartedAt {
                Date().timeIntervalSince(thumbnailWarmingStartedAt)
            } else {
                TimeInterval.zero
            }
            let delay = Self.automaticCacheDelay(externalPower: power == .charging || power == .full,
                                                 thermal: conditions.thermalState, visibleDemand: media?.thumbnailEngine.visibleDemand ?? 0,
                                                 idleSeconds: CACurrentMediaTime() - (media?.lastTimelineMovement ?? -.infinity),
                                                 afterBatch: needsInterval, foregroundSeconds: foregroundSeconds, thumbnailsOnly: thumbnailsOnly)
            if delay > .zero, !needsInterval {
                traceCache((media?.thumbnailEngine.visibleDemand ?? 0) > 0 ? "visible" : "scroll")
            } else if delay == .zero, lastCacheDiagnostic == "visible" || lastCacheDiagnostic == "scroll" {
                traceCache("resumed")
            }
            guard delay > .zero else { return }
            try await Task.sleep(for: delay)
            needsInterval = false
        }
    }

    private func warmThumbnails(manual: Bool = false, rebuild: Bool = false, resetTransfers: Bool = false) {
        refreshPlaces(onlyIfNeeded: true)
        guard !backgroundRefreshOnly, warmingTask == nil, thumbnailWarmingEnabled || manual, !thumbnailWarmingPaused else { return }
        let continuesRun = !resetTransfers && pendingThumbnailRequest != nil
            && activeThumbnailRequest?.rebuild == rebuild && thumbnailWarmingStartedAt != nil
        if manual {
            pendingThumbnailRequest = ThumbnailRequest(manual: true, rebuild: rebuild)
            if let scope {
                preferences.set(rebuild ? "rebuild" : "sync", forKey: "library-transfer-cache-intent-\(scope.cacheNamespace)")
            }
        }
        let conditions = resourceConditions()
        if let reason = conditions.waitReason {
            thumbnailWarmingWaitingReason = reason
            thumbnailWarmingThermalState = reason == .lowPowerMode ? nil : conditions.thermalState
            thumbnailWarmingStatus = .waiting
            traceCache(reason.rawValue)
            Self.logger.info("Thumbnail warming deferred reason=\(reason.rawValue, privacy: .public)")
            return
        }
        thumbnailWarmingThermalState = nil
        guard let scope, let endpoint, let accessToken else {
            thumbnailWarmingWaitingReason = .session
            thumbnailWarmingStatus = .waiting
            traceCache("session")
            Self.logger.info("Thumbnail warming deferred reason=session-unavailable")
            return
        }
        thumbnailWarmingWaitingReason = nil
        activeThumbnailRequest = ThumbnailRequest(manual: manual, rebuild: rebuild)
        pendingThumbnailRequest = nil
        warmingRunID &+= 1
        let currentWarmingRunID = warmingRunID
        thumbnailWarmingStatus = .warming
        traceCache("start")
        // Keep the last committed inventory visible while the next window
        // restores its snapshot. Continuation is still the same cache operation.
        warmingProcessedOffset = continuesRun ? thumbnailWarmingProcessedCount : 0
        if !continuesRun {
            thumbnailWarmingStartedAt = Date()
            thumbnailWarmingProcessedCount = 0
            thumbnailWarmingPendingCount = 0
        }
        thumbnailWarmingCompletedElapsed = nil
        thumbnailWarmingFailures = []
        thumbnailWarmingFailedAt = nil
        #if DEBUG
            lastWarmingLoggedMilestone = -1
            lastWarmingLoggedAt = .distantPast
        #endif
        lastLiveStorageReportAt = .distantPast
        let runStartedAt = thumbnailWarmingStartedAt ?? Date()
        let cache = thumbnailCache
        let store = store
        warmingTask = Task(priority: .utility) { [weak self] in
            guard let self, currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
            let startedAt = runStartedAt
            let automatic = !manual && !rebuild
            let monitor = automatic && !UIDevice.current.isBatteryMonitoringEnabled
            if monitor {
                UIDevice.current.isBatteryMonitoringEnabled = true
            }
            defer {
                if monitor {
                    UIDevice.current.isBatteryMonitoringEnabled = false
                }
            }
            let pacing: LibraryThumbnailCache.AutomaticPacing = { [weak self] afterBatch in
                guard let self else { throw CancellationError() }
                try await waitForAutomaticCache(run: currentWarmingRunID, afterBatch: afterBatch)
            }
            var readingGeneration: Int64?
            do {
                if automatic {
                    // 增量换代后沿用上一轮的启动时间。继续遵守滑动、可见请求、低电量和温控让行。
                    if timelineWindows[.photos] != nil {
                        let remaining = 3 - max(0, Date().timeIntervalSince(runStartedAt))
                        if remaining > 0 { try await Task.sleep(for: .seconds(remaining)) }
                    }
                    try await pacing(false)
                }
                if resetTransfers {
                    await transfers?.invalidate(namespace: scope.cacheNamespace, lane: "cache")
                }
                await transfers?.setAssetCacheEnabled(true, namespace: scope.cacheNamespace)
                let progress: @Sendable (LibraryThumbnailCache.WarmProgress) async -> Void = { [weak self] progress in
                    await self?.publishThumbnailWarmingProgress(
                        progress,
                        warmingRunID: currentWarmingRunID
                    )
                }
                let finalProgress: LibraryThumbnailCache.WarmProgress
                let state = try await store.syncState(scope: scope)
                let paged = !rebuild && state.acceptedGeneration != nil && state.indexedAssetCount > 0
                if paged, let generation = state.acceptedGeneration {
                    traceCache("images")
                    readingGeneration = generation
                    // 两轮各自保存资产 ID。增量换代后按当前排序定位，锚点消失时从头核对。
                    let imageKey = "library-thumbnail-cursor-\(scope.cacheNamespace)"
                    let publish: LibraryThumbnailCache.ThumbnailPublication = { [weak self] files in
                        guard let self, warmingRunID == currentWarmingRunID, self.scope == scope, !Task.isCancelled else { return }
                        media?.registerWarmedThumbnails(files, replacing: false)
                    }
                    // 分页之间可被系统终止。第二轮持久标记确保重启后不会反复跳过同一批已关联项目。
                    let inclusiveKey = "library-thumbnail-inclusive-" + scope.cacheNamespace
                    let linkedPhotos: LibraryThumbnailCache.LinkedPhotos = { [weak self] candidates in
                        guard let self, self.warmingRunID == currentWarmingRunID, self.scope == scope,
                              let media = self.media, media.scope == scope else { return [] }
                        let matches = media.localMediaMatches
                        return Set(candidates.compactMap { asset in
                            matches.hasLocalPhotoIdentity(assetID: asset.id, revision: asset.updatedAt) ? asset.id : nil
                        })
                    }
                    @MainActor func imagePass(linked: LibraryThumbnailCache.LinkedPhotos?) async throws -> LibraryThumbnailCache.WarmProgress {
                        try await cache.warmPages(
                            database: store, scope: scope, generation: generation, total: state.indexedAssetCount,
                            endpoint: endpoint, accessToken: accessToken, resumeAfter: preferences.string(forKey: imageKey),
                            thumbnailsOnly: true, automaticPacing: { [weak self] afterBatch in
                                guard let self else { throw CancellationError() }
                                if automatic {
                                    try await waitForAutomaticCache(run: currentWarmingRunID, afterBatch: afterBatch, thumbnailsOnly: true)
                                }
                            }, publish: publish, linkedPhotos: linked, priorityIDs: { [weak self] in
                                guard let self, self.warmingRunID == currentWarmingRunID else { return [] }
                                return await self.albumIndex.priorityIDs(account: scope, run: currentWarmingRunID)
                            }, checkpoint: { [weak self] id in
                                await self?.checkpointCache(id, key: imageKey, run: currentWarmingRunID)
                            }, progress: progress
                        )
                    }
                    let preferGaps = automatic && media != nil && !preferences.bool(forKey: inclusiveKey)
                    var imageResult = try await imagePass(linked: preferGaps ? linkedPhotos : nil)
                    guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                    if imageResult.deferredThumbnails > 0 {
                        traceCache("remainingImages")
                        preferences.set(true, forKey: inclusiveKey)
                        warmingProcessedOffset += imageResult.processedCount
                        imageResult = try await imagePass(linked: nil)
                        guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                    }
                    preferences.removeObject(forKey: inclusiveKey)
                    let images = imageResult
                    if images.cachedCount == state.indexedAssetCount {
                        finalProgress = images
                    } else {
                        traceCache("metadata")
                        let key = "library-cache-cursor-\(scope.cacheNamespace)"
                        let cursor = preferences.string(forKey: key) ?? (preferences.dictionary(forKey: key)?["id"] as? String)
                        finalProgress = try await cache.warmPages(
                            database: store, scope: scope, generation: generation, total: state.indexedAssetCount,
                            endpoint: endpoint, accessToken: accessToken, resumeAfter: cursor,
                            automaticPacing: { afterBatch in
                                if automatic { try await pacing(afterBatch) }
                            }, publish: publish, checkpoint: { [weak self] id in
                                await self?.checkpointCache(id, key: key, run: currentWarmingRunID)
                            }, progress: { partial in
                                await progress(.init(processedCount: images.processedCount + partial.processedCount,
                                                     pendingCount: images.processedCount + partial.pendingCount,
                                                     cachedCount: max(images.cachedCount, partial.cachedCount),
                                                     thumbnailCachedCount: max(images.thumbnailCachedCount, partial.thumbnailCachedCount),
                                                     metadataCachedCount: max(images.metadataCachedCount, partial.metadataCachedCount),
                                                     cachedBytes: max(images.cachedBytes, partial.cachedBytes),
                                                     eligibleCount: partial.eligibleCount, failures: partial.failures))
                            }
                        )
                    }
                } else {
                    guard let snapshot = try await store.snapshot(scope: scope) else {
                        guard currentWarmingRunID == warmingRunID, !Task.isCancelled else { return }
                        pendingThumbnailRequest = activeThumbnailRequest
                        thumbnailWarmingWaitingReason = .index
                        thumbnailWarmingStatus = .waiting
                        traceCache("index")
                        Self.logger.info("Thumbnail warming deferred reason=index-unavailable")
                        if currentWarmingRunID == warmingRunID {
                            warmingTask = nil
                        }
                        return
                    }
                    guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                    if !continuesRun || preparedCacheGeneration != snapshot.generation {
                        try await cache.reconcile(scope: scope)
                        guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                        if let media {
                            let thumbnails = try await cache.availableThumbnails(scope: scope)
                            guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                            media.registerWarmedThumbnails(thumbnails)
                        }
                        preparedCacheGeneration = snapshot.generation
                        Self.logger.info("Cache inventory prepared generation=\(snapshot.generation)")
                    } else if let media {
                        let thumbnails = await cache.indexedThumbnails(from: snapshot, scope: scope)
                        guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                        media.registerWarmedThumbnails(thumbnails)
                        Self.logger.info("Cache inventory continuation reused generation=\(snapshot.generation)")
                    }
                    Self.logger.info(
                        "Offline asset caching started eligible=\(snapshot.assets.count) workers=2"
                    )
                    if rebuild {
                        Self.logger.info("Thumbnail cache rebuild started")
                        finalProgress = try await cache.rebuild(
                            assets: snapshot.assets,
                            scope: scope,
                            endpoint: endpoint,
                            accessToken: accessToken,
                            progress: progress
                        )
                    } else {
                        finalProgress = try await cache.warm(
                            assets: snapshot.assets,
                            scope: scope,
                            endpoint: endpoint,
                            accessToken: accessToken,
                            automaticPacing: automatic ? pacing : nil,
                            progress: progress
                        )
                    }
                    guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                }
                let completedReport = try await store.storageReport(scope: scope)
                guard currentWarmingRunID == warmingRunID, !Task.isCancelled else { return }
                storageReport = completedReport
                thumbnailWarmingCompletedElapsed = Date().timeIntervalSince(startedAt)
                let unavailableCount = finalProgress.eligibleCount - finalProgress.cachedCount
                thumbnailWarmingFailures = finalProgress.failures
                let completedAt = Date()
                await recordCacheSync(at: completedAt, scope: scope)
                guard currentWarmingRunID == warmingRunID, !Task.isCancelled else { return }
                traceCache(unavailableCount == 0 ? "complete" : "incomplete")
                if unavailableCount == 0 {
                    await transfers?.finishCachePass(namespace: scope.cacheNamespace)
                    await locations?.reloadProgress()
                    guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                    preferences.removeObject(forKey: "library-transfer-cache-intent-\(scope.cacheNamespace)")
                    thumbnailWarmingStatus = thumbnailWarmingEnabled ? .upToDate : .off
                    thumbnailWarmingFailedAt = nil
                } else {
                    thumbnailWarmingStatus = .failed(
                        "\(unavailableCount.formatted()) failed"
                    )
                    thumbnailWarmingFailedAt = Date()
                }
                if !automatic, let media {
                    let thumbnails = try await cache.availableThumbnails(scope: scope)
                    guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                    media.registerWarmedThumbnails(thumbnails)
                }
                guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                Self.logger.info(
                    "Offline asset caching completed paired=\(finalProgress.cachedCount) thumbnails=\(finalProgress.thumbnailCachedCount) metadata=\(finalProgress.metadataCachedCount) eligible=\(finalProgress.eligibleCount) unavailable=\(unavailableCount) bytes=\(finalProgress.cachedBytes) elapsedMs=\(Self.elapsedMilliseconds(since: startedAt))"
                )
                refreshPlaces(onlyIfNeeded: true)
            } catch {
                if Task.isCancelled || error is CancellationError {
                    if currentWarmingRunID == warmingRunID, !Task.isCancelled {
                        thumbnailWarmingStatus = .waiting
                        thumbnailWarmingWaitingReason = .index
                        // 另一轮索引可能在旧缓存任务退出之前已经尝试过启动缓存。
                        // 只有确认已切换到新的有效快照时才接续，禁止对一般取消反复重试。
                        if automatic, let readingGeneration,
                           let latest = try? await store.syncState(scope: scope),
                           let next = latest.acceptedGeneration, next != readingGeneration, !latest.isPaused,
                           latest.indexedAssetCount > 0, currentWarmingRunID == warmingRunID,
                           self.scope == scope, !Task.isCancelled, !indexPaused, !backgroundRefreshOnly,
                           thumbnailWarmingEnabled, !thumbnailWarmingPaused, self.endpoint == endpoint,
                           self.accessToken == accessToken {
                            pendingThumbnailRequest = activeThumbnailRequest
                            warmingTask = nil
                            warmThumbnails()
                            return
                        }
                    }
                    Self.logger.info(
                        "Thumbnail warming cancelled elapsedMs=\(Self.elapsedMilliseconds(since: startedAt))"
                    )
                } else {
                    guard currentWarmingRunID == warmingRunID, self.scope == scope else { return }
                    if rebuild,
                       let snapshot = try? await store.snapshot(scope: scope),
                       let restoredProgress = try? await cache.cachedProgress(
                           assets: snapshot.assets,
                           scope: scope
                       )
                    {
                        guard currentWarmingRunID == warmingRunID, !Task.isCancelled, self.scope == scope else { return }
                        applyThumbnailWarmingProgress(restoredProgress)
                    }
                    if currentWarmingRunID == warmingRunID {
                        let failedAt = Date()
                        thumbnailWarmingCompletedElapsed = Date().timeIntervalSince(startedAt)
                        thumbnailWarmingStatus = .failed(
                            "Failed: \(Self.message(for: error))"
                        )
                        thumbnailWarmingFailedAt = failedAt
                        traceCache("failed")
                        await recordCacheSync(at: failedAt, scope: scope)
                    }
                    Self.logger.error(
                        "Thumbnail warming failed elapsedMs=\(Self.elapsedMilliseconds(since: startedAt)) error=\(Self.message(for: error), privacy: .public)"
                    )
                }
            }
            if currentWarmingRunID == warmingRunID {
                warmingTask = nil
            }
        }
    }

    private func checkpointCache(_ id: String?, key: String, run: UInt64) {
        guard warmingRunID == run, !Task.isCancelled else { return }
        if let id {
            preferences.set(id, forKey: key)
        } else {
            preferences.removeObject(forKey: key)
        }
    }

    private func cancelThumbnailWarming(reason: String) {
        warmingRunID &+= 1
        guard let warmingTask else {
            if thumbnailWarmingPaused {
                thumbnailWarmingStatus = .paused
            } else if thumbnailWarmingEnabled, thumbnailWarmingStatus != .upToDate {
                if case .failed = thumbnailWarmingStatus {
                    return
                }
                thumbnailWarmingStatus = .waiting
            }
            return
        }
        thumbnailWarmingCompletedElapsed = thumbnailWarmingStartedAt.map {
            Date().timeIntervalSince($0)
        }
        if reason == "suspended" || reason == "index-changed" {
            pendingThumbnailRequest = activeThumbnailRequest
        }
        traceCache(reason)
        warmingTask.cancel()
        self.warmingTask = nil
        thumbnailWarmingStatus = thumbnailWarmingEnabled ? (thumbnailWarmingPaused ? .paused : .waiting) : .off
        Self.logger.info(
            "Thumbnail warming cancellation requested reason=\(reason, privacy: .public)"
        )
    }

    private func resumeThumbnailWarming() {
        if thumbnailWarmingPaused, let elapsed = thumbnailWarmingCompletedElapsed {
            thumbnailWarmingStartedAt = Date().addingTimeInterval(-elapsed)
        }
        thumbnailWarmingPaused = false
        thumbnailWarmingThermalState = nil
        saveCachePreferences()
    }

    private func publishThumbnailWarmingProgress(
        _ progress: LibraryThumbnailCache.WarmProgress,
        warmingRunID: UInt64
    ) async {
        guard warmingRunID == self.warmingRunID else { return }
        let metadataChanged = progress.metadataCachedCount != thumbnailWarmingMetadataCount
        applyThumbnailWarmingProgress(progress, updateWorkSample: true)
        if progress.processedCount > 0 { traceCache("committing") }
        if metadataChanged {
            // Progress is coalesced by the cache worker. Schedule place work
            // alongside it without awaiting any Photon network requests.
            locations?.cachedMetadataDidChange()
            refreshPlaces()
        }
        // 缓存进度已由批次实时提供。分页自动补齐只偶尔统计整个衍生文件表，完成时仍精确核对。
        let automaticWindow = activeThumbnailRequest?.manual == false && activeThumbnailRequest?.rebuild == false && timelineWindows[.photos] != nil
        let reportInterval: TimeInterval = automaticWindow ? 60 : 5
        if Date().timeIntervalSince(lastLiveStorageReportAt) >= reportInterval, let expectedScope = scope {
            lastLiveStorageReportAt = Date()
            let report = try? await store.storageReport(scope: expectedScope)
            guard warmingRunID == self.warmingRunID, scope == expectedScope, !Task.isCancelled else { return }
            if let report {
                storageReport = report
            }
        }
        #if DEBUG
            let percentage = progress.eligibleCount == 0
                ? 100
                : Int((Double(progress.cachedCount) / Double(progress.eligibleCount) * 100).rounded())
            let milestone = percentage / 5
            let now = Date()
            guard milestone != lastWarmingLoggedMilestone || progress.processedCount == progress.pendingCount
                || now.timeIntervalSince(lastWarmingLoggedAt) >= 5
            else {
                return
            }
            lastWarmingLoggedMilestone = milestone
            lastWarmingLoggedAt = now
            let context = LibraryTransferQueue.diagnosticContext()
            Self.logger.info(
                "Offline asset caching progress \(context, privacy: .public) paired=\(progress.cachedCount) thumbnails=\(progress.thumbnailCachedCount) metadata=\(progress.metadataCachedCount) eligible=\(progress.eligibleCount) bytes=\(progress.cachedBytes) processed=\(progress.processedCount) pending=\(progress.pendingCount) percent=\(percentage)"
            )
        #endif
    }

    private func applyThumbnailWarmingProgress(_ progress: LibraryThumbnailCache.WarmProgress, updateWorkSample: Bool = false) {
        thumbnailWarmingCachedCount = progress.cachedCount
        thumbnailWarmingThumbnailCount = progress.thumbnailCachedCount
        thumbnailWarmingMetadataCount = progress.metadataCachedCount
        thumbnailWarmingCachedBytes = progress.cachedBytes
        thumbnailWarmingEligibleCount = progress.eligibleCount
        if updateWorkSample {
            thumbnailWarmingProcessedCount = warmingProcessedOffset + progress.processedCount
            thumbnailWarmingPendingCount = warmingProcessedOffset + progress.pendingCount
        }
        if !progress.failures.isEmpty {
            thumbnailWarmingFailures = progress.failures
        }
    }

    private func recordIndexSync(at date: Date, scope expectedScope: MediaAccountScope, refreshStatistics: Bool = true) async {
        guard scope == expectedScope else { return }
        lastUpdatedAt = date
        do {
            try await store.recordIndexDate(date, scope: expectedScope, refreshStatistics: refreshStatistics)
        } catch {
            Self.logger.error(
                "Failed to persist index sync time error=\(Self.message(for: error), privacy: .public)"
            )
        }
    }

    private func successKey(_ scope: MediaAccountScope) -> String {
        "library-index-last-success-\(scope.cacheNamespace)"
    }

    private func saveDisplaySummary() {
        guard let scope else { return }
        LibraryIndexSummaryCache(indexed: indexedAssetCount, photos: indexedPhotoCount, videos: indexedVideoCount,
                                 expected: expectedAssetCount, updatedAt: lastUpdatedAt)
            .save(to: preferences, namespace: scope.cacheNamespace)
    }

    private func recordCacheSync(at date: Date, scope expectedScope: MediaAccountScope) async {
        guard scope == expectedScope else { return }
        thumbnailWarmingLastUpdatedAt = date
        do {
            try await store.setLastCacheSyncAt(date, scope: expectedScope)
        } catch {
            Self.logger.error(
                "Failed to persist cache sync time error=\(Self.message(for: error), privacy: .public)"
            )
        }
    }

    private func publish(_ result: LibraryIndexSyncResult, force: Bool) {
        acceptedPartnerTimelinePolicy = result.appliedPartnerPolicy
        if !force {
            let context = LibraryTransferQueue.diagnosticContext()
            Self.logger.info(
                "Library index generation accepted \(context, privacy: .public) mode=\(Self.label(for: result.mode), privacy: .public) generation=\(result.generation) indexed=\(result.indexedAssetCount) expected=\(result.expectedAssetCount) hasMoreHistory=\(result.hasMoreHistory) prunedGenerations=\(result.cleanup.removedGenerations) prunedAssets=\(result.cleanup.removedAssetRows) prunedGroups=\(result.cleanup.removedGroupRows)"
            )
            if !result.removedBucketKeys.isEmpty {
                Self.logger.notice(
                    "Library index retired absent server buckets generation=\(result.generation) buckets=\(result.removedBucketKeys.joined(separator: ","), privacy: .public) removedAssets=\(result.removedBucketAssetCount)"
                )
            }
            if result.isComplete, result.indexedAssetCount != result.expectedAssetCount {
                Self.logger.notice(
                    "Library index count mismatch generation=\(result.generation) indexed=\(result.indexedAssetCount) expected=\(result.expectedAssetCount)"
                )
            }
        }
        let now = Date()
        guard force || now.timeIntervalSince(lastPublishedAt) >= 1 else { return }
        indexedAssetCount = result.indexedAssetCount
        indexedPhotoCount = result.indexedPhotoCount
        indexedVideoCount = result.indexedVideoCount
        expectedAssetCount = result.expectedAssetCount
        lastPublishedAt = now
        saveDisplaySummary()
    }

    private func publish(_ progress: LibraryIndexProgress, expectedRunID: UInt64) {
        guard expectedRunID == runID, status == .indexing else { return }
        let now = Date()
        guard now.timeIntervalSince(lastPublishedAt) >= 1 else { return }
        indexedAssetCount = progress.indexedAssetCount
        indexedPhotoCount = progress.indexedPhotoCount
        indexedVideoCount = progress.indexedVideoCount
        expectedAssetCount = progress.expectedAssetCount
        lastPublishedAt = now
    }

    private nonisolated static func label(for mode: LibraryIndexSyncMode) -> String {
        switch mode {
        case .recent: "recent"
        case .historical: "historical"
        case .incremental: "incremental"
        case .fullReconciliation: "rebuild"
        }
    }

    private nonisolated static func label(for thermalState: ProcessInfo.ThermalState) -> String {
        switch thermalState {
        case .nominal: "nominal"
        case .fair: "fair"
        case .serious: "serious"
        case .critical: "critical"
        @unknown default: "unknown"
        }
    }

    private nonisolated static func elapsedMilliseconds(since date: Date) -> Int {
        max(0, Int(Date().timeIntervalSince(date) * 1000))
    }

    private static func message(for error: Error) -> String {
        if let localized = error as? LocalizedError, let description = localized.errorDescription {
            return description
        }
        return String(describing: error)
    }
}
