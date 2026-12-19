import XCTest
@testable import Unimich

final class ForkAlbumDirectoryTests: XCTestCase {
    func testOfflineMixedOrderAndGroupSlots() throws {
        let state = ForkAlbumDirectory.State(categories: [], groups: [], headings: ["smart:a": "One", "b": "One"])
        var directory = ForkAlbumDirectory(state: state, albums: [
            .init(id: "b", customGroupName: "A"), .init(id: "middle", customGroupName: "B"),
            .init(id: "last", customGroupName: "C"), .init(id: "smart:a", customGroupName: "A")
        ])
        directory.cardOrder = ["smart:a", "b", "smart:a"]
        var catalog = SmartAlbumCatalog()
        catalog.folderOrder = ["C", "A"]
        let saved = try JSONEncoder().encode(directory.including(catalog))
        let local = try JSONDecoder().decode(ForkAlbumDirectory.self, from: saved)
        let items = local.ordered(["b", "middle", "smart:a", "last"], id: \.self)
        XCTAssertEqual(items, ["smart:a", "b", "middle", "last"])
        let blocks = local.blocks(items, id: \.self)
        XCTAssertEqual(blocks.map(\.group), ["C", "B", "A"])
        XCTAssertEqual(local.sections(blocks[2].items, group: "A", id: \.self).first?.items, ["smart:a", "b"])
    }

    func testPartitionsOnlySkipsAlbumRequestAndGroupDecoding() async throws {
        let reader = ForkServerReader(apiURL: URL(string: "https://example.invalid/api")!, token: "test")
        let directory = try await reader.albumDirectory(partitionsOnly: true, read: { request in
            let url = try XCTUnwrap(request.url)
            XCTAssertEqual(url.path, "/api/fork/album-categories")
            let data = Data(#"{"categories":[{"id":"c","name":"Travel"}]}"#.utf8)
            return (data, HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        })
        XCTAssertEqual(directory?.categories.map(\.name), ["Travel"])
    }

    func testDirectorySearchResolvesLabelsAndUnknownCategories() {
        let state = ForkAlbumDirectory.State(categories: [.init(id: "c", name: "Travel")],
                                             groups: [.init(groupName: "x", categoryId: "c"), .init(groupName: "y", categoryId: "removed")],
                                             labels: ["x": "Paris", "y": "London", "z": "Rome"])
        let directory = ForkAlbumDirectory(state: state, albums: ["x", "y", "z"].map { .init(id: $0, customGroupName: $0) })
        XCTAssertEqual(directory.searchText(albumID: "x"), "Travel Paris")
        XCTAssertEqual(directory.searchText(albumID: "y"), "默认 London")
        XCTAssertEqual(directory.searchText(albumID: "z"), "默认 Rome")
    }

    func testDefaultCategoryAndGroupIntersection() throws {
        let state = try JSONDecoder().decode(ForkAlbumDirectory.State.self, from: Data(#"{"categories":[{"id":"c","name":"Trips"}],"groups":[{"groupName":"Paris","categoryId":"c"}]}"#.utf8))
        let albums = try JSONDecoder().decode([ForkAlbumDirectory.Album].self, from: Data(#"[{"id":"a","customGroupName":" Paris "},{"id":"b"}]"#.utf8))
        let directory = ForkAlbumDirectory(state: state, albums: albums)
        XCTAssertTrue(directory.includes(albumID: "a", category: "c", group: "Paris"))
        XCTAssertFalse(directory.includes(albumID: "a", category: ForkAlbumDirectory.defaultCategory, group: nil))
        XCTAssertTrue(directory.includes(albumID: "b", category: ForkAlbumDirectory.defaultCategory, group: ""))
        XCTAssertEqual(directory.searchText(albumID: "a"), "Trips Paris")
    }

    func testOrderedHeadingsIncludeUnassignedAndSmartAlbums() throws {
        let data = Data(#"{"categories":[],"groups":[],"headings":{"a":" North ","b":"South","smart:x":"South","c":"East"},"headingOrders":{"g":["South","Missing","South","North"]}}"#.utf8)
        let state = try JSONDecoder().decode(ForkAlbumDirectory.State.self, from: data)
        let ids = ["a", "b", "other", "c", "smart:x"]
        let directory = ForkAlbumDirectory(state: state, albums: ids.map { .init(id: $0, customGroupName: "g") })
        let sections = directory.sections(ids, group: "g", id: \.self)
        XCTAssertEqual(sections.map(\.heading), ["", "South", "North", "East"])
        XCTAssertEqual(sections.map(\.items), [["other"], ["b", "smart:x"], ["a"], ["c"]])
        XCTAssertTrue(directory.searchText(albumID: "a").contains("North"))
        XCTAssertEqual(directory.sections(ids, group: nil, id: \.self).map(\.items), [ids])
        XCTAssertEqual(directory.sections(ids, group: "", id: \.self).map(\.items), [ids])
        XCTAssertEqual(directory.sections(["a"], group: "g", id: \.self).map(\.heading), ["North"])
    }

    func testHeadingGridStartsAtTopLeft() {
        var metrics = AlbumReflowMetrics.overview(availableWidth: 390)
        metrics.fillsFromTop = true
        XCTAssertEqual(metrics.frame(at: 0, count: 3, list: false).origin, .zero)
        XCTAssertGreaterThan(metrics.frame(at: 1, count: 3, list: false).minX, 0)
        XCTAssertEqual(metrics.frame(at: 2, count: 3, list: false).minX, 0)
    }

    func testPreheatOrderIsBoundedUniqueAndStableAcrossTies() {
        let frames = (0 ..< 5).map { CGRect(x: 0, y: $0 * 100, width: 100, height: 100) }
        func order(_ velocity: CGFloat, _ limit: Int) -> [Int] {
            TimelineThumbnailPreheatGeometry.orderedIndices([4, 1, 2, 3, 0, 3, -1, 5], frames: frames,
                                                             viewport: frames[2], velocity: velocity, landing: frames[4], limit: limit)
        }
        XCTAssertEqual(order(1, 3), [2, 4, 3])
        XCTAssertEqual(order(-1, 5), [2, 4, 1, 3, 0])
        XCTAssertEqual(order(1, 0), [])
    }
}
