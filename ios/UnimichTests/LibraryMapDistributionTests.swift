import Foundation
import Testing
@testable import Unimich

struct LibraryMapDistributionTests {
    @Test @MainActor func bundledStyleDoesNotReferenceNetworkResources() throws {
        let style = try #require(OfflineAtlas.styleURL)
        let cities = try #require(OfflineAtlas.boundaries)
        #expect(style.isFileURL && cities.isFileURL)
        let json = try JSONSerialization.jsonObject(with: Data(contentsOf: style))
        let root = try #require(json as? [String: Any])
        let sources = try #require(root["sources"] as? [String: Any])
        #expect(sources.isEmpty)
        for key in ["sprite", "glyphs", "imports"] { #expect(root[key] == nil) }
    }

    private func point(_ id: String, _ lat: Double, _ lon: Double) throws -> LibraryMapPoint {
        try .init(id: id, revision: .distantPast, coordinate: #require(PlaceCoordinate(latitude: lat, longitude: lon)), place: nil)
    }

    @Test func localCityRadiusCrossesDateLine() throws {
        let origin = try point("a", 0, 179.999).coordinate
        #expect(try CityVisit.near(origin, point("b", 0, -179.999).coordinate))
        #expect(try !CityVisit.near(origin, point("c", 0, -179.98).coordinate))
    }

    @Test func groupsAcrossDateLineKeepCoincidentMembersAndRespectZoom() throws {
        let points = try [point("latest", 0, 179.99), point("same", 0, 179.99), point("near", 0, -179.99), point("outside", 0, 0)]
        let size = CGSize(width: 400, height: 300)
        let wide = LibraryMapViewport(center: points[0].coordinate, zoom: 4, size: size)
        let close = LibraryMapViewport(center: points[0].coordinate, zoom: 12, size: size)
        #expect(try wide.groups(points, spacing: 60).map { $0.points.map(\.id) } == [["latest", "same", "near"]])
        #expect(try close.groups(points, spacing: 60).map(\.points.count) == [2, 1])
    }

    @Test func cityBoundaryIncludesEdgesButNotInteriorHoles() throws {
        let rings: [[[Double]]] = [[[0, 0], [0, 5], [5, 5], [5, 0], [0, 0]], [[1, 1], [2, 1], [2, 2], [1, 2], [1, 1]]]
        #expect(try LibraryCityDistribution.contains(point("edge", 0, 3).coordinate, rings: rings))
        #expect(try LibraryCityDistribution.contains(point("inside", 3, 3).coordinate, rings: rings))
        #expect(try !LibraryCityDistribution.contains(point("hole", 1.5, 1.5).coordinate, rings: rings))
    }

    @Test func bundledWebBoundariesProduceExactMembership() async throws {
        let url = try #require(Bundle.main.url(forResource: "china-cities", withExtension: "json"))
        let points = try [point("a", 39.9, 116.4), point("b", 39.9, 116.4), point("c", 31.23, 121.47), point("d", 51.51, -0.13)]
        let result = try await LibraryCityDistribution.build(points, url: url, chinese: true)
        #expect(result.cities.map(\.id) == ["110000", "310000"])
        #expect(result.cities.first?.points.map(\.id) == ["a", "b"])
        #expect(result.unmatched == 1)
    }
}
