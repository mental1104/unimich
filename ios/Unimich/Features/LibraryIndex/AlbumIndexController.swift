import Foundation
import Observation
import OSLog

/// Album metadata shares the account database and transfer queue, never a media cache.
@MainActor @Observable
final class AlbumIndexController {
    private static let logger = Logger(subsystem: "io.github.ender-wang.Remmich", category: "AlbumIndex")
    private(set) var status: LibraryIndexController.Status = .idle
    private(set) var albumCount = 0
    private(set) var indexedAlbumCount = 0
    private(set) var membershipCount = 0
    private(set) var totalItemCount = 0
    private(set) var processedItemCount = 0
    private(set) var currentAlbum: String?
    private(set) var currentAlbumItemCount: Int?
    private(set) var storageStatistics: FeatureIndexStorage?
    private(set) var failures: [String] = []
    private(set) var lastUpdatedAt: Date?
    private(set) var isPaused = false
    private var startedAt: Date?
    private var completedElapsed: TimeInterval?
    private let source: (any AlbumReading & TimelineReading)?
    private let store: any AlbumCatalogStoring
    private let transfers: LibraryTransferQueue?
    private let preferences: UserDefaults
    private var scope: MediaAccountScope?
    private var task: Task<Void, Never>?
    var syncCovers: ((MediaAccountScope, [String]) async -> Void)?
    weak var localSearch: LocalSearchController?
    var sharedMonthsChanged: ((MediaAccountScope, Set<String>) -> Void)?
    private(set) var publication = 0
    private(set) var pendingRules = 0
    private(set) var sharedCount = 0
    private var generation = 0

    init(source: (any AlbumReading & TimelineReading)?, store: any AlbumCatalogStoring,
         transfers: LibraryTransferQueue?, preferences: UserDefaults)
    {
        self.source = source
        self.store = store
        self.transfers = transfers
        self.preferences = preferences
    }

    var isRunning: Bool {
        task != nil
    }

    var automaticWorkEnabled: Bool {
        source != nil && !isPaused
    }

    var fractionCompleted: Double {
        albumCount > 0 ? Double(indexedAlbumCount) / Double(albumCount) : 0
    }

    var diagnostics: String? {
        failures.isEmpty ? nil : failures.joined(separator: "\n")
    }

    func elapsed(at date: Date) -> TimeInterval? {
        startedAt.map { max(0, date.timeIntervalSince($0)) } ?? completedElapsed
    }

    func estimatedRemaining(at date: Date) -> TimeInterval? {
        guard status == .indexing, currentAlbum != nil, processedItemCount > 0, processedItemCount < totalItemCount,
              let elapsed = elapsed(at: date) else { return nil }
        return elapsed * Double(totalItemCount - processedItemCount) / Double(processedItemCount)
    }

    func configure(scope: MediaAccountScope) {
        guard self.scope != scope else { return }
        suspend()
        self.scope = scope
        viewedIDs = []
        servicedRun = nil
        pendingRules = 0
        sharedCount = 0
        albumCount = 0
        indexedAlbumCount = 0
        membershipCount = 0
        totalItemCount = 0
        processedItemCount = 0
        storageStatistics = nil
        completedElapsed = preferences.object(forKey: elapsedKey(scope)) as? Double
        failures = []
        isPaused = preferences.bool(forKey: pauseKey(scope))
        lastUpdatedAt = preferences.object(forKey: successKey(scope)) as? Date
        status = isPaused ? .paused : .idle
    }

    func applyStorageStatistics(_ statistics: FeatureIndexStorage?, scope expectedScope: MediaAccountScope) {
        guard scope == expectedScope else { return }
        if let statistics, let current = storageStatistics, statistics.measuredAt < current.measuredAt {
            return
        }
        storageStatistics = statistics
    }

    func restore() async {
        guard let scope, task == nil else { return }
        let request = generation
        do {
            let statistics = try? await store.albumStorageStatistics(scope: scope, refresh: false)
            guard self.scope == scope, generation == request, task == nil else { return }
            applyStorageStatistics(statistics, scope: scope)
            let count = try await (store as? SQLiteLibraryIndexStore)?.sharedIndexCount(scope: scope)
            let summary = try await store.albumIndexSummary(scope: scope)
            guard !Task.isCancelled, self.scope == scope, generation == request, task == nil else { return }
            sharedCount = count ?? 0
            guard let summary else {
                lastUpdatedAt = nil
                completedElapsed = nil
                preferences.removeObject(forKey: successKey(scope))
                preferences.removeObject(forKey: elapsedKey(scope))
                return
            }
            albumCount = summary.albumCount
            indexedAlbumCount = summary.indexedAlbumCount
            membershipCount = summary.membershipCount
            totalItemCount = summary.totalItemCount
            processedItemCount = summary.membershipCount
            let complete = lastUpdatedAt != nil && indexedAlbumCount == albumCount && summary.groupsPrepared
            status = isPaused ? .paused : complete ? .upToDate : .idle
        } catch {
            guard self.scope == scope, generation == request else { return }
            failures = [error.localizedDescription]
        }
    }

    // 浏览仅更新本地提示。只有已启动的离线同步可以消费，每轮相同页只处理一次。
    @ObservationIgnored private var viewedIDs: [String] = []
    @ObservationIgnored private var servicedRun: UInt64?

    func notePage(_ ids: [String], account: MediaAccountScope) {
        guard scope == account, !ids.isEmpty else { return }
        let page = Array(ids.prefix(240))
        guard page != viewedIDs else { return }
        viewedIDs = page
        servicedRun = nil
    }

    func priorityIDs(account: MediaAccountScope, run: UInt64) async -> [String] {
        guard scope == account, !isPaused, servicedRun != run else { return [] }
        servicedRun = run
        if !viewedIDs.isEmpty { return viewedIDs }
        // 重启后从本机目录恢复上次浏览的首屏，不等待下一次目录同步。
        guard let id = preferences.string(forKey: "album-thumbnail-priority-" + account.cacheNamespace),
              let local = store as? SQLiteLibraryIndexStore,
              let directory = try? await local.collectionPayload(SmartAlbumCatalog.self, key: "smart-directory", scope: account),
              let rule = directory.rules.first(where: { $0.id == id }) else { return [] }
        let assets: [TimelineAssetSummary]
        if let page = try? await localSearch?.smartPage(rule, cursor: nil, account: account) {
            assets = page.assets
        } else {
            assets = (try? await local.smartPage(rule, offset: 0, scope: account))?.assets ?? []
        }
        guard scope == account, !isPaused, servicedRun == run, !Task.isCancelled else { return [] }
        return assets.map(\.id)
    }

    func noteViewed(_ rule: SmartAlbumRule, account: MediaAccountScope) {
        guard scope == account else { return }
        preferences.set(rule.id, forKey: "album-thumbnail-priority-" + account.cacheNamespace)
    }

    @ObservationIgnored var resourceConditions: () -> LibraryCacheResourceConditions = { .current }
    @ObservationIgnored private var automaticTask = false
    @ObservationIgnored private var deferredRebuild: Bool?

    func resourceConditionsChanged() {
        if resourceConditions().waitReason != nil {
            guard automaticTask, task != nil else { return }
            suspend()
            // Resume the existing pass without clearing its accepted pages.
            deferredRebuild = false
        } else if let deferredRebuild {
            start(rebuild: deferredRebuild, refreshDirectory: true)
        }
    }

    func start(automatic: Bool = true, rebuild: Bool = false, refreshDirectory: Bool = false) {
        guard let scope, let source, task == nil, !isPaused else { return }
        if automatic, !refreshDirectory, !rebuild, status == .upToDate, let lastUpdatedAt, Date().timeIntervalSince(lastUpdatedAt) < 900 {
            return
        }
        if automatic, resourceConditions().waitReason != nil {
            deferredRebuild = rebuild || deferredRebuild == true
            return
        }
        deferredRebuild = nil
        automaticTask = automatic
        generation &+= 1
        let request = generation
        status = .indexing
        startedAt = .now
        completedElapsed = nil
        failures = []
        Self.logger.info("Album index pass started rebuild=\(rebuild)")
        task = Task { [weak self] in
            guard let self else { return }
            defer {
                if self.generation == request {
                    self.completedElapsed = self.elapsed(at: .now)
                    self.startedAt = nil
                    self.task = nil
                    self.currentAlbum = nil
                    self.currentAlbumItemCount = nil
                }
            }
            do {
                await transfers?.finishAlbumIndexPass(namespace: scope.cacheNamespace)
                let repository = source as? ImmichTimelineRepository
                let albums = if let repository { try await repository.foregroundAlbums() } else { try await source.albums() }
                try Task.checkCancellation()
                guard self.scope == scope, generation == request else { return }
                try await store.saveAlbumList(albums, scope: scope)
                publication &+= 1
                var rules: [SmartAlbumRule] = []
                var smartDirectory: SmartAlbumCatalog?
                var covers = Set(albums.compactMap(\.thumbnailAssetID))
                var requiredTags = Set<String>()
                if let local = store as? SQLiteLibraryIndexStore, let repository = source as? ImmichTimelineRepository {
                    do {
                        var directory = try await source.forkAlbumDirectory(partitionsOnly: false)
                        if directory != nil {
                            do {
                                let client = try await repository.collectionSyncClient(scope: scope)
                                directory?.cardOrder = try await client.albumCardOrder()
                            } catch {
                                try Task.checkCancellation()
                                let previous = try await local.collectionPayload(ForkAlbumDirectory.self, key: "album-directory", scope: scope)
                                directory?.cardOrder = previous?.cardOrder
                            }
                        }
                        try await repository.requireCollectionAccount(scope)
                        try Task.checkCancellation()
                        try await local.saveCollectionPayload(directory, key: "album-directory", scope: scope)
                    } catch {
                        try Task.checkCancellation()
                        failures.append("Album directory")
                    }
                    do {
                        let client = try await repository.collectionSyncClient(scope: scope)
                        let catalog = try await client.smartAlbumCatalog()
                        try await repository.requireCollectionAccount(scope)
                        try Task.checkCancellation()
                        smartDirectory = catalog
                        covers.formUnion(catalog.rules.compactMap(\.coverID))
                        // 无指定封面的规则仍会重算首项。未变的规则先把上次本地选图纳入首轮补图，
                        // 避免后续成员同步耗时较长或资源条件变化时一直缺图。
                        if let previous = try? await local.collectionPayload(SmartAlbumCatalog.self, key: "smart-directory", scope: scope) {
                            let known = Dictionary(previous.rules.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
                            for rule in catalog.rules where rule.coverID == nil {
                                if let old = known[rule.id], old.updatedAt == rule.updatedAt, old.conditions == rule.conditions,
                                   let id = old.coverID { covers.insert(id) }
                            }
                        }
                        let missing = try await local.saveSmartDirectory(catalog, scope: scope)
                        if let preferred = preferences.string(forKey: "album-thumbnail-priority-" + scope.cacheNamespace),
                           let rule = catalog.rules.first(where: { $0.id == preferred }) {
                            // 每轮优先前五页，限制额外下载量，余下交给原有全库缓存。
                            var cursor: String?
                            for _ in 0..<5 {
                                try Task.checkCancellation()
                                guard generation == request else { return }
                                let page: (assets: [TimelineAssetSummary], cursor: String?)?
                                if (try? LocalSmartAlbumFilter(rule)) != nil {
                                    page = try? await localSearch?.smartPage(rule, cursor: cursor, account: scope)
                                } else {
                                    page = try? await local.smartPage(rule, offset: Int(cursor ?? "0") ?? 0, scope: scope)
                                }
                                guard let page else { break }
                                covers.formUnion(page.assets.map(\.id))
                                cursor = page.cursor
                                if cursor == nil { break }
                            }
                        }
                        // 本机可执行的规则不再逐本下载成员。模型和编辑版本等外部结果仍在同步阶段原子发布。
                        let external = catalog.rules.filter { rule in
                            guard let filter = try? LocalSmartAlbumFilter(rule) else { return true }
                            requiredTags.formUnion(filter.tags)
                            return false
                        }
                        let missingIDs = Set(missing.map(\.id))
                        let pending = external.filter { missingIDs.contains($0.id) }
                        pendingRules = automatic ? pending.count : external.count
                        rules = automatic && !pending.isEmpty ? pending : external
                        if automatic, !rules.isEmpty {
                            let key = "smart-album-cursor-" + scope.cacheNamespace
                            let offset = preferences.integer(forKey: key) % rules.count
                            rules = Array(rules.dropFirst(offset)) + rules.prefix(offset)
                            preferences.set((offset + min(8, rules.count)) % rules.count, forKey: key)
                        }
                    } catch {
                        try Task.checkCancellation()
                        failures.append("Smart album directory")
                    }
                    guard generation == request else { return }
                    publication &+= 1
                }
                await syncCovers?(scope, Array(covers))
                try Task.checkCancellation()
                guard self.scope == scope, generation == request else { return }
                publication &+= 1
                albumCount = albums.count
                indexedAlbumCount = 0
                membershipCount = 0
                totalItemCount = albums.reduce(0) { $0 + $1.assetCount }
                processedItemCount = 0
                var reusedAlbums = 0
                var refreshedAlbums = 0
                for album in albums {
                    try Task.checkCancellation()
                    guard self.scope == scope, generation == request else { return }
                    currentAlbum = album.title
                    currentAlbumItemCount = album.assetCount
                    let processedBeforeAlbum = processedItemCount
                    do {
                        let saved = try await store.albumCatalog(scope: scope, albumID: album.id)
                        let catalog: AlbumCatalog
                        if !rebuild, let saved, saved.revision == album.catalogRevision {
                            catalog = try await saved.preparingGroups()
                            if saved.groupedCatalogs == nil {
                                try Task.checkCancellation()
                                guard generation == request else { return }
                                try await store.saveAlbumCatalog(catalog, scope: scope, albumID: album.id)
                            }
                            reusedAlbums += 1
                        } else {
                            let live: any TimelineReading = if let repository { try await repository.managementTimelineReader() } else { source }
                            let reader = AlbumTimelineReader(source: live, albumID: album.id, revision: album.catalogRevision) { [weak self] count in
                                guard let self, generation == request, self.scope == scope else { return }
                                processedItemCount = processedBeforeAlbum + count
                            }
                            let summaries = try await reader.bucketSummaries(query: .init())
                            let assets = await reader.completeCatalogAssets()
                            let groups = await reader.preparedGroupedCatalogs()
                            catalog = AlbumCatalog(summaries: summaries, assetsByBucket: assets,
                                                   revision: album.catalogRevision, fetchedAt: .now, groupedCatalogs: groups)
                            try Task.checkCancellation()
                            guard self.scope == scope, generation == request else { return }
                            try await store.saveAlbumCatalog(catalog, scope: scope, albumID: album.id)
                            refreshedAlbums += 1
                        }
                        try Task.checkCancellation()
                        guard generation == request else { return }
                        let actualCount = catalog.assetsByBucket.values.reduce(0) { $0 + $1.count }
                        indexedAlbumCount += 1
                        membershipCount += actualCount
                        processedItemCount = processedBeforeAlbum + actualCount
                    } catch {
                        try Task.checkCancellation()
                        guard generation == request else { return }
                        failures.append("\(album.title) [\(album.id)]: \(error.localizedDescription)")
                    }
                }
                guard generation == request else { return }
                publication &+= 1
                if let repository = source as? ImmichTimelineRepository, let local = store as? SQLiteLibraryIndexStore {
                    let client = try await repository.collectionSyncClient(scope: scope)
                    do {
                        let ids = try await local.sharedMemberIDs(scope: scope)
                        for offset in stride(from: 0, to: ids.count, by: 2000) {
                            try Task.checkCancellation()
                            let batch = Array(ids[offset ..< min(offset + 2000, ids.count)])
                            let rows = try await client.sharedIndex(batch)
                            try await repository.requireCollectionAccount(scope)
                            try Task.checkCancellation()
                            guard generation == request else { return }
                            try await local.saveSharedIndex(rows, requested: batch, scope: scope)
                        }
                        let count = try await local.sharedIndexCount(scope: scope)
                        guard generation == request else { return }
                        sharedCount = count
                        publication &+= 1
                    } catch {
                        try Task.checkCancellation()
                        failures.append("Shared metadata")
                    }
                    // 相簿可能晚于主时间线完成。即使本次撤销与新增相抵也需要再核对旧月。
                    if let sharedMonthsChanged {
                        let months = try await local.sharedTimelineChanges(scope: scope)
                        try Task.checkCancellation()
                        guard generation == request, self.scope == scope else { return }
                        if !months.isEmpty { sharedMonthsChanged(scope, months) }
                    }
                    // 自动同步分批填充，手动同步重算成员。完整读到末页才原子替换。
                    for rule in rules.prefix(automatic ? 8 : rules.count) {
                        try Task.checkCancellation()
                        currentAlbum = rule.name
                        do {
                            var members: [TimelineAssetSummary] = []
                            var seen = Set<String>(), cursors = Set<String>()
                            var cursor: String?
                            repeat {
                                let page = try await client.smartAlbumPage(rule, cursor: cursor)
                                try await repository.requireCollectionAccount(scope)
                                try Task.checkCancellation()
                                guard generation == request else { return }
                                members += page.assets.filter { seen.insert($0.id).inserted }
                                cursor = page.cursor
                                if let cursor {
                                    guard !page.assets.isEmpty, cursors.insert(cursor).inserted, cursors.count < 10000 else { throw TimelineReadError.invalidResponse }
                                }
                            } while cursor != nil
                            try await local.saveSmartMembers(members, rule: rule, scope: scope)
                            pendingRules = max(0, pendingRules - 1)
                        } catch {
                            try Task.checkCancellation()
                            failures.append("Smart album")
                        }
                    }
                    publication &+= 1
                }
                if automatic, !requiredTags.isEmpty {
                    try await localSearch?.fillMissingTags(requiredTags, account: scope)
                    try Task.checkCancellation()
                    guard generation == request else { return }
                }
                // 无指定封面时仅在本机快照选取首项，下一次同步以服务器指定的封面为准。
                if var catalog = smartDirectory, let local = store as? SQLiteLibraryIndexStore {
                    var extra = Set<String>()
                    for i in catalog.rules.indices where catalog.rules[i].coverID == nil {
                        try Task.checkCancellation()
                        guard generation == request else { return }
                        let rule = catalog.rules[i]
                        let first: String?
                        if (try? LocalSmartAlbumFilter(rule)) != nil {
                            first = try? await localSearch?.smartPage(rule, cursor: nil, account: scope).assets.first?.id
                        } else {
                            first = try? await local.smartPage(rule, offset: 0, scope: scope).assets.first?.id
                        }
                        if let first {
                            catalog.rules[i].coverID = first
                            extra.insert(first)
                        }
                    }
                    if !extra.isEmpty {
                        try Task.checkCancellation()
                        guard generation == request else { return }
                        try await local.saveCollectionPayload(catalog, key: "smart-directory", scope: scope)
                        await syncCovers?(scope, Array(extra.subtracting(covers)))
                        try Task.checkCancellation()
                        guard generation == request else { return }
                        publication &+= 1
                    }
                }
                let statistics = try? await store.albumStorageStatistics(scope: scope, refresh: true)
                guard generation == request else { return }
                applyStorageStatistics(statistics, scope: scope)
                completedElapsed = elapsed(at: .now)
                startedAt = nil
                if failures.isEmpty {
                    lastUpdatedAt = .now
                    preferences.set(lastUpdatedAt, forKey: successKey(scope))
                    preferences.set(completedElapsed, forKey: elapsedKey(scope))
                    status = .upToDate
                } else {
                    status = .failed("\(failures.count) album(s) could not be indexed.")
                }
                await transfers?.finishAlbumIndexPass(namespace: scope.cacheNamespace)
                let completedAlbums = indexedAlbumCount
                let totalAlbums = albumCount
                let memberships = membershipCount
                let failureCount = failures.count
                let reusedCount = reusedAlbums
                let refreshedCount = refreshedAlbums
                Self.logger.info("Album index pass finished albums=\(completedAlbums)/\(totalAlbums) memberships=\(memberships) reused=\(reusedCount) refreshed=\(refreshedCount) failures=\(failureCount)")
            } catch {
                guard generation == request, !Task.isCancelled else { return }
                failures = [error.localizedDescription]
                status = .failed(error.localizedDescription)
                Self.logger.error("Album index pass failed: \(error.localizedDescription, privacy: .public)")
            }
        }
    }

    func pause() {
        guard let scope else { return }
        isPaused = true
        preferences.set(true, forKey: pauseKey(scope))
        suspend()
        status = .paused
        let completedAlbums = indexedAlbumCount
        let totalAlbums = albumCount
        Self.logger.info("Album index paused albums=\(completedAlbums)/\(totalAlbums)")
    }

    func resume() {
        guard let scope else { return }
        isPaused = false
        preferences.set(false, forKey: pauseKey(scope))
        start(automatic: false)
    }

    func suspend() {
        deferredRebuild = nil
        automaticTask = false
        completedElapsed = elapsed(at: .now)
        startedAt = nil
        generation &+= 1
        task?.cancel()
        task = nil
        currentAlbum = nil
        currentAlbumItemCount = nil
        if status == .indexing {
            status = isPaused ? .paused : .idle
        }
    }

    func clear() {
        suspend()
        scope = nil
        viewedIDs = []
        servicedRun = nil
        sharedCount = 0
        albumCount = 0
        indexedAlbumCount = 0
        membershipCount = 0
        totalItemCount = 0
        processedItemCount = 0
        storageStatistics = nil
        completedElapsed = nil
        failures = []
        lastUpdatedAt = nil
        isPaused = false
        status = .idle
    }

    func finish() async -> Bool {
        await task?.value
        return !Task.isCancelled && deferredRebuild == nil && (source == nil || isPaused || status == .upToDate)
    }

    func removePreferences(namespace: String) {
        preferences.removeObject(forKey: LocalAlbumEdits.key(namespace))
        preferences.removeObject(forKey: "album-thumbnail-priority-" + namespace)
        preferences.removeObject(forKey: "smart-album-cursor-" + namespace)
        preferences.removeObject(forKey: "album-index-paused-\(namespace)")
        preferences.removeObject(forKey: "album-index-success-v6-\(namespace)")
        preferences.removeObject(forKey: "album-index-elapsed-\(namespace)")
    }

    private func pauseKey(_ scope: MediaAccountScope) -> String {
        "album-index-paused-\(scope.cacheNamespace)"
    }

    private func successKey(_ scope: MediaAccountScope) -> String {
        "album-index-success-v6-\(scope.cacheNamespace)"
    }

    private func elapsedKey(_ scope: MediaAccountScope) -> String {
        "album-index-elapsed-\(scope.cacheNamespace)"
    }
}
