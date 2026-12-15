import SwiftUI

extension EnvironmentValues {
    @Entry var browseRepository: ImmichTimelineRepository?
}

struct BrowseLink: View {
    @Environment(\.browseRepository) private var source
    let scope: BrowseScope
    let title: String
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let presentations: AssetViewerPresentationStore?

    var body: some View {
        if let source {
            NavigationLink {
                BrowseView(source: source, scope: scope, title: title, media: media, assetDetails: assetDetails, presentations: presentations)
            } label: {
                Image(systemName: "line.3.horizontal.decrease.circle").font(.title2).frame(width: 44, height: 44)
            }
            .accessibilityLabel("Filters")
            .accessibilityIdentifier("browse-open")
        }
    }
}

struct BrowseView: View {
    let source: ImmichTimelineRepository
    let scope: BrowseScope
    let title: String
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let presentations: AssetViewerPresentationStore?

    var body: some View {
        Group {
            if let client = media.management.client, let owner = media.scope, owner == media.management.backupScope {
                BrowseContent(page: self, client: client, owner: owner)
                    .id(media.management.generation)
            } else {
                ContentUnavailableView("Connect to your library to explore photos.", systemImage: "wifi.slash")
            }
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.visible, for: .navigationBar)
    }
}

@MainActor @Observable private final class BrowseResults {
    var tiles = [SceneStackTile]()
    var expanded = Set<String>()
    var failed = false
    var sceneUnavailable = false
    var finished = false
    var loading = false
    var revision = 0
    private var groups = [SceneStackGroup]()
    private var assets = [TimelineAssetSummary]()
    private var cursor = BrowseCursor()
    private var months: [String]?
    private var index = 0
    private var exclusions: Data?
    private(set) var hasAlbumExclusions = false
    private(set) var includesExcludedAlbums = false

    /// 只改变当前人物筛选页的查询范围，不写账号偏好或相簿设置。
    func changingAlbumScope() -> BrowseResults {
        let next = BrowseResults()
        next.includesExcludedAlbums = !includesExcludedAlbums
        return next
    }

    private let seed = UInt32.random(in: .min ... .max)

    func restarted(keepExclusions: Bool = true) -> BrowseResults {
        let next = BrowseResults()
        next.includesExcludedAlbums = includesExcludedAlbums
        if keepExclusions {
            next.hasAlbumExclusions = hasAlbumExclusions
            next.exclusions = exclusions
        }
        return next
    }

    func toggle(_ group: SceneStackGroup) {
        if !expanded.insert(group.id).inserted {
            expanded.remove(group.id)
        }
        tiles = SceneStackValidator.project(assets: assets, groups: groups, expanded: expanded)
    }

    func more(client: LibraryMutationClient, page: BrowseView, filters: BrowseFilters) async {
        guard !loading, !finished, !failed, page.media.management.client === client else { return }
        loading = true
        defer {
            loading = false
            if !Task.isCancelled {
                revision += 1
            }
        }
        do {
            if exclusions == nil {
                if case .person = page.scope, includesExcludedAlbums {
                    exclusions = Data("{}".utf8)
                } else {
                    let scope = try await client.browseExclusions(scope: page.scope, favorites: filters.favorites)
                    if case .person = page.scope {
                        hasAlbumExclusions = try BrowseScope.hasAlbumExclusions(scope)
                    }
                    exclusions = scope
                }
            }
            guard let exclusions else { return }
            let random = filters.sort == .random
            if !random, months == nil {
                months = try await client.browseMonths(page.scope, filters: filters, exclusions: exclusions)
            }
            // 星级/收藏交集可能每月只有一张，不能依赖已经在屏幕内的页尾再次出现。
            let target = tiles.count + 30
            while !finished, tiles.count < target {
                try Task.checkCancellation()
                if !random, index >= (months?.count ?? 0) {
                    finished = true; return
                }
                let batch = try await page.source.browseAssets(client: client, scope: page.scope, filters: filters, exclusions: exclusions,
                                                               month: months?[index], seed: seed, after: cursor.after)
                try Task.checkCancellation()
                guard page.media.management.client === client else { return }
                var evidence: [SceneStackGroup] = []
                if filters.scenes, filters.media == .photos, !random, page.scope == .timeline, batch.count >= 2 {
                    do {
                        let reader = try await page.source.sceneStackReader()
                        let result = try await reader.groupsForTimeline(batch)
                        if case let .available(values) = result {
                            evidence = values
                        } else {
                            sceneUnavailable = true
                        }
                    } catch { sceneUnavailable = true }
                }
                try Task.checkCancellation()
                guard page.media.management.client === client else { return }
                let positions = cursor.accept(batch.map(\.id), random: random)
                index += 1
                finished = random ? cursor.finished : index >= (months?.count ?? 0)
                guard !positions.isEmpty else { continue }
                let added = positions.map { batch[$0] }
                if positions.count != batch.count {
                    evidence = []
                }
                assets.append(contentsOf: added)
                groups.append(contentsOf: evidence)
                tiles.append(contentsOf: SceneStackValidator.project(assets: added, groups: evidence, expanded: expanded))
            }
        } catch {
            if !Task.isCancelled {
                failed = true
            }
        }
    }
}

private struct BrowseContent: View {
    let page: BrowseView
    let client: LibraryMutationClient
    let owner: MediaAccountScope
    @State private var filters = BrowseFilters(.timeline)
    @State private var results = BrowseResults()
    @State private var ready = false
    @State private var syncFailed = false
    @State private var saveTask: Task<Void, Never>?
    @State private var selection: RandomPhotoSelection?
    @Namespace private var namespace
    private var key: String {
        "browse." + owner.cacheNamespace + "." + page.scope.key
    }

    var body: some View {
        VStack(spacing: 0) {
            if ready {
                controls
                if syncFailed {
                    Text("Browse settings are local only").font(.caption).foregroundStyle(.secondary)
                }
                if results.sceneUnavailable {
                    Text("Scene groups could not be verified. Original order is shown.").font(.caption)
                }
                if results.includesExcludedAlbums {
                    HStack {
                        Text("Including excluded albums")
                        Spacer()
                        Button("Restore exclusions") { results = results.changingAlbumScope() }
                            .frame(minHeight: 44).accessibilityIdentifier("browse-restore-exclusions")
                    }.font(.subheadline).padding(.horizontal)
                }
                grid.id(ObjectIdentifier(results))
            } else {
                ProgressView()
            }
        }
        .toolbar {
            if ready {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    if filters.sort == .random {
                        Button("Shuffle again", systemImage: "shuffle") { results = results.restarted() }
                            .labelStyle(.iconOnly).frame(minWidth: 40, minHeight: 44).accessibilityIdentifier("browse-shuffle")
                    }
                    Menu {
                        Picker("Order", selection: Binding(get: { filters.sort }, set: { sort in update { $0.sort = sort } })) {
                            Text("Newest first").tag(BrowseFilters.Sort.latest)
                            Text("Oldest first").tag(BrowseFilters.Sort.oldest)
                            if page.scope.supportsShuffle {
                                Text("Random photos").tag(BrowseFilters.Sort.random)
                            }
                        }
                    } label: {
                        HStack(spacing: 3) {
                            Text(L10n.string(filters.sort == .random ? "Random photos" : filters.sort == .latest ? "Newest first" : "Oldest first"))
                            Image(systemName: "chevron.down").font(.caption2)
                        }.font(.subheadline).fixedSize().frame(minHeight: 44)
                    }.accessibilityIdentifier("browse-order")
                }
            }
        }
        .task {
            guard !ready else { return }
            var value = BrowseFilters(page.scope)
            if let data = UserDefaults.standard.data(forKey: key), let saved = try? JSONDecoder().decode(BrowseFilters.self, from: data) {
                value = saved
            }
            if page.scope.synchronized {
                do { try await value.restore(client.browseSnapshot(page.scope), scope: page.scope) }
                catch { syncFailed = true }
            }
            guard !Task.isCancelled, page.media.management.client === client else { return }
            filters = value
            ready = true
        }
        .fullScreenCover(item: $selection) { selected in
            AssetViewerView(route: selected.route, store: selected.timeline, media: page.media, assetDetails: page.assetDetails,
                            opensFromSource: false, namespace: namespace, close: { selection = nil }, visibilityChanged: { _ in })
        }
    }

    private func update(_ change: (inout BrowseFilters) -> Void) {
        guard page.media.management.client === client else { return }
        let old = filters
        change(&filters)
        guard old != filters else { return }
        results = results.restarted(keepExclusions: old.favorites == filters.favorites)
        UserDefaults.standard.set(try? JSONEncoder().encode(filters), forKey: key)
        let scope = page.scope
        guard old.snapshot(for: scope) != filters.snapshot(for: scope) else { return }
        let pending = saveTask
        saveTask = Task { [filters] in
            await pending?.value
            guard page.media.management.client === client else { return }
            do { try await client.saveBrowse(scope, from: old, to: filters) }
            catch { syncFailed = true }
        }
    }

    private var controls: some View {
        VStack(spacing: 4) {
            HStack(spacing: 8) {
                Picker("Media type", selection: Binding(get: { filters.media }, set: { type in update { $0.media = type } })) {
                    Text("All").tag(BrowseFilters.Media.all)
                    Text("Photos").tag(BrowseFilters.Media.photos)
                    Text("Videos").tag(BrowseFilters.Media.videos)
                }.pickerStyle(.segmented).frame(maxWidth: 380)
                Spacer(minLength: 0)
                if page.scope != .favorites {
                    Button { update { $0.favorites.toggle() } } label: {
                        Image(systemName: filters.favorites ? "heart.fill" : "heart")
                            .foregroundStyle(filters.favorites ? Color.pink : Color.primary)
                            .frame(width: 44, height: 44)
                    }.accessibilityLabel("Favorites only").accessibilityIdentifier("browse-favorites")
                }
                Menu {
                    Toggle("Group stacks", isOn: Binding(get: { filters.stacks }, set: { value in update { $0.stacks = value } }))
                    if page.scope == .timeline, filters.media == .photos, filters.sort != .random {
                        Toggle("Scene grouping", isOn: Binding(get: { filters.scenes }, set: { value in update { $0.scenes = value } }))
                    }
                    Button("Reset") { update { $0 = BrowseFilters(page.scope) } }
                } label: {
                    Image(systemName: filters.stacks ? "square.stack.3d.up.fill" : "square.stack.3d.up")
                        .frame(width: 44, height: 44)
                }.accessibilityLabel("Group stacks").accessibilityIdentifier("browse-stacks")
            }.font(.title3)
            HStack(spacing: 6) {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach([5, 4, 3, 2, 1, 0], id: \.self) { number in
                            let selected = filters.ratings.contains(number)
                            Button {
                                update {
                                    if !$0.ratings.insert(number).inserted {
                                        $0.ratings.remove(number)
                                    }
                                }
                            } label: {
                                Text(number == 0 ? L10n.string("Unrated") : "\(number)★")
                                    .font(.subheadline.weight(.medium)).fixedSize()
                                    .padding(.horizontal, 8).frame(minHeight: 32)
                                    .foregroundStyle(selected ? Color.accentColor : Color.secondary)
                                    .background(selected ? Color.accentColor.opacity(0.14) : Color.secondary.opacity(0.09), in: .capsule)
                                    .frame(minHeight: 44).contentShape(.rect)
                            }.accessibilityIdentifier("browse-rating-\(number)").accessibilityAddTraits(selected ? .isSelected : [])
                        }
                        Button("Any rating") { update { $0.ratings = [] } }.font(.subheadline)
                    }
                }
            }
        }.padding(.horizontal, 12).background(.bar)
    }

    private var grid: some View {
        let current = results
        let applied = filters
        return ScrollView {
            LazyVGrid(columns: [.init(.adaptive(minimum: 104, maximum: 180), spacing: 2)], spacing: 2) {
                ForEach(current.tiles) { tile in
                    cell(tile)
                }
                if !current.finished, !current.failed {
                    ProgressView().frame(minHeight: 64)
                        .task(id: current.revision) {
                            await current.more(client: client, page: page, filters: applied)
                        }
                }
            }
            if current.failed {
                Button("Retry") { current.failed = false; current.revision += 1 }.frame(minHeight: 44).accessibilityIdentifier("browse-retry")
            } else if current.finished, current.tiles.isEmpty {
                ContentUnavailableView {
                    Label("No Results", systemImage: "photo.on.rectangle")
                } description: {
                    if current.hasAlbumExclusions {
                        Text("This view uses your timeline album exclusions. You can include those albums just for this visit.")
                    } else {
                        Text("Try changing the rating, media type or favorites filter.")
                    }
                } actions: {
                    if current.hasAlbumExclusions {
                        Button("Include excluded albums once") { results = current.changingAlbumScope() }
                            .buttonStyle(.bordered).controlSize(.large).accessibilityIdentifier("browse-include-excluded")
                    }
                }
            }
        }.accessibilityIdentifier("browse-results")
    }

    private func cell(_ tile: SceneStackTile) -> some View {
        Button { open(tile.asset) } label: {
            LibraryAssetCover(assetID: tile.id, revision: tile.asset.thumbnailRevision, media: page.media)
                .aspectRatio(1, contentMode: .fit).clipped().contentShape(.rect)
        }
        .buttonStyle(.plain).accessibilityLabel("Open photo").accessibilityIdentifier("browse-photo")
        .overlay(alignment: .topTrailing) {
            if tile.asset.isFavorite {
                Image(systemName: "heart.fill").foregroundStyle(.white).shadow(radius: 2).padding(6)
            }
        }
        .overlay(alignment: .bottomLeading) {
            if let group = tile.group {
                Button { results.toggle(group) } label: {
                    Label(String(group.memberIDs.count), systemImage: results.expanded.contains(group.id) ? "rectangle.compress.vertical" : "square.stack")
                        .padding(6).background(.black.opacity(0.65), in: .capsule).frame(minHeight: 44)
                }.foregroundStyle(.white).font(.caption).padding(.leading, 4)
            } else if let stack = tile.asset.stack, stack.assetCount >= 2 {
                Label(String(stack.assetCount), systemImage: "square.stack").font(.caption)
                    .foregroundStyle(.white).shadow(radius: 2).padding(6).allowsHitTesting(false)
            } else if tile.asset.mediaKind == .video {
                Image(systemName: "play.fill").foregroundStyle(.white).shadow(radius: 2).padding(6).allowsHitTesting(false)
            }
        }
    }

    private func open(_ asset: TimelineAssetSummary) {
        guard let selected = RandomPhotoSelection(assetID: asset.id, assets: results.tiles.map(\.asset)) else { return }
        guard let presentations = page.presentations else { selection = selected; return }
        let space = namespace
        presentations.present(ownerID: selected.id, assetID: asset.id) { [page] id, _ in
            AnyView(AssetViewerView(route: selected.route, store: selected.timeline, media: page.media, assetDetails: page.assetDetails,
                                    opensFromSource: false, namespace: space,
                                    close: { [weak presentations] in presentations?.finish(id: id) },
                                    dismissalBegan: { [weak presentations] in _ = presentations?.beginReturn(id: id) },
                                    visibilityChanged: { _ in }))
        }
    }
}
