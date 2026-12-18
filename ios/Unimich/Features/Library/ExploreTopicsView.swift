import SwiftUI

private var exploreChinese: Bool { L10n.language.resolvedCode() == "zh-Hans" }

#if DEBUG
    private var storyFixtures: Bool {
        let args = ProcessInfo.processInfo.arguments
        return args.contains("-ui-testing-profile") && args.contains("-ui-testing-stories")
    }
#endif

struct ExploreDeck {
    struct Card: Identifiable {
        let id: String
        let title: String
        let total: Int
        var covers: [String]
    }

    private(set) var cards: [Card]
    let slides: [Card]
    static let batch = 8

    init(_ response: ExploreTopics) {
        let featured = ["semantic:golden_sunlit_snow_peaks", "semantic:lake", "semantic:forest", "semantic:milky_way"]
        let items = response.themes.compactMap { key, topic -> Card? in
            guard topic.total > 0, !topic.ids.isEmpty else { return nil }
            let title = (exploreChinese ? topic.zh : topic.en) ?? topic.en ?? topic.zh ?? L10n.string("Explore")
            return Card(id: key, title: title, total: topic.total, covers: topic.ids)
        }.shuffled()
        slides = Array(items.filter { $0.id != "semantic:screenshot" }.sorted {
            (featured.firstIndex(of: $0.id) ?? featured.count) < (featured.firstIndex(of: $1.id) ?? featured.count)
        }.prefix(4))
        cards = items
    }

    mutating func shuffle(expanded: Bool) {
        let split = expanded ? cards.count : Self.batch
        cards = cards.dropFirst(split).shuffled() + cards.prefix(split).shuffled()
        for index in cards.indices {
            let first = cards[index].covers.removeFirst()
            cards[index].covers.append(first)
        }
    }
}

struct ExploreTopicsView<Fallback: View>: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let active: Bool
    let columns: [GridItem]
    @ViewBuilder let fallback: () -> Fallback
    @Environment(LibraryIndexController.self) private var index: LibraryIndexController?
    @State private var deck: ExploreDeck?
    @State private var localCovers: [String: TimelineAssetSummary] = [:]
    @State private var requestedCloud = false
    @State private var expanded = false
    @State private var failed = false
    @State private var legacy = false
    @State private var retry = 0

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if let deck, !deck.slides.isEmpty {
                TabView {
                    ForEach(deck.slides) { card in
                        tile(card, hero: true)
                    }
                }
                .tabViewStyle(.page)
                .frame(height: columns.count > 2 ? 300 : 204)
                .clipShape(.rect(cornerRadius: 20))
            } else if !legacy, deck != nil || failed {
                NavigationLink {
                    gallery("all", title: L10n.string("Explore"))
                } label: {
                    Label(exploreChinese ? "查看全部照片" : "View all photos", systemImage: "photo.on.rectangle")
                }
            }
            ExploreStoriesView(source: source, media: media, assetDetails: assetDetails, active: active)
            HStack {
                Text("Topics").font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Spacer()
                if let deck, !deck.cards.isEmpty {
                    Button {
                        self.deck?.shuffle(expanded: expanded)
                    } label: {
                        Label(exploreChinese ? "换一批" : "Shuffle", systemImage: "shuffle")
                    }.accessibilityIdentifier("topic-shuffle")
                    if deck.cards.count > ExploreDeck.batch {
                        Button(expanded ? (exploreChinese ? "收起" : "Collapse") : (exploreChinese ? "全部" : "Show all")) {
                            expanded.toggle()
                        }.accessibilityIdentifier("topic-expand")
                    }
                }
            }
            if legacy {
                fallback()
            } else if failed {
                Button(studio("从云端加载主题", "Load topics from cloud")) { requestedCloud = true; deck = nil; failed = false; retry += 1 }
            } else if let deck {
                if deck.cards.isEmpty {
                    Text(exploreChinese ? "暂无照片主题" : "No photo topics yet").foregroundStyle(.secondary)
                }
                LazyVGrid(columns: columns, spacing: 12) {
                    ForEach(deck.cards.prefix(expanded ? deck.cards.count : ExploreDeck.batch)) { card in
                        tile(card, hero: false).aspectRatio(1.3, contentMode: .fit)
                    }
                }
            } else {
                ProgressView().frame(maxWidth: .infinity)
            }
        }
        .onChange(of: index?.albumIndex.publication) {
            guard !requestedCloud else { return }
            deck = nil
            failed = false
            retry += 1
        }
        .task(id: active ? retry : nil) {
            guard active, deck == nil, !legacy, !failed else { return }
            #if DEBUG
                if storyFixtures {
                    let names = ["湖泊", "森林", "雪山", "银河", "海边", "日落", "美食", "建筑", "宠物", "花卉"]
                    let pairs = names.enumerated().map { i, name in
                        ("semantic:\(i)", ExploreTopics.Topic(zh: name, en: name, ids: ["story-\(i % 6 + 1)"], total: PreviewFixtures.assets.count))
                    }
                    deck = ExploreDeck(.init(themes: Dictionary(uniqueKeysWithValues: pairs), themesUnavailable: false))
                    return
                }
            #endif
            if !requestedCloud, let topics = try? await source.indexedTopics(), !Task.isCancelled {
                let ids = Set(topics.themes.values.flatMap(\.ids))
                let assets = (try? await source.indexedAssets(Array(ids))) ?? []
                guard !Task.isCancelled else { return }
                localCovers = Dictionary(uniqueKeysWithValues: assets.map { ($0.id, $0) })
                deck = ExploreDeck(topics)
                return
            }
            guard requestedCloud else { failed = true; return }
            guard let client = media.management.client, let scope = media.scope, scope == media.management.backupScope else {
                legacy = true
                return
            }
            do {
                let topics = try await client.exploreTopics(seed: .random(in: .min ... .max))
                try Task.checkCancellation()
                guard client === media.management.client, scope == media.scope, scope == media.management.backupScope else { return }
                deck = ExploreDeck(topics)
                failed = topics.themesUnavailable == true && deck?.cards.isEmpty == true
            } catch let LibraryWriteError.http(code) where [400, 404, 405, 501].contains(code) {
                if !Task.isCancelled { legacy = true }
            } catch {
                if !Task.isCancelled { failed = true }
            }
        }
    }

    private func gallery(_ id: String, title: String) -> some View {
        ExploreThemeGallery(source: source, media: media, assetDetails: assetDetails, theme: id, title: title, anchor: nil)
    }

    private func tile(_ card: ExploreDeck.Card, hero: Bool) -> some View {
        NavigationLink {
            gallery(card.id, title: card.title)
        } label: {
            Color.secondary.opacity(0.15)
                .overlay {
                    if requestedCloud {
                        ImmichThumbnail(descriptor: .init(assetID: card.covers[0], updatedAt: .init(timeIntervalSince1970: 0),
                                                          derivative: hero ? .preview : .thumbnail, targetPixels: nil),
                                        media: media, contentMode: .fill)
                    } else if let asset = card.covers.compactMap({ localCovers[$0] }).first {
                        LibraryAssetCover(assetID: asset.id, revision: asset.thumbnailRevision, media: media).scaledToFill()
                    } else {
                        Image(systemName: "photo").foregroundStyle(.secondary)
                    }
                }
                .overlay(LinearGradient(colors: [.clear, .black.opacity(0.72)], startPoint: .top, endPoint: .bottom))
                .overlay(alignment: .bottomLeading) {
                    VStack(alignment: .leading, spacing: 5) {
                        Text(card.title).font(hero ? .largeTitle.bold() : .headline)
                        if hero {
                            Label(exploreChinese ? "查看全部" : "View all", systemImage: "arrow.right.circle").font(.headline)
                        } else {
                            Text(card.total, format: .number).font(.subheadline.monospacedDigit())
                        }
                    }.foregroundStyle(.white).padding(hero ? 22 : 12).padding(.bottom, hero ? 14 : 0)
                }
                .clipShape(.rect(cornerRadius: 16))
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(hero ? "topic-featured" : "topic-card")
    }
}

struct ExplorePages {
    let seed = UInt32.random(in: .min ... .max)
    private(set) var assets = [TimelineAssetSummary]()
    private(set) var total: Int?
    private(set) var after: String?
    private var seen = Set<String>()
    private var cursors = Set<String>()
    var needsPage: Bool { total == nil || after != nil }

    mutating func append(_ items: [TimelineAssetSummary], total: Int, next: String?) throws {
        guard needsPage, next.map({ !cursors.contains($0) }) ?? true else { throw LibraryWriteError.malformedResponse }
        if let next { cursors.insert(next) }
        for item in items where seen.insert(item.id).inserted { assets.append(item) }
        self.total = total
        after = next
    }
}

struct ExploreThemeGallery: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let theme: String
    let title: String
    let anchor: String?
    @State private var pages = ExplorePages()
    @State private var cloud = false
    @State private var failed = false
    @State private var selection: RandomPhotoSelection?
    @Namespace private var namespace

    var body: some View {
        ScrollView {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 106, maximum: 180), spacing: 3)], spacing: 3) {
                ForEach(pages.assets, id: \.id) { asset in
                    Button {
                        selection = RandomPhotoSelection(assetID: asset.id, assets: pages.assets, contentName: title)
                    } label: {
                        LibraryAssetCover(assetID: asset.id, revision: asset.thumbnailRevision, media: media)
                                .aspectRatio(1, contentMode: .fit).clipped().contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(asset.capturedAt.formatted())
                    .accessibilityIdentifier("topic-photo")
                }
                if failed {
                    Button(L10n.string("Retry")) { failed = false }
                } else if pages.needsPage {
                    ProgressView().task(id: "\(pages.seed)|\(pages.after ?? "")") { await load() }
                }
            }
            if !pages.needsPage && pages.assets.isEmpty {
                ContentUnavailableView(exploreChinese ? "暂无照片" : "No photos", systemImage: "photo")
            }
        }
        .navigationTitle(pages.total.map { "\(title) · \($0)" } ?? title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    cloud.toggle()
                    failed = false
                    pages = ExplorePages()
                } label: {
                    Image(systemName: cloud ? "icloud.fill" : "internaldrive")
                }.accessibilityLabel(cloud ? studio("查看本机", "View local") : studio("查看云端全部结果", "View all cloud results"))
                Button("Shuffle", systemImage: "shuffle") {
                    failed = false
                    pages = ExplorePages()
                }.disabled(pages.total == nil)
            }
        }
        .fullScreenCover(item: $selection) { selected in
            AssetViewerView(route: selected.route, store: selected.timeline, media: media, assetDetails: assetDetails,
                            opensFromSource: false, namespace: namespace, close: { selection = nil }, visibilityChanged: { _ in })
        }
    }

    private func load() async {
        let seed = pages.seed
        let cursor = pages.after
        do {
            #if DEBUG
                if storyFixtures {
                    try pages.append(PreviewFixtures.assets.map(PreviewTimelineReader.map), total: PreviewFixtures.assets.count, next: nil)
                    return
                }
            #endif
            if !cloud {
                let snapshot = try await source.indexedLibraryValue(ExploreOffline.self, key: ExploreOffline.key) ?? ExploreOffline()
                let topics = try await source.indexedTopics(detail: theme)
                let stories = try await source.indexedLibraryValue([ExploreStory].self, key: "explore-stories") ?? []
                let ids = snapshot.members(theme: theme, anchor: anchor, topics: topics, stories: stories)
                let assets = try await source.indexedAssets(ids)
                guard !Task.isCancelled, seed == pages.seed else { return }
                try pages.append(anchor == nil ? assets.shuffled() : assets, total: assets.count, next: nil)
                if let anchor, assets.first?.id == anchor {
                    selection = RandomPhotoSelection(assetID: anchor, assets: assets, contentName: title)
                }
                return
            }
            guard let client = media.management.client, let scope = media.scope, scope == media.management.backupScope else {
                throw LibraryWriteError.unavailable
            }
            let page = try await source.explorePage(client: client, theme: theme, seed: seed, anchor: anchor, after: cursor)
            try Task.checkCancellation()
            guard client === media.management.client, scope == media.scope, scope == media.management.backupScope,
                  seed == pages.seed, cursor == pages.after else { return }
            try pages.append(page.items, total: page.total, next: page.next)
            if cursor == nil, let anchor, pages.assets.first?.id == anchor {
                selection = RandomPhotoSelection(assetID: anchor, assets: pages.assets, contentName: title)
            }
        } catch {
            if !Task.isCancelled, seed == pages.seed { failed = true }
        }
    }
}
