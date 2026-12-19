import Observation
import SwiftUI
import UIKit

nonisolated struct AlbumScrollGeometry: Equatable {
    let offset: CGFloat
    let topInset: CGFloat
    let viewportHeight: CGFloat
    let contentHeight: CGFloat
    var bottomInset: CGFloat = 0

    var bottomGap: CGFloat {
        // SwiftUI's measured content extent already includes the scroll
        // margins. Offset is normalized by the top inset at collection time.
        max(0, contentHeight - viewportHeight - offset)
    }

    func scrollDelta(from previous: Self) -> CGFloat? {
        guard topInset == previous.topInset, bottomInset == previous.bottomInset, viewportHeight == previous.viewportHeight,
              contentHeight == previous.contentHeight else { return nil }
        return offset - previous.offset
    }
}

enum AlbumScope: String, CaseIterable, Identifiable {
    case all = "All"
    case mine = "Mine"
    case shared = "Shared"
    var id: Self {
        self
    }
}

private enum AlbumDiscoveryScrollTarget: Hashable {
    case content
}

private nonisolated struct AlbumScopeContentGeometry: Equatable {
    let scope: String
    let height: CGFloat
}

private struct AlbumScopeCaptureKey: Equatable {
    let albums: [AlbumSummary]
    let category: String?
    let group: String?
    let query: String
    let sort: AlbumSort
    let direction: AlbumSortDirection
    let list: Bool
    let labelHeight: CGFloat
    let viewport: CGSize
}

/// 原生相簿总览保留卡片转场/搜索/scope状态，标题栏按当前窗口与字号适配，不更改相簿业务或服务器契约。
struct AlbumsView: View {
    @Environment(LibraryIndexController.self) private var index: LibraryIndexController?
    private struct LoadRequest: Equatable {
        let publication: Int
        let choosingPartition: Bool
        let endpoint: URL?
    }

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOverEnabled
    @Environment(\.scenePhase) private var scenePhase
    @ScaledMetric(relativeTo: .body) private var headerTextHeight: CGFloat = 24
    @ScaledMetric(relativeTo: .subheadline) private var scopeFontSize: CGFloat = 13
    let source: any AlbumReading & TimelineReading
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let activeEndpoint: URL?
    let scrollToLatestRequest: Int
    let persistence: (any AlbumCatalogStoring)?
    let accountScope: MediaAccountScope?
    let viewerPresentations: AssetViewerPresentationStore
    let tabSelectionState: NativeTabSelectionState
    @Binding var tabBarTop: CGFloat
    @Binding private var navigationPath: NavigationPath
    let windowTopInset: CGFloat
    let openingLayoutMeasured: () -> Void
    let openAlbum: (AlbumSummary, Bool) -> Void
    let showAccount: () -> Void
    private let store: AlbumsStore
    @State private var scope: AlbumScope = .all
    @State private var contentScope: AlbumScope = .all
    @State private var query = ""
    @State private var showsAlbumManagement = false
    @State private var forkCategory: String? = {
        #if DEBUG
            if ProcessInfo.processInfo.arguments.contains("-ui-default-albums") { return ForkAlbumDirectory.defaultCategory }
        #endif
        return nil
    }()
    @State private var forkGroup: String?
    @State private var collapsedHeadings: Set<String> = []
    @State private var catalog = SmartAlbumCatalog()
    @State private var catalogGeneration: UUID?
    @State private var followsDirectory = true
    @State private var coverAssets: [String: LibraryIndexAssetRecord] = [:]
    @State private var catalogUnavailable = false
    @State private var sort: AlbumSort = .mostRecentPhoto
    @State private var sortDirection: AlbumSortDirection = .ascending
    @State private var isReordering = false
    @State private var reorderGeneration = 0
    @State private var showsList = false
    @State private var albumLayoutProgress: CGFloat = 0
    @State private var pinchSettling = false
    @State private var searchFocusRequest: UUID?
    @State private var albumLabelHeight: CGFloat?
    @State private var reflowCompletion = AlbumReflowCompletion()
    @State private var reflowViewport = AlbumReflowViewport()
    @State private var pinchInteraction = AlbumPinchInteraction()
    @State private var listVisible = false
    @State private var transitionAlbumID: String?
    @State private var navigationRoot = CardNavigationRoot()
    @Namespace private var albumTransition
    @State private var timelineSessions = AlbumTimelineSessions()
    @State private var scopeSlide = AlbumScopeSlide()
    @FocusState private var searchFocused: Bool
    private let headerControlSize: CGFloat = 44

    init(store: AlbumsStore, source: any AlbumReading & TimelineReading, media: MediaLibraryController,
         assetDetails: any AssetDetailReading, activeEndpoint: URL?,
         scrollToLatestRequest: Int = 0,
         persistence: (any AlbumCatalogStoring)? = nil, scope: MediaAccountScope? = nil,
         viewerPresentations: AssetViewerPresentationStore, tabSelectionState: NativeTabSelectionState,
         tabBarTop: Binding<CGFloat>, navigationPath: Binding<NavigationPath>, windowTopInset: CGFloat,
         openingLayoutMeasured: @escaping () -> Void,
         openAlbum: @escaping (AlbumSummary, Bool) -> Void,
         showAccount: @escaping () -> Void)
    {
        self.source = source
        self.media = media
        self.assetDetails = assetDetails
        self.activeEndpoint = activeEndpoint
        self.scrollToLatestRequest = scrollToLatestRequest
        self.persistence = persistence
        accountScope = scope
        self.viewerPresentations = viewerPresentations
        self.tabSelectionState = tabSelectionState
        _tabBarTop = tabBarTop
        _navigationPath = navigationPath
        self.windowTopInset = windowTopInset
        self.openingLayoutMeasured = openingLayoutMeasured
        self.openAlbum = openAlbum
        self.showAccount = showAccount
        self.store = store
    }

    private func showPartitions() {
        dismissSearch(animated: false)
        forkCategory = nil
        forkGroup = nil
        collapsedHeadings.removeAll()
        catalog = .init()
        catalogUnavailable = false
        scopeSlide.cancel(clearCache: true)
    }

    private func refreshDirectory() async {
        if forkCategory == nil {
            await store.loadPartitions()
        } else {
            await store.load(fresh: true)
        }
    }

    private var partitionPicker: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                HStack {
                    Text("Album partitions").font(.title.bold()).accessibilityAddTraits(.isHeader)
                    Spacer()
                    if media.management.client != nil {
                        Button("相簿管理", systemImage: "ellipsis.circle") { showsAlbumManagement = true }
                            .labelStyle(.iconOnly).font(.title2).frame(width: 44, height: 44)
                    }
                }
                if store.partitionLoadFailed {
                    Button { Task { await store.loadPartitions() } } label: {
                        Label("Server album extensions could not be loaded.", systemImage: "arrow.clockwise")
                    }
                }
                if let partitions = store.partitions {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 156, maximum: 300), spacing: 12)], spacing: 12) {
                        partitionButton(ForkAlbumDirectory.defaultCategory, name: L10n.string("默认"), symbol: "tray.fill")
                        ForEach(partitions) { partition in
                            partitionButton(partition.id, name: partition.name, symbol: "folder.fill")
                        }
                    }
                } else if store.partitionLoadFailed {
                    Button("Albums") { forkCategory = ForkAlbumDirectory.defaultCategory }
                } else {
                    ProgressView().frame(maxWidth: .infinity).padding()
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, windowTopInset + 10)
            .padding(.bottom, 100)
        }
        .refreshable { await store.loadPartitions() }
        .accessibilityIdentifier("album-partitions")
    }

    private func partitionButton(_ id: String, name: String, symbol: String) -> some View {
        Button {
            forkCategory = id
        } label: {
            VStack(alignment: .leading, spacing: 20) {
                Image(systemName: symbol).font(.title).foregroundStyle(Color.accentColor)
                HStack {
                    Text(verbatim: name).font(.headline).lineLimit(2).multilineTextAlignment(.leading)
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(.tertiary)
                }
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 18))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("album-partition-" + id)
    }

    private var currentCatalog: SmartAlbumCatalog {
        guard catalogGeneration == media.management.generation, media.scope == accountScope else { return .init() }
        return catalog
    }

    private var combined: [AlbumSummary] {
        guard let owner = accountScope?.userID else { return store.albums }
        return currentCatalog.combined(with: store.albums, owner: owner)
    }

    private var directory: ForkAlbumDirectory? {
        store.forkDirectory?.including(currentCatalog)
    }

    private var allowsUnpartitionedAlbums: Bool {
        forkCategory == ForkAlbumDirectory.defaultCategory && store.partitions?.isEmpty != false && !store.isLoading
    }

    private var filtered: [AlbumSummary] {
        filtered(in: directory)
    }

    private func filtered(in directory: ForkAlbumDirectory?) -> [AlbumSummary] {
        guard let forkCategory else { return [] }
        guard directory != nil || allowsUnpartitionedAlbums else { return [] }
        let owner = accountScope?.userID ?? ""
        let matching = combined.filter { album in
            let matchesScope = switch contentScope {
            case .all: true
            case .mine: album.isOwned(by: owner)
            case .shared: album.isShared
            }
            return matchesScope
                && (directory?.includes(albumID: album.id, category: forkCategory, group: forkGroup) ?? true)
                && (query.isEmpty || album.title.localizedStandardContains(query)
                    || album.description.localizedStandardContains(query)
                    || (directory?.searchText(albumID: album.id).localizedStandardContains(query) ?? false))
        }
        if followsDirectory, let directory { return directory.ordered(matching, id: \.id) }
        return Array(sort.sorted(matching, direction: sortDirection).reversed())
    }

    private func loadSmartAlbums() async {
        let manager = media.management
        let generation = manager.generation
        guard let owner = accountScope, let local = persistence as? SQLiteLibraryIndexStore,
              owner == media.scope else { return }
        do {
            let value = try await local.collectionPayload(SmartAlbumCatalog.self, key: "smart-directory", scope: owner) ?? .init()
            guard forkCategory != nil, !Task.isCancelled, manager.generation == generation,
                  media.scope == owner else { return }
            let ids = Set(store.albums.compactMap(\.thumbnailAssetID) + value.rules.compactMap(\.coverID))
            let window = try? await local.albumCoverWindow(scope: owner, assetIDs: Array(ids))
            guard !Task.isCancelled, manager.generation == generation, media.scope == owner else { return }
            coverAssets = Dictionary(uniqueKeysWithValues: (window?.assets ?? []).map { ($0.id, $0) })
            if let window {
                media.registerWarmedThumbnails(LibraryThumbnailCache.projectIndexedThumbnails(records: window.thumbnails, scope: owner), replacing: false)
            }
            catalog = value
            catalogGeneration = generation
            catalogUnavailable = false
        } catch {
            guard forkCategory != nil, !Task.isCancelled, manager.generation == generation, media.scope == owner else { return }
            catalogUnavailable = true
        }
    }

    private func directoryChip(_ title: String) -> some View {
        HStack(spacing: 10) {
            Text(verbatim: title).lineLimit(1).truncationMode(.middle)
            Image(systemName: "chevron.down").font(.caption.bold())
        }
        .font(.subheadline.weight(.medium))
        .foregroundStyle(Color.accentColor)
        .padding(.horizontal, 13)
        .frame(minHeight: 38)
        .background(Color.accentColor.opacity(0.09), in: RoundedRectangle(cornerRadius: 12))
        .frame(minHeight: 44)
        .contentShape(Rectangle())
    }

    @ViewBuilder private func directoryMenus(_ directory: ForkAlbumDirectory) -> some View {
        let category = directory.categories.first { $0.id == forkCategory }?.name
        let groups = directory.groups(in: forkCategory)
        Menu {
            Picker("Album partitions", selection: Binding(get: { forkCategory }, set: { forkCategory = $0; forkGroup = nil })) {
                Text("默认").tag(Optional(ForkAlbumDirectory.defaultCategory))
                ForEach(directory.categories) { Text(verbatim: $0.name).tag(Optional($0.id)) }
            }
        } label: {
            directoryChip(category ?? L10n.string("默认"))
        }
        .accessibilityIdentifier("album-category-filter")
        Image(systemName: "chevron.right").font(.caption.weight(.medium)).foregroundStyle(.secondary).accessibilityHidden(true)
        Menu {
            Picker("相簿分组", selection: $forkGroup) {
                Text("全部分组").tag(String?.none)
                ForEach(groups, id: \.self) { name in
                    Text(verbatim: name.isEmpty ? L10n.string("未分组") : directory.groupLabel(name)).tag(Optional(name))
                }
            }
        } label: {
            directoryChip(forkGroup.map { $0.isEmpty ? L10n.string("未分组") : directory.groupLabel($0) } ?? L10n.string("全部分组"))
        }
        .accessibilityIdentifier("album-group-filter")
    }

    private func albumDirectoryFilters(_ directory: ForkAlbumDirectory?) -> some View {
        HStack(spacing: 8) {
            Button("Album partitions", systemImage: "chevron.left") { showPartitions() }
                .labelStyle(.iconOnly).frame(width: 36, height: 44)
                .accessibilityIdentifier("album-partitions-back")
            if let directory {
                directoryMenus(directory)
            } else {
                Text(verbatim: store.partitions?.first { $0.id == forkCategory }?.name ?? L10n.string("默认")).font(.headline)
            }
            Spacer(minLength: 0)
            if forkGroup != nil {
                Button("清除目录筛选", systemImage: "xmark.circle") { forkGroup = nil }
                    .labelStyle(.iconOnly).foregroundStyle(.secondary)
                    .frame(width: 36, height: 44)
            }
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 16)
    }

    private var isSearchExpanded: Bool {
        tabSelectionState.isAlbumSearchExpanded
    }

    private var canDismissSearchBySwipe: Bool {
        isSearchExpanded && listVisible && navigationPath.isEmpty && tabSelectionState.canActivateContent(in: .albums)
    }

    /// 控件行至少44点，并为当前文字行保留完整高度；不把动态字号塞回固定44高的UIKit分段框。
    private var headerRowHeight: CGFloat {
        AlbumOverviewHeaderLayout.controlRowHeight(fontSize: scopeFontSize, textHeight: headerTextHeight)
    }

    /// 只按窗口与当前字号生成几何，不缓存旧宽度或改变搜索/排序/相簿卡片的身份。
    private func headerLayout(for metrics: AlbumReflowMetrics) -> AlbumOverviewHeaderLayout {
        .init(availableWidth: metrics.width, fontSize: scopeFontSize, textHeight: headerTextHeight, searchExpanded: isSearchExpanded)
    }

    /// 快捷键只属于可交互的相簿根页；保留的旧导航树、其他tab、查看器或管理sheet不能响应后方命令。
    private var headerInteractionsEnabled: Bool {
        listVisible && navigationPath.isEmpty && !showsAlbumManagement && viewerPresentations.activeID == nil
            && scenePhase == .active && tabSelectionState.canActivateContent(in: .albums) && !scopeSlide.isActive
    }

    var body: some View {
        GeometryReader { geometry in
            let viewportWidth = geometry.size.width
            let width = viewportWidth + geometry.safeAreaInsets.leading + geometry.safeAreaInsets.trailing
            let viewportHeight = geometry.size.height
            Group {
                // The initial bottom anchor needs the complete padded extent,
                // including the measured label height, at the first layout.
                if forkCategory == nil {
                    partitionPicker
                } else if let albumLabelHeight, !store.isWaitingForInitialContent {
                    albumContent(availableWidth: width, viewportHeight: viewportHeight, labelHeight: albumLabelHeight)
                } else {
                    Color.clear
                }
            }
            .overlay(alignment: .topLeading) {
                AlbumLabelMeasurement()
                    .frame(width: AlbumReflowMetrics.overview(availableWidth: width).coverWidth)
                    .hidden()
                    .onGeometryChange(for: CGFloat.self) {
                        viewportWidth > 0 && viewportHeight > 0 ? $0.size.height : 0
                    } action: { height in
                        guard height > 0 else { return }
                        if let albumLabelHeight, abs(albumLabelHeight - height) <= 0.01 {
                            return
                        }
                        let isFirstMeasurement = albumLabelHeight == nil
                        albumLabelHeight = height
                        if isFirstMeasurement {
                            openingLayoutMeasured()
                        }
                    }
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
            }
        }
        // The navigation container can change its top safe area as a prepared
        // tab attaches. Use the window inset for this overview's layout.
        .ignoresSafeArea(.container, edges: .top)
        .overlay {
            if forkCategory != nil {
                LoadingStateView(isLoading: store.isWaitingForInitialContent || albumLabelHeight == nil, label: "Loading albums")
            }
        }
        .toolbar(.hidden, for: .navigationBar)
        .task(id: tabSelectionState.selection == .albums ? LoadRequest(publication: index?.albumIndex.publication ?? 0, choosingPartition: forkCategory == nil, endpoint: activeEndpoint) : nil) {
            guard tabSelectionState.selection == .albums else { return }
            if forkCategory == nil {
                await store.loadPartitions()
            } else {
                await store.load()
                await loadSmartAlbums()
            }
        }
        .navigationDestination(for: AlbumSummary.self) { album in
            Group {
                if album.id.hasPrefix("smart:") {
                    if let scope = accountScope, let rule = currentCatalog.rules.first(where: { $0.id == album.id }) {
                        SmartAlbumView(rule: rule, scope: scope, media: media, assetDetails: assetDetails, local: persistence as? SQLiteLibraryIndexStore)
                            .id(rule)
                    } else {
                        ContentUnavailableView("Smart album unavailable", systemImage: "rectangle.stack")
                            .toolbar(.visible, for: .navigationBar)
                    }
                } else {
                    AlbumDetailView(album: album, source: source, media: media, assetDetails: assetDetails,
                                    activeEndpoint: activeEndpoint, scrollToLatestRequest: scrollToLatestRequest,
                                    persistence: persistence, scope: accountScope,
                                    timelineRuntime: timelineSessions.runtime(albumID: album.id, namespace: accountScope?.cacheNamespace ?? "unscoped"),
                                    viewerPresentations: viewerPresentations,
                                    tabSelectionState: tabSelectionState, tabBarTop: $tabBarTop, showAccount: showAccount)
                }
            }
            .cardNavigationDestination(id: album.id, in: albumTransition)
        }
        .sheet(isPresented: $showsAlbumManagement, onDismiss: { Task { await refreshDirectory() } }) {
            AlbumManagementView(controller: media.management, source: source, media: media)
        }
        .onChange(of: media.management.revision) { _, _ in
            if tabSelectionState.selection == .albums {
                index?.albumIndex.start(refreshDirectory: true)
                Task { await refreshDirectory() }
            }
        }
        .accessibilityIdentifier("albums-root")
        .background { CardNavigationRootAnchor(root: navigationRoot).allowsHitTesting(false) }
        .onChange(of: tabSelectionState.selection) { _, current in
            if current != .albums {
                dismissSearch(animated: false)
            }
            cancelAlbumReflow()
            scopeSlide.cancel(clearCache: true)
        }
        .albumSearchSwipe(enabled: canDismissSearchBySwipe, dismiss: dismissSearchBySwipe)
        .nativeEdgeBackAction(active: canDismissSearchBySwipe, animatesContent: false, action: dismissSearchBySwipe)
    }

    /// availableWidth为含横向安全区的窗口点宽，viewportHeight为可见窗口点高，labelHeight为当前字号实测卡片标题高度。
    /// 返回原有稳定相簿树；标题栏总高度同时用于内容留白、滚动指示和重排可用视口，查询/转场仍由原状态控制。
    private func albumContent(availableWidth: CGFloat, viewportHeight: CGFloat, labelHeight: CGFloat) -> some View {
        let metrics = AlbumReflowMetrics.overview(availableWidth: availableWidth, labelHeight: labelHeight)
        let directory = directory
        let clearance = headerLayout(for: metrics).contentTopClearance(windowTopInset: windowTopInset)
            + headerRowHeight
        let request = reorderGeneration
        let albums = filtered(in: directory)
        let directoryAnchor: UnitPoint = .top
        let blocks = directory?.blocks(albums, id: \.id) ?? [(group: "", items: albums)]
        let openingEnd = max(0, viewportHeight) * CGFloat(TimelineGridOrder.openingScreenCount)
        return ScrollViewReader { proxy in
            let grid = ScrollView {
                VStack(spacing: 16) {
                    if catalogUnavailable {
                        Button { Task { await loadSmartAlbums() } } label: {
                            Label("Smart album unavailable", systemImage: "arrow.clockwise")
                        }
                    }
                    if let error = store.errorMessage, !store.albums.isEmpty {
                        Button { Task { await store.load(fresh: true) } } label: {
                            Label(error, systemImage: "arrow.clockwise").font(.callout)
                        }.padding(.horizontal)
                    }
                    if store.errorMessage != nil, !store.hasLoaded {
                        ErrorStateView(title: "Couldn’t Load Albums") { Task { await store.load(fresh: true) } }
                    } else if directory == nil, !allowsUnpartitionedAlbums {
                        ErrorStateView(title: "Server album extensions could not be loaded.") { Task { await store.load() } }
                    } else if albums.isEmpty {
                        ContentUnavailableView(
                            query.isEmpty ? (contentScope == .shared ? "No Shared Albums" : "No Albums") : "No Results",
                            systemImage: "rectangle.stack",
                            description: Text(L10n.string(query.isEmpty ? "Albums available to this account will appear here." : "Try another album name."))
                        )
                    } else {
                        VStack(spacing: 20) {
                            ForEach(blocks, id: \.group) { block in
                                if forkGroup == nil, let directory {
                                    Text(verbatim: block.group.isEmpty ? "未分组" : directory.groupLabel(block.group))
                                        .font(.title2.bold()).frame(maxWidth: .infinity, alignment: .leading)
                                        .accessibilityAddTraits(.isHeader)
                                }
                                let sections = directory?.sections(block.items, group: block.group, id: \.id) ?? [(heading: "", items: block.items)]
                                ForEach(sections, id: \.heading) { section in
                                    albumSection(section.heading, group: block.group, albums: section.items, metrics: metrics,
                                                 clearance: clearance, proxy: proxy, request: request,
                                                 openingEnd: section.items.first?.id == blocks.first?.items.first?.id ? openingEnd : 0)
                                }
                            }
                        }
                        .albumPinch(enabled: listVisible && !voiceOverEnabled,
                                    canBegin: { canBeginAlbumPinch(at: $0) },
                                    canReceive: { canReceiveAlbumPinch(at: $0) },
                                    newInputBegan: { pinchInteraction.prepareForNewInput() },
                                    update: { state, magnification, location in
                                        handleAlbumPinch(state: state, magnification: magnification,
                                                         location: location, metrics: metrics)
                                    })
                        .scrollTargetLayout()
                        .padding(.horizontal, 16)
                        .transition(.identity)
                        .transaction { transaction in
                            guard reflowCompletion.claim(request) else { return }
                            transaction.addAnimationCompletion(criteria: .removed) {
                                guard reorderGeneration == request, !pinchInteraction.isActive else { return }
                                isReordering = false
                                pinchSettling = false
                            }
                        }
                        .animation(isReordering && !pinchInteraction.isActive && !reduceMotion ? .smooth(duration: 0.35) : nil, value: request)
                    }
                }
                .padding(.vertical)
                // Count header clearance in the scroll extent from the first
                // layout, so attachment cannot rebase the bottom offset.
                .padding(.top, clearance)
                .onGeometryChange(for: AlbumScopeContentGeometry.self) { [scopeName = contentScope.rawValue] geometry in
                    AlbumScopeContentGeometry(scope: scopeName, height: geometry.size.height)
                } action: { scopeSlide.contentChanged($0) }
                .background { AlbumScopeSlideAnchor(slide: scopeSlide) }
                .onGeometryChange(for: AlbumScrollGeometry.self) { geometry in
                    let rect = geometry.bounds(of: .scrollView) ?? .zero
                    return AlbumScrollGeometry(offset: max(0, rect.minY), topInset: 0,
                                               viewportHeight: rect.height, contentHeight: geometry.size.height)
                } action: { new in
                    guard new.viewportHeight > 0 else { return }
                    scopeSlide.scrollChanged(scope: contentScope.rawValue, geometry: new)
                    if reflowViewport.visibleHeight != max(0, new.viewportHeight - clearance) {
                        cancelAlbumReflow()
                    }
                    reflowViewport.visibleHeight = max(0, new.viewportHeight - clearance)
                }
                // Explicit bottom requests include the trailing clearance.
                // This stable target installs no content-resize anchoring.
                .id(AlbumDiscoveryScrollTarget.content)
            }
            .ignoresSafeArea(.container, edges: .horizontal)
            .scrollDisabled(pinchInteraction.isActive)
            .contentMargins(.top, clearance, for: .scrollIndicators)

            let positioned = grid.initialScrollAnchor(directoryAnchor, align: true)
            .onChange(of: forkGroup) {
                collapsedHeadings.removeAll()
                cancelAlbumReflow()
                scopeSlide.cancel(clearCache: true)
                proxy.scrollTo(AlbumDiscoveryScrollTarget.content, anchor: directoryAnchor)
            }
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { frame in
                reflowViewport.frame = frame
            }
            .onAppear {
                if contentScope != scope, !scopeSlide.isActive {
                    contentScope = scope
                }
                listVisible = true
            }
            .onDisappear {
                listVisible = false
                searchFocusRequest = nil
                searchFocused = false
                cancelAlbumReflow()
                scopeSlide.cancel(clearCache: true)
                // Navigation retains this ScrollView. Geometry callbacks report
                // changes, so an unchanged frame is not sent again on return.
                // Keep its measured geometry; visibility gates input while hidden.
            }

            positioned.onChange(of: scrollToLatestRequest) {
                guard listVisible, !albums.isEmpty else { return }
                cancelAlbumReflow()
                scopeSlide.cancel(clearCache: true)
                withAnimation(reduceMotion ? nil : .smooth(duration: 0.35)) { proxy.scrollTo(AlbumDiscoveryScrollTarget.content, anchor: directoryAnchor) }
            }
            .galleryScrollPhase { phase in
                if phase == .interacting, !pinchInteraction.isActive {
                    reflowViewport.cancelMotion()
                }
            }

            .refreshable { await store.load(fresh: true) }
            .onChange(of: contentScope) {
                cancelAlbumReflow()
                // A scope is a new collection. Sort/mode changes continue to
                // use their existing viewport and touched-album policies.
                withTransaction(Transaction(animation: nil)) {
                    proxy.scrollTo(AlbumDiscoveryScrollTarget.content, anchor: directoryAnchor)
                }
                scopeSlide.start()
            }
            .onChange(of: Set(albums.map(\.id))) { _, _ in cancelAlbumReflow() }
            .onChange(of: metrics) { _, _ in
                cancelAlbumReflow()
                scopeSlide.cancel(clearCache: true)
            }
            .onChange(of: clearance) { _, new in
                // 字号或分行高度可独立于窗口尺寸变化；立即更新可用视口，避免下一次手势仍沿用旧标题高度。
                reflowViewport.visibleHeight = max(0, reflowViewport.frame.height - new)
                cancelAlbumReflow()
                scopeSlide.cancel(clearCache: true)
            }
            .onChange(of: reduceMotion) { _, _ in
                cancelAlbumReflow()
                scopeSlide.cancel(clearCache: true)
            }
            .onChange(of: voiceOverEnabled) { _, _ in
                cancelAlbumReflow()
                scopeSlide.cancel(clearCache: true)
            }
            .onChange(of: scenePhase) { _, phase in
                if phase != .active {
                    scopeSlide.cancel(clearCache: true)
                } else if contentScope != scope {
                    contentScope = scope
                }
            }
            .onChange(of: query) { _, _ in collapsedHeadings.removeAll(); scopeSlide.cancel(clearCache: true) }
            .onChange(of: store.albums) { _, _ in scopeSlide.cancel(clearCache: true) }
            .onReceive(NotificationCenter.default.publisher(for: UIApplication.didReceiveMemoryWarningNotification)) { _ in
                scopeSlide.cancel(clearCache: true)
            }
            .onChange(of: scopeSlide.phase) { _, new in
                // Cached viewport motion gets its own render pass. Building
                // All's live card tree must not delay its first visible frame.
                if new == .installing || new == .idle, contentScope != scope {
                    withTransaction(Transaction(animation: nil)) { contentScope = scope }
                }
            }
            .allowsHitTesting(!scopeSlide.isActive)
            .overlay {
                AlbumScopeSlideHost(slide: scopeSlide)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .ignoresSafeArea(.container, edges: [.top, .horizontal])
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
            }
            .animation(nil, value: isSearchExpanded)
            .overlay(alignment: .top) {
                VStack(spacing: 0) {
                    albumHeader(metrics: metrics)
                    albumDirectoryFilters(directory)
                        .frame(height: headerRowHeight)
                        .disabled(!headerInteractionsEnabled)
                }
                .background(.bar)
            }
            .scrollDismissesKeyboard(.interactively)
        }
    }

    /// metrics固定当前窗口宽度；用同一控件树切换单/双行位置，防止大字号被固定44高的分段框裁切。
    private func albumHeader(metrics: AlbumReflowMetrics) -> some View {
        let layout = headerLayout(for: metrics)
        return AlbumOverviewHeader(layout: layout, scope: Binding(get: { scope }, set: selectAlbumScope), fontSize: scopeFontSize) {
            searchControl(width: layout.searchFrame.width)
        } options: {
            albumOptions(metrics: metrics)
        }
        .disabled(!headerInteractionsEnabled)
        .modifier(AlbumOverviewHeaderInsets(windowTopInset: windowTopInset))
        .background {
            ZStack {
                TimelineMemoryGradientBackdrop(visible: true, extended: true, reduceMotion: reduceMotion)
                    .ignoresSafeArea(edges: .top)
                // Fill the gaps between controls so taps cannot open albums underneath.
                Color.clear
                    .contentShape(.rect)
                    .onTapGesture {}
                    .accessibilityHidden(true)
            }
        }
        .ignoresSafeArea(.container, edges: .horizontal)
    }

    /// width为当前标题栏分配的搜索宽度；Cmd-F始终打开/聚焦，展开后的独立关闭按钮支持Escape。
    private func searchControl(width: CGFloat) -> some View {
        let focusRequest = searchFocusRequest
        return HStack(spacing: 0) {
            Button { focusAlbumSearch() } label: {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 20))
                    .frame(width: headerControlSize, height: headerRowHeight)
                    .contentShape(.circle)
            }
            .buttonStyle(.plain)
            .keyboardShortcut("f", modifiers: .command)
            .hoverEffect(.highlight)
            .accessibilityLabel("Search Albums")
            .accessibilityIdentifier("albums-search-button")

            if isSearchExpanded {
                TextField("Search Albums", text: $query)
                    .focused($searchFocused)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.search)
                    .accessibilityIdentifier("albums-search")
                    .transition(.opacity)
                    .task(id: focusRequest) {
                        guard let focusRequest, searchFocusRequest == focusRequest, canDismissSearchBySwipe, !Task.isCancelled else { return }
                        searchFocusRequest = nil
                        searchFocused = true
                    }
                Button { dismissSearch() } label: {
                    Image(systemName: "xmark").font(.system(size: 20))
                        .frame(width: headerControlSize, height: headerRowHeight).contentShape(.circle)
                }
                .buttonStyle(.plain).keyboardShortcut(.cancelAction).hoverEffect(.highlight)
                .accessibilityLabel("Close Search")
                .accessibilityIdentifier("albums-search-close-button")
            }
        }
        .frame(width: width, height: headerRowHeight, alignment: .leading)
        .clipped()
        .adaptiveGlassEffect(.regular.interactive(), in: .capsule)
    }

    /// 目录与排序共用入口，选择目录后在标题栏保留快捷切换和清除按钮。
    private func albumOptions(metrics: AlbumReflowMetrics) -> some View {
        return Menu {
            if media.management.client != nil {
                Button("相簿管理", systemImage: "rectangle.stack") { showsAlbumManagement = true }
                Divider()
            }
            if let message = store.forkErrorMessage {
                Text(L10n.string(message))
            }
            Menu("Sort Albums", systemImage: "arrow.up.arrow.down") {
                Toggle("按目录顺序", isOn: $followsDirectory)
                Picker("Sort Albums", selection: Binding(get: { sort }, set: { followsDirectory = false; updateAlbumLayout(sort: $0, direction: sortDirection, metrics: metrics) })) {
                    ForEach(AlbumSort.allCases) { Text(L10n.string($0.rawValue)).tag($0) }
                }
                Divider()
                Picker("Order", selection: Binding(get: { sortDirection }, set: { followsDirectory = false; updateAlbumLayout(sort: sort, direction: $0, metrics: metrics) })) {
                    ForEach(AlbumSortDirection.allCases) { Text(L10n.string($0.rawValue)).tag($0) }
                }
                .pickerStyle(.inline)
            }
            Divider()
            Toggle("List View", systemImage: "list.bullet", isOn: Binding(get: { showsList }, set: { updateAlbumLayout(sort: sort, direction: sortDirection, list: $0, metrics: metrics) }))
        } label: {
            Image(systemName: "arrow.up.arrow.down")
                .font(.system(size: 20)).frame(width: headerControlSize, height: headerRowHeight)
        }
        .buttonStyle(.plain)
        .adaptiveGlassEffect(.regular.interactive(), in: .circle)
        .hoverEffect(.highlight)
        .accessibilityLabel("Album Options")
    }

    /// 对当前可交互相簿根页打开或聚焦搜索；重复Cmd-F保留查询，不把快捷键当作关闭按钮。
    private func focusAlbumSearch() {
        guard headerInteractionsEnabled else { return }
        if isSearchExpanded {
            searchFocused = true
        } else {
            expandSearch()
        }
    }

    private func expandSearch() {
        guard !isSearchExpanded, !scopeSlide.isActive, tabSelectionState.canActivateContent(in: .albums) else { return }
        cancelAlbumReflow()
        searchFocusRequest = UUID()
        withAnimation(reduceMotion ? nil : .smooth(duration: 0.3)) {
            tabSelectionState.isAlbumSearchExpanded = true
        }
    }

    private func dismissSearch(animated: Bool = true) {
        guard isSearchExpanded else { return }
        searchFocusRequest = nil
        searchFocused = false
        query = ""
        withAnimation(animated && !reduceMotion ? .smooth(duration: 0.3) : nil) {
            tabSelectionState.isAlbumSearchExpanded = false
        }
    }

    private func dismissSearchBySwipe() {
        guard canDismissSearchBySwipe else { return }
        dismissSearch()
    }

    /// album为真实相簿，compact/progress为原卡片向列表的布局端点/进度，metrics为当前窗口几何；proxy执行原滚动锚定。
    /// generation拒绝旧重排回调，initiallyMounted保留原首次挂载策略；返回稳定按钮，锚点只改用当前完整标题栏高度。
    private func albumSection(_ heading: String, group: String, albums: [AlbumSummary], metrics: AlbumReflowMetrics, clearance: CGFloat,
                              proxy: ScrollViewProxy, request: Int, openingEnd: CGFloat) -> some View {
        var layout = metrics
        layout.fillsFromTop = true
        let key = group + "\u{0}" + heading
        let collapsed = !heading.isEmpty && collapsedHeadings.contains(key)
        return VStack(spacing: 8) {
            if !heading.isEmpty {
                Button {
                    if collapsed { collapsedHeadings.remove(key) } else { collapsedHeadings.insert(key) }
                } label: {
                    HStack(spacing: 8) {
                        Text(verbatim: heading).font(.title3.bold()).multilineTextAlignment(.leading)
                        Image(systemName: collapsed ? "chevron.right" : "chevron.down").font(.caption.bold()).foregroundStyle(.secondary)
                        Text("\(albums.count) 本").font(.subheadline).foregroundStyle(.secondary).fixedSize()
                        Rectangle().fill(Color(uiColor: .separator)).frame(height: 0.5).frame(minWidth: 12)
                    }
                    .frame(minHeight: 44).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(.isHeader)
                .accessibilityValue(collapsed ? "已折叠" : "已展开")
                .accessibilityIdentifier("album-section-" + heading)
            }
            if !collapsed {
                AlbumReflowLayout(progress: albumLayoutProgress, metrics: layout) {
                    ForEach(Array(albums.enumerated()), id: \.element.id) { index, album in
                        let frame = layout.frame(at: index, count: albums.count, list: showsList)
                        albumLink(album, compact: showsList, progress: albumLayoutProgress,
                                  metrics: layout, clearance: clearance, proxy: proxy, generation: request,
                                  initiallyMounted: frame.minY < openingEnd)
                    }
                }
            }
        }
    }

    private func albumLink(_ album: AlbumSummary, compact: Bool, progress: CGFloat, metrics: AlbumReflowMetrics, clearance: CGFloat,
                           proxy: ScrollViewProxy, generation: Int, initiallyMounted: Bool) -> some View
    {
        Button { activateAlbum(album) } label: {
            AlbumCard(album: album, media: media, compact: compact, progress: progress, sort: sort, persistence: persistence,
                      scope: accountScope, transitionNamespace: albumTransition, coverWidth: metrics.coverWidth,
                      listWidth: metrics.width, isReordering: isReordering, initiallyMounted: initiallyMounted,
                      keepsTransitionSource: transitionAlbumID == album.id, coverRevision: album.thumbnailAssetID.flatMap { coverAssets[$0]?.updatedAt } ?? store.coverRevisions[album.id],
                      coverHash: album.thumbnailAssetID.flatMap { coverAssets[$0]?.thumbhash })
                      // Retain the accepted inner text/layout endpoints. The outer
                      // wrapper reports the current animated proposal to scrolling.
                      .frame(height: metrics.itemSize(progress: progress).height, alignment: .top)
                      .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .top)
        }
        .buttonStyle(.plain)
        // Resolve each album's movement before drawing its descendants. Without
        // this boundary, sort interpolation can span far-apart text positions
        // in multi-thousand-point drawing surfaces across the scroll content.
        .geometryGroup()
        .allowsHitTesting(!isReordering || pinchInteraction.isActive || pinchSettling)
        .id(album.id)
        .transition(.identity)
        .onGeometryChange(for: AlbumReflowItemGeometry.self) {
            AlbumReflowItemGeometry(frame: $0.frame(in: .global), size: $0.size)
        } action: { geometry in
            guard generation == reorderGeneration else { return }
            reflowViewport.items[album.id] = geometry.frame
            if let anchor = reflowViewport.consumeMotionSample(albumID: album.id, size: geometry.size, generation: generation) {
                let alignment = anchor.alignment(for: geometry.size.height, topClearance: clearance)
                withTransaction(Transaction(animation: nil)) {
                    proxy.scrollTo(anchor.albumID, anchor: UnitPoint(x: 0.5, y: alignment))
                }
            }
        }
        .onDisappear { reflowViewport.items[album.id] = nil }
        .accessibilityIdentifier("album-\(album.id)")
        .accessibilityAction { activateAlbum(album, accessibility: true) }
    }

    private func selectAlbumScope(_ next: AlbumScope) {
        guard scope != next, !scopeSlide.isActive else { return }
        let canCacheSource = !isReordering && !pinchInteraction.isActive
        cancelAlbumReflow()
        withTransaction(Transaction(animation: nil)) {
            if !reduceMotion, listVisible, store.hasLoaded, let albumLabelHeight {
                let viewport = reflowViewport.usableFrame
                scopeSlide.prepare(current: contentScope.rawValue, target: next.rawValue,
                                   key: AlbumScopeCaptureKey(albums: combined, category: forkCategory, group: forkGroup, query: query, sort: sort,
                                                             direction: sortDirection, list: showsList,
                                                             labelHeight: albumLabelHeight, viewport: viewport.size),
                                   cacheSource: canCacheSource, viewport: viewport,
                                   direction: next == .shared ? .next : .previous)
                scopeSlide.start()
            }
            scope = next
            // Cache misses still prepare new content behind the outgoing image.
            // A cache hit already has all pixels needed for the entire slide.
            if !scopeSlide.isActive || !scopeSlide.hasPreparedIncoming {
                contentScope = next
            }
        }
    }

    private func activateAlbum(_ album: AlbumSummary, accessibility: Bool = false) {
        guard !isReordering, !pinchInteraction.isActive, !scopeSlide.isActive,
              accessibility || !pinchInteraction.blocksAlbumActivation
        else { return }
        transitionAlbumID = album.id
        searchFocusRequest = nil
        searchFocused = false
        openAlbum(album, navigationRoot.isSettledRoot)
    }

    private func updateAlbumLayout(sort nextSort: AlbumSort, direction: AlbumSortDirection, list: Bool? = nil,
                                   metrics: AlbumReflowMetrics)
    {
        let nextList = list ?? showsList
        guard sort != nextSort || sortDirection != direction || showsList != nextList else { return }
        pinchInteraction.end(cancelled: true)
        let changesSort = sort != nextSort || sortDirection != direction
        let anchor = showsList != nextList && !changesSort ? reflowViewport.anchor(in: filtered.map(\.id)) : nil
        withTransaction(Transaction(animation: nil)) {
            reorderGeneration &+= 1
            pinchSettling = false
            let destination = metrics.itemSize(progress: nextList ? 1 : 0)
            reflowViewport.beginMotion(anchor: anchor, destinationSize: destination, generation: reorderGeneration)
            isReordering = !reduceMotion
            sort = nextSort
            sortDirection = direction
            showsList = nextList
            albumLayoutProgress = nextList ? 1 : 0
            // Only the album layout installs animation. Its selected item's
            // actual size drives anchoring; completion never requests scrolling.
        }
    }

    private func cancelAlbumReflow() {
        withTransaction(Transaction(animation: nil)) {
            pinchInteraction.end(cancelled: true)
            reflowViewport.cancelMotion()
            guard isReordering || pinchSettling || albumLayoutProgress != (showsList ? 1 : 0) else { return }
            reorderGeneration &+= 1
            isReordering = false
            pinchSettling = false
            albumLayoutProgress = showsList ? 1 : 0
        }
    }

    private func canReceiveAlbumPinch(at point: CGPoint) -> Bool {
        listVisible && !scopeSlide.isActive && tabSelectionState.canActivateContent(in: .albums)
            && reflowViewport.usableFrame.contains(point)
    }

    private func canBeginAlbumPinch(at point: CGPoint) -> Bool {
        canReceiveAlbumPinch(at: point) && store.hasLoaded && !filtered.isEmpty
            && (!isReordering || pinchSettling) && !searchFocused && !voiceOverEnabled && !pinchInteraction.isActive
    }

    private func handleAlbumPinch(state: UIGestureRecognizer.State, magnification: CGFloat, location: CGPoint, metrics: AlbumReflowMetrics) {
        switch state {
        case .began:
            guard canBeginAlbumPinch(at: location),
                  let anchor = reflowViewport.anchor(in: filtered.map(\.id), at: location) else { return }
            let progress = pinchSettling ? metrics.progress(for: anchor.itemFrame.size) ?? albumLayoutProgress : albumLayoutProgress
            withTransaction(Transaction(animation: nil)) {
                reorderGeneration &+= 1
                pinchSettling = false
                isReordering = true
                albumLayoutProgress = progress
                reflowViewport.beginMotion(anchor: anchor, destinationSize: nil, generation: reorderGeneration)
                pinchInteraction.begin(showsList: showsList, anchor: anchor, progress: progress)
            }
        case .changed, .ended:
            guard listVisible, tabSelectionState.canActivateContent(in: .albums), !searchFocused, !voiceOverEnabled else {
                cancelAlbumReflow()
                return
            }
            if let progress = pinchInteraction.update(magnification: magnification), !reduceMotion {
                withTransaction(Transaction(animation: nil)) {
                    albumLayoutProgress = progress
                }
            }
            if state == .ended {
                finishAlbumPinch(metrics: metrics, cancelled: false)
            }
        case .cancelled, .failed:
            finishAlbumPinch(metrics: metrics, cancelled: true)
        default:
            break
        }
    }

    private func finishAlbumPinch(metrics: AlbumReflowMetrics, cancelled: Bool) {
        guard let result = pinchInteraction.end(cancelled: cancelled) else { return }
        guard filtered.contains(where: { $0.id == result.anchor.albumID }) else {
            cancelAlbumReflow()
            return
        }
        withTransaction(Transaction(animation: nil)) {
            reorderGeneration &+= 1
            let target: CGFloat = result.list ? 1 : 0
            pinchSettling = !reduceMotion && abs(albumLayoutProgress - target) > 0.001
            isReordering = pinchSettling
            showsList = result.list
            reflowViewport.finishInteractiveMotion(destinationSize: metrics.itemSize(progress: target), generation: reorderGeneration)
            albumLayoutProgress = target
        }
    }
}

/// Local viewport wiring; both album scopes and root pages use the same animator.
@MainActor
@Observable
private final class AlbumScopeSlide {
    enum Phase: String { case idle, preparing, animating, installing }
    private(set) var phase = Phase.idle
    var isActive: Bool {
        phase != .idle
    }

    var hasPreparedIncoming: Bool {
        capturedIncoming
    }

    @ObservationIgnored weak var anchor: UIView?
    @ObservationIgnored weak var stageHost: UIView?
    @ObservationIgnored private weak var scrollView: UIScrollView?
    @ObservationIgnored private var cover: UIView?
    @ObservationIgnored private var outgoing: UIView?
    @ObservationIgnored private var incoming: UIView?
    @ObservationIgnored private var animator: UIViewPropertyAnimator?
    @ObservationIgnored private var targetScope = ""
    @ObservationIgnored private var capturedIncoming = false
    @ObservationIgnored private var cachedViewports: [String: UIView] = [:]
    @ObservationIgnored private var cacheKey: AlbumScopeCaptureKey?
    @ObservationIgnored private var cacheStyle = UIUserInterfaceStyle.unspecified
    @ObservationIgnored private var readinessTimeout: Task<Void, Never>?
    @ObservationIgnored private var contentGeometry: AlbumScopeContentGeometry?
    @ObservationIgnored private var scrollGeometry: AlbumScrollGeometry?
    @ObservationIgnored private var direction = NativeTabPageDirection.next
    @ObservationIgnored private var generation = 0

    var scrollViewContainingAnchor: UIScrollView? {
        var ancestor = anchor?.superview
        while let view = ancestor, !(view is UIScrollView) {
            ancestor = view.superview
        }
        return ancestor as? UIScrollView
    }

    func prepare(current: String, target: String, key: AlbumScopeCaptureKey,
                 cacheSource: Bool, viewport: CGRect, direction: NativeTabPageDirection)
    {
        cancel()
        guard let scroll = scrollViewContainingAnchor,
              let window = scroll.window, let stageHost, stageHost.window === window,
              !stageHost.isDescendant(of: scroll),
              !stageHost.bounds.isEmpty, !viewport.isEmpty else { return }
        if cacheKey != key || cacheStyle != scroll.traitCollection.userInterfaceStyle {
            cachedViewports.removeAll()
            cacheKey = key
            cacheStyle = scroll.traitCollection.userInterfaceStyle
        }
        // Use UIKit's current frame; a root transition can leave SwiftUI's
        // last global x-coordinate offscreen until its next geometry callback.
        let nativeFrame = scroll.convert(scroll.bounds, to: window)
        let bottom = nativeFrame.maxY - scroll.adjustedContentInset.bottom
        // Keep the real header above both pages. Its material must sample the
        // sliding content under it, including the region above the album rows.
        let top = nativeFrame.minY
        let nativeViewport = CGRect(x: nativeFrame.minX, y: top,
                                    width: nativeFrame.width, height: bottom - top)
        let crop = scroll.convert(nativeViewport, from: window).intersection(scroll.bounds)
        guard !crop.isEmpty,
              let captured = scroll.resizableSnapshotView(from: crop, afterScreenUpdates: false, withCapInsets: .zero)
        else { return }
        let container = UIView(frame: scroll.convert(crop, to: stageHost))
        container.clipsToBounds = true
        container.isUserInteractionEnabled = false
        container.accessibilityElementsHidden = true
        let resolved = scroll.backgroundColor?.resolvedColor(with: scroll.traitCollection)
        let background: UIColor = if let resolved, resolved.cgColor.alpha == 1 {
            resolved
        } else {
            UIColor.systemBackground.resolvedColor(with: scroll.traitCollection)
        }
        container.backgroundColor = background
        container.isOpaque = true
        let from = UIView(frame: container.bounds)
        let to = UIView(frame: container.bounds)
        from.backgroundColor = background
        to.backgroundColor = background
        from.isOpaque = true
        to.isOpaque = true
        from.isUserInteractionEnabled = false
        to.isUserInteractionEnabled = false
        from.accessibilityElementsHidden = true
        to.accessibilityElementsHidden = true
        to.isHidden = true
        captured.frame = CGRect(origin: .zero, size: crop.size)
        captured.isUserInteractionEnabled = false
        captured.accessibilityElementsHidden = true
        from.addSubview(captured)
        let nativeBottom = max(-scroll.adjustedContentInset.top,
                               scroll.contentSize.height + scroll.adjustedContentInset.bottom - scroll.bounds.height)
        if cacheSource, abs(scroll.contentOffset.y - nativeBottom) < 1 {
            cachedViewports[current] = captured
        }
        let cached = cachedViewports[target]
        if let cached, cached.bounds.size == crop.size {
            cached.frame = to.bounds
            to.addSubview(cached)
            capturedIncoming = true
        } else {
            capturedIncoming = false
        }
        container.addSubview(from)
        container.addSubview(to)
        stageHost.addSubview(container)
        cover = container
        outgoing = from
        incoming = to
        scrollView = scroll
        targetScope = target
        self.direction = direction
        phase = .preparing
        armTimeout(for: .preparing)
    }

    func start() {
        guard phase == .preparing, capturedIncoming, let outgoing, let incoming else { return }
        readinessTimeout?.cancel()
        readinessTimeout = nil
        let request = generation
        // UIKit animates only owned viewport stages. SwiftUI can install the
        // incoming collection behind them without rebasing an animated view.
        let animation = NativePageSlideAnimation.makeAnimator(from: outgoing, to: incoming,
                                                              direction: direction, width: outgoing.bounds.width)
        incoming.isHidden = false
        animation.addCompletion { [weak self] _ in
            guard let self, generation == request else { return }
            beginInstallation()
        }
        animator = animation
        phase = .animating
        animation.startAnimation()
    }

    func contentChanged(_ value: AlbumScopeContentGeometry) {
        if phase == .installing, value.scope != targetScope {
            return
        }
        contentGeometry = value
        if let scrollGeometry {
            _ = finishInstallation(scope: value.scope, geometry: scrollGeometry)
                || captureIncoming(scope: value.scope, geometry: scrollGeometry)
        }
    }

    func scrollChanged(scope: String, geometry: AlbumScrollGeometry) {
        scrollGeometry = geometry
        _ = finishInstallation(scope: scope, geometry: geometry) || captureIncoming(scope: scope, geometry: geometry)
    }

    private func nativeContentIsReady(scope: String, geometry: AlbumScrollGeometry) -> Bool {
        guard isActive, scope == targetScope,
              let contentGeometry, contentGeometry.scope == scope,
              abs(contentGeometry.height - geometry.contentHeight) < 1,
              let scrollView,
              abs(scrollView.contentSize.height - geometry.contentHeight) < 1,
              abs(scrollView.adjustedContentInset.top - geometry.topInset) < 1,
              abs(scrollView.adjustedContentInset.bottom - geometry.bottomInset) < 1,
              abs(max(0, scrollView.contentOffset.y + scrollView.adjustedContentInset.top) - geometry.offset) < 1,
              abs(geometry.offset - max(0, geometry.contentHeight - geometry.viewportHeight)) < 1
        else { return false }
        return true
    }

    private func captureIncoming(scope: String, geometry: AlbumScrollGeometry) -> Bool {
        guard phase == .preparing, !capturedIncoming, nativeContentIsReady(scope: scope, geometry: geometry),
              let scrollView, let cover, let incoming else { return false }
        capturedIncoming = true
        let crop = scrollView.convert(cover.bounds, from: cover).intersection(scrollView.bounds)
        guard !crop.isEmpty,
              let captured = scrollView.resizableSnapshotView(from: crop, afterScreenUpdates: true, withCapInsets: .zero)
        else {
            cancel()
            return false
        }
        UIView.performWithoutAnimation {
            captured.frame = CGRect(origin: .zero, size: crop.size)
            captured.isUserInteractionEnabled = false
            captured.accessibilityElementsHidden = true
            incoming.addSubview(captured)
        }
        cachedViewports[targetScope] = captured
        start()
        return true
    }

    private func beginInstallation() {
        animator = nil
        phase = .installing
        if let scrollGeometry, finishInstallation(scope: targetScope, geometry: scrollGeometry) {
            return
        }
        armTimeout(for: .installing)
    }

    private func finishInstallation(scope: String, geometry: AlbumScrollGeometry) -> Bool {
        guard phase == .installing, nativeContentIsReady(scope: scope, geometry: geometry) else { return false }
        cancel()
        return true
    }

    private func armTimeout(for waitingPhase: Phase) {
        readinessTimeout?.cancel()
        let request = generation
        readinessTimeout = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(500))
            guard !Task.isCancelled, let self, generation == request, phase == waitingPhase else { return }
            cancel()
        }
    }

    func cancel(clearCache: Bool = false) {
        generation &+= 1
        readinessTimeout?.cancel()
        readinessTimeout = nil
        if animator?.state == .active {
            animator?.stopAnimation(true)
        }
        animator = nil
        cover?.removeFromSuperview()
        cover = nil
        outgoing = nil
        incoming = nil
        scrollView = nil
        capturedIncoming = false
        if clearCache {
            cachedViewports.removeAll()
            cacheKey = nil
        }
        phase = .idle
    }
}

/// Declare the native stage below the complete SwiftUI header, rather than
/// inserting a sibling above SwiftUI's shared drawing surface at runtime.
private struct AlbumScopeSlideHost: UIViewRepresentable {
    let slide: AlbumScopeSlide

    func makeUIView(context _: Context) -> UIView {
        let view = UIView()
        view.isUserInteractionEnabled = false
        view.accessibilityElementsHidden = true
        slide.stageHost = view
        return view
    }

    func updateUIView(_ uiView: UIView, context _: Context) {
        slide.stageHost = uiView
    }
}

private struct AlbumScopeSlideAnchor: UIViewRepresentable {
    let slide: AlbumScopeSlide
    func makeUIView(context _: Context) -> UIView {
        let view = UIView()
        view.isUserInteractionEnabled = false
        view.accessibilityElementsHidden = true
        slide.anchor = view
        return view
    }

    func updateUIView(_ view: UIView, context _: Context) {
        slide.anchor = view
    }
}

@available(iOS 18.0, *)
private struct AlbumSearchDismissSwipe: UIGestureRecognizerRepresentable {
    let enabled: Bool
    let dismiss: () -> Void

    func makeCoordinator(converter _: CoordinateSpaceConverter) -> Coordinator {
        Coordinator()
    }

    func makeUIGestureRecognizer(context: Context) -> UISwipeGestureRecognizer {
        let swipe = UISwipeGestureRecognizer()
        swipe.direction = .left
        swipe.cancelsTouchesInView = false
        swipe.isEnabled = enabled
        swipe.delegate = context.coordinator
        return swipe
    }

    func updateUIGestureRecognizer(_ swipe: UISwipeGestureRecognizer, context _: Context) {
        if swipe.isEnabled != enabled {
            swipe.isEnabled = enabled
        }
    }

    func handleUIGestureRecognizerAction(_ swipe: UISwipeGestureRecognizer, context _: Context) {
        if enabled, swipe.state == .ended {
            dismiss()
        }
    }

    final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        func gestureRecognizer(_: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
            var candidate = touch.view
            while let view = candidate {
                if view is UITextField || view is UITextView {
                    return false
                }
                candidate = view.superview
            }
            return true
        }

        func gestureRecognizer(_: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
            other is UIPanGestureRecognizer
        }
    }
}

private struct AlbumLabelMeasurement: View {
    var body: some View {
        VStack(spacing: 4) {
            Text("1 item").font(.caption).lineLimit(1)
            Text("Album").font(.headline).lineLimit(2, reservesSpace: true)
        }
    }
}

private struct AlbumCard: View {
    let album: AlbumSummary
    let media: MediaLibraryController
    let compact: Bool
    let progress: CGFloat
    let sort: AlbumSort
    let persistence: (any AlbumCatalogStoring)?
    let scope: MediaAccountScope?
    let transitionNamespace: Namespace.ID
    let coverWidth: CGFloat
    let listWidth: CGFloat
    let isReordering: Bool
    let initiallyMounted: Bool
    let keepsTransitionSource: Bool
    let coverRevision: Date?
    let coverHash: String?
    @State private var mounted: Bool?
    @State private var nearby = false

    var body: some View {
        Group {
            if keepsTransitionSource || (mounted ?? initiallyMounted) {
                AlbumCardReflowLayout(progress: progress, coverWidth: coverWidth, listWidth: listWidth) {
                    cover
                    labels(compact: false)
                        .opacity(1 - progress)
                        .accessibilityHidden(compact)
                    labels(compact: true)
                        .opacity(progress)
                        .accessibilityHidden(!compact)
                    Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary)
                        .opacity(progress)
                        .accessibilityHidden(!compact)
                }
            } else {
                Color.clear
                    .accessibilityLabel(album.title)
                    .accessibilityValue(album.id.hasPrefix("smart:") ? L10n.string("Smart album") : album.countLabel)
            }
        }
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
        .onGeometryChange(for: Bool.self) { geometry in
            guard let viewport = geometry.bounds(of: .scrollView(axis: .vertical)),
                  !viewport.isEmpty, geometry.size.width > 0, geometry.size.height > 0
            else { return false }
            let frame = CGRect(origin: .zero, size: geometry.size)
            let margin = max(viewport.height / 2, frame.height)
            return frame.intersects(viewport.insetBy(dx: 0, dy: -margin))
        } action: { next in
            nearby = next
            if next || !isReordering { updateMount(next) }
        }
        .onChange(of: isReordering) { _, active in
            if !active {
                updateMount(nearby)
            }
        }
    }

    private func updateMount(_ shouldMount: Bool) {
        guard mounted != shouldMount else { return }
        mounted = shouldMount
    }

    private func labels(compact: Bool) -> some View {
        VStack(alignment: .center, spacing: 4) {
            HStack(spacing: 4) {
                if album.isShared {
                    Image(systemName: "person.2.fill")
                        .accessibilityLabel("Shared album")
                }
                if album.id.hasPrefix("smart:") {
                    Label("Smart album", systemImage: "sparkles")
                } else if let date = sort.date(in: album) {
                    Text("\(album.countLabel) · \(date.formatted(.dateTime.month(.abbreviated).day().year().locale(L10n.locale)))")
                } else {
                    Text(album.countLabel)
                }
            }
            .font(.caption).foregroundStyle(.secondary)
            .lineLimit(1).minimumScaleFactor(0.85)
            Text(album.title).font(.headline).foregroundStyle(.primary)
                .lineLimit(2, reservesSpace: !compact)
                .multilineTextAlignment(.center)
        }.frame(maxWidth: .infinity, alignment: .center)
    }

    private var cover: some View {
        let cornerRadius = DesignMetrics.defaultCornerRadius + (12 - DesignMetrics.defaultCornerRadius) * progress
        return AlbumCover(album: album, media: media, persistence: persistence, scope: scope,
                          requestWidth: coverWidth, cachedRevision: coverRevision, coverHash: coverHash)
        .clipShape(.rect(cornerRadius: cornerRadius))
        .cardNavigationSource(id: album.id, in: transitionNamespace, cornerRadius: cornerRadius)
    }
}

private struct AlbumCover: View {
    @Environment(\.displayScale) private var displayScale
    let album: AlbumSummary
    let media: MediaLibraryController

    let persistence: (any AlbumCatalogStoring)?
    let scope: MediaAccountScope?
    let requestWidth: CGFloat
    let cachedRevision: Date?
    let coverHash: String?
    @State private var revision: Date?

    var body: some View {
        GeometryReader { geometry in
            let descriptor = album.thumbnailAssetID.flatMap { id in
                (cachedRevision ?? revision).map {
                    AlbumReflowMetrics.coverDescriptor(assetID: id, revision: $0, width: requestWidth, scale: displayScale)
                }
            }
            Group {
                if let descriptor {
                    ImmichThumbnail(descriptor: descriptor, media: media, cacheOnly: true,
                                    placeholderImage: TimelineThumbhashPreview.image(coverHash).map { UIImage(cgImage: $0) },
                                    animatesImageLoading: false)
                } else {
                    Rectangle().fill(.quaternary)
                        .overlay { Image(systemName: "rectangle.stack").foregroundStyle(.secondary) }
                }
            }
            .frame(width: geometry.size.width, height: geometry.size.height)
            .clipped()
        }
        .accessibilityHidden(true)
        .task(id: "\(album.thumbnailAssetID ?? "none")|\(album.catalogRevision)|\(String(describing: cachedRevision))") {
            guard cachedRevision == nil, let assetID = album.thumbnailAssetID else { return }
            let canonical: Date? = if let persistence, let scope {
                try? await persistence.albumCoverRevision(scope: scope, albumID: album.id, assetID: assetID)
            } else {
                nil
            }
            guard !Task.isCancelled else { return }
            revision = canonical ?? album.updatedAt
        }
    }
}

@MainActor
private final class AlbumTimelineSessions {
    private var runtimes: [String: [String: TimelineSemanticRuntime]] = [:]

    func runtime(albumID: String, namespace: String) -> TimelineSemanticRuntime {
        if let runtime = runtimes[namespace]?[albumID] {
            return runtime
        }
        let runtime = TimelineSemanticRuntime()
        runtimes[namespace, default: [:]][albumID] = runtime
        return runtime
    }
}

private struct AlbumDetailView: View {
    let album: AlbumSummary
    let source: any AlbumReading & TimelineReading
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let activeEndpoint: URL?
    let scrollToLatestRequest: Int
    let timelineRuntime: TimelineSemanticRuntime
    let viewerPresentations: AssetViewerPresentationStore
    let tabSelectionState: NativeTabSelectionState
    @Binding var tabBarTop: CGFloat
    let showAccount: () -> Void
    @Environment(LibraryIndexController.self) private var index: LibraryIndexController?
    @Environment(\.dismiss) private var dismiss
    @State private var detail: AlbumSummary
    @State private var store: PhotosTimelineStore
    @State private var reader: AlbumTimelineReader
    @State private var presentation = PhotosPresentationState(
        store: UserDefaultsPresentationPreferencesStore(key: "album-presentation-preferences")
    )
    @State private var path: [PhotosRangeRoute] = []
    @State private var metadataError: String?
    @State private var metadataReload = 0
    @State private var showsDetails = false

    init(album: AlbumSummary, source: any AlbumReading & TimelineReading, media: MediaLibraryController,
         assetDetails: any AssetDetailReading, activeEndpoint: URL?,
         scrollToLatestRequest: Int,
         persistence: (any AlbumCatalogStoring)?, scope: MediaAccountScope?,
         timelineRuntime: TimelineSemanticRuntime,
         viewerPresentations: AssetViewerPresentationStore, tabSelectionState: NativeTabSelectionState,
         tabBarTop: Binding<CGFloat>, showAccount: @escaping () -> Void)
    {
        self.album = album
        self.source = source
        self.media = media
        self.assetDetails = assetDetails
        self.activeEndpoint = activeEndpoint
        self.scrollToLatestRequest = scrollToLatestRequest
        self.timelineRuntime = timelineRuntime
        self.viewerPresentations = viewerPresentations
        self.tabSelectionState = tabSelectionState
        _tabBarTop = tabBarTop
        self.showAccount = showAccount
        _detail = State(initialValue: album)
        let reader = AlbumTimelineReader(source: source, albumID: album.id, revision: album.catalogRevision,
                                         persistence: persistence, scope: scope)
        _reader = State(initialValue: reader)
        _store = State(initialValue: PhotosTimelineStore(reader: reader, openingSource: .init(label: "album") {
            guard let scope, let window = try await reader.openingWindow(limit: $0),
                  !Task.isCancelled, media.scope == scope else { return nil }
            media.registerWarmedThumbnails(
                LibraryThumbnailCache.projectIndexedThumbnails(records: window.thumbnails, scope: scope), replacing: false
            )
            return window.snapshot
        }))
    }

    var body: some View {
        PhotosView(store: store, presentation: presentation, media: media, assetDetails: assetDetails,
                   navigationPath: $path, tabBarTop: $tabBarTop, timelineRuntime: timelineRuntime,
                   scrollToLatestRequest: scrollToLatestRequest,
                   contentName: detail.title,
                   rootAccessibilityID: "album-assets-\(album.id)", collectionTitle: detail.title,
                   collectionSubtitle: detail.countLabel, browseAlbumID: album.id, collectionInfoAction: { showsDetails = true },
                   compactChromeChanged: { _ in }, tabSelectionState: tabSelectionState,
                   tabDestination: .albums, viewerPresentations: viewerPresentations, showAccount: showAccount)
            .sheet(isPresented: $showsDetails) {
                NavigationStack {
                    Form {
                        Section {
                            Text(detail.countLabel)
                            if let owner = detail.ownerName, !owner.isEmpty {
                                LabeledContent("Owner", value: owner)
                            }
                            if detail.isShared {
                                Label("Shared Album", systemImage: "person.2")
                            }
                            if !detail.description.isEmpty {
                                Text(detail.description)
                            }
                            LabeledContent("Updated", value: detail.updatedAt.formatted(date: .abbreviated, time: .shortened))
                        }
                        if let metadataError {
                            Section {
                                Text(metadataError).foregroundStyle(.secondary)
                                Button("Retry Album Details") { metadataReload &+= 1 }
                            }
                        }
                    }
                    .navigationTitle(detail.title)
                    .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { showsDetails = false } } }
                }
                .presentationDetents([.medium, .large])
            }
            .task(id: "\(index?.albumIndex.publication ?? 0)|\(metadataReload)") {
                await store.load()
                guard !Task.isCancelled else { return }
                if let scope = media.scope {
                    let ids = store.sections.lazy.flatMap(\.assets).prefix(240).map(\.id)
                    index?.albumIndex.notePage(Array(ids), account: scope)
                }
                do {
                    guard let loaded = try await reader.localSummary() else {
                        if await reader.usesLocalCatalog, !Task.isCancelled { dismiss() }
                        return
                    }
                    guard !Task.isCancelled else { return }
                    detail = loaded
                    metadataError = nil
                    if await reader.needsRefresh(for: loaded.catalogRevision), !Task.isCancelled {
                        await store.refresh()
                    }
                } catch {
                    guard !Task.isCancelled else { return }
                    metadataError = error.localizedDescription
                }
            }
            .onChange(of: activeEndpoint) { _, endpoint in
                store.routeDidChange(isReachable: endpoint != nil)
            }
    }
}

private extension View {
    @ViewBuilder
    func albumSearchSwipe(enabled: Bool, dismiss: @escaping () -> Void) -> some View {
        if #available(iOS 18.0, *) {
            gesture(AlbumSearchDismissSwipe(enabled: enabled, dismiss: dismiss))
        } else {
            horizontalPan17(enabled: enabled) { state, translation, _ in
                if state == .ended, translation.x < -60 {
                    dismiss()
                }
            }
        }
    }

    @ViewBuilder
    func albumPinch(enabled: Bool, canBegin: @escaping (CGPoint) -> Bool, canReceive: @escaping (CGPoint) -> Bool,
                    newInputBegan: @escaping () -> Void, update: @escaping (UIGestureRecognizer.State, CGFloat, CGPoint) -> Void) -> some View
    {
        if #available(iOS 18.0, *) {
            gesture(AlbumPinchGesture(enabled: enabled, canBegin: canBegin, canReceive: canReceive,
                                      newInputBegan: newInputBegan, update: update))
        } else {
            modifier(AlbumMagnification(enabled: enabled, begin: newInputBegan, update: update))
        }
    }
}

private struct AlbumMagnification: ViewModifier {
    let enabled: Bool
    let begin: () -> Void
    let update: (UIGestureRecognizer.State, CGFloat, CGPoint) -> Void
    @State private var origin: CGPoint?
    @State private var frame = CGRect.zero
    @GestureState private var active = false

    func body(content: Content) -> some View {
        content.onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { frame = $0 }
            .simultaneousGesture(MagnifyGesture().updating($active) { _, state, _ in state = true }
                .onChanged { value in
                    guard enabled else { return }
                    if origin == nil {
                        begin()
                        let point = CGPoint(x: frame.minX + value.startAnchor.x * frame.width, y: frame.minY + value.startAnchor.y * frame.height)
                        origin = point
                        update(.began, 1, point)
                    }
                    if let origin {
                        update(.changed, value.magnification, origin)
                    }
                }
                .onEnded { value in
                    if let origin {
                        update(.ended, value.magnification, origin)
                    }
                    origin = nil
                    begin()
                })
            .onChange(of: active) { _, active in
                if !active, let point = origin {
                    update(.cancelled, 1, point)
                    origin = nil
                    begin()
                }
            }
    }
}

@MainActor
private extension AlbumSummary {
    var countLabel: String {
        assetCount == 1 ? L10n.string("1 item") : L10n.text("\(assetCount) items")
    }
}
