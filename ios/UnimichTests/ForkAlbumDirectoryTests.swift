import XCTest
@testable import Unimich

final class ForkAlbumDirectoryTests: XCTestCase {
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
}
