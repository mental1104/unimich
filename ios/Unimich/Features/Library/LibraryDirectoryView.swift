import MapLibre
import Nuke
import NukeUI
import Observation
import SwiftUI

struct LibraryCollectionNavigation {
    let tabBarTop: Binding<CGFloat>
    let tabSelectionState: NativeTabSelectionState?
    let viewerPresentations: AssetViewerPresentationStore?
    let viewerVisibilityChanged: (Bool) -> Void
}

nonisolated enum LibraryDirectory: String {
    case people = "People"
    case places = "Places"
    case partners = "Partners"

    var symbol: String {
        switch self {
        case .people: "person.2"
        case .places: "map"
        case .partners: "person.2.wave.2"
        }
    }
}

nonisolated struct LibraryPortraitCoverLayout {
    static let spacing: CGFloat = 6
    static let topPadding: CGFloat = 8

    let columns: Int
    let count: Int
    let size: CGFloat

    init(width: CGFloat, height: CGFloat, count: Int, expands: Bool, footerHeight: CGFloat) {
        let space = max(1, height - footerHeight - Self.topPadding)
        let capacity = max(0, count)
        let availableWidth = max(1, width - 24)
        func size(columns: Int, rows: Int) -> CGFloat {
            min(52, max(1, (availableWidth - CGFloat(columns - 1) * Self.spacing) / CGFloat(columns)),
                max(1, (space - CGFloat(rows - 1) * Self.spacing) / CGFloat(rows)))
        }
        if expands, capacity >= 8, size(columns: 4, rows: 2) >= 38 {
            columns = 4
            self.count = 8
        } else if expands, capacity >= 6, size(columns: 3, rows: 2) >= 32 {
            columns = 3
            self.count = 6
        } else {
            columns = 2
            self.count = min(capacity, 4)
        }
        self.size = size(columns: columns, rows: self.count > columns ? 2 : 1)
    }
}

enum LibraryDirectoryEntry: Identifiable {
    case person(LibraryPerson)
    case place(TimelinePlace, cover: TimelineAssetSummary)
    case partner(LibraryPartner)

    var id: String {
        switch self {
        case let .person(person): person.id
        case let .place(place, _): place.directoryID
        case let .partner(partner): partner.id
        }
    }

    var name: String {
        switch self {
        case let .person(person): person.displayName
        case let .place(place, _): place.name
        case let .partner(partner): partner.name.isEmpty ? "Partner" : partner.name
        }
    }

    var place: TimelinePlace? {
        guard case let .place(place, _) = self else { return nil }
        return place
    }
}

private struct LibraryPlaceLabelRequest: Hashable {
    let place: TimelinePlace
    let revision: Int
}

private struct LibraryPlaceLabelLoad: Equatable {
    let request: LibraryPlaceLabelRequest
    let cacheSyncDate: Date?
}

@MainActor @Observable
final class LibraryDirectoryStore {
    static let placeQuery = TimelineQuery(includesStacks: true, includesPartners: false)
    fileprivate private(set) var entries: [LibraryDirectoryEntry] = []
    private(set) var error: String?
    private(set) var finished = false
    private(set) var indexedPlaceCount: Int?
    fileprivate var selectedPlace: LibraryDirectoryEntry?
    fileprivate private(set) var placeLabels: [LibraryPlaceLabelRequest: TimelinePlace] = [:]
    @ObservationIgnored private var loadingPlaceLabels: Set<LibraryPlaceLabelRequest> = []
    @ObservationIgnored private var loadTask: Task<Void, Never>?
    @ObservationIgnored private var placeOpening: LibraryOpeningBuckets?
    private var buckets: [TimelineBucketSummary]?
    private var nextBucket = 0
    private var places: Set<TimelinePlace> = []

    var isConfirmedEmpty: Bool {
        indexedPlaceCount.map { $0 == 0 } ?? (finished && entries.isEmpty)
    }

    func adoptIndexedPeople(_ people: [LibraryPerson]) {
        guard loadTask == nil else { return }
        entries = people.map(LibraryDirectoryEntry.person)
        finished = true
        error = nil
    }

    /// 管理页完整fresh读取后同步原生浏览；撤销尚在途的旧目录读取，避免重放旧姓名或已隐藏人物。
    func adoptManagedPeople(_ people: [ManagedPerson]) {
        loadTask?.cancel()
        loadTask = nil
        entries = people.filter { !$0.isHidden }.map {
            .person(.init(id: $0.id, name: $0.name, updatedAt: $0.updatedAt ?? .distantPast))
        }
        finished = true
        error = nil
    }

    func adoptIndexedPartners(_ partners: [LibraryPartner]) {
        guard loadTask == nil else { return }
        entries = partners.map(LibraryDirectoryEntry.partner)
        finished = true
        error = nil
    }

    func refreshIndexedPlaces(source: ImmichTimelineRepository) async {
        guard !Task.isCancelled,
              let indexed = try? await source.libraryPlaceCovers(offset: 0, limit: .max) else { return }
        await loadTask?.value
        guard !Task.isCancelled, loadTask == nil else { return }
        adoptIndexedPlaces(indexed)
    }

    private func adoptIndexedPlaces(_ indexed: LibraryIndexedPlaces) {
        indexedPlaceCount = indexed.count
        buckets = nil
        nextBucket = 0
        entries.removeAll(keepingCapacity: true)
        places.removeAll(keepingCapacity: true)
        appendIndexedPlaces(indexed.covers)
        finished = true
        error = nil
    }

    private func appendIndexedPlaces(_ covers: [TimelineAssetSummary]) {
        entries.append(contentsOf: covers.compactMap { cover in
            guard let place = cover.place, places.insert(place).inserted else { return nil }
            return .place(place, cover: cover)
        })
    }

    @discardableResult
    func dismissSelectedPlace() -> Bool {
        guard selectedPlace != nil else { return false }
        selectedPlace = nil
        return true
    }

    fileprivate func loadPlaceLabel(_ request: LibraryPlaceLabelRequest, assetID: String, locations: AssetLocationStore,
                                    mapSource: LibraryPlacesMapSource?) async
    {
        guard placeLabels[request] == nil, loadingPlaceLabels.insert(request).inserted else { return }
        defer { loadingPlaceLabels.remove(request) }
        let place = request.place
        do {
            var label = try await locations.libraryPlaceLabel(assetID: assetID, place: place)
            if label == nil, let mapSource, usesLocalPlaceNames(place, preferences: locations.preferences) {
                let candidates = try await mapSource.store.libraryLocalPlaceLabelAssets(place, scope: mapSource.scope)
                for candidate in candidates where candidate != assetID {
                    try Task.checkCancellation()
                    label = try await locations.libraryPlaceLabel(assetID: candidate, place: place)
                    if label != nil {
                        break
                    }
                }
            }
            guard !Task.isCancelled, locations.revision == request.revision else { return }
            placeLabels[request] = label
        } catch {
            // An unavailable place cache leaves the Immich label usable.
        }
    }

    private func usesLocalPlaceNames(_ place: TimelinePlace, preferences: MapsPlacesPreferences) -> Bool {
        guard let country = place.country else { return !preferences.localCountries.isEmpty }
        let english = Locale(identifier: "en_US")
        return preferences.localCountries.contains {
            english.localizedString(forRegionCode: $0)?.caseInsensitiveCompare(country) == .orderedSame
        }
    }

    func placeReader(source: ImmichTimelineRepository) -> LibraryOpeningBuckets {
        if let placeOpening {
            return placeOpening
        }
        let reader = LibraryOpeningBuckets(source: source, query: Self.placeQuery)
        placeOpening = reader
        return reader
    }

    func loadNext(_ directory: LibraryDirectory, source: ImmichTimelineRepository, openingLimit: Int? = nil) async {
        if let loadTask {
            await loadTask.value
            if openingLimit == nil, !entries.isEmpty || error != nil {
                return
            }
        }
        guard !finished, !Task.isCancelled, loadTask == nil,
              openingLimit.map({ entries.count < $0 }) ?? true else { return }
        let task = Task(priority: openingLimit == nil ? .userInitiated : .utility) {
            defer { loadTask = nil }
            await loadPage(directory, source: source, openingLimit: openingLimit)
        }
        loadTask = task
        await task.value
    }

    private func loadPage(_ directory: LibraryDirectory, source: ImmichTimelineRepository, openingLimit: Int?) async {
        do {
            switch directory {
            case .people:
                let people = try await source.libraryPeople()
                try Task.checkCancellation()
                entries = people.map(LibraryDirectoryEntry.person)
                finished = true
            case .partners:
                let partners = try await source.libraryPartners()
                try Task.checkCancellation()
                entries = partners.map(LibraryDirectoryEntry.partner)
                finished = true
            case .places:
                if buckets == nil {
                    let indexed = try await source.libraryPlaceCovers(offset: 0, limit: .max)
                    try Task.checkCancellation()
                    if let indexed {
                        adoptIndexedPlaces(indexed)
                        return
                    }
                }
                let reader = placeReader(source: source)
                if buckets == nil {
                    buckets = try await reader.bucketSummaries(query: Self.placeQuery)
                }
                guard let buckets else { return }
                let target = openingLimit ?? (entries.count + 1)
                let end = openingLimit == nil ? buckets.count : min(buckets.count, nextBucket + LibraryOpeningBuckets.monthLimit)
                while nextBucket < end, entries.count < target {
                    try Task.checkCancellation()
                    let assets = try await reader.assets(in: buckets[nextBucket].id, query: Self.placeQuery)
                    try Task.checkCancellation()
                    nextBucket += 1
                    for asset in assets where asset.mediaKind == .image || asset.mediaKind == .video {
                        if let place = asset.place, places.insert(place).inserted {
                            entries.append(.place(place, cover: asset))
                        }
                    }
                }
                finished = nextBucket == buckets.count
            }
            error = nil
        } catch {
            guard !Task.isCancelled, !(error is CancellationError) else { return }
            self.error = error.localizedDescription
        }
    }

    func imageRequests(directory: LibraryDirectory, media: MediaLibraryController, scale: CGFloat,
                       cardWidth: CGFloat, limit: Int, forHub: Bool, footerHeight: CGFloat = 52) -> [ImageRequest]
    {
        let layout = LibraryPortraitCoverLayout(width: cardWidth, height: cardWidth / LibraryCollectionCardMetrics.aspectRatio,
                                                count: entries.count, expands: directory == .people, footerHeight: footerHeight)
        return entries.prefix(forHub ? min(limit, layout.count) : limit).compactMap { entry in
            if case let .place(_, asset) = entry {
                let descriptor = LibraryCollectionCardMetrics.coverDescriptor(.init(asset), scale: scale)
                return media.imageRequest(for: descriptor, priority: .low, isSpeculative: true)
            }
            let size = forHub ? layout.size : cardWidth
            return LibraryDirectoryPortrait.request(for: entry, media: media, pixels: max(1, Int((size * scale).rounded(.up))))
        }
    }
}

struct LibraryDirectoryCard: View {
    @ScaledMetric(relativeTo: .caption) private var footerHeight: CGFloat = 52
    let directory: LibraryDirectory
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let context: LibraryCollectionNavigation
    let store: LibraryDirectoryStore
    var heatmap: UIImage?
    var placesMapSource: LibraryPlacesMapSource?

    var body: some View {
        LibraryHubLink {
            LibraryDirectoryView(directory: directory, store: store, source: source, media: media, assetDetails: assetDetails,
                                 context: context, placesMapSource: placesMapSource)
        } label: {
            LibraryCollectionCard(title: L10n.string(directory.rawValue), count: store.indexedPlaceCount ?? (store.finished ? store.entries.count : nil),
                                  symbol: directory.symbol, appearance: hasCover ? .photographic : .glass)
            {
                if directory != .places {
                    GeometryReader { geometry in
                        let layout = LibraryPortraitCoverLayout(width: geometry.size.width, height: geometry.size.height,
                                                                count: store.entries.count, expands: directory == .people, footerHeight: footerHeight)
                        VStack(spacing: LibraryPortraitCoverLayout.spacing) {
                            ForEach(Array(stride(from: 0, to: layout.count, by: layout.columns)), id: \.self) { offset in
                                HStack(spacing: LibraryPortraitCoverLayout.spacing) {
                                    ForEach(store.entries[offset ..< min(layout.count, offset + layout.columns)]) { entry in
                                        LibraryDirectoryPortrait(entry: entry, media: media, size: layout.size)
                                    }
                                }
                            }
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.top, LibraryPortraitCoverLayout.topPadding)
                    }
                } else if let heatmap {
                    GeometryReader { geometry in
                        Image(uiImage: heatmap).resizable().scaledToFill()
                            .frame(width: geometry.size.width, height: geometry.size.height)
                            .clipped()
                    }
                    .accessibilityHidden(true)
                }
            }
        }
        .buttonStyle(.plain)
    }

    private var hasCover: Bool {
        directory == .places ? heatmap != nil : !store.entries.isEmpty
    }
}

nonisolated struct ExplorePlaceLayout {
    let columns: Int
    let itemWidth: CGFloat
    var limit: Int {
        columns * 2
    }

    init?(width: CGFloat, accessibility: Bool) {
        guard width.isFinite, width >= 600 else { return nil }
        columns = accessibility ? 2 : (width >= 960 ? 4 : 3)
        itemWidth = (width - CGFloat(columns - 1) * 12) / CGFloat(columns)
    }
}

struct LibraryDirectoryView: View {
    struct Explore {
        let layout: ExplorePlaceLayout
        let active: Bool
        let excluded: Set<String>
    }

    @Environment(\.assetLocations) private var locations
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let directory: LibraryDirectory
    let store: LibraryDirectoryStore
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let context: LibraryCollectionNavigation
    let placesMapSource: LibraryPlacesMapSource?
    var rootAccount: (() -> Void)?
    var explore: Explore?
    @State private var showsGraph = false
    @State private var peopleSearch = ""
    @State private var selectsPeople = false
    @State private var selectedPeople = Set<String>()
    @State private var together: [String]?
    @State private var journal: LibraryMapGroup?
    @State private var mapSelection: SelectedMapTimeline?
    @State private var mapMode: LibraryMapMode = {
        #if DEBUG
            for mode in LibraryMapMode.allCases where ProcessInfo.processInfo.arguments.contains("-ui-map-" + mode.rawValue) {
                return mode
            }
        #endif
        return .photos
    }()

    @State private var showsPeopleManagement = false
    @Namespace private var cardTransition

    var body: some View {
        if let explore {
            VStack(spacing: 0) {
                explorePlaces(explore)
            }
            .task(id: explore.active) {
                if explore.active, store.entries.isEmpty {
                    await store.loadNext(.places, source: source, openingLimit: 8 + explore.excluded.count)
                }
            }
        } else {
            directoryPage
        }
    }

    private var directoryPage: some View {
        Group {
            if directory == .places {
                placesPage
            } else if directory == .people, let rootAccount {
                peopleRoot
                    .navigationTitle("People")
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .topBarTrailing) {
                            Button("Manage") { showsPeopleManagement = true }
                                .accessibilityIdentifier("people-manage-entry")
                        }
                        AccountToolbarButton(action: rootAccount, showsOnPhone: true)
                    }
            } else if directory == .people {
                directoryContent.safeAreaInset(edge: .top, spacing: 0) {
                    LibraryPageHeader(title: directory.rawValue) {
                        Button("Manage") { showsPeopleManagement = true }
                            .accessibilityIdentifier("people-manage-entry")
                    }
                }
                .toolbar(.hidden, for: .navigationBar)
            } else {
                directoryContent.libraryPageHeader(directory.rawValue)
            }
        }
        .task(id: media.management.generation) {
            if store.entries.isEmpty {
                await store.loadNext(directory, source: source)
            }
        }
        .sheet(isPresented: $showsPeopleManagement) {
            let owner = media.management.generation
            PeopleManagementView(source: source, media: media, owner: owner, onFresh: store.adoptManagedPeople,
                                 onAttemptFinished: { media.management.publishChanges(ifGeneration: owner) })
                .id(owner)
        }
        .onChange(of: media.management.generation) { _, _ in
            showsPeopleManagement = false
            selectedPeople.removeAll()
            together = nil
            selectsPeople = false
        }
        .navigationDestination(item: $together) { ids in
            LibraryCollectionTimeline(title: L10n.string("Together"),
                                      source: LibrarySelectionTimelineReader { [source] in
                                          var result: [TimelineAssetSummary] = []
                                          for (offset, id) in Set(ids).sorted().enumerated() {
                                              let photos = try await source.indexedPersonAssets(id)
                                              if offset == 0 { result = photos }
                                              else {
                                                  let matches = Set(photos.map(\.id))
                                                  result.removeAll { !matches.contains($0.id) }
                                              }
                                              if result.isEmpty { break }
                                          }
                                          return result
                                      },
                                      query: LibraryDirectoryStore.placeQuery, separatesMedia: true, media: media,
                                      assetDetails: assetDetails, tabSelectionState: context.tabSelectionState,
                                      viewerPresentations: context.viewerPresentations, tabBarTop: context.tabBarTop)
        }
    }

    @ViewBuilder private func explorePlaces(_ explore: Explore) -> some View {
        let entries = store.entries.lazy.filter { entry in
            guard case let .place(_, cover) = entry else { return false }
            return !explore.excluded.contains(cover.id)
        }.prefix(explore.layout.limit)
        if !entries.isEmpty {
            let columns = explore.layout.columns
            let itemWidth = explore.layout.itemWidth
            VStack(alignment: .leading, spacing: 12) {
                Text("Places").font(.title2.bold()).accessibilityAddTraits(.isHeader)
                LazyVGrid(columns: Array(repeating: GridItem(.fixed(itemWidth), spacing: 12), count: columns), spacing: 12) {
                    ForEach(Array(entries)) { entry in
                        directoryLink(entry, width: itemWidth)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 16)
            .accessibilityIdentifier("explore-places")
        }
    }

    @ViewBuilder private var peopleRoot: some View {
        let term = peopleSearch.trimmingCharacters(in: .whitespacesAndNewlines)
        let matches = term.isEmpty ? store.entries : store.entries.filter { $0.name.localizedStandardContains(term) }
        VStack(spacing: 8) {
            HStack(spacing: 12) {
                HStack {
                    Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                    TextField("Search people", text: $peopleSearch)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    if !peopleSearch.isEmpty {
                        Button("Clear", systemImage: "xmark.circle.fill") { peopleSearch = "" }
                            .labelStyle(.iconOnly)
                    }
                }
                .padding(.horizontal, 12).frame(minHeight: 44)
                .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 15))
                Button { showsGraph = true } label: {
                    Image(systemName: "point.3.connected.trianglepath.dotted").font(.title3).frame(width: 44, height: 44)
                }
                .accessibilityLabel(studio("关系图谱", "People graph"))
                .accessibilityIdentifier("people-graph")
                .sheet(isPresented: $showsGraph) {
                    PeopleGraphView(start: nil, source: source, media: media)
                }
                Button {
                    selectsPeople.toggle()
                    selectedPeople.removeAll()
                } label: {
                    Text(selectsPeople ? "Cancel" : "Select people")
                }
            }.padding(.horizontal, 16)
            if store.entries.isEmpty {
                directoryContent.frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if matches.isEmpty {
                ContentUnavailableView("No matching people", systemImage: "person.2")
            } else {
                GeometryReader { geometry in
                    let layout = LibraryCardRows(width: geometry.size.width, preferredColumns: max(3, Int(geometry.size.width / 100)))
                    ScrollView {
                        LazyVGrid(columns: [.init(.adaptive(minimum: layout.itemWidth), spacing: 8)], spacing: 12) {
                            ForEach(matches) { entry in
                                if selectsPeople {
                                    Button {
                                        if !selectedPeople.insert(entry.id).inserted {
                                            selectedPeople.remove(entry.id)
                                        }
                                    } label: {
                                        rowCard(entry, width: layout.itemWidth)
                                            .overlay(alignment: .topTrailing) {
                                                if selectedPeople.contains(entry.id) {
                                                    Image(systemName: "checkmark.circle.fill")
                                                        .font(.title2).symbolRenderingMode(.palette)
                                                        .foregroundStyle(.white, Color.accentColor)
                                                }
                                            }
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityAddTraits(selectedPeople.contains(entry.id) ? .isSelected : [])
                                } else {
                                    directoryLink(entry, width: layout.itemWidth)
                                }
                            }
                        }.padding(16)
                    }.scrollDismissesKeyboard(.interactively)
                }
            }
            if selectsPeople {
                Button { together = selectedPeople.sorted() } label: {
                    Label("Together", systemImage: "person.2")
                    Text(selectedPeople.count, format: .number)
                }
                .adaptiveGlassButton(prominent: true)
                .disabled(selectedPeople.count < 2)
                .padding(.bottom, 8)
            }
        }
        .onChange(of: store.entries.map(\.id)) { _, ids in selectedPeople.formIntersection(ids) }
    }

    private var placesPage: some View {
        let selection = store.selectedPlace
        return GeometryReader { geometry in
            let layout = LibraryCardRows(availableWidth: geometry.size.width - 32)
            let twoRows = 2 * layout.itemWidth / LibraryCollectionCardMetrics.aspectRatio
            let mapHeight = min(max(twoRows, geometry.size.height * 0.50), geometry.size.height * (geometry.size.width > geometry.size.height ? 0.46 : 0.55))
            if geometry.size.width > 760, rootAccount != nil {
                HStack(spacing: 0) {
                    placesMapHeader(height: geometry.size.height, selection: selection)
                        .frame(width: geometry.size.width * 0.56)
                    placesResults(selection: selection)
                }
            } else {
                VStack(spacing: 0) {
                    placesMapHeader(height: mapHeight, selection: selection)
                    placesResults(selection: selection)
                }
            }
        }
        .onChange(of: placesMapSource?.revision.scope) { _, _ in mapSelection = nil }
        .toolbar(.hidden, for: .navigationBar)
        .nativeEdgeBackAction(active: (selection != nil || mapSelection != nil) && (context.tabSelectionState?.canActivateContent(in: .library) ?? true),
                              animatesContent: false, action: dismissPlace)
    }

    @ViewBuilder private func placesResults(selection: LibraryDirectoryEntry?) -> some View {
        if let mapSelection {
            VStack(spacing: 0) {
                HStack {
                    Text(mapSelection.title).font(.headline).lineLimit(1)
                    Spacer()
                    if let group = mapSelection.city {
                        Button(studio("城市足迹", "City visits")) { journal = group }
                            .sheet(item: $journal) { entry in
                                if let anchor = entry.points.first { CityJournal(media: media, anchor: anchor, city: entry) }
                            }
                    }
                    if !mapSelection.exact {
                        BrowseLink(scope: .region(mapSelection.bounds), title: L10n.string(mapSelection.title), media: media, assetDetails: assetDetails, presentations: context.viewerPresentations)
                    }
                    Button("Show places", action: dismissPlace)
                }.padding(.horizontal, 16).frame(minHeight: 44)
                LibraryTimelineViewport { clearance in
                    LibraryTimelineLane(store: mapSelection.timeline, name: mapSelection.title, active: true,
                                        media: media, assetDetails: assetDetails,
                                        tabSelectionState: context.tabSelectionState, viewerPresentations: context.viewerPresentations,
                                        tabBarTop: context.tabBarTop, clearance: clearance)
                } header: { EmptyView() }
                    .id(mapSelection.id)
            }
        } else {
            placesContent(selection: selection)
        }
    }

    private func selectGroup(_ group: LibraryMapGroup) {
        guard let bounds = LibraryPlacesMapBounds.fitting(group.points.lazy.map(\.coordinate), minimumSpan: 0.0001, paddingFraction: 0.001),
              let area = LibraryMapArea(south: bounds.sw.latitude, north: bounds.ne.latitude, west: bounds.sw.longitude, east: bounds.ne.longitude) else { return }
        selectMapArea(area, viewport: false, group: group)
    }

    private func selectMapArea(_ area: LibraryMapArea, viewport: Bool, group: LibraryMapGroup? = nil) {
        guard let source = placesMapSource, media.scope == source.scope else { return }
        let store = source.store, scope = source.scope
        let ids = group.map { Set($0.points.map(\.id)) }
        let reader = LibrarySelectionTimelineReader(loadAssets: { try await store.libraryMapAssets(in: area, scope: scope, members: ids) })
        let name = group?.name ?? L10n.string(viewport ? "Visible area" : "Selected location")
        let title = group.map { name + " · " + $0.points.count.formatted() } ?? name
        mapSelection = SelectedMapTimeline(area: area, city: group?.cityBounds == nil ? nil : group, cityBounds: group?.cityBounds, exact: group != nil, title: title,
                                           timeline: PhotosTimelineStore(reader: reader))
    }

    private struct SelectedMapTimeline {
        let area: LibraryMapArea
        let city: LibraryMapGroup?
        let cityBounds: LibraryMapArea?
        let exact: Bool
        var bounds: String {
            [area.west, area.south, area.east, area.north].map { String($0) }.joined(separator: ",")
        }

        let id = UUID()
        let title: String
        let timeline: PhotosTimelineStore
    }

    private func placesMapHeader(height: CGFloat, selection: LibraryDirectoryEntry?) -> some View {
        let onArea: ((LibraryMapArea, Bool) -> Void)? = placesMapSource == nil ? nil : { area, viewport in
            selectMapArea(area, viewport: viewport)
        }
        return VStack(spacing: 0) {
            placesToolbar(selection)
            LibraryPlacesMap(source: placesMapSource, place: selection?.place, mode: mapMode, media: media,
                             cityFocus: mapSelection?.cityBounds, onGroup: selectGroup, onArea: onArea)
        }
        .frame(height: height)
    }

    private var mapPicker: some View {
        Picker("Map", selection: $mapMode) {
            ForEach(LibraryMapMode.allCases, id: \.self) { mode in
                Text(L10n.string(mode.label)).tag(mode)
            }
        }
        .pickerStyle(.segmented)
        .frame(maxWidth: 420)
        .background(.regularMaterial, in: .capsule)
        .accessibilityIdentifier("map-modes")
        .onChange(of: mapMode) { _, _ in mapSelection = nil }
    }

    @ViewBuilder private func placesToolbar(_ selection: LibraryDirectoryEntry?) -> some View {
        if selection == nil, let rootAccount {
            HStack {
                mapPicker
                Button(action: rootAccount) { AccountAvatarView(size: 32) }
                    .accessibilityLabel("Account")
            }
            .padding(.horizontal, 16)
            .frame(minHeight: 52)
        } else {
            let backAction: (() -> Void)? = selection == nil ? nil : { dismissPlace() }
            let label = selection.map { title(for: $0) } ?? directory.rawValue
            LibraryPageHeader(title: label, backLabel: selection == nil ? "Back to Library" : "Back to Places",
                              backAction: backAction) { EmptyView() }
            mapPicker.padding(.horizontal, 16).padding(.bottom, 6)
        }
    }

    private func placesContent(selection: LibraryDirectoryEntry?) -> some View {
        ZStack {
            directoryContent
                .opacity(selection == nil ? 1 : 0)
                .allowsHitTesting(selection == nil)
                .accessibilityHidden(selection != nil)
            if let selection {
                timeline(for: selection, showsHeader: false)
                    .id(selection.id)
                    .transition(.opacity)
            }
        }
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.25), value: selection?.id)
    }

    private func dismissPlace() {
        mapSelection = nil
        store.dismissSelectedPlace()
    }

    @ViewBuilder private var directoryContent: some View {
        if !store.entries.isEmpty {
            GeometryReader { geometry in
                let peopleColumns = directory != .places ? max(4, Int(geometry.size.width / 98)) : nil
                let layout = LibraryCardRows(width: geometry.size.width, preferredColumns: peopleColumns)
                let rows = layout.identifiedRows(store.entries)
                let canPage = directory == .places && !store.finished
                LibraryCardScroll(initialRowID: store.entries.first?.id ?? "", viewportHeight: geometry.size.height,
                                  alignment: directory == .partners ? .top : .bottom,
                                  oldestRowID: canPage ? rows.first?.id : nil,
                                  oldestItemID: canPage ? store.entries.last?.id : nil,
                                  loadOlder: canPage ? { await store.loadNext(directory, source: source) } : nil)
                {
                    LazyVStack(spacing: LibraryCollectionCardMetrics.spacing) {
                        ForEach(directory == .partners ? Array(rows.reversed()) : rows) { row in
                            HStack(alignment: .top, spacing: LibraryCollectionCardMetrics.spacing) {
                                ForEach(row.items) { entry in
                                    directoryLink(entry, width: layout.itemWidth)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.top, directory == .partners && row.id == store.entries.first?.id ? 16 : 0)
                        }
                    }
                    .scrollTargetLayout()
                    .padding(.horizontal, 16)
                    .padding(.top, directory == .partners ? 0 : 16)
                    .padding(.bottom, 16)
                }
            }
        } else if let error = store.error {
            ErrorStateView(title: "Couldn’t Load \(directory.rawValue)") {
                Task { await store.loadNext(directory, source: source) }
            }
            .accessibilityHint(error)
        } else if store.finished {
            ContentUnavailableView("No \(directory.rawValue)", systemImage: directory.symbol,
                                   description: directory == .partners ? Text("Partner libraries appear here when someone shares with you.") : nil)
        } else {
            ProgressView()
        }
    }

    @ViewBuilder private func directoryLink(_ entry: LibraryDirectoryEntry, width: CGFloat) -> some View {
        if case let .place(place, cover) = entry {
            let load = locations.map {
                LibraryPlaceLabelLoad(request: .init(place: place, revision: $0.revision), cacheSyncDate: $0.cacheRun.lastSyncedAt)
            }
            Group {
                if explore != nil {
                    NavigationLink {
                        timeline(for: entry)
                    } label: {
                        rowCard(entry, width: width)
                    }
                } else {
                    Button {
                        store.selectedPlace = entry
                    } label: {
                        rowCard(entry, width: width)
                    }
                }
            }
            .buttonStyle(.plain)
            .task(id: load) {
                guard let load, let locations else { return }
                await store.loadPlaceLabel(load.request, assetID: cover.id, locations: locations, mapSource: placesMapSource)
            }
        } else {
            LibraryCardLink(id: entry.id, namespace: cardTransition) {
                timeline(for: entry)
            } label: {
                rowCard(entry, width: width)
            }
        }
    }

    private func localizedLabel(for place: TimelinePlace) -> TimelinePlace? {
        guard let locations else { return nil }
        return store.placeLabels[.init(place: place, revision: locations.revision)]
    }

    private func title(for entry: LibraryDirectoryEntry) -> String {
        guard let place = entry.place, let label = localizedLabel(for: place) else { return entry.name }
        return (place.city == nil ? label.country : label.city) ?? entry.name
    }

    @ViewBuilder private func rowCard(_ entry: LibraryDirectoryEntry, width: CGFloat) -> some View {
        switch entry {
        case .person, .partner:
            VStack(spacing: 4) {
                LibraryDirectoryPortrait(entry: entry, media: media, size: width)
                Text(entry.name)
                    .font(.caption)
                    .lineLimit(2, reservesSpace: true)
                    .multilineTextAlignment(.center)
            }
            .frame(width: width)
            .accessibilityElement(children: .combine)
        case let .place(place, cover):
            let label = localizedLabel(for: place)
            ZStack(alignment: .bottomLeading) {
                LibraryAssetCover(assetID: cover.id, revision: cover.thumbnailRevision, media: media)
                LinearGradient(colors: [.clear, .black.opacity(0.7)], startPoint: .center, endPoint: .bottom)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title(for: entry))
                        .font(.headline)
                        .lineLimit(2)
                    if place.city != nil, let country = label == nil ? place.country : label?.country {
                        Text(country).font(.caption)
                    }
                }
                .foregroundStyle(.white)
                .padding(12)
            }
            .frame(width: width, height: width / LibraryCollectionCardMetrics.aspectRatio)
            .clipShape(.rect(cornerRadius: DesignMetrics.defaultCornerRadius))
        }
    }

    private func timeline(for entry: LibraryDirectoryEntry, showsHeader: Bool = true) -> some View {
        var query = LibraryDirectoryStore.placeQuery
        var place: TimelinePlace?
        var newestBucket: TimelineBucketID?
        switch entry {
        case let .person(person):
            query.personID = person.id
            query.visibility = nil
        case let .partner(partner):
            query.userID = partner.id
        case let .place(value, cover):
            place = value
            let day = TimelineCaptureDay(capturedAt: cover.captureLocalDate)
            newestBucket = .init(rawValue: String(format: "%04d-%02d-01", day.year, day.month))
        }
        let sharedReads: LibraryOpeningBuckets = if place != nil {
            store.placeReader(source: source)
        } else if let id = query.personID {
            LibraryOpeningBuckets(source: LibrarySelectionTimelineReader { [source] in
                try await source.indexedPersonAssets(id)
            }, query: query)
        } else {
            LibraryOpeningBuckets(source: source, query: query)
        }
        let timelineReader = LibraryScopedTimelineReader(source: sharedReads, query: query, media: nil, place: place, newestBucket: newestBucket)
        return LibraryDirectoryTimeline(entry: entry, directory: directory, media: media, assetDetails: assetDetails, context: context,
                                        sharedReads: sharedReads, title: title(for: entry), showsHeader: showsHeader,
                                        store: PhotosTimelineStore(reader: timelineReader, hasUnfilteredBucketCounts: place != nil))
    }
}

private struct LibraryDirectoryTimeline: View {
    let entry: LibraryDirectoryEntry
    let directory: LibraryDirectory
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let context: LibraryCollectionNavigation
    let sharedReads: LibraryOpeningBuckets?
    let title: String
    let showsHeader: Bool
    @State var store: PhotosTimelineStore

    var body: some View {
        LibraryTimelineViewport { clearance in
            LibraryTimelineLane(store: store, name: title, active: true, media: media, assetDetails: assetDetails,
                                tabSelectionState: context.tabSelectionState, viewerPresentations: context.viewerPresentations,
                                tabBarTop: context.tabBarTop, clearance: clearance, sharedReads: sharedReads)
        } header: {
            if showsHeader {
                VStack(spacing: 0) {
                    LibraryPageHeader(title: title, backLabel: "Back to \(directory.rawValue)") {
                        if case let .person(person) = entry {
                            BrowseLink(scope: .person(person.id), title: title, media: media, assetDetails: assetDetails, presentations: context.viewerPresentations)
                        }
                    }
                    if directory != .places {
                        LibraryDirectoryPortrait(entry: entry, media: media, size: 72)
                            .padding(.top, 4)
                            .padding(.bottom, 8)
                    }
                }
            }
        }
        .toolbar(.hidden, for: .navigationBar)
    }
}

struct LibraryDirectoryPortrait: View {
    @Environment(\.displayScale) private var scale
    let entry: LibraryDirectoryEntry
    let media: MediaLibraryController
    let size: CGFloat
    var cachedOnly = false

    var body: some View {
        LazyImage(request: request) { state in
            if let image = state.image {
                image.resizable().scaledToFill()
            } else if cachedOnly, case let .person(person) = entry, let initial = person.name.first {
                let colors: [Color] = [.indigo, .teal, .orange, .purple, .blue, .pink]
                let tint = colors[Int(person.id.utf8.last ?? 0) % colors.count]
                Text(String(initial).uppercased())
                    .font(.system(size: size * 0.41, weight: .semibold, design: .rounded))
                    .foregroundStyle(tint).frame(width: size, height: size).background(tint.opacity(0.15))
            } else if case .partner = entry {
                Text(entry.name.split(whereSeparator: \.isWhitespace).prefix(2).compactMap(\.first).map(String.init).joined().uppercased())
                    .font(.system(size: size * 0.32, weight: .semibold))
                    .foregroundStyle(.primary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(.thinMaterial)
            } else {
                Image(systemName: "person.crop.circle.fill").resizable().scaledToFit().foregroundStyle(.secondary)
            }
        }
        .pipeline(media.pipeline ?? .shared)
        .frame(width: size, height: size)
        .clipShape(.circle)
        .accessibilityHidden(true)
    }

    private var request: ImageRequest? {
        let pixels = max(1, Int((size * scale).rounded(.up)))
        var value = Self.request(for: entry, media: media, pixels: pixels)
        if cachedOnly { value?.options.insert(.returnCacheDataDontLoad) }
        return value
    }

    static func request(for entry: LibraryDirectoryEntry, media: MediaLibraryController, pixels: Int) -> ImageRequest? {
        switch entry {
        case let .person(person): media.personThumbnailRequest(person, pixels: pixels)
        case let .partner(partner): media.partnerProfileRequest(partner, pixels: pixels)
        case .place: nil
        }
    }
}

/// 按月求同一账号下多个人物的资产交集。每个人沿用单人时间线的可见范围，拒绝空条件回退到整个图库。
nonisolated struct PeopleTogetherReader: TimelineReading {
    let source: any TimelineReading
    let ids: [String]

    private var queries: [TimelineQuery] {
        Set(ids).sorted().map { id in
            var query = TimelineQuery(includesStacks: true, includesPartners: false)
            query.personID = id
            query.visibility = nil
            return query
        }
    }

    func bucketSummaries(query _: TimelineQuery) async throws -> [TimelineBucketSummary] {
        var overlap: [TimelineBucketSummary] = []
        guard Set(ids).count > 1 else { return [] }
        for (index, person) in queries.enumerated() {
            try Task.checkCancellation()
            let buckets = try await source.bucketSummaries(query: person)
            if index == 0 {
                overlap = buckets
            } else {
                let months = Set(buckets.map(\.id))
                overlap.removeAll { !months.contains($0.id) }
            }
            if overlap.isEmpty {
                break
            }
        }
        return overlap
    }

    func assets(in bucketID: TimelineBucketID, query _: TimelineQuery) async throws -> [TimelineAssetSummary] {
        var overlap: [TimelineAssetSummary] = []
        guard Set(ids).count > 1 else { return [] }
        for (index, person) in queries.enumerated() {
            try Task.checkCancellation()
            let assets = try await source.assets(in: bucketID, query: person)
            if index == 0 {
                overlap = assets
            } else {
                let members = Set(assets.map(\.id))
                overlap.removeAll { !members.contains($0.id) }
            }
            if overlap.isEmpty {
                break
            }
        }
        return overlap
    }

    func memories() async throws -> [TimelineMemorySummary] {
        []
    }
}
