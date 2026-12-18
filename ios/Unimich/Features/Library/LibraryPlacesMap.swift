import CoreLocation
import MapLibre
import SwiftUI

struct LibraryPlacesMapSource {
    let store: SQLiteLibraryIndexStore
    let scope: MediaAccountScope
    let index: LibraryIndexController

    struct Revision: Equatable {
        let scope: MediaAccountScope
        let indexDate: Date?
        let metadataDate: Date?
        let albums: Int
    }

    var revision: Revision {
        .init(scope: scope, indexDate: index.lastUpdatedAt, metadataDate: index.thumbnailWarmingLastUpdatedAt, albums: index.albumIndex.publication)
    }
}

struct LibraryPlacesMap: View {
    @Environment(\.assetLocations) private var locations
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let source: LibraryPlacesMapSource?
    let place: TimelinePlace?
    let mode: LibraryMapMode
    let media: MediaLibraryController
    let cityFocus: LibraryMapArea?
    let onGroup: (LibraryMapGroup) -> Void
    var onArea: ((LibraryMapArea, Bool) -> Void)?
    @State private var visibleArea: LibraryMapArea?
    @State private var snapshot: LibraryPlacesMapSnapshot?
    @State private var failed = false
    @State private var viewport: LibraryMapViewport?
    @State private var groups = [LibraryMapGroup]()
    @State private var distribution: LibraryCityDistribution?
    @State private var cityError = false
    @State private var showsAttribution = false
    @State private var retry = 0

    private struct ProjectionKey: Equatable {
        let id: UUID?
        let place: TimelinePlace?
        let mode: LibraryMapMode
        var viewport: LibraryMapViewport?
        var retry = 0
    }

    private var cityMode: Bool {
        mode == .city
    }

    private var showsPins: Bool {
        mode == .photos || mode == .counts || (mode == .heat && (viewport?.zoom ?? 0) >= 13)
    }

    @AppStorage("map-use-online-base") private var online = false

    private var styleURL: URL? {
        if !online || failed || locations?.mapStyles == nil { return OfflineAtlas.styleURL }
        guard let styles = locations?.mapStyles, styles.enabled else { return nil }
        return colorScheme == .dark ? styles.dark : styles.light
    }

    var body: some View {
        ZStack {
            Color(uiColor: .secondarySystemBackground)
            if let styleURL {
                NativeLibraryPlacesMap(styleURL: styleURL, snapshot: snapshot, place: place, animated: !reduceMotion,
                                       mode: mode, cityFocus: cityFocus, cities: cityMode ? distribution : nil, onGroup: onGroup,
                                       cameraChanged: { viewport = $0 },
                                       didLoadStyle: { if styleURL != OfflineAtlas.styleURL { failed = false } }, didFail: { failed = true },
                                       visible: { visibleArea = $0 }, tapped: { onArea?($0, false) })
                    .id(styleURL)
            }
            if let viewport, !failed, styleURL != nil {
                if showsPins {
                    ForEach(groups) { group in
                        pin(group).position(viewport.position(group.coordinate))
                    }
                } else if cityMode, let distribution {
                    ForEach(cityLabels(distribution, viewport)) { group in
                        pin(group).position(viewport.position(group.coordinate))
                    }
                }
            }
            if failed || (online && locations?.mapStyles?.enabled == false) {
                Text("Map Unavailable")
                    .font(.caption)
                    .padding(8)
                    .background(.regularMaterial, in: .capsule)
                    .allowsHitTesting(false)
            } else if styleURL == nil {
                ProgressView().accessibilityLabel("Loading map")
                    .allowsHitTesting(false)
            } else if let snapshot, let place, snapshot.coordinates[place]?.isEmpty != false {
                Text("No cached locations for this place")
                    .font(.caption)
                    .padding(8)
                    .background(.regularMaterial, in: .capsule)
                    .allowsHitTesting(false)
            }
        }
        .clipped()
        .overlay(alignment: .bottom) {
            if cityMode, !failed, styleURL != nil {
                Group {
                    if let distribution {
                        Menu {
                            Button("China city boundaries · CTAmap 2.0") { showsAttribution = true }
                            ForEach(distribution.cities) { group in
                                Button { onGroup(group) } label: {
                                    Text((group.name ?? "") + " · " + group.points.count.formatted())
                                }
                            }
                            Text(L10n.string("Outside city boundaries") + " · " + distribution.unmatched.formatted())
                        } label: {
                            Label(L10n.string("City") + " · " + distribution.cities.count.formatted(), systemImage: "building.2")
                        }.accessibilityIdentifier("map-city-list")
                    } else if cityError {
                        Button("Retry") { retry += 1 }
                    } else {
                        ProgressView()
                    }
                }
                .font(.subheadline.weight(.medium)).padding(.horizontal, 12).frame(height: 40)
                .background(.regularMaterial, in: .capsule).padding(12)
            }
        }
        .overlay(alignment: .bottomTrailing) {
            if let onArea, let visibleArea, !failed, styleURL != nil, snapshot != nil {
                Button("Visible area", systemImage: "viewfinder") { onArea(visibleArea, true) }
                    .labelStyle(.iconOnly)
                    .adaptiveGlassButton()
                    .padding(12)
                    .accessibilityIdentifier("map-visible-area")
            }
        }
        .sheet(isPresented: $showsAttribution) {
            NavigationStack {
                ScrollView {
                    if let url = Bundle.main.url(forResource: "china-cities.LICENSE", withExtension: "txt"),
                       let notice = try? String(contentsOf: url, encoding: .utf8)
                    {
                        Text(verbatim: notice).font(.callout).textSelection(.enabled).padding()
                    }
                }
                .navigationTitle("CTAmap 2.0")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar { Button("Done") { showsAttribution = false } }
            }
        }
        .task(id: source?.revision) {
            if source?.scope != snapshot?.scope {
                snapshot = nil; groups = []; distribution = nil
            }
            guard let source else { return }
            do {
                let points = try await source.store.libraryMapPoints(scope: source.scope)
                let result = await LibraryPlacesMapSnapshot.make(scope: source.scope, points: points)
                guard !Task.isCancelled else { return }
                snapshot = result
            } catch {
                if !Task.isCancelled {
                    failed = true
                }
            }
        }
        .task(id: ProjectionKey(id: snapshot?.id, place: place, mode: mode, viewport: viewport)) {
            guard showsPins, let viewport, let snapshot else { groups = []; return }
            let spacing: Double = 61
            do {
                // 平移时已有标记随镜头移动，等镜头停稳后才重新聚合。
                try await Task.sleep(for: .milliseconds(100))
                let result = try await snapshot.clusters(place: place, viewport: viewport, spacing: spacing)
                if !Task.isCancelled {
                    groups = result
                }
            } catch {}
        }
        .task(id: ProjectionKey(id: snapshot?.id, place: place, mode: mode, retry: retry)) {
            distribution = nil
            cityError = false
            guard cityMode, let snapshot else { return }
            do {
                guard let url = Bundle.main.url(forResource: "china-cities", withExtension: "json") else { throw CocoaError(.fileNoSuchFile) }
                let result = try await LibraryCityDistribution.build(snapshot.selected(place), url: url, chinese: Bundle.main.preferredLocalizations.first?.hasPrefix("zh") == true)
                if !Task.isCancelled {
                    distribution = result
                }
            } catch {
                if !Task.isCancelled {
                    cityError = true
                }
            }
        }
        .overlay(alignment: .topTrailing) {
            Button {
                failed = false
                online.toggle()
            } label: {
                Label(online ? studio("在线底图", "Online") : studio("离线市界", "Offline"),
                      systemImage: online ? "globe" : "map")
                    .font(.caption.bold()).padding(10).background(.regularMaterial, in: Capsule())
            }.padding(8).accessibilityIdentifier("map-base")
        }
        .overlay(alignment: .bottomLeading) {
            if styleURL == OfflineAtlas.styleURL {
                Button("CTAmap 2.0") { showsAttribution = true }
                    .font(.caption2).padding(5).background(.regularMaterial, in: Capsule()).padding(5)
            }
        }
        .task(id: online ? locations?.mapEndpoint : nil) {
            guard online else { return }
            do {
                try await locations?.loadMapStyles()
            } catch {
                if !Task.isCancelled, styleURL == nil {
                    failed = true
                }
            }
        }
        .onChange(of: online) { failed = false }
    }

    private func cityLabels(_ data: LibraryCityDistribution, _ viewport: LibraryMapViewport) -> [LibraryMapGroup] {
        var frames = [CGRect]()
        return data.cities.filter { city in
            let p = viewport.position(city.coordinate)
            let box = CGRect(x: p.x - 41, y: p.y - 22, width: 82, height: 44)
            guard box.minY > 4, box.maxY < viewport.size.height - 48, CGRect(origin: .zero, size: viewport.size).contains(box), !frames.contains(where: { $0.intersects(box) }) else { return false }
            frames.append(box)
            return true
        }
    }

    private func pin(_ group: LibraryMapGroup) -> some View {
        let count = group.points.count.formatted(.number.notation(.compactName))
        return Button { onGroup(group) } label: {
            if let name = group.name {
                VStack(spacing: 0) {
                    Text(name).lineLimit(1).minimumScaleFactor(0.7)
                    Text(count).monospacedDigit()
                }.font(.caption.bold()).frame(width: 76, height: 38).background(.regularMaterial, in: .rect(cornerRadius: 10))
            } else if mode == .counts {
                Text(count).font(.caption.bold()).monospacedDigit().foregroundStyle(.white)
                    .frame(width: 40, height: 40).background(.blue.gradient, in: .circle)
                    .overlay(Circle().stroke(.white, lineWidth: 2)).frame(width: 44, height: 44)
            } else if let cover = group.points.first {
                LibraryAssetCover(assetID: cover.id, revision: cover.revision, media: media)
                    .frame(width: 44, height: 44).clipShape(.rect(cornerRadius: 10))
                    .overlay(RoundedRectangle(cornerRadius: 10).stroke(.white, lineWidth: 2))
                    .overlay(alignment: .bottomTrailing) {
                        if group.points.count > 1 {
                            Text(count).font(.caption2.bold()).foregroundStyle(.white).padding(.horizontal, 5).padding(.vertical, 2)
                                .background(.blue, in: .capsule).offset(x: 6, y: 6)
                        }
                    }
            }
        }
        .buttonStyle(.plain).shadow(color: .black.opacity(0.28), radius: 3, y: 1)
        .accessibilityLabel((group.name ?? L10n.string("Photos")) + " · " + group.points.count.formatted())
        .accessibilityIdentifier("map-pin-" + mode.rawValue)
    }
}

private nonisolated struct LibraryPlacesMapSnapshot: Sendable {
    let scope: MediaAccountScope
    let points: [LibraryMapPoint]

    @concurrent static func make(scope: MediaAccountScope, points: [LibraryMapPoint]) async -> Self {
        Self(scope: scope, points: points, coordinates: Dictionary(grouping: points, by: \.place).mapValues { $0.map(\.coordinate) })
    }

    func selected(_ place: TimelinePlace?) -> [LibraryMapPoint] {
        guard let place else { return points }
        return points.filter { $0.place == place }
    }

    @concurrent func clusters(place: TimelinePlace?, viewport: LibraryMapViewport, spacing: Double) async throws -> [LibraryMapGroup] {
        try viewport.groups(selected(place), spacing: spacing)
    }

    let id = UUID()
    let coordinates: [TimelinePlace?: [PlaceCoordinate]]
}

private struct NativeLibraryPlacesMap: UIViewRepresentable {
    let styleURL: URL
    let snapshot: LibraryPlacesMapSnapshot?
    let place: TimelinePlace?
    let animated: Bool
    let mode: LibraryMapMode
    let cityFocus: LibraryMapArea?
    let cities: LibraryCityDistribution?
    let onGroup: (LibraryMapGroup) -> Void
    let cameraChanged: (LibraryMapViewport) -> Void
    let didLoadStyle: () -> Void
    let didFail: () -> Void
    let visible: (LibraryMapArea) -> Void
    let tapped: (LibraryMapArea) -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator()
    }

    func makeUIView(context: Context) -> MLNMapView {
        let view = MLNMapView(frame: .zero, styleURL: styleURL)
        view.delegate = context.coordinator
        view.automaticallyAdjustsContentInset = false
        view.isScrollEnabled = true
        view.isZoomEnabled = true
        view.isPitchEnabled = false
        view.isRotateEnabled = false
        view.accessibilityLabel = L10n.string(mode.label)
        let tap = UITapGestureRecognizer(target: context.coordinator, action: #selector(Coordinator.selectPoint(_:)))
        tap.cancelsTouchesInView = false
        for gesture in view.gestureRecognizers ?? [] {
            if let other = gesture as? UITapGestureRecognizer, other.numberOfTapsRequired > 1 {
                tap.require(toFail: other)
            }
        }
        view.addGestureRecognizer(tap)
        context.coordinator.update(view, value: self)
        return view
    }

    func updateUIView(_ view: MLNMapView, context: Context) {
        context.coordinator.update(view, value: self)
    }

    static func dismantleUIView(_ view: MLNMapView, coordinator _: Coordinator) {
        view.delegate = nil
    }

    final class Coordinator: NSObject, MLNMapViewDelegate {
        private var value: NativeLibraryPlacesMap?
        private var source: MLNShapeSource?
        private var overviewHeat: MLNHeatmapStyleLayer?
        private var placeHeat: MLNHeatmapStyleLayer?
        private var installedSnapshotID: UUID?
        private var activeMode: LibraryMapMode?
        private var citySource: MLNShapeSource?
        private var cityID: UUID?
        private var focusedCity: LibraryMapArea?
        private var beforeCity: MLNMapCamera?
        private var lastViewport: LibraryMapViewport?
        private var positioned = false
        private var displayedPlace: TimelinePlace?
        private var displayedPlaceHasCoordinates = false
        private var overviewCamera: MLNMapCamera?
        private var cameraGeneration = 0

        private func area(_ bounds: MLNCoordinateBounds) -> LibraryMapArea? {
            LibraryMapArea(south: bounds.sw.latitude, north: bounds.ne.latitude, west: bounds.sw.longitude, east: bounds.ne.longitude)
        }

        @objc func selectPoint(_ gesture: UITapGestureRecognizer) {
            guard let view = gesture.view as? MLNMapView, gesture.state == .ended else { return }
            if value?.mode == .city, value?.cities == nil {
                return
            }
            let point = gesture.location(in: view)
            if let cities = value?.cities {
                if let code = view.visibleFeatures(at: point, styleLayerIdentifiers: ["unimich-cities-fill"]).first?.attribute(forKey: "code") as? String,
                   let group = cities.cities.first(where: { $0.id == code })
                {
                    value?.onGroup(group)
                }
                return
            }
            let box = CGRect(x: point.x - 22, y: point.y - 22, width: 44, height: 44).intersection(view.bounds)
            if let selected = area(view.convert(box, toCoordinateBoundsFrom: view)) {
                value?.tapped(selected)
            }
        }

        func mapView(_ view: MLNMapView, regionDidChangeAnimated _: Bool) {
            publishViewport(view)
        }

        private func publishViewport(_ view: MLNMapView) {
            guard view.bounds.width > 1, view.bounds.height > 1, let center = PlaceCoordinate(latitude: view.centerCoordinate.latitude, longitude: view.centerCoordinate.longitude),
                  let visible = area(view.visibleCoordinateBounds) else { return }
            let viewport = LibraryMapViewport(center: center, zoom: view.zoomLevel, size: view.bounds.size)
            guard lastViewport != viewport else { return }
            lastViewport = viewport
            Task { @MainActor [weak self] in self?.value?.cameraChanged(viewport) }
            Task { @MainActor [weak self] in self?.value?.visible(visible) }
        }

        func update(_ view: MLNMapView, value: NativeLibraryPlacesMap) {
            self.value = value
            view.accessibilityLabel = L10n.string(value.mode.label)
            if view.styleURL != value.styleURL {
                source = nil
                view.styleURL = value.styleURL
            }
            updateContent(in: view)
        }

        func mapView(_ view: MLNMapView, didFinishLoading style: MLNStyle) {
            if value?.styleURL == OfflineAtlas.styleURL { OfflineAtlas.install(in: style) }
            let source = MLNShapeSource(identifier: "remmich-places", shape: nil, options: nil)
            let overview = Self.heatmap("remmich-places-overview", source: source, radiusStops: [0, 8, 22, 52])
            let detail = Self.heatmap("remmich-places-detail", source: source, radiusStops: [0, 2, 4, 4, 8, 7, 12, 12, 16, 18])
            detail.heatmapOpacity = NSExpression(forConstantValue: 0)
            style.addSource(source)
            for layer in [overview, detail] {
                if let labels = style.layers.first(where: { $0 is MLNSymbolStyleLayer }) {
                    style.insertLayer(layer, below: labels)
                } else {
                    style.addLayer(layer)
                }
            }
            let polygons = MLNShapeSource(identifier: "unimich-cities", shape: nil, options: nil)
            style.addSource(polygons)
            let fill = MLNFillStyleLayer(identifier: "unimich-cities-fill", source: polygons)
            fill.fillColor = NSExpression(mglJSONObject: ["to-color", ["get", "color"]] as [Any])
            fill.fillOpacity = NSExpression(forConstantValue: 0.66)
            fill.fillOutlineColor = NSExpression(forConstantValue: UIColor.white)
            if let labels = style.layers.first(where: { $0 is MLNSymbolStyleLayer }) {
                style.insertLayer(fill, below: labels)
            } else {
                style.addLayer(fill)
            }
            citySource = polygons
            cityID = nil
            self.source = source
            overviewHeat = overview
            placeHeat = detail
            installedSnapshotID = nil
            updateContent(in: view, forceLayers: true)
            Task { @MainActor [weak self] in self?.value?.didLoadStyle() }
        }

        func mapViewDidFinishRenderingMap(_ view: MLNMapView, fullyRendered _: Bool) {
            publishViewport(view)
            updateContent(in: view)
        }

        func mapViewDidFailLoadingMap(_: MLNMapView, withError _: Error) {
            Task { @MainActor [weak self] in self?.value?.didFail() }
        }

        private func updateContent(in view: MLNMapView, forceLayers: Bool = false) {
            guard let value, let snapshot = value.snapshot, let source, view.bounds.width > 1, view.bounds.height > 1 else { return }
            if cityID != value.cities?.id {
                cityID = value.cities?.id
                citySource?.shape = value.cities.flatMap { try? MLNShape(data: $0.shape, encoding: String.Encoding.utf8.rawValue) }
            }
            let changed = activeMode != value.mode
            activeMode = value.mode
            let dataChanged = installedSnapshotID != snapshot.id
            if dataChanged {
                installedSnapshotID = snapshot.id
                let features = snapshot.coordinates.compactMap { place, points -> MLNPointCollectionFeature? in
                    guard !points.isEmpty else { return nil }
                    var coordinates = points.map { CLLocationCoordinate2D(latitude: $0.latitude, longitude: $0.longitude) }
                    let feature = MLNPointCollectionFeature(coordinates: &coordinates, count: UInt(coordinates.count))
                    feature?.attributes = ["place": place?.directoryID ?? ""]
                    return feature
                }
                source.shape = MLNShapeCollectionFeature(shapes: features)
            }

            let selectionChanged = displayedPlace != value.place
            let selectedPoints = value.place.flatMap { snapshot.coordinates[$0] } ?? []
            let gainedCoordinates = !displayedPlaceHasCoordinates && !selectedPoints.isEmpty
            let duration: TimeInterval = positioned && value.animated && (selectionChanged || gainedCoordinates) ? 0.42 : 0
            if changed || forceLayers || dataChanged || selectionChanged {
                if let place = value.place {
                    placeHeat?.predicate = NSPredicate(format: "%K == %@", "place", place.directoryID)
                }
                let transition = MLNTransition(duration: duration, delay: 0)
                overviewHeat?.heatmapOpacityTransition = transition
                placeHeat?.heatmapOpacityTransition = transition
                overviewHeat?.heatmapOpacity = NSExpression(forConstantValue: value.mode == .heat && value.place == nil ? 0.72 : 0)
                placeHeat?.heatmapOpacity = NSExpression(forConstantValue: value.mode == .heat && value.place != nil ? 0.72 : 0)
            }

            if positioned, focusedCity != value.cityFocus {
                focusedCity = value.cityFocus
                if let box = focusedCity {
                    if beforeCity == nil {
                        beforeCity = view.camera
                    }
                    let bounds = MLNCoordinateBounds(sw: .init(latitude: box.south, longitude: box.west),
                                                     ne: .init(latitude: box.north, longitude: box.east))
                    let inset = min(36, view.bounds.height / 6)
                    let target = view.cameraThatFitsCoordinateBounds(bounds, edgePadding: .init(top: inset, left: inset, bottom: inset * 1.7, right: inset))
                    view.setCamera(target, animated: value.animated)
                } else if let original = beforeCity {
                    beforeCity = nil
                    if !selectionChanged {
                        view.setCamera(original, animated: value.animated)
                    }
                }
            }
            guard !positioned || selectionChanged || gainedCoordinates else { return }
            if positioned, displayedPlace == nil, value.place != nil, overviewCamera == nil {
                overviewCamera = view.camera
            }
            displayedPlace = value.place
            displayedPlaceHasCoordinates = !selectedPoints.isEmpty
            let camera: MLNMapCamera?
            if value.place != nil {
                if overviewCamera == nil {
                    overviewCamera = Self.camera(for: snapshot.coordinates.values.joined(), in: view, minimumSpan: 0.06)
                }
                camera = Self.camera(for: selectedPoints, in: view, minimumSpan: 0.012)
            } else {
                camera = overviewCamera ?? Self.camera(for: snapshot.coordinates.values.joined(), in: view, minimumSpan: 0.06)
            }
            if let camera {
                positioned = true
                cameraGeneration &+= 1
                let generation = cameraGeneration
                view.setCamera(camera, withDuration: duration, animationTimingFunction: CAMediaTimingFunction(name: .easeInEaseOut)) { [weak self] in
                    guard let self, generation == cameraGeneration, displayedPlace == nil else { return }
                    overviewCamera = nil
                }
            }
        }

        private static func heatmap(_ id: String, source: MLNShapeSource, radiusStops: [Int]) -> MLNHeatmapStyleLayer {
            let layer = MLNHeatmapStyleLayer(identifier: id, source: source)
            let radiusExpression: [Any] = ["interpolate", ["linear"], ["zoom"]]
            layer.heatmapRadius = NSExpression(mglJSONObject: radiusExpression + radiusStops)
            layer.heatmapIntensity = NSExpression(mglJSONObject: [
                "interpolate", ["linear"], ["zoom"], 0, 0.12, 5, 0.20, 9, 0.45, 14, 0.75,
            ] as [Any])
            layer.heatmapColor = NSExpression(mglJSONObject: [
                "interpolate", ["linear"], ["heatmap-density"],
                0, "rgba(255, 170, 25, 0)", 0.12, "rgba(255, 170, 25, 0.28)",
                0.45, "rgba(255, 112, 22, 0.49)", 1, "rgba(227, 64, 30, 0.72)",
            ] as [Any])
            return layer
        }

        private static func camera(for points: some Sequence<PlaceCoordinate>, in view: MLNMapView, minimumSpan: Double) -> MLNMapCamera? {
            guard let bounds = LibraryPlacesMapBounds.fitting(points, minimumSpan: minimumSpan) else { return nil }
            return view.cameraThatFitsCoordinateBounds(bounds, edgePadding: .init(top: min(view.bounds.height * 0.18, 48),
                                                                                  left: 26, bottom: 24, right: 26))
        }
    }
}

nonisolated enum LibraryPlacesMapBounds {
    static func fitting(_ points: some Sequence<PlaceCoordinate>, minimumSpan: Double, paddingFraction: Double = 0) -> MLNCoordinateBounds? {
        var south = Double.infinity
        var north = -Double.infinity
        var west = Double.infinity
        var east = -Double.infinity
        var shiftedWest = Double.infinity
        var shiftedEast = -Double.infinity
        for point in points {
            south = min(south, point.latitude)
            north = max(north, point.latitude)
            west = min(west, point.longitude)
            east = max(east, point.longitude)
            let shifted = point.longitude < 0 ? point.longitude + 360 : point.longitude
            shiftedWest = min(shiftedWest, shifted)
            shiftedEast = max(shiftedEast, shifted)
        }
        guard south.isFinite else { return nil }
        if shiftedEast - shiftedWest < east - west {
            west = shiftedWest
            east = shiftedEast
        }
        let latitudeSpan = north - south
        let longitudeSpan = east - west
        let latitudePadding = max((minimumSpan - latitudeSpan) / 2, latitudeSpan * paddingFraction)
        let longitudePadding = min(max((minimumSpan - longitudeSpan) / 2, longitudeSpan * paddingFraction), (360 - longitudeSpan) / 2)
        let mercatorLatitudeLimit = 85.05112878
        return MLNCoordinateBounds(
            sw: .init(latitude: max(-mercatorLatitudeLimit, south - latitudePadding), longitude: west - longitudePadding),
            ne: .init(latitude: min(mercatorLatitudeLimit, north + latitudePadding), longitude: east + longitudePadding)
        )
    }
}

/// 内置市界只依赖 App 包内资源，不使用远端样式、字体、瓦片或设备定位。
enum OfflineAtlas {
    static let styleURL = Bundle.main.url(forResource: "UnimichOffline", withExtension: "json")
    static let boundaries = Bundle.main.url(forResource: "china-cities", withExtension: "json")

    static func install(in style: MLNStyle) {
        guard let boundaries, style.source(withIdentifier: "local-cities") == nil else { return }
        let source = MLNShapeSource(identifier: "local-cities", url: boundaries, options: nil)
        style.addSource(source)
        let fill = MLNFillStyleLayer(identifier: "local-land", source: source)
        fill.fillColor = NSExpression(forConstantValue: UIColor(red: 0.17, green: 0.29, blue: 0.35, alpha: 1))
        style.addLayer(fill)
        let borders = MLNLineStyleLayer(identifier: "local-borders", source: source)
        borders.lineWidth = NSExpression(forConstantValue: 0.9)
        borders.lineColor = NSExpression(forConstantValue: UIColor.white.withAlphaComponent(0.38))
        style.addLayer(borders)
    }
}
