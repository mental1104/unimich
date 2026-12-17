import Foundation
import SwiftUI
import UIKit

/// Sidebar choices select existing destinations; none starts a sync or media write.
nonisolated enum LibrarySidebarAction: Sendable {
    case photos, videos, albums, collections, people, map, explore, studio, pending, memories, sharedLinks, tags, sync, account, favorites, archive, trash, savedSearches
    case savedSearch(NativeSearchQuery)

    var collection: LibraryAssetCollection? {
        switch self {
        case .favorites: .favorites
        case .archive: .archive
        case .trash: .trash
        default: nil
        }
    }
}

/// One explicit navigation intent. UUID acknowledgement cannot consume a newer tap,
/// and the account/endpoint generation prevents an old preset crossing accounts.
nonisolated struct LibrarySidebarSearchRequest: Identifiable, Sendable {
    let id = UUID()
    let owner: UUID
    let query: NativeSearchQuery?
    let showsPresets: Bool
}

nonisolated struct LibrarySidebarCollectionRequest: Identifiable, Sendable {
    let id = UUID()
    let owner: UUID
    let action: LibrarySidebarAction
}

/// Read-only sidebar over the existing account preset store. Full conditions are
/// decoded by the same codec as SearchPresetsPanel, including advanced filters.
struct LibraryNavigationSidebar: View {
    @Environment(\.sidebarPreferences) private var preferences
    let manager: LibraryManagementController
    let destination: NativeTabDestination
    let navigate: (LibrarySidebarAction, UUID) -> Void
    let close: () -> Void
    var sceneControl: AnyView?
    @State private var presets = NativeSearchPresetStore()
    @State private var loadedOwner: UUID?
    @State private var conversionError: String?

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Text("Library").font(.headline)
                Spacer()
                Button("Close", systemImage: "xmark", action: close)
                    .labelStyle(.iconOnly).buttonStyle(.plain)
                    .frame(width: 44, height: 44)
                    .accessibilityIdentifier("library-sidebar-close")
            }
            .padding(.horizontal, 16)
            List {
                Section {
                    route("Photos", symbol: "photo", action: .photos, id: "photos", selected: destination == .photos)
                    route("Videos", symbol: "video", action: .videos, id: "videos", selected: destination == .videos)
                    route("Explore", symbol: "safari", action: .explore, id: "explore")
                    route("Studio", symbol: "rectangle.on.rectangle.angled", action: .studio, id: "studio")
                    route("Albums", symbol: "rectangle.stack", action: .albums, id: "albums")
                    route("Collections", symbol: "square.grid.2x2", action: .collections, id: "collections")
                    if preferences?.showsPeople != false {
                        route("People", symbol: "person.2", action: .people, id: "people")
                    }
                    route("Map", symbol: "map", action: .map, id: "map")
                    if preferences?.showsMemories == true {
                        route("Memories", symbol: "sparkles.rectangle.stack", action: .memories, id: "memories")
                    }
                    if preferences?.showsSharedLinks == true {
                        route("Shared Links", symbol: "link", action: .sharedLinks, id: "shared-links")
                    }
                    if preferences?.sidebarTags == true {
                        route("Tags", symbol: "tag", action: .tags, id: "tags")
                    }
                    route("Pending albums", symbol: "tray", action: .pending, id: "pending")
                    route("Favorites", symbol: "heart", action: .favorites, id: "favorites")
                    route("Archive", symbol: "archivebox", action: .archive, id: "archive")
                    route("Trash", symbol: "trash", action: .trash, id: "trash")
                }
                Section("Saved searches") {
                    savedSearches
                    route("Manage saved searches", symbol: "slider.horizontal.3", action: .savedSearches, id: "saved-searches")
                }
                if let sceneControl {
                    Section("Display") {
                        HStack {
                            Text("Scene grouping")
                            Spacer()
                            sceneControl
                        }
                    }
                }
            }
            .listStyle(.sidebar)
            .labelStyle(.titleAndIcon)
            .scrollContentBackground(.hidden)
        }
        // A toolbar popover can report compact even on iPad. Its source button's
        // icon-only label style and intrinsic width must not size the actual menu.
        .labelStyle(.titleAndIcon)
        .frame(width: UIDevice.current.userInterfaceIdiom == .pad ? 320 : nil,
               height: UIDevice.current.userInterfaceIdiom == .pad ? 560 : nil)
        .frame(maxWidth: UIDevice.current.userInterfaceIdiom == .pad ? 320 : .infinity,
               maxHeight: UIDevice.current.userInterfaceIdiom == .pad ? 560 : .infinity)
        .presentationDetents([.medium, .large])
        .task(id: manager.generation) { await loadPresets() }
        .onChange(of: manager.generation) { _, _ in
            presets.invalidate(); loadedOwner = nil; conversionError = nil; close()
        }
        .onDisappear { presets.invalidate() }
        .accessibilityIdentifier("library-navigation-sidebar")
    }

    private func route(_ title: String, symbol: String, action: LibrarySidebarAction, id: String, selected: Bool = false) -> some View {
        Button {
            navigate(action, manager.generation)
        } label: {
            HStack {
                Label(L10n.string(title), systemImage: symbol)
                    .labelStyle(.titleAndIcon)
                Spacer()
                if selected {
                    Image(systemName: "checkmark").accessibilityHidden(true)
                }
            }
        }
        .accessibilityIdentifier("library-sidebar-" + id)
    }

    @ViewBuilder private var savedSearches: some View {
        if presets.busy {
            ProgressView("Loading")
        } else if let error = conversionError ?? presets.error {
            Text(L10n.string(error)).font(.caption).foregroundStyle(.secondary)
            Button("Reload saved searches") { Task { await loadPresets() } }
        } else if presets.supported == false {
            Text("This server does not provide saved searches.").font(.caption).foregroundStyle(.secondary)
        } else if presets.hasFreshData, loadedOwner == manager.generation {
            if presets.presets.isEmpty {
                Text("No saved searches").font(.caption).foregroundStyle(.secondary)
            }
            ForEach(presets.presets) { preset in
                Button {
                    guard loadedOwner == manager.generation, presets.hasFreshData else { return }
                    do {
                        let query = try NativeSearchPresetCodec.restore(preset.conditions, timeZone: .current)
                        navigate(.savedSearch(query), manager.generation)
                    } catch { conversionError = error.localizedDescription }
                } label: {
                    Label(preset.name, systemImage: "bookmark")
                        .labelStyle(.titleAndIcon)
                }
                .accessibilityIdentifier("library-sidebar-preset-" + preset.id)
            }
        }
    }

    private func loadPresets() async {
        let owner = manager.generation
        loadedOwner = nil; conversionError = nil
        await presets.load(manager: manager)
        guard !Task.isCancelled, manager.generation == owner else { return }
        loadedOwner = owner
    }
}

/// Reuses the normal collection timeline and its source policy. If the route or
/// account changes before the navigation finishes, no old collection is shown.
/// A fresh scoped reader is built from this route's source; shared opening caches
/// may outlive a management generation and must not be adopted here.
struct SidebarLibraryCollection: View {
    let owner: UUID
    let collection: LibraryAssetCollection
    let source: any TimelineReading
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let navigation: NativeTabSelectionState
    let viewerPresentations: AssetViewerPresentationStore
    let tabBarTop: Binding<CGFloat>

    var body: some View {
        if media.management.generation == owner {
            LibraryCollectionTimeline(title: L10n.string(collection.rawValue), source: source, query: collection.query,
                                      separatesMedia: collection.separatesMedia, media: media, assetDetails: assetDetails,
                                      tabSelectionState: navigation, viewerPresentations: viewerPresentations,
                                      tabBarTop: tabBarTop, opening: nil)
        } else {
            ContentUnavailableView("Connection changed", systemImage: "arrow.triangle.2.circlepath",
                                   description: Text("Open the collection again from the sidebar."))
        }
    }
}

/// 宽窗口侧栏与手机照片页的快捷菜单共用同一账号校验和导航操作。
struct PermanentLibrarySidebar: View {
    let manager: LibraryManagementController
    let selection: NativeTabDestination
    @Environment(\.sidebarPreferences) private var preferences
    let navigate: (LibrarySidebarAction, UUID) -> Void

    var body: some View {
        VStack(spacing: 4) {
            HStack {
                Image(systemName: "photo.stack").foregroundStyle(.tint)
                Text(verbatim: "Unimich").font(.title2.bold())
                Spacer()
            }.padding(.horizontal, 22).padding(.vertical, 10)
            ScrollView {
                VStack(spacing: 3) {
                    route("Photos", "photo", .photos, .photos)
                    route("Videos", "video", .videos, .videos)
                    route("Explore", "safari", .explore, .search)
                    route("Studio", "rectangle.on.rectangle.angled", .studio)
                    Divider().padding(.vertical, 7)
                    route("Albums", "rectangle.stack", .albums, .albums)
                    route("Collections", "square.grid.2x2", .collections, .library)
                    if preferences?.showsPeople != false {
                        route("People", "person.2", .people, .people)
                    }
                    route("Map", "map", .map, .map)
                    Divider().padding(.vertical, 7)
                    route("Favorites", "heart", .favorites)
                    if preferences?.showsMemories == true {
                        route("Memories", "sparkles.rectangle.stack", .memories)
                    }
                    if preferences?.showsSharedLinks == true {
                        route("Shared Links", "link", .sharedLinks)
                    }
                    if preferences?.sidebarTags == true {
                        route("Tags", "tag", .tags)
                    }
                    route("Pending albums", "tray", .pending)
                    route("Archive", "archivebox", .archive)
                    route("Trash", "trash", .trash)
                    route("Saved searches", "bookmark", .savedSearches)
                }.padding(.horizontal, 12)
            }
            VStack(spacing: 4) {
                route("Library sync", "arrow.triangle.2.circlepath", .sync)
                Divider()
                Button { navigate(.account, manager.generation) } label: {
                    HStack(spacing: 12) {
                        AccountAvatarView(size: 30)
                        Text("Account").font(.headline)
                        Spacer()
                    }.padding(.horizontal, 8).frame(minHeight: 48).contentShape(Rectangle())
                }.buttonStyle(.plain).accessibilityIdentifier("sidebar-account")
            }.padding(.horizontal, 12).padding(.bottom, 8)
        }
        .background(.regularMaterial)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("library-permanent-sidebar")
    }

    private func route(_ title: String, _ icon: String, _ action: LibrarySidebarAction, _ tab: NativeTabDestination? = nil) -> some View {
        let active = selection == tab
        return Button { navigate(action, manager.generation) } label: {
            HStack(spacing: 10) {
                Image(systemName: icon).frame(width: 26)
                Text(L10n.string(title)).lineLimit(2)
                Spacer(minLength: 0)
            }
            .font(.body.weight(active ? .semibold : .regular))
            .foregroundStyle(active ? Color.accentColor : Color.primary)
            .padding(.horizontal, 12).frame(minHeight: 44)
            .background(active ? Color.accentColor.opacity(0.14) : Color.clear, in: .rect(cornerRadius: 14))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(active ? .isSelected : [])
        .accessibilityIdentifier("sidebar-" + icon)
    }
}

extension EnvironmentValues {
    @Entry var sidebarPreferences: LibraryFeaturePreferences? = nil
}

struct LibraryTagDirectory: View {
    let showAccount: () -> Void
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    @Environment(\.dismiss) private var dismiss
    @State private var tags: [NativeSearchTag]?
    @State private var failed = false
    @State private var filter = ""
    @State private var retry = 0

    var body: some View {
        Group {
            if let tags {
                let matches = tags.filter { filter.isEmpty || $0.value.localizedCaseInsensitiveContains(filter) }
                List(matches) { tag in
                    NavigationLink {
                        SearchView(source: source, media: media, assetDetails: assetDetails, showAccount: showAccount,
                                   sidebarRequest: request(tag))
                    } label: {
                        Label(tag.value, systemImage: "tag")
                    }
                }
                .searchable(text: $filter)
                .overlay {
                    if tags.isEmpty {
                        ContentUnavailableView("No tags", systemImage: "tag")
                    } else if matches.isEmpty {
                        ContentUnavailableView.search(text: filter)
                    }
                }
            } else if failed {
                Button(L10n.string("Retry")) { retry += 1 }
            } else {
                ProgressView()
            }
        }
        .navigationTitle("Tags")
        .toolbar {
            ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
        }
        .task(id: retry) {
            guard tags == nil else { return }
            failed = false
            do {
                let values = try await source.searchTags()
                try Task.checkCancellation()
                tags = values
            } catch {
                if !Task.isCancelled { failed = true }
            }
        }
    }

    private func request(_ tag: NativeSearchTag) -> LibrarySidebarSearchRequest {
        var query = NativeSearchQuery()
        query.tags.setSelected(tag.id, selected: true)
        return .init(owner: media.management.generation, query: query, showsPresets: false)
    }
}
