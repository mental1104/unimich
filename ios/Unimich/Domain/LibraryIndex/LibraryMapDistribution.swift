import Foundation

nonisolated enum LibraryMapMode: String, CaseIterable, Sendable {
    case photos, counts, heat, city

    var label: String {
        switch self {
        case .photos: "Photos"
        case .counts: "Map counts"
        case .heat: "Heatmap"
        case .city: "City"
        }
    }
}

nonisolated struct LibraryMapPoint: Identifiable, Sendable {
    let id: String
    let revision: Date
    let coordinate: PlaceCoordinate
    let place: TimelinePlace?
}

nonisolated struct LibraryMapGroup: Identifiable, Sendable {
    let id: String
    let name: String?
    let coordinate: PlaceCoordinate
    let points: [LibraryMapPoint]
    var cityBounds: LibraryMapArea?
}

nonisolated struct LibraryMapViewport: Equatable, Sendable {
    let center: PlaceCoordinate
    let zoom: Double
    let size: CGSize

    private func mercator(_ latitude: Double) -> Double {
        asinh(tan(latitude * .pi / 180)) / (2 * .pi)
    }

    func position(_ point: PlaceCoordinate) -> CGPoint {
        let scale = 512 * exp2(zoom)
        var delta = (point.longitude - center.longitude) / 360
        delta -= delta.rounded()
        return CGPoint(x: size.width / 2 + delta * scale,
                       y: size.height / 2 + (mercator(center.latitude) - mercator(point.latitude)) * scale)
    }

    /// 屏幕网格限制可见封面请求数。相邻单元跨边界时也合并过近的标记，成员只分配一次。
    func groups(_ points: [LibraryMapPoint], spacing: Double) throws -> [LibraryMapGroup] {
        var buckets = [Int: [Int]]()
        var centers = [CGPoint]()
        var members = [[LibraryMapPoint]]()
        let columns = Int(size.width / spacing) + 3
        for (index, point) in points.enumerated() {
            if index.isMultiple(of: 1024) {
                try Task.checkCancellation()
            }
            let p = position(point.coordinate)
            guard p.x >= 0, p.y >= 0, p.x <= size.width, p.y <= size.height else { continue }
            let x = Int(p.x / spacing), y = Int(p.y / spacing)
            var match: Int?
            outer: for row in (y - 1) ... (y + 1) {
                for col in (x - 1) ... (x + 1) {
                    for i in buckets[row * columns + col] ?? [] where abs(centers[i].x - p.x) < spacing && abs(centers[i].y - p.y) < spacing {
                        match = i
                        break outer
                    }
                }
            }
            if let match {
                members[match].append(point)
            } else {
                buckets[y * columns + x, default: []].append(centers.count)
                centers.append(p)
                members.append([point])
            }
        }
        return members.map { LibraryMapGroup(id: $0[0].id, name: nil, coordinate: $0[0].coordinate, points: $0) }
    }
}

/// 与 Web city-coverage.ts 共用 GeoJSON。先按经纬度网格缩小候选，再按纬度分带处理多边形内洞和共界。
nonisolated struct LibraryCityDistribution: Sendable {
    let id = UUID()
    let cities: [LibraryMapGroup]
    let shape: Data
    let unmatched: Int
    static let colors = ["#49c7bd", "#179edb", "#2560ee", "#6541db", "#b42cb9", "#ed2463"]

    private struct Edge {
        let x: Double, y: Double, endX: Double, endY: Double
    }

    static func contains(_ point: PlaceCoordinate, rings: [[[Double]]]) -> Bool {
        let polygon = Polygon(rings)
        return polygon.contains(point)
    }

    private struct Polygon {
        var bands = [Int: [Edge]]()
        var west = 180.0, east = -180.0, south = 90.0, north = -90.0

        init(_ rings: [[[Double]]]) {
            for ring in rings where ring.count >= 4 {
                for (a, b) in zip(ring, ring.dropFirst()) where a.count >= 2 && b.count >= 2 {
                    let edge = Edge(x: a[0], y: a[1], endX: b[0], endY: b[1])
                    west = min(west, edge.x)
                    east = max(east, edge.x)
                    north = max(north, edge.y)
                    south = min(south, edge.y)
                    for band in Int(floor(min(edge.y, edge.endY) * 64)) ... Int(floor(max(edge.y, edge.endY) * 64)) {
                        bands[band, default: []].append(edge)
                    }
                }
            }
        }

        func contains(_ point: PlaceCoordinate) -> Bool {
            let x = point.longitude, y = point.latitude
            guard x >= west, x <= east, y >= south, y <= north else { return false }
            var inside = false
            for e in bands[Int(floor(y * 64))] ?? [] {
                if y < min(e.y, e.endY) || y > max(e.y, e.endY) {
                    continue
                }
                let dx = e.endX - e.x, dy = e.endY - e.y
                let cross = dx * (y - e.y) - dy * (x - e.x)
                if abs(cross) <= 1e-12 * (abs(dx) + abs(dy)), x >= min(e.x, e.endX), x <= max(e.x, e.endX) {
                    return true
                }
                if (e.y > y) != (e.endY > y), dy > 0 ? cross > 0 : cross < 0 {
                    inside.toggle()
                }
            }
            return inside
        }
    }

    @concurrent static func build(_ points: [LibraryMapPoint], url: URL, chinese: Bool) async throws -> Self {
        let data = try Data(contentsOf: url, options: .mappedIfSafe)
        guard let root = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let features = root["features"] as? [[String: Any]] else { throw CocoaError(.fileReadCorruptFile) }
        var grid = [Int: [Int]]()
        for (index, point) in points.enumerated() {
            let location = point.coordinate
            grid[Int(floor(location.latitude)) * 361 + Int(floor(location.longitude)), default: []].append(index)
        }
        var assigned = Set<Int>()
        var groups = [LibraryMapGroup]()
        var shapes = [[String: Any]]()
        for feature in features {
            try Task.checkCancellation()
            guard let properties = feature["properties"] as? [String: Any], let code = properties["code"] as? String,
                  let name = properties["name"] as? String, let center = properties["center"] as? [Double], center.count == 2,
                  let coordinate = PlaceCoordinate(latitude: center[1], longitude: center[0]),
                  let geometry = feature["geometry"] as? [String: Any] else { throw CocoaError(.fileReadCorruptFile) }
            let parts: [[[[Double]]]]
            if let polygon = geometry["coordinates"] as? [[[Double]]] {
                parts = [polygon]
            } else if let polygons = geometry["coordinates"] as? [[[[Double]]]] {
                parts = polygons
            } else {
                throw CocoaError(.fileReadCorruptFile)
            }
            var members = [LibraryMapPoint]()
            for rings in parts {
                let polygon = Polygon(rings)
                guard polygon.west <= polygon.east, polygon.south <= polygon.north else { continue }
                for y in Int(floor(polygon.south)) ... Int(floor(polygon.north)) {
                    for x in Int(floor(polygon.west)) ... Int(floor(polygon.east)) {
                        for i in grid[y * 361 + x] ?? [] where !assigned.contains(i) && polygon.contains(points[i].coordinate) {
                            assigned.insert(i)
                            members.append(points[i])
                        }
                    }
                }
            }
            guard !members.isEmpty else { continue }
            let label = chinese ? name : (properties["nameEn"] as? String ?? name)
            guard let bounds = feature["bbox"] as? [Double], bounds.count == 4,
                  let area = LibraryMapArea(south: bounds[1], north: bounds[3], west: bounds[0], east: bounds[2]) else { throw CocoaError(.fileReadCorruptFile) }
            groups.append(.init(id: code, name: label, coordinate: coordinate, points: members, cityBounds: area))
            let level = [100, 1000, 5000, 10000, 30000].filter { members.count >= $0 }.count
            shapes.append(["type": "Feature", "geometry": geometry, "properties": ["code": code, "color": colors[level]]])
        }
        let shape = try JSONSerialization.data(withJSONObject: ["type": "FeatureCollection", "features": shapes])
        return Self(cities: groups.sorted { $0.points.count > $1.points.count }, shape: shape, unmatched: points.count - assigned.count)
    }
}
