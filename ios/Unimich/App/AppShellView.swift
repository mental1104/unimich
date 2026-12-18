import Nuke
import NukeUI
import Observation
import SwiftUI
import UIKit

@MainActor
@Observable
private final class AlbumsOverviewState {
    var store: AlbumsStore?
    var windowTopInset: CGFloat?
    var hasMeasuredOpeningLayout = false
}

struct AppShellView: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.scenePhase) private var exportScenePhase

    let session: AccountSession
    let profile: ConnectionProfile
    let activeRoute: ActiveConnectionRoute?
    let routeStatus: ConnectionRouteStatus
    let photos: PhotosTimelineStore
    let videos: PhotosTimelineStore
    let assetDetails: any AssetDetailReading
    let albumSource: any AlbumReading & TimelineReading
    let presentation: PhotosPresentationState
    let media: MediaLibraryController
    let libraryIndex: LibraryIndexController
    let saveProfile: (ConnectionProfileDraft) async -> ConnectionProfileSaveResult
    let signOut: (Bool) async -> Void
    var primaryContentLoadingChanged: ((Bool) -> Void)?
    var sessionController: AppSessionController?
    #if DEBUG
        var previewRepository: ImmichTimelineRepository?
    #endif

    private var browsingRepository: ImmichTimelineRepository? {
        #if DEBUG
            if let previewRepository {
                return previewRepository
            }
        #endif
        return albumSource as? ImmichTimelineRepository
    }

    @State private var tabSelectionState = NativeTabSelectionState()
    @State private var tabContentActivationState = NativeTabContentActivationState()
    @State private var timelineRotationState = TimelineRotationState()
    @State private var photosTimelineRuntime = TimelineSemanticRuntime()
    @State private var videosTimelineRuntime = TimelineSemanticRuntime()
    @State private var tabBarTop: CGFloat = 0
    @State private var compactPhotosTabs = false
    @State private var compactVideosTabs = false
    @State private var groupedMediaOwner: NativeTabDestination = .photos
    @State private var photosScrollRequest = 0
    @State private var videosScrollRequest = 0
    @State private var albumsScrollRequest = 0
    @State private var albumsOverview = AlbumsOverviewState()
    @State private var savedPhotos = SavedPhotosLibrary()
    @State private var libraryOpening = LibraryOpeningState()
    @State private var librarySection: NativeTabDestination = .albums
    @State private var language = AppLanguageSettings.shared
    @State private var videoPresentation = PhotosPresentationState(
        store: UserDefaultsPresentationPreferencesStore(key: "video-presentation-preferences")
    )
    @State private var groupedScrollRequests: [NativeTabDestination: Int] = [:]
    @State private var photosRangeRequest: TimelineLibraryRangeRequest?
    @State private var videosRangeRequest: TimelineLibraryRangeRequest?
    @State private var rangeRequestGeneration = 0
    @State private var photosPath: [PhotosRangeRoute] = []
    @State private var videosPath: [PhotosRangeRoute] = []
    @State private var albumsPath = NavigationPath()
    @State private var albumAfterPathRecovery: AlbumSummary?
    @State private var libraryPath = NavigationPath()
    @State private var libraryNavigationRoot = CardNavigationRoot()
    @State private var libraryPushGeneration = 0
    @State private var libraryCardAfterPathRecovery: LibraryHubDestination?
    @State private var searchPath = NavigationPath()
    @State private var photosSearchPresented = false
    @State private var sidebarSearchRequest: LibrarySidebarSearchRequest?
    @State private var sidebarCollectionRequest: LibrarySidebarCollectionRequest?
    @State private var sidebarOwnsLibraryPath = false
    @State private var sidebarNavigationFailed = false
    @State private var legacyViewerPresented = false
    @State private var viewerPresentations = AssetViewerPresentationStore()
    @State private var photosContentLoading = true
    @State private var videosContentLoading = true

    private enum Panel: String, Identifiable {
        case account, search, pending, memories, sharedLinks, tags
        var id: String {
            rawValue
        }
    }

    @State private var panel: Panel?
    @State private var showsStudio = false
    @State private var showsSync = false
    @State private var peoplePath = NavigationPath()
    @State private var mapPath = NavigationPath()
    @State private var restoreFilterFor: MediaAccountScope?

    private var mainMediaDestination: NativeTabDestination {
        switch tabSelectionState.selection {
        case .weeks, .months, .years, .videos: tabSelectionState.selection
        default: tabSelectionState.filter == .videos ? .videos : .photos
        }
    }

    private var rootCollectionNavigation: LibraryCollectionNavigation {
        .init(tabBarTop: $tabBarTop, tabSelectionState: nil, viewerPresentations: viewerPresentations,
              viewerVisibilityChanged: setViewerPresented)
    }

    private var placesMapSource: LibraryPlacesMapSource? {
        sessionController.map {
            LibraryPlacesMapSource(store: $0.libraryIndexStore, scope: MediaAccountScope(session: session), index: libraryIndex)
        }
    }

    @ViewBuilder private func directoryRoot(_ directory: LibraryDirectory) -> some View {
        let people = directory == .people
        let title = people ? "People" : "Map"
        NativeTabContentGate(destination: people ? .people : .map, title: title, activationState: tabContentActivationState) {
            NavigationStack(path: people ? $peoplePath : $mapPath) {
                if let source = browsingRepository {
                    if people, libraryOpening.preferences?.peopleEnabled == false {
                        ContentUnavailableView(L10n.string(title), systemImage: directory.symbol)
                    } else {
                        LibraryDirectoryView(directory: directory, store: people ? libraryOpening.people : libraryOpening.places,
                                             source: source, media: media, assetDetails: assetDetails, context: rootCollectionNavigation,
                                             placesMapSource: placesMapSource, rootAccount: showAccount)
                            .navigationDestination(for: LibraryNestedCardDestination.self) { destination in
                                destination.makeView()
                                    .nativeEdgeBack(canBegin: false, priority: 25) { _ in }
                            }
                    }
                } else {
                    ContentUnavailableView(L10n.string(title), systemImage: directory.symbol)
                }
            }
        }
    }

    private var tabShell: some View {
        @Bindable var navigation = tabSelectionState
        // The native tab retains its hosting root across selections.
        let overviewState = albumsOverview
        return NativeAppTabShell(
            selection: $navigation.selection,
            tabBarTop: $tabBarTop,
            rotationState: timelineRotationState,
            contentActivationState: tabContentActivationState,
            preparedDestinations: tabContentActivationState.preparedDestinations,
            compactOwner: nil,
            isViewerPresented: viewerPresented,
            pageSwipeEnabled: pageSwipeEnabled,
            albumSearchExpanded: { tabSelectionState.isAlbumSearchExpanded },
            pageInteractionChanged: { tabSelectionState.isPageInteractionActive = $0 },
            photosScrollRequest: photosScrollRequest,
            videosScrollRequest: videosScrollRequest,
            albumsScrollRequest: albumsScrollRequest,
            groupedScrollRequests: groupedScrollRequests,
            groupedMediaOwner: groupedMediaOwner,
            timelineRangeRequestGeneration: rangeRequestGeneration,
            languageCode: language.selection.resolvedCode(),
            librarySection: librarySection,
            libraryAtRoot: librarySection == .albums ? albumsPath.isEmpty : libraryPath.isEmpty,
            selectLibrarySection: { section in
                librarySection = section
                tabSelectionState.selection = section
            },
            libraryContentRevision: .init(
                profile: profile,
                activeRoute: activeRoute,
                routeStatus: routeStatus
            ),
            photosRetapped: {
                photosScrollRequest &+= 1
                compactPhotosTabs = false
            },
            videosRetapped: {
                videosScrollRequest &+= 1
                compactVideosTabs = false
            },
            albumsRetapped: retapAlbums,
            libraryRetapped: retapLibrary,
            groupedTabRetapped: { destination in
                groupedScrollRequests[destination, default: 0] &+= 1
            },
            account: AnyView(
                NavigationStack {
                    MyView(session: session, profile: profile, activeRoute: activeRoute, routeStatus: routeStatus,
                           libraryIndex: libraryIndex, saveProfile: saveProfile, signOut: signOut, sessionController: sessionController)
                }
            ),
            photos: AnyView(
                NativeTabContentGate(
                    destination: .photos,
                    title: "Photos",
                    activationState: tabContentActivationState
                ) {
                    NavigationStack {
                        PhotosView(
                            store: photos,
                            presentation: presentation,
                            media: media,
                            assetDetails: assetDetails,
                            navigationPath: $photosPath,
                            tabBarTop: $tabBarTop,
                            rotationState: timelineRotationState,
                            timelineRuntime: photosTimelineRuntime,
                            scrollToLatestRequest: photosScrollRequest,
                            requestedLibraryRange: photosRangeRequest,
                            requestedLibraryRangeHandled: { photosRangeRequest = nil },
                            compactChromeChanged: { compact in
                                compactPhotosTabs = compact
                                if compact, tabSelectionState.selection == .photos {
                                    groupedMediaOwner = .photos
                                }
                            },
                            viewerVisibilityChanged: setViewerPresented,
                            loadingVisibilityChanged: primaryContentLoadingChanged == nil ? nil : { photosContentLoading = $0 },
                            tabSelectionState: tabSelectionState,
                            tabDestination: .photos,
                            viewerPresentations: viewerPresentations,
                            showAccount: showAccount,
                            sidebarNavigation: navigateSidebar,
                            bottomPull: openPhotosSearch
                        )
                        #if DEBUG
                        .navigationDestination(isPresented: $openBrowse) {
                            if let source = browsingRepository {
                                BrowseView(source: source, scope: .timeline, title: L10n.string("Filters"), media: media,
                                           assetDetails: assetDetails, presentations: viewerPresentations)
                            }
                        }
                        #endif
                        .accessibilityAction(named: Text("Search"), openPhotosSearch)
                        .overlay {
                            if photosSearchPresented {
                                SearchView(source: albumSource as? ImmichTimelineRepository, media: media,
                                           assetDetails: assetDetails, showAccount: showAccount,
                                           sidebarRequest: sidebarSearchRequest, sidebarRequestConsumed: { id in
                                               if sidebarSearchRequest?.id == id {
                                                   sidebarSearchRequest = nil
                                               }
                                           })
                                           .background(.background)
                                           .safeAreaInset(edge: .top, spacing: 0) {
                                               HStack {
                                                   Text("Search").font(.headline)
                                                   Spacer()
                                                   Button("Close") { photosSearchPresented = false }
                                                       .accessibilityIdentifier("photos-search-close")
                                               }.padding().background(.bar)
                                           }
                                           .accessibilityIdentifier("photos-inline-search")
                            }
                        }
                    }
                }
            ),
            videos: AnyView(
                NativeTabContentGate(
                    destination: .videos,
                    title: "Videos",
                    activationState: tabContentActivationState
                ) {
                    NavigationStack {
                        PhotosView(
                            store: videos,
                            presentation: videoPresentation,
                            media: media,
                            assetDetails: assetDetails,
                            navigationPath: $videosPath,
                            tabBarTop: $tabBarTop,
                            rotationState: timelineRotationState,
                            timelineRuntime: videosTimelineRuntime,
                            scrollToLatestRequest: videosScrollRequest,
                            requestedLibraryRange: videosRangeRequest,
                            requestedLibraryRangeHandled: { videosRangeRequest = nil },
                            contentName: "Videos",
                            rootAccessibilityID: "videos-root",
                            compactChromeChanged: { compact in
                                compactVideosTabs = compact
                                if compact, tabSelectionState.selection == .videos {
                                    groupedMediaOwner = .videos
                                }
                            },
                            viewerVisibilityChanged: setViewerPresented,
                            loadingVisibilityChanged: primaryContentLoadingChanged == nil ? nil : { videosContentLoading = $0 },
                            tabSelectionState: tabSelectionState,
                            tabDestination: .videos,
                            viewerPresentations: viewerPresentations,
                            loadTimeline: {
                                if let sessionController {
                                    await sessionController.openVideosTimeline()
                                } else {
                                    await videos.load()
                                }
                            },
                            showAccount: showAccount,
                            sidebarNavigation: navigateSidebar,
                            bottomPull: openPhotosSearch
                        )
                    }
                }
            ),
            albums: AnyView(
                NativeTabContentGate(
                    destination: .albums,
                    title: "Albums",
                    activationState: tabContentActivationState
                ) {
                    if let store = overviewState.store, overviewState.windowTopInset != nil {
                        NavigationStack(path: $albumsPath) {
                            AlbumsView(store: store, source: albumSource, media: media, assetDetails: assetDetails,
                                       activeEndpoint: libraryReaderEndpoint,
                                       scrollToLatestRequest: albumsScrollRequest,
                                       persistence: sessionController?.libraryIndexStore, scope: MediaAccountScope(session: session),
                                       viewerPresentations: viewerPresentations,
                                       tabSelectionState: tabSelectionState, tabBarTop: $tabBarTop,
                                       navigationPath: $albumsPath,
                                       windowTopInset: 0,
                                       openingLayoutMeasured: { overviewState.hasMeasuredOpeningLayout = true },
                                       openAlbum: openAlbum,
                                       showAccount: showAccount)
                        }
                    }
                }
            ),
            library: AnyView(
                NativeTabContentGate(
                    destination: .library,
                    title: "Library",
                    activationState: tabContentActivationState
                ) {
                    NavigationStack(path: $libraryPath) {
                        LibraryView(
                            collections: PreviewFixtures.collections,
                            exports: media.exports,
                            savedPhotos: savedPhotos,
                            media: media,
                            collectionSource: sessionController?.timeline,
                            assetDetails: assetDetails,
                            session: session,
                            libraryIndex: libraryIndex,
                            navigationPath: $libraryPath,
                            navigationRoot: libraryNavigationRoot,
                            openLibraryCard: openLibraryCard,
                            reconcileNavigationRoot: reconcileLibraryNavigationRoot,
                            sessionController: sessionController,
                            tabSelectionState: tabSelectionState,
                            viewerPresentations: viewerPresentations,
                            tabBarTop: $tabBarTop,
                            viewerVisibilityChanged: setViewerPresented,
                            opening: libraryOpening,
                            hubReadyForRotation: tabContentActivationState.isHydrated(.library)
                        )
                    }
                }
            ),
            years: AnyView(
                NativeTabContentGate(
                    destination: .years,
                    title: "Years",
                    activationState: tabContentActivationState
                ) {
                    PhotosGroupedTabView(
                        kind: .years,
                        isSelected: tabSelectionState.selection == .years,
                        scrollToLatestRequest: groupedScrollRequests[.years, default: 0],
                        tabBarTop: tabBarTop,
                        store: groupedMediaStore,
                        presentation: groupedMediaPresentation,
                        media: media,
                        assetDetails: assetDetails,
                        contentName: groupedMediaContentName,
                        rangePinched: pinchGroupedRange,
                        timelineRuntime: groupedTimelineRuntime,
                        returnToTimeline: returnGroupedTimelineToRoot,
                        viewerVisibilityChanged: setViewerPresented,
                        showAccount: showAccount
                    )
                    .id(groupedMediaOwner)
                }
            ),
            months: AnyView(
                NativeTabContentGate(
                    destination: .months,
                    title: "Months",
                    activationState: tabContentActivationState
                ) {
                    PhotosGroupedTabView(
                        kind: .months,
                        isSelected: tabSelectionState.selection == .months,
                        scrollToLatestRequest: groupedScrollRequests[.months, default: 0],
                        tabBarTop: tabBarTop,
                        store: groupedMediaStore,
                        presentation: groupedMediaPresentation,
                        media: media,
                        assetDetails: assetDetails,
                        contentName: groupedMediaContentName,
                        rangePinched: pinchGroupedRange,
                        timelineRuntime: groupedTimelineRuntime,
                        returnToTimeline: returnGroupedTimelineToRoot,
                        viewerVisibilityChanged: setViewerPresented,
                        showAccount: showAccount
                    )
                    .id(groupedMediaOwner)
                }
            ),
            weeks: AnyView(
                NativeTabContentGate(
                    destination: .weeks,
                    title: "Weeks",
                    activationState: tabContentActivationState
                ) {
                    PhotosGroupedTabView(
                        kind: .weeks,
                        isSelected: tabSelectionState.selection == .weeks,
                        scrollToLatestRequest: groupedScrollRequests[.weeks, default: 0],
                        tabBarTop: tabBarTop,
                        store: groupedMediaStore,
                        presentation: groupedMediaPresentation,
                        media: media,
                        assetDetails: assetDetails,
                        contentName: groupedMediaContentName,
                        rangePinched: pinchGroupedRange,
                        timelineRuntime: groupedTimelineRuntime,
                        returnToTimeline: returnGroupedTimelineToRoot,
                        viewerVisibilityChanged: setViewerPresented,
                        showAccount: showAccount
                    )
                    .id(groupedMediaOwner)
                }
            ),
            search: AnyView(
                NativeTabContentGate(
                    destination: .search,
                    title: "Explore",
                    activationState: tabContentActivationState
                ) {
                    NavigationStack(path: $searchPath) {
                        if let source = browsingRepository {
                            ExploreOverview(source: source, media: media, assetDetails: assetDetails, opening: libraryOpening,
                                            active: tabSelectionState.selection == .search, placesMapSource: placesMapSource,
                                            context: rootCollectionNavigation, showAccount: showAccount,
                                            studio: { showsStudio = true }, search: { panel = .search })
                        } else {
                            ContentUnavailableView("Explore", systemImage: "safari",
                                                   description: Text("Connect to your library to explore photos."))
                        }
                    }
                }
            ),
            searchNavigationRequestID: sidebarSearchRequest?.id,
            photosSearchPresented: photosSearchPresented,
            searchAccountGeneration: media.management.generation,
            locations: sessionController?.locations,
            people: AnyView(directoryRoot(.people)),
            map: AnyView(directoryRoot(.places)),
            timelineDestination: mainMediaDestination,
            sidebarVisible: tabSelectionState.hasSidebar,
            libraryIndex: libraryIndex,
            avatarMedia: media
        )
    }

    private func openPhotosSearch() {
        guard !viewerPresented, !photosSearchPresented else { return }
        if tabSelectionState.selection == .videos {
            panel = .search
            return
        }
        guard photosPath.isEmpty, tabSelectionState.selection == .photos else { return }
        photosSearchPresented = true
    }

    @ViewBuilder private func panelView(_ value: Panel) -> some View {
        switch value {
        case .account:
            NavigationStack {
                MyView(session: session, profile: profile, activeRoute: activeRoute, routeStatus: routeStatus,
                       libraryIndex: libraryIndex, saveProfile: saveProfile, signOut: signOut, sessionController: sessionController)
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) { Button("Done") { panel = nil } }
                    }
            }
        case .search:
            NavigationStack {
                SearchView(source: albumSource as? ImmichTimelineRepository, media: media,
                           assetDetails: assetDetails, showAccount: showAccount)
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) { Button("Done") { panel = nil } }
                    }
            }
        case .pending, .memories, .sharedLinks, .tags:
            NavigationStack {
                if let source = browsingRepository {
                    if value == .tags {
                        LibraryTagDirectory(showAccount: showAccount, source: source, media: media, assetDetails: assetDetails)
                            .id(media.management.generation)
                    } else if value == .sharedLinks {
                        LibrarySharedLinksView(store: libraryOpening.links, source: source, media: media,
                                               assetDetails: assetDetails, context: rootCollectionNavigation)
                    } else if value == .pending {
                        LibraryPendingAlbumsView(source: source, ownerID: session.userID, media: media,
                                                 assetDetails: assetDetails, context: rootCollectionNavigation)
                    } else {
                        LibraryMemoriesView(source: source, catalog: libraryOpening.memories,
                                            media: media, assetDetails: assetDetails, context: rootCollectionNavigation)
                    }
                } else {
                    ContentUnavailableView("Library", systemImage: "photo")
                }
            }
        }
    }

    private var adaptiveNavigation: some View {
        GeometryReader { proxy in
            let wide = UIDevice.current.userInterfaceIdiom == .pad && proxy.size.width >= 840
            HStack(spacing: 0) {
                if wide {
                    PermanentLibrarySidebar(manager: media.management, selection: tabSelectionState.selection,
                                            navigate: navigateSidebar)
                        .padding(.top, proxy.safeAreaInsets.top)
                        .padding(.bottom, proxy.safeAreaInsets.bottom)
                        .frame(width: min(264, max(222, proxy.size.width * 0.228)))
                        .disabled(viewerPresented)
                    Divider()
                }
                tabShell
            }
            .environment(\.sidebarPreferences, libraryOpening.preferences)
            .onChange(of: wide, initial: true) { _, visible in tabSelectionState.updateSidebar(visible) }
        }
        .gallerySyncPresentation(isPresented: $showsSync) {
            GallerySyncPanel(media: media).environment(libraryIndex)
        }
        .fullScreenCover(isPresented: $showsStudio) {
            NavigationStack {
                if let source = browsingRepository {
                    StudioView(source: source, media: media)
                        .id(media.management.generation)
                } else {
                    ContentUnavailableView("Library", systemImage: "photo")
                        .toolbar { Button("Done") { showsStudio = false } }
                }
            }
        }
        .sheet(item: $panel) { value in
            panelView(value)
                .environment(libraryIndex)
                .environment(\.accountAvatarMedia, media)
        }
    }

    private var sidebarShell: some View {
        let overviewState = albumsOverview
        return adaptiveNavigation
            .task(id: sidebarCollectionRequest?.id) { await openSidebarCollection() }
            .onChange(of: media.management.generation) { _, _ in
                sidebarSearchRequest = nil
                photosSearchPresented = false
                sidebarCollectionRequest = nil
                sidebarNavigationFailed = false
                if sidebarOwnsLibraryPath {
                    libraryCardAfterPathRecovery = nil
                    libraryPushGeneration &+= 1
                    clearLibraryNavigationPath()
                    sidebarOwnsLibraryPath = false
                }
            }
            .alert("Unable to open collection", isPresented: $sidebarNavigationFailed) {
                Button("OK", role: .cancel) {}
            } message: { Text("Please open the sidebar and try again.") }
            .nativeEdgeBackRoot()
            .ignoresSafeArea(.container, edges: .all)
            .background {
                TimelineWindowSafeAreaReader { inset in
                    guard overviewState.windowTopInset != inset else { return }
                    overviewState.windowTopInset = inset
                }
            }
            .environment(\.accountAvatarMedia, media)
            // 同一管理观察器交付日期/伙伴索引核对，并通知原备份Controller；两条消费路径共用原账号上下文。
            .onChange(of: media.management.revision) { _, _ in
                sessionController?.libraryIndex.syncNow(metadataDates: media.management.takeMetadataDateProjections(),
                                                        partnerTimelineRefresh: media.management.takePartnerTimelineRefreshRequest(), manager: media.management)
                media.photoBackups.automaticManagementChanged()
                media.photoBackupAlbumAutomation.managementChanged(media.management.revision)
            }
            .onChange(of: media.photoBackups.running) {
                _, running in if !running {
                    media.photoBackupAlbumAutomation.contentsChanged()
                }
            }
            .onChange(of: media.localMediaMatches.revision) { _, _ in
                media.photoBackupAlbumAutomation.contentsChanged()
                media.refreshDeviceGalleryLinks()
            }
            .onChange(of: media.localMediaMatches.running) {
                _, running in if !running {
                    media.photoBackupAlbumAutomation.contentsChanged()
                }
            }
            .onChange(of: media.photoBackupAlbumSync.state.mappings) { _, _ in media.photoBackupAlbumAutomation.contentsChanged() }
            .onAppear { media.logShellPresented() }
    }

    private var lifecycleShell: some View {
        sidebarShell
            .task(id: "\(exportScenePhase):\(routeStatus):\(activeRoute?.endpoint.absoluteString ?? ""):\(session.userID)") {
                guard exportScenePhase == .active, routeStatus == .connected else { return }
                while !Task.isCancelled {
                    await libraryIndex.discoverServerUpdates(visibleSummaries: photos.serverBucketSummaries)
                    do { try await Task.sleep(for: .seconds(15)) } catch { return }
                }
            }
            .task(id: "\(routeStatus):\(media.hasShownStartupPhoto || photos.loadState == .empty)") {
                #if DEBUG
                    // 缓存首图可早于连接就绪；到达验收必须等待真实服务器路由，不能提前消费唯一启动机会。
                    guard media.hasShownStartupPhoto || photos.loadState == .empty,
                          let probe = LiveDeviceAcceptanceProbe.current,
                          probe.scenario != .arrivals || routeStatus == .connected,
                          probe.claimShellNavigation() else { return }
                    if probe.scenario == .cache {
                        showAccount()
                    } else {
                        tabSelectionState.selectMedia(probe.scenario == .video || probe.wantsVideoGrid ? .videos : .all, scope: nil)
                    }
                    if probe.scenario == .arrivals, let sessionController {
                        probe.startArrivals(session: sessionController)
                    }
                #endif
            }
            .onChange(of: media.photoBackups.backgroundAutomaticEnabled) { _, _ in
                // 冷恢复或明确修改同意后更新原系统请求；不会移动已排请求的最早日期。
                LibraryBackgroundSyncCoordinator.shared.scheduleNextSync()
            }
            .onChange(of: media.scope, initial: true) { _, _ in media.exports.detailReader = assetDetails }
            .onChange(of: exportScenePhase, initial: true) { _, phase in
                media.exports.sceneActivityChanged(active: phase == .active)
                // 来电、控制中心等短暂失焦无需中断正在传输的原片。
                if phase == .active || phase == .background {
                    media.photoBackups.automaticConditionsChanged(using: media.management, scope: media.scope, active: phase == .active)
                }
                media.photoBackupAlbumAutomation.conditionsChanged(using: media.management, scope: media.scope, active: phase == .active)
                if phase == .active {
                    // 恢复当前账号本机关联；只检查已有权限，重复前台事件复用当前扫描，不主动弹授权框。
                    media.localMediaMatches.restoreAndRefresh(using: media.management, scope: media.scope)
                    Task { await media.exports.reconcile() }
                }
            }
            .onChange(of: isPrimaryContentLoading, initial: true) { _, loading in
                primaryContentLoadingChanged?(loading)
                #if DEBUG
                    if !loading, pendingMap, tabSelectionState.selection == .photos {
                        pendingMap = false
                        tabSelectionState.selection = .map
                    }
                    if !loading, pendingBrowse, tabSelectionState.selection == .photos {
                        pendingBrowse = false
                        openBrowse = true
                    }
                #endif
            }
            .overlay(alignment: .topLeading) {
                #if DEBUG
                    if ProcessInfo.processInfo.arguments.contains("-ui-testing-range-library") {
                        Text(String(describing: tabBarTop))
                            .frame(width: 1, height: 1)
                            .opacity(0.01)
                            .allowsHitTesting(false)
                            .accessibilityIdentifier("timeline-test-tab-bar-top")
                    }
                #endif
            }
            .accessibilityHidden(viewerPresentations.activeID != nil)
            .overlay { AssetViewerPresentationOverlay(presentations: viewerPresentations) }
            .onChange(of: viewerPresented || !viewerPresentations.entries.isEmpty, initial: true) { _, presented in
                libraryIndex.setTimelinePublicationDeferred(presented)
                photos.setCatalogPublicationDeferred(presented)
                videos.setCatalogPublicationDeferred(presented)
            }
    }

    private var preparedShell: some View {
        let overviewState = albumsOverview
        return lifecycleShell
            .task(id: media.hasShownStartupPhoto || photos.loadState == .empty) {
                guard let sessionController, media.hasShownStartupPhoto || photos.loadState == .empty else { return }
                if !tabContentActivationState.isHydrated(.search) {
                    tabContentActivationState.prepare(.search)
                }
                async let videoOpening: Void = prepareVideosOpening(using: sessionController)
                if !tabContentActivationState.isHydrated(.library) {
                    tabContentActivationState.prepare(.library)
                }
                prepareAlbumsOpening(in: overviewState)
                await videoOpening
            }
            .task(id: libraryCoverRequest) {
                guard libraryCoverRequest.isActive, let source = sessionController?.timeline, let window = openingWindow else { return }
                await libraryOpening.prepareCovers(source: source, media: media, viewport: .init(window: window), camera: libraryCameraMetadata)
                if !Task.isCancelled, libraryCoverRequest.endpoint != nil {
                    libraryIndex.collections.start()
                }
            }
            .task(id: libraryPath.isEmpty && mayWarmLibraryCovers ? libraryIndex.collections.publicationRevision : nil) {
                guard libraryPath.isEmpty, libraryIndex.collections.publicationRevision > 0, mayWarmLibraryCovers,
                      let source = sessionController?.timeline, let window = openingWindow else { return }
                await libraryOpening.refreshIndexedCovers(revision: libraryIndex.collections.publicationRevision,
                                                          source: source, media: media, viewport: .init(window: window),
                                                          camera: libraryCameraMetadata)
            }
            .task(id: libraryIndex.collections.featureRevision) {
                guard libraryIndex.collections.featureRevision > 0, let source = sessionController?.timeline else { return }
                await libraryOpening.refreshIndexedPreferences(source: source)
            }
            .task(id: libraryCoverEndpoint == nil ? nil : libraryIndex.thumbnailWarmingLastUpdatedAt) {
                guard libraryCoverEndpoint != nil, libraryIndex.thumbnailWarmingLastUpdatedAt != nil,
                      let scale = openingWindow?.traitCollection.displayScale else { return }
                await libraryOpening.refreshIncompleteTakenCover(media: media, scale: scale)
            }
            .task(id: libraryPlacesCoverRequest) {
                guard let request = libraryPlacesCoverRequest, let sessionController, let scale = openingWindow?.traitCollection.displayScale else {
                    libraryOpening.placesCover.stop()
                    return
                }
                await libraryOpening.placesCover.prepare(store: sessionController.libraryIndexStore, scope: MediaAccountScope(session: session),
                                                         locations: sessionController.locations, dark: request.dark, scale: scale)
            }
            .task(id: libraryDestinationRequest) {
                guard libraryDestinationRequest.isActive else {
                    libraryOpening.stopDestinationImages()
                    return
                }
                guard let window = openingWindow else { return }
                let viewport = LibraryOpeningViewport(window: window)
                if let source = sessionController?.timeline {
                    await libraryOpening.prepareDestinations(source: source, media: media, viewport: viewport, camera: libraryCameraMetadata)
                }
            }
            .onChange(of: libraryIndex.lastUpdatedAt) {
                guard libraryCoverEndpoint != nil else { return }
                libraryIndex.collections.start()
            }
            .onChange(of: mayWarmLibraryCovers, initial: true) { _, active in
                if active {
                    savedPhotos.startObserving()
                } else {
                    savedPhotos.stopObserving()
                }
            }
            .onDisappear { savedPhotos.stopObserving() }
    }

    private var inventoryShell: some View {
        let inventoryContext = downloadsInventoryContext
        let historyCoverID = inventoryContext == nil ? nil : media.exports.latestCompletedDownload?.id
        return preparedShell
            .task(id: inventoryContext) {
                guard let context = inventoryContext else { return }
                await prepareSavedPhotosInventory(context)
                if !Task.isCancelled, let item = savedPhotos.items.first, let scale = openingWindow?.traitCollection.displayScale {
                    await savedPhotos.prepareCardCover(.init(item: item, pixels: LibraryCollectionCardMetrics.coverPixels(scale: scale)))
                }
            }
            .task(id: tabSelectionState.selection == .library ? inventoryContext : nil) {
                guard tabSelectionState.selection == .library, let context = inventoryContext, let window = openingWindow else { return }
                let viewport = LibraryOpeningViewport(window: window)
                libraryOpening.prepareHistoryRows(media: media, viewport: viewport)
                await prepareSavedPhotosInventory(context)
                guard !Task.isCancelled else { return }
                await libraryOpening.prepareDownloads(library: savedPhotos, scope: context.scope, viewport: viewport)
            }
            .task(id: historyCoverID) {
                guard let id = historyCoverID, let job = media.exports.latestCompletedDownload, job.id == id,
                      let context = inventoryContext, let scale = openingWindow?.traitCollection.displayScale else { return }
                await prepareSavedPhotosInventory(context)
                guard !Task.isCancelled else { return }
                await libraryOpening.prepareHistoryCover(job, savedPhotos: savedPhotos, media: media, scale: scale)
            }
    }

    #if DEBUG
        @State private var pendingMap = ProcessInfo.processInfo.arguments.contains("-ui-start-map")
        @State private var openBrowse = false
        @State private var pendingBrowse = ProcessInfo.processInfo.arguments.contains("-ui-start-browse")
    #endif

    var body: some View {
        let overviewState = albumsOverview
        return inventoryShell
            .environment(\.browseRepository, browsingRepository)
            .environment(libraryIndex)
            .onChange(of: MediaAccountScope(session: session), initial: true) { _, scope in
                guard restoreFilterFor != scope else { return }
                restoreFilterFor = scope
                panel = nil
                showsStudio = false
                showsSync = false
                #if DEBUG
                    if previewRepository != nil {
                        libraryOpening.prepareNavigationFixture()
                        let arguments = ProcessInfo.processInfo.arguments
                        if arguments.contains("-profile-explore") {
                            tabSelectionState.selection = .search
                        } else if arguments.contains("-profile-people") {
                            tabSelectionState.selection = .people
                        } else if arguments.contains("-profile-albums") {
                            tabSelectionState.selection = .albums
                        } else {
                            tabSelectionState.selectMedia(arguments.contains("-profile-videos") ? .videos : .all, scope: nil)
                        }
                        return
                    }
                    // 实机调试复用正常登录、鉴权和数据源，仅改变本次启动的初始页。
                    if ProcessInfo.processInfo.arguments.contains("-ui-start-sync") { showsSync = true }
                    if ProcessInfo.processInfo.arguments.contains("-ui-start-albums") {
                        tabSelectionState.selection = .albums
                        return
                    }
                    if ProcessInfo.processInfo.arguments.contains("-ui-start-explore") {
                        tabSelectionState.selection = .search
                        return
                    }
                #endif
                tabSelectionState.selectMedia(.saved(for: scope), scope: nil)
            }
            .task(id: tabSelectionState.selection) {
                guard tabSelectionState.selection == .albums else { return }
                prepareAlbumsOpening(in: overviewState)
            }
            .task(id: albumsPath.count) { await recoverAlbumNavigation() }
            .task(id: libraryPath.count) { await recoverLibraryNavigation() }
            .onChange(of: tabSelectionState.selection) { previous, current in
                if current != .library {
                    sidebarCollectionRequest = nil
                }
                if current != .photos {
                    sidebarSearchRequest = nil
                    photosSearchPresented = false
                }
                if current == .albums || current == .library {
                    librarySection = current
                }
                if previous == .albums, current != .albums {
                    albumAfterPathRecovery = nil
                    media.cancelPrefetching()
                }
                if previous == .library, current != .library {
                    libraryCardAfterPathRecovery = nil
                }
                if current == .library {
                    reconcileLibraryNavigationRoot()
                }
                if current != .photos, current != .videos {
                    media.resumeOpeningPhotosHydration()
                }
                guard current == .years || current == .months || current == .weeks else { return }
                if previous == .photos {
                    photosTimelineRuntime.beginGrouping()
                } else if previous == .videos {
                    videosTimelineRuntime.beginGrouping()
                }
            }
            .onDisappear {
                tabSelectionState.isPageInteractionActive = false
                viewerPresentations.removeAll()
            }
            .environment(\.assetLocations, sessionController?.locations)
    }

    private func retapAlbums() {
        albumAfterPathRecovery = nil
        if albumsPath.isEmpty {
            albumsScrollRequest &+= 1
        } else {
            withAnimation { albumsPath.removeLast() }
        }
    }

    private func retapLibrary() {
        libraryCardAfterPathRecovery = nil
        if !libraryPath.isEmpty, !libraryOpening.places.dismissSelectedPlace() {
            withAnimation { libraryPath.removeLast() }
        }
    }

    private func openAlbum(_ album: AlbumSummary, listIsSettledRoot: Bool) {
        guard tabSelectionState.canActivateContent(in: .albums), albumAfterPathRecovery == nil else { return }
        if albumsPath.isEmpty {
            pushAlbum(album)
        } else if listIsSettledRoot {
            // An interrupted native zoom can leave the bound path ahead of the visible stack.
            albumAfterPathRecovery = album
            var transaction = Transaction(animation: nil)
            transaction.disablesAnimations = true
            withTransaction(transaction) { albumsPath = NavigationPath() }
        }
    }

    private func pushAlbum(_ album: AlbumSummary) {
        withAnimation { albumsPath.append(album) }
    }

    private func recoverAlbumNavigation() async {
        // The tab host retains its content. Observe the cleared path from the shell.
        guard albumsPath.isEmpty, let album = albumAfterPathRecovery else { return }
        await Task.yield()
        guard !Task.isCancelled, albumsPath.isEmpty, albumAfterPathRecovery == album else { return }
        albumAfterPathRecovery = nil
        guard tabSelectionState.canActivateContent(in: .albums) else { return }
        pushAlbum(album)
    }

    private func recoverLibraryNavigation() async {
        guard libraryPath.isEmpty else { return }
        libraryOpening.places.dismissSelectedPlace()
        guard let card = libraryCardAfterPathRecovery else { return }
        await Task.yield()
        guard !Task.isCancelled, libraryPath.isEmpty, libraryCardAfterPathRecovery == card else { return }
        libraryCardAfterPathRecovery = nil
        guard tabSelectionState.canActivateContent(in: .library) else { return }
        pushLibraryCard(card)
    }

    /// Navigation only: Photos/Videos retain their original runtime and scroll position.
    private func navigateSidebar(_ action: LibrarySidebarAction, owner: UUID) {
        guard owner == media.management.generation else { return }
        sidebarNavigationFailed = false
        switch action {
        case .photos:
            tabSelectionState.selectMedia(tabSelectionState.filter == .videos ? .all : tabSelectionState.filter, scope: media.scope)
        case .videos: tabSelectionState.selectMedia(.videos, scope: media.scope)
        case .collections:
            librarySection = .library
            tabSelectionState.selection = .library
        case .people: tabSelectionState.selection = .people
        case .map: tabSelectionState.selection = .map
        case .explore: tabSelectionState.selection = .search
        case .pending: panel = .pending
        case .memories: panel = .memories
        case .sharedLinks: panel = .sharedLinks
        case .tags: panel = .tags
        case .studio: showsStudio = true
        case .sync: showsSync.toggle()
        case .account: showAccount()
        case .albums:
            librarySection = .albums
            tabSelectionState.selection = .albums
        case let .savedSearch(query):
            photosSearchPresented = true
            sidebarSearchRequest = LibrarySidebarSearchRequest(owner: owner, query: query, showsPresets: false)
            tabSelectionState.selectMedia(.all, scope: media.scope)
        case .savedSearches:
            photosSearchPresented = true
            sidebarSearchRequest = LibrarySidebarSearchRequest(owner: owner, query: nil, showsPresets: true)
            tabSelectionState.selectMedia(.all, scope: media.scope)
        case .favorites, .archive, .trash:
            sidebarCollectionRequest = LibrarySidebarCollectionRequest(owner: owner, action: action)
            librarySection = .library
            tabSelectionState.selection = .library
        }
    }

    private func openSidebarCollection() async {
        guard let request = sidebarCollectionRequest,
              request.owner == media.management.generation,
              let collection = request.action.collection else { return }
        libraryCardAfterPathRecovery = nil
        libraryPushGeneration &+= 1
        if !libraryPath.isEmpty {
            clearLibraryNavigationPath()
        }
        // Wait only for the native tab/navigation transition, never a full-library read.
        for _ in 0 ..< 100 {
            guard !Task.isCancelled, sidebarCollectionRequest?.id == request.id,
                  request.owner == media.management.generation else { return }
            if tabSelectionState.canActivateContent(in: .library), libraryNavigationRoot.isSettledRoot {
                let source: any TimelineReading = if let sessionController {
                    sessionController.timeline
                } else {
                    albumSource
                }
                let card = LibraryHubDestination(id: request.id) {
                    AnyView(SidebarLibraryCollection(owner: request.owner, collection: collection, source: source,
                                                     media: media, assetDetails: assetDetails,
                                                     navigation: tabSelectionState, viewerPresentations: viewerPresentations,
                                                     tabBarTop: $tabBarTop))
                }
                sidebarOwnsLibraryPath = true
                pushLibraryCard(card)
                if sidebarCollectionRequest?.id == request.id {
                    sidebarCollectionRequest = nil
                }
                return
            }
            do { try await Task.sleep(for: .milliseconds(20)) } catch { return }
        }
        guard !Task.isCancelled, sidebarCollectionRequest?.id == request.id,
              request.owner == media.management.generation else { return }
        sidebarCollectionRequest = nil
        sidebarNavigationFailed = true
    }

    private func openLibraryCard(_ card: LibraryHubDestination) {
        guard tabSelectionState.canActivateContent(in: .library), libraryCardAfterPathRecovery == nil else { return }
        if libraryPath.isEmpty {
            pushLibraryCard(card)
        } else if libraryNavigationRoot.isSettledRoot {
            libraryCardAfterPathRecovery = card
            clearLibraryNavigationPath()
        }
    }

    private func pushLibraryCard(_ card: LibraryHubDestination) {
        libraryOpening.places.dismissSelectedPlace()
        libraryPushGeneration &+= 1
        withAnimation { libraryPath.append(card) }
    }

    private func reconcileLibraryNavigationRoot() {
        guard !libraryPath.isEmpty, libraryCardAfterPathRecovery == nil else { return }
        let generation = libraryPushGeneration
        Task { @MainActor in
            if let transition = libraryNavigationRoot.transitionCoordinator,
               transition.animate(alongsideTransition: nil, completion: { _ in
                   Task { @MainActor in clearStaleLibraryPath(generation: generation) }
               })
            {
                return
            }
            clearStaleLibraryPath(generation: generation)
        }
    }

    private func clearStaleLibraryPath(generation: Int) {
        guard libraryPushGeneration == generation, tabSelectionState.selection == .library,
              !libraryPath.isEmpty, libraryCardAfterPathRecovery == nil, libraryNavigationRoot.isSettledRoot
        else { return }
        clearLibraryNavigationPath()
    }

    private func clearLibraryNavigationPath() {
        var transaction = Transaction(animation: nil)
        transaction.disablesAnimations = true
        withTransaction(transaction) { libraryPath = NavigationPath() }
    }

    private func prepareVideosOpening(using sessionController: AppSessionController) async {
        await sessionController.prepareVideosOpening()
        guard !Task.isCancelled, !tabContentActivationState.isHydrated(.videos) else { return }
        let limit = TimelineGridOrder.openingWindowLimit()
        let assets = videos.newestSemanticAssets(limit: limit)
        guard !assets.isEmpty else { return }
        let revision = videos.semanticContentRevision
        let window = openingWindow
        let viewport = window?.bounds.size ?? .zero
        let traits = window?.traitCollection
        let displayScale = traits?.displayScale ?? 1
        let isPhone = traits?.userInterfaceIdiom == .phone
        let dark = traits?.userInterfaceStyle == .dark
        let scale: TimelineSemanticScale = videoPresentation.preferences.assetLayout == .square ? .square : .natural
        let build = Task.detached(priority: .utility) {
            let catalog = TimelineSemanticCatalog(assets: assets)
            guard !Task.isCancelled else { return (catalog, [MediaRequestDescriptor]()) }
            let layout = TimelineSemanticProjection.complete(catalog: catalog, scale: scale, size: viewport, isPhone: isPhone, dark: dark)
            let requests = layout.items.reversed().filter { !$0.isHeader }.map { item in
                TimelineAssetThumbnail.thumbnailDescriptor(for: catalog.assets[item.nodeIndex],
                                                           points: max(item.frame.width, item.frame.height), scale: displayScale)
            }
            return (catalog, requests)
        }
        let (catalog, requests) = await withTaskCancellationHandler { await build.value } onCancel: { build.cancel() }
        guard !Task.isCancelled, media.scope == MediaAccountScope(session: session),
              !tabContentActivationState.isHydrated(.videos),
              revision == videos.semanticContentRevision || assets == videos.newestSemanticAssets(limit: limit) else { return }
        videosTimelineRuntime.preparedOpeningCatalog = catalog
        tabContentActivationState.prepare(.videos)
        await media.prefetchManagedThumbnails(requests)
    }

    private func prepareAlbumsOpening(in overviewState: AlbumsOverviewState) {
        guard overviewState.store == nil else { return }
        overviewState.store = AlbumsStore(reader: albumSource, persistence: sessionController?.libraryIndexStore,
                                          scope: MediaAccountScope(session: session))
    }

    private var openingWindow: UIWindow? {
        UIApplication.shared.connectedScenes.compactMap { ($0 as? UIWindowScene)?.keyWindow }.first
    }

    private struct LibraryDestinationRequest: Equatable {
        let isActive: Bool
        let endpoint: URL?
    }

    private struct LibraryPlacesCoverRequest: Equatable {
        let indexUpdatedAt: Date?
        let metadataUpdatedAt: Date?
        let endpoint: URL?
        let styles: AssetMapStyles?
        let dark: Bool
    }

    private var libraryPlacesCoverRequest: LibraryPlacesCoverRequest? {
        guard let sessionController, mayWarmLibraryCovers else { return nil }
        return .init(indexUpdatedAt: libraryIndex.lastUpdatedAt, metadataUpdatedAt: libraryIndex.thumbnailWarmingLastUpdatedAt,
                     endpoint: libraryReaderEndpoint, styles: sessionController.locations.mapStyles, dark: colorScheme == .dark)
    }

    private var libraryDestinationRequest: LibraryDestinationRequest {
        let active = exportScenePhase == .active && tabSelectionState.selection == .library
        return .init(isActive: active, endpoint: active ? libraryReaderEndpoint : nil)
    }

    private var libraryCoverRequest: LibraryDestinationRequest {
        let active = mayWarmLibraryCovers && (libraryReaderEndpoint != nil || sessionController?.foregroundResourcesReady == true)
        return .init(isActive: active, endpoint: active ? libraryReaderEndpoint : nil)
    }

    private var mayWarmLibraryCovers: Bool {
        #if DEBUG
            if previewRepository != nil {
                return false
            }
        #endif
        return exportScenePhase == .active && (media.hasShownStartupPhoto || photos.loadState == .empty
            || tabSelectionState.selection == .library || tabSelectionState.selection == .search)
    }

    private var libraryCameraMetadata: LibraryCameraMetadata? {
        sessionController.map { .init(store: $0.libraryIndexStore, scope: MediaAccountScope(session: session), details: $0.persistentAssetDetails) }
    }

    private var libraryCoverEndpoint: URL? {
        mayWarmLibraryCovers ? libraryReaderEndpoint : nil
    }

    private var libraryReaderEndpoint: URL? {
        // Route selection can be visible while the repository is still being configured.
        guard let selected = activeRoute?.endpoint, sessionController?.timelineEndpoint == selected else { return nil }
        return selected
    }

    private var downloadsInventoryContext: SavedPhotosContext? {
        guard mayWarmLibraryCovers, media.exports.ready || media.exports.message != nil else { return nil }
        return SavedPhotosContext(scope: MediaAccountScope(session: session), journal: media.exports.journal)
    }

    private func prepareSavedPhotosInventory(_ context: SavedPhotosContext) async {
        guard !Task.isCancelled else { return }
        savedPhotos.configure(context)
        await savedPhotos.loadIfNeeded(priority: .utility)
    }

    private func showAccount() {
        panel = .account
    }

    private func setViewerPresented(_ presented: Bool) {
        legacyViewerPresented = presented
    }

    private var viewerPresented: Bool {
        legacyViewerPresented || viewerPresentations.activeID != nil
    }

    private func pinchGroupedRange(_ kind: PhotosGroupedTabKind, _ gesture: PhotosPinchGesture) {
        switch (kind, gesture.direction) {
        case (.years, .finer):
            tabSelectionState.selection = .months
        case (.months, .coarser):
            tabSelectionState.selection = .years
        case (.months, .finer):
            tabSelectionState.selection = .weeks
        case (.weeks, .coarser):
            tabSelectionState.selection = .months
        case (.weeks, .finer):
            rangeRequestGeneration &+= 1
            let request = TimelineLibraryRangeRequest(
                range: .day,
                generation: rangeRequestGeneration
            )
            if groupedMediaOwner == .videos {
                videosRangeRequest = request
                tabSelectionState.selection = .videos
            } else {
                photosRangeRequest = request
                tabSelectionState.selection = .photos
            }
        case (.years, .coarser):
            break
        }
    }

    private var groupedTimelineRuntime: TimelineSemanticRuntime {
        groupedMediaOwner == .videos ? videosTimelineRuntime : photosTimelineRuntime
    }

    private func returnGroupedTimelineToRoot() {
        groupedTimelineRuntime.prepareRootReturn()
        rangeRequestGeneration &+= 1
        let request = TimelineLibraryRangeRequest(range: .all, generation: rangeRequestGeneration)
        if groupedMediaOwner == .videos {
            videosRangeRequest = request
            tabSelectionState.selection = .videos
        } else {
            photosRangeRequest = request
            tabSelectionState.selection = .photos
        }
    }

    private var compactTabOwner: NativeTabDestination? {
        switch tabSelectionState.selection {
        case .photos: compactPhotosTabs ? .photos : nil
        case .videos: compactVideosTabs ? .videos : nil
        case .weeks, .months, .years: groupedMediaOwner
        default: nil
        }
    }

    private var pageSwipeEnabled: Bool {
        let hasNavigationDestination: Bool = switch tabSelectionState.selection {
        case .photos: !photosPath.isEmpty
        case .videos: !videosPath.isEmpty
        case .albums: !albumsPath.isEmpty
        case .library: !libraryPath.isEmpty
        case .people: !peoplePath.isEmpty
        case .map: true // 水平平移交给地图。
        case .search: !searchPath.isEmpty
        case .account: true
        case .weeks, .months, .years: false
        }
        return RootPageSwipePolicy.allowsPaging(
            viewerPresented: viewerPresented,
            hasNavigationDestination: hasNavigationDestination,
            librarySelected: tabSelectionState.selection == .library,
            libraryAccountPresented: false
        )
    }

    private var isPrimaryContentLoading: Bool {
        guard !viewerPresented else { return false }
        switch tabSelectionState.selection {
        case .photos: return photosPath.isEmpty && photosContentLoading
        case .videos: return videosPath.isEmpty && videosContentLoading
        case .albums:
            return albumsPath.isEmpty && (!tabContentActivationState.isHydrated(.albums)
                || !albumsOverview.hasMeasuredOpeningLayout)
        default: return false
        }
    }

    private var groupedMediaStore: PhotosTimelineStore {
        groupedMediaOwner == .videos ? videos : photos
    }

    private var groupedMediaPresentation: PhotosPresentationState {
        groupedMediaOwner == .videos ? videoPresentation : presentation
    }

    private var groupedMediaContentName: String {
        groupedMediaOwner == .videos ? "Videos" : "Photos"
    }
}

private struct NativeTabContentGate<Content: View>: View {
    let destination: NativeTabDestination
    let title: String
    let activationState: NativeTabContentActivationState
    @ViewBuilder let content: () -> Content

    var body: some View {
        if activationState.isHydrated(destination) {
            content()
        } else {
            Color(uiColor: .systemBackground)
                .ignoresSafeArea()
                .accessibilityLabel("Loading \(title)")
        }
    }
}

struct AccountAvatarView: View {
    @Environment(\.accountAvatarMedia) private var media
    @Environment(\.displayScale) private var displayScale

    let size: CGFloat

    var body: some View {
        Group {
            if let media {
                LazyImage(request: media.profileImageRequest(targetPixels: Int(size * displayScale))) { state in
                    if let image = state.image {
                        image.resizable().scaledToFill()
                    } else {
                        Image(systemName: "person.crop.circle")
                            .resizable()
                            .scaledToFit()
                    }
                }
                .pipeline(media.pipeline ?? .shared)
                .onDisappear(.cancel)
            } else {
                Image(systemName: "person.crop.circle")
                    .resizable()
                    .scaledToFit()
            }
        }
        .frame(width: size, height: size)
        .clipShape(Circle())
    }
}

struct AccountToolbarButton: ToolbarContent {
    let action: () -> Void
    var showsOnPhone = false

    @ToolbarContentBuilder
    var body: some ToolbarContent {
        if showsOnPhone || UIDevice.current.userInterfaceIdiom == .pad {
            ToolbarItem(placement: .topBarTrailing) {
                Button(action: action) {
                    AccountAvatarView(size: 32)
                        .background(Circle().fill(.regularMaterial))
                        .contentShape(Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Account")
                .accessibilityIdentifier("account-button")
            }
        }
    }
}

extension EnvironmentValues {
    @Entry var accountAvatarMedia: MediaLibraryController? = nil
}

#Preview {
    let store = PhotosTimelineStore(reader: PreviewTimelineReader())
    AppShellView(
        session: .fixture,
        profile: .init(),
        activeRoute: nil,
        routeStatus: .waitingForNetwork,
        photos: store,
        videos: PhotosTimelineStore(reader: VideoTimelineReader(source: PreviewTimelineReader())),
        assetDetails: PreviewTimelineReader(),
        albumSource: PreviewAlbumReader(),
        presentation: .init(),
        media: .init(),
        libraryIndex: LibraryIndexController(source: PreviewTimelineReader()),
        saveProfile: { _ in .saved(profile: .init()) },
        signOut: { _ in }
    )
}

enum PhotosBottomPullPolicy {
    static func opensSearch(start: CGFloat, bottom: CGFloat, dx: CGFloat, dy: CGFloat) -> Bool {
        bottom > 0 && (0 ... 44).contains(bottom - start) && dy < -30 && -dy > abs(dx)
    }
}

private struct ExploreOverview: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var topicWidth: CGFloat = 0

    private var showsMemories: Bool {
        opening.preferences?.memoriesEnabled == true
    }

    private var coverColumns: Int {
        if typeSize.isAccessibilitySize || topicWidth < 302 {
            return 1
        }
        let count = showsMemories ? 4 : 3
        return topicWidth >= CGFloat(count * 157 - 12) ? count : 2
    }

    private var topicColumns: [GridItem] {
        let count = typeSize.isAccessibilitySize || topicWidth < 302 ? 1 : (topicWidth >= 459 ? 3 : 2)
        return Array(repeating: GridItem(.flexible(), spacing: 12), count: count)
    }

    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let opening: LibraryOpeningState
    let active: Bool
    let placesMapSource: LibraryPlacesMapSource?
    let context: LibraryCollectionNavigation
    let showAccount: () -> Void
    let studio: () -> Void
    let search: () -> Void

    var body: some View {
        ScrollView {
            ExploreTopicsView(source: source, media: media, assetDetails: assetDetails, active: active, columns: topicColumns) {
                LazyVGrid(columns: topicColumns, spacing: 12) {
                    topic("Mountains", icon: "mountain.2")
                    topic("Seaside", icon: "water.waves")
                    topic("Sunset", icon: "sunset")
                    topic("Night views", icon: "moon.stars")
                    topic("Food", icon: "fork.knife")
                    topic("Pets", icon: "pawprint")
                }
            }
            .id(media.management.generation)
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { topicWidth = $0 }
            .padding()
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 12), count: coverColumns), spacing: 12) {
                ForEach([LibraryAssetCollection.recentlyAdded, .recentlyTaken]) { collection in
                    NavigationLink {
                        LibraryCollectionTimeline(title: L10n.string(collection.rawValue), source: source,
                                                  query: collection.query, separatesMedia: true,
                                                  media: media, assetDetails: assetDetails,
                                                  tabSelectionState: nil, viewerPresentations: context.viewerPresentations,
                                                  tabBarTop: context.tabBarTop, opening: opening.collections[collection])
                    } label: {
                        cover(collection.rawValue, icon: collection.symbol, asset: opening.previews[collection]?.cover.map(LibraryCoverAsset.init))
                    }
                }
                if showsMemories {
                    NavigationLink {
                        LibraryMemoriesView(source: source, catalog: opening.memories,
                                            media: media, assetDetails: assetDetails, context: context)
                    } label: {
                        cover("Memories", icon: "sparkles.rectangle.stack", asset: opening.memories.covers.first?.asset)
                    }
                }
                if showsMemories || coverColumns != 2 {
                    randomPhotos
                }
            }
            .buttonStyle(.plain)
            .padding(.horizontal, 16)
            if !showsMemories, coverColumns == 2 {
                randomPhotos
                    .buttonStyle(.plain)
                    .padding(.horizontal, 16)
            }
            if let layout = ExplorePlaceLayout(width: topicWidth, accessibility: typeSize.isAccessibilitySize) {
                let covers = [opening.previews[.recentlyAdded]?.cover?.id, opening.previews[.recentlyTaken]?.cover?.id,
                              showsMemories ? opening.memories.covers.first?.asset.id : nil]
                LibraryDirectoryView(directory: .places, store: opening.places, source: source, media: media,
                                     assetDetails: assetDetails, context: context, placesMapSource: placesMapSource,
                                     explore: .init(layout: layout, active: active, excluded: Set(covers.compactMap(\.self))))
            }
        }
        .navigationTitle("Explore")
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Button(action: studio) {
                    Label("Studio", systemImage: "rectangle.on.rectangle.angled").labelStyle(.titleAndIcon)
                }.accessibilityIdentifier("open-studio")
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button("Search", systemImage: "magnifyingglass", action: search)
            }
            AccountToolbarButton(action: showAccount, showsOnPhone: true)
        }
        .accessibilityIdentifier("explore-root")
    }

    private var randomPhotos: some View {
        NavigationLink {
            BrowseView(source: source, scope: .random, title: L10n.string("Random photos"), media: media, assetDetails: assetDetails,
                       presentations: context.viewerPresentations)
        } label: {
            cover("Random photos", icon: "shuffle", asset: nil, wide: coverColumns == 2 && !showsMemories)
        }
    }

    private func cover(_ title: String, icon: String, asset: LibraryCoverAsset?, wide: Bool = false) -> some View {
        ZStack(alignment: .bottomLeading) {
            RoundedRectangle(cornerRadius: 20).fill(Color.accentColor.gradient)
            if let asset {
                LibraryAssetCover(assetID: asset.id, revision: asset.revision, media: media)
            } else {
                Image(systemName: icon)
                    .font(.system(size: 54, weight: .medium))
                    .foregroundStyle(.white.opacity(0.85))
                    .frame(maxWidth: .infinity, maxHeight: .infinity).padding(.bottom, 12)
            }
            LinearGradient(colors: [.clear, .black.opacity(0.66)], startPoint: .center, endPoint: .bottom)
            Text(L10n.string(title)).font(.headline).foregroundStyle(.white).padding(14)
        }
        .aspectRatio(wide ? 3 : 1.15, contentMode: .fit)
        .clipShape(.rect(cornerRadius: 20))
    }

    private func topic(_ title: String, icon: String) -> some View {
        var query = NativeSearchQuery()
        query.text = L10n.string(title)
        let request = LibrarySidebarSearchRequest(owner: media.management.generation, query: query, showsPresets: false)
        return NavigationLink {
            SearchView(source: source, media: media, assetDetails: assetDetails, showAccount: showAccount, sidebarRequest: request)
        } label: {
            Label(L10n.string(title), systemImage: icon)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 14).frame(minHeight: 54)
                .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 16))
                .contentShape(.rect(cornerRadius: 16))
        }
    }
}
