import Foundation
import Observation
import OSLog

@MainActor @Observable
final class LibraryCollectionIndexController {
    private nonisolated static let logger = Logger(subsystem: "io.github.ender-wang.Remmich", category: "CollectionIndex")

    private nonisolated struct Pass: Codable, Sendable {
        let rebuild: Bool
        var completed: Set<LibraryIndexCard> = []
    }

    private(set) var status: LibraryIndexController.Status = .idle
    private(set) var isPaused = false
    private(set) var cardCount: Int?
    private(set) var indexedCardCount = 0
    private(set) var currentCard: LibraryIndexCard?
    private(set) var checkedMonths = 0
    private(set) var monthsToCheck: Int?
    private(set) var failures: [LibraryIndexCard] = []
    private(set) var lastSyncedAt: Date?
    private(set) var publicationRevision = 0
    private(set) var featureRevision = 0

    private let source: ImmichTimelineRepository?
    private let store: SQLiteLibraryIndexStore
    weak var localSearch: LocalSearchController?
    private let defaults: UserDefaults
    private let shouldYieldToBrowsing: @MainActor () -> Bool
    private var scope: MediaAccountScope?
    @ObservationIgnored private var pass: Pass?
    @ObservationIgnored private var task: Task<Void, Never>?
    @ObservationIgnored private var runID = UUID()
    @ObservationIgnored private var lastAttempt: Date?

    init(source: ImmichTimelineRepository?, store: SQLiteLibraryIndexStore, defaults: UserDefaults,
         shouldYieldToBrowsing: @escaping @MainActor () -> Bool)
    {
        self.shouldYieldToBrowsing = shouldYieldToBrowsing
        self.source = source
        self.store = store
        self.defaults = defaults
    }

    var isRunning: Bool {
        status == .indexing
    }

    var automaticWorkEnabled: Bool {
        source != nil && !isPaused
    }

    var fractionCompleted: Double {
        guard let cardCount, cardCount > 0 else { return 0 }
        return Double(indexedCardCount) / Double(cardCount)
    }

    func configure(scope: MediaAccountScope) {
        clear()
        self.scope = scope
        isPaused = defaults.bool(forKey: key("pause", scope))
        lastSyncedAt = defaults.object(forKey: key("success", scope)) as? Date
        let lastTotal = defaults.object(forKey: key("count", scope)) as? Int
        if let encoded = defaults.data(forKey: key("pass", scope)) {
            pass = try? JSONDecoder().decode(Pass.self, from: encoded)
        }
        cardCount = lastTotal
        indexedCardCount = pass.map(\.completed.count) ?? lastTotal ?? 0
        if isPaused {
            status = .paused
        } else if pass == nil, lastSyncedAt != nil {
            status = .upToDate
        }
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
            start(rebuild: deferredRebuild)
        }
    }

    func start(automatic: Bool = true, rebuild: Bool = false) {
        guard let source, let scope, task == nil, !isPaused else { return }
        if automatic, let recent = lastAttempt ?? (pass == nil ? lastSyncedAt : nil),
           Date().timeIntervalSince(recent) < LibrarySyncPolicy.backgroundRequestInterval
        {
            return
        }
        if automatic, resourceConditions().waitReason != nil {
            deferredRebuild = rebuild || deferredRebuild == true
            return
        }
        deferredRebuild = nil
        automaticTask = automatic
        lastAttempt = .now
        if rebuild || pass == nil {
            pass = Pass(rebuild: rebuild)
            savePass(scope)
            indexedCardCount = 0
        }
        let request = UUID()
        runID = request
        status = .indexing
        failures = []
        currentCard = nil
        monthsToCheck = nil
        cardCount = nil
        task = Task(priority: .utility) { await run(source: source, scope: scope, request: request, automatic: automatic) }
    }

    func pause() {
        guard let scope, isRunning || deferredRebuild != nil else { return }
        isPaused = true
        defaults.set(true, forKey: key("pause", scope))
        suspend()
    }

    func resume() {
        guard let scope, isPaused else { return }
        isPaused = false
        defaults.set(false, forKey: key("pause", scope))
        start(automatic: false)
    }

    func suspend() {
        deferredRebuild = nil
        automaticTask = false
        runID = UUID()
        task?.cancel()
        task = nil
        currentCard = nil
        monthsToCheck = nil
        if isRunning {
            status = isPaused ? .paused : .idle
        }
        // A suspended pass is eligible to resume at the next processing grant.
        if pass != nil {
            lastAttempt = nil
        }
    }

    func finish() async -> Bool {
        await task?.value
        return !Task.isCancelled && deferredRebuild == nil && (source == nil || isPaused || status == .upToDate)
    }

    func clear() {
        suspend()
        scope = nil
        pass = nil
        lastAttempt = nil
        lastSyncedAt = nil
        isPaused = false
        cardCount = nil
        indexedCardCount = 0
        checkedMonths = 0
        publicationRevision = 0
        featureRevision = 0
        failures = []
        status = .idle
    }

    func removePreferences(namespace: String) {
        for setting in ["pause", "success", "count", "pass"] {
            defaults.removeObject(forKey: "collection-index-\(setting)-\(namespace)")
        }
    }

    private func run(source: ImmichTimelineRepository, scope: MediaAccountScope, request: UUID, automatic: Bool) async {
        defer {
            if runID == request {
                task = nil
                currentCard = nil
                monthsToCheck = nil
            }
        }
        do {
            try await source.requireCollectionAccount(scope)
            let features = try await source.libraryPreferences(refresh: true)
            let cards = LibraryIndexCard.enabled(in: features)
            try check(request)
            try await store.saveCollectionPayload(features, key: "preferences", scope: scope)
            try check(request)
            featureRevision &+= 1
            cardCount = cards.count
            defaults.set(cards.count, forKey: key("count", scope))
            pass?.completed.formIntersection(cards)
            let rebuild = pass?.rebuild == true
            indexedCardCount = pass?.completed.count ?? 0
            for card in cards where card != .places && pass?.completed.contains(card) != true {
                try await waitForBrowsing(request, automatic: automatic)
                currentCard = card
                checkedMonths = 0
                monthsToCheck = nil
                do {
                    if let query = card.timelineQuery {
                        try await syncTimeline(card, query: query, source: source, scope: scope, rebuild: rebuild, request: request, automatic: automatic)
                    } else {
                        try await syncDirectory(card, source: source, scope: scope, request: request)
                    }
                    try check(request)
                    if card == .recentlyTaken || card == .places {
                        let client = try await source.collectionSyncClient(scope: scope)
                        try await syncExplore(source: source, client: client, scope: scope, request: request, automatic: automatic)
                        // Both projections read the same accepted owner-only months.
                        pass?.completed.formUnion([.recentlyTaken, .places])
                    } else {
                        pass?.completed.insert(card)
                    }
                    indexedCardCount = pass?.completed.count ?? 0
                    savePass(scope)
                } catch {
                    try check(request)
                    if error as? TimelineReadError == .staleGeneration {
                        throw error
                    }
                    failures.append(card)
                    if card == .recentlyTaken {
                        failures.append(.places)
                    }
                    Self.logger.error("Library card sync failed card=\(card.rawValue, privacy: .public) error=\(error.localizedDescription, privacy: .private)")
                }
            }
            try check(request)
            publicationRevision &+= 1
            if let localSearch {
                try await waitForBrowsing(request, automatic: automatic)
                await localSearch.prepare(readOnly: true)
                // 高级搜索是独立完整快照，不在浏览或每次增量时重建。
                if !automatic || localSearch.status == nil {
                    await localSearch.prepare(force: !automatic)
                }
                try check(request)
                if let generation = localSearch.status?.generation {
                    let token = key("people-cursor", scope)
                    let prefix = generation.uuidString + "|"
                    let saved = defaults.string(forKey: token) ?? ""
                    var cursor = saved.hasPrefix(prefix) ? String(saved.dropFirst(prefix.count)) : ""
                    // 每次自动同步有上限。手动同步完成整代，切换快照后从头核对。
                    for _ in 0 ..< (automatic ? 4 : 1001) where cursor != "done" {
                        try await waitForBrowsing(request, automatic: automatic)
                        cursor = try await localSearch.fillPeople(in: store, account: scope, after: cursor, generation: generation) ?? "done"
                        try check(request)
                        defaults.set(prefix + cursor, forKey: token)
                    }
                }
            }
            if failures.isEmpty {
                let completedAt = Date.now
                lastSyncedAt = completedAt
                defaults.set(completedAt, forKey: key("success", scope))
                pass = nil
                savePass(scope)
                status = .upToDate
            } else {
                status = .failed("Couldn’t index \(failures.map(\.title).joined(separator: ", ")).")
            }
        } catch {
            guard runID == request, !Task.isCancelled else { return }
            if error as? TimelineReadError == .staleGeneration {
                lastAttempt = nil
                status = .idle
            } else {
                status = .failed(error.localizedDescription)
            }
        }
    }

    /// 只在自动同步的卡片和月份边界让出资源。等待期间不持有数据库事务，不中断已发出的读取。
    private func waitForBrowsing(_ request: UUID, automatic: Bool) async throws {
        try check(request)
        while automatic, shouldYieldToBrowsing() {
            try await Task.sleep(for: .seconds(1))
            try check(request)
        }
    }

    private func syncTimeline(_ card: LibraryIndexCard, query: TimelineQuery, source: ImmichTimelineRepository,
                              scope: MediaAccountScope, rebuild: Bool, request: UUID, automatic: Bool) async throws
    {
        let key = card.timelineKey
        let saved = try await store.collectionTimeline(key, scope: scope)
        let reader = await source.collectionNetworkReader(for: query)
        if saved != nil || rebuild {
            await reader.invalidateCompletedReads()
        }
        let summaries = try await reader.bucketSummaries(query: query).sorted { $0.id.rawValue > $1.id.rawValue }
        try check(request)
        guard Set(summaries.map(\.id)).count == summaries.count else { throw TimelineReadError.invalidResponse }
        let delta = LibraryTimelineCatalog.delta(from: saved, summaries: summaries, rebuild: rebuild)
        monthsToCheck = delta.buckets.count
        let removed = Set(saved?.summaries.map(\.id) ?? []).subtracting(summaries.map(\.id))
        try await store.refreshCollectionTimeline(.init(summaries: summaries, olderCursor: delta.cursor), key: key,
                                                  scope: scope, reviewing: delta.buckets, removing: removed)
        { [self] bucket in
            try await waitForBrowsing(request, automatic: automatic)
            let assets = try await reader.assets(in: bucket.id, query: query)
            try await MainActor.run {
                try check(request)
                guard !assets.isEmpty || bucket.assetCount == 0 else { throw TimelineReadError.invalidResponse }
                checkedMonths += 1
            }
            return assets
        } validate: { [self] in
            try await source.requireCollectionAccount(scope)
            try await check(request)
        }
    }

    private func syncDirectory(_ card: LibraryIndexCard, source: ImmichTimelineRepository,
                               scope: MediaAccountScope, request: UUID) async throws
    {
        func accept(_ payload: some Codable & Sendable, prefix: String? = nil, ids: Set<String> = []) async throws {
            try await source.requireCollectionAccount(scope)
            try check(request)
            try await store.saveCollectionPayload(payload, key: card.rawValue, scope: scope, childPrefix: prefix, childIDs: ids)
        }

        switch card {
        case .people:
            let people = try await source.libraryPeople(refresh: true)
            try await accept(people, prefix: "person:", ids: Set(people.map(\.id)))
            let client = try await source.collectionSyncClient(scope: scope)
            // 扩展接口不可用时仍保留官方目录；不发布未经过偏好过滤的人物关联。
            if let visible = try? await client.visiblePhotoPeople(people), let prefs = try? await client.graphPreferences() {
                let ids = Set(visible.map(\.id))
                let bound = prefs["self"].map(ids.contains) == true
                let evidence: [GraphEvidence]?
                do {
                    evidence = bound ? try await client.graphEvidence() : []
                } catch {
                    // 同步失败时不把旧授权下的关联或服务错误当作生成中的图谱。
                    try Task.checkCancellation()
                    try await source.requireCollectionAccount(scope)
                    try check(request)
                    try await store.removeGraphSnapshot(scope: scope)
                    return
                }
                let snapshot = GraphSnapshot(visible: ids, preferences: prefs, evidence: evidence)
                try await source.requireCollectionAccount(scope)
                try check(request)
                try await store.saveCollectionPayload(snapshot, key: GraphSnapshot.key, scope: scope)
            } else {
                try await source.requireCollectionAccount(scope)
                try check(request)
                try await store.removeGraphSnapshot(scope: scope)
            }
        case .partners:
            let partners = try await source.libraryPartners(refresh: true)
            try await accept(partners, prefix: "partner:", ids: Set(partners.map(\.id)))
        case .sharedLinks: try await accept(source.librarySharedLinks(refresh: true))
        case .folders:
            let folders = try await source.libraryFolderTree(refresh: true)
            try await accept(folders, prefix: "folder:", ids: folders.assetPaths)
        case .memories:
            let size = 24
            var page = 1
            var seen = Set<String>()
            var memories: [TimelineMemorySummary] = []
            while true {
                let values = try await source.libraryMemories(page: page, size: size, refresh: true)
                try check(request)
                let unique = values.filter { seen.insert($0.id).inserted }
                memories.append(contentsOf: unique)
                if values.count < size {
                    break
                }
                guard !unique.isEmpty else { throw TimelineReadError.invalidResponse }
                page += 1
            }
            try await source.requireCollectionAccount(scope)
            try check(request)
            try await store.saveCollectionMemories(memories, scope: scope)
        default: throw TimelineReadError.invalidResponse
        }
    }

    private func check(_ request: UUID) throws {
        try Task.checkCancellation()
        guard request == runID else { throw CancellationError() }
    }

    private func savePass(_ scope: MediaAccountScope) {
        let value = pass.flatMap { try? JSONEncoder().encode($0) }
        defaults.set(value, forKey: key("pass", scope))
    }

    private func key(_ name: String, _ scope: MediaAccountScope) -> String {
        "collection-index-\(name)-\(scope.cacheNamespace)"
    }
}

/// 限制每轮拉取量。只同步服务端返回的主题成员及漫游顺序，不传模型或向量。
nonisolated struct ExploreOffline: Codable {
    static let key = "explore-offline-v1"
    var themes: [String: [String]] = [:]
    var rotation = 0
    var walks: [String: [ExploreStory.Photo]] = [:]

    mutating func plan(_ topics: ExploreTopics, budget: Int = 6) -> [String] {
        let keys = topics.themes.keys.sorted().filter { topics.themes[$0]?.total ?? 0 > 0 }
        themes = themes.filter { keys.contains($0.key) }
        guard !keys.isEmpty else { return [] }
        let batch = (0 ..< min(keys.count, budget)).map { keys[(rotation + $0) % keys.count] }
        rotation = (rotation + batch.count) % keys.count
        return batch
    }

    func members(theme: String, anchor: String?, topics: ExploreTopics?, stories: [ExploreStory]) -> [String] {
        var ids: [String] = []
        if let anchor {
            ids = [anchor] + (walks[anchor] ?? stories.first(where: { $0.photos.contains { $0.id == anchor } })?.photos
                ?? walks.values.first(where: { $0.contains { $0.id == anchor } }) ?? []).map(\.id)
        } else if theme == "all" {
            ids = themes.keys.sorted().flatMap { themes[$0] ?? [] }
            ids += topics?.themes.values.flatMap { $0.ids } ?? []
        } else {
            ids = (themes[theme] ?? []) + (topics?.themes[theme]?.ids ?? [])
        }
        var seen = Set<String>()
        return ids.filter { seen.insert($0).inserted }
    }
}

extension LibraryCollectionIndexController {
    private func syncExplore(source: ImmichTimelineRepository, client: LibraryMutationClient, scope: MediaAccountScope,
                             request: UUID, automatic: Bool) async throws {
        var snapshot = try await source.indexedLibraryValue(ExploreOffline.self, key: ExploreOffline.key) ?? ExploreOffline()
        if let topics = try? await client.exploreTopics(seed: .random(in: .min ... .max)), topics.themesUnavailable != true {
            try await source.requireCollectionAccount(scope)
            try check(request)
            try await store.saveCollectionPayload(topics, key: "explore-topics", scope: scope)
            for theme in snapshot.plan(topics) {
                try await waitForBrowsing(request, automatic: automatic)
                if let page = try? await source.explorePage(client: client, theme: theme, seed: .random(in: .min ... .max), anchor: nil, after: nil) {
                    snapshot.themes[theme] = page.items.map(\.id)
                }
            }
        }
        if let stories = try? await client.exploreStories(anchor: nil) {
            try await source.requireCollectionAccount(scope)
            try check(request)
            try await store.saveCollectionPayload(stories, key: "explore-stories", scope: scope)
            let anchors = Set(stories.flatMap { $0.photos.map(\.id) })
            snapshot.walks = snapshot.walks.filter { anchors.contains($0.key) }
            for anchor in stories.compactMap({ $0.photos.first?.id }).prefix(3) {
                try await waitForBrowsing(request, automatic: automatic)
                if let walk = try? await client.exploreStories(anchor: anchor).first, walk.photos.first?.id == anchor {
                    snapshot.walks[anchor] = walk.photos
                }
            }
        }
        try await source.requireCollectionAccount(scope)
        try check(request)
        try await store.saveCollectionPayload(snapshot, key: ExploreOffline.key, scope: scope)
    }
}
