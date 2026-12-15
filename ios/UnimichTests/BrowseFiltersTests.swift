import Foundation
import Testing
@testable import Unimich

struct BrowseFiltersTests {
    @Test func onlyNonemptyAlbumExclusionsOfferTemporaryInclusion() throws {
        #expect(try !BrowseScope.hasAlbumExclusions(Data(#"{"albumIds":[],"excludedIds":[],"rules":[]}"#.utf8)))
        for key in ["albumIds", "rules", "excludedIds"] {
            let data = try JSONSerialization.data(withJSONObject: [key: ["entry"]])
            #expect(try BrowseScope.hasAlbumExclusions(data))
        }
    }

    @Test func expandingRandomResultsKeepsStackMembers() {
        var filters = BrowseFilters(.random)
        #expect(filters.randomStackParameter == true)
        filters.stacks = false
        #expect(filters.randomStackParameter == nil)
        #expect(filters.parameters(scope: .timeline, user: "owner")["withStacked"] == "false")
    }

    @Test func ratingSelectionAndScopeMatchWeb() {
        var filters = BrowseFilters(.timeline)
        #expect(filters.encodedRatings == "5,4,3,0")
        filters.ratings = [4, 5]
        filters.favorites = true
        filters.sort = .oldest
        let params = filters.parameters(scope: .album("id"), user: "owner")
        #expect(params["albumRatings"] == "5,4")
        #expect(params["ratings"] == nil)
        #expect(params["assetType"] == "IMAGE")
        #expect(params["order"] == "asc")
        #expect(params["userId"] == "owner")
        #expect(params["isFavorite"] == "true")
        #expect(filters.parameters(scope: .person("id"), user: "owner")["withPartners"] == nil)
        #expect(filters.snapshot(for: .person("id")) == ["ratings": "5,4", "sort": "oldest"])
        filters.ratings = []
        #expect(filters.encodedRatings == "5,4,3,2,1,0")
        #expect(filters.parameters(scope: .album("id"), user: "owner")["albumRatings"] == nil)
    }

    @Test func restoreOnlySupportedFields() {
        let fields = ["ratings": "all", "sort": "random", "media": "VIDEO", "albumFilter": "favorite"]
        var filters = BrowseFilters(.person("id"))
        filters.restore(fields, scope: .person("id"))
        #expect(filters.media == .all && !filters.favorites)
        #expect(filters.ratings.isEmpty && filters.sort == .random)
        filters.restore(fields, scope: .album("id"))
        #expect(filters.media == .videos && filters.favorites)
        #expect(filters.snapshot(for: .album("id")) == fields)
        filters.restore(["ratings": "3,8"], scope: .album("id"))
        #expect(filters.ratings.isEmpty)
        #expect(filters.snapshot(for: .timeline).isEmpty)
    }

    @Test func randomCursorUsesRawTailAndStopsOnRepeatedPage() {
        var cursor = BrowseCursor()
        #expect(cursor.accept((0 ..< 60).map(String.init), random: true).count == 60)
        #expect(cursor.after == "59" && !cursor.finished)
        #expect(cursor.accept((50 ..< 110).map(String.init), random: true).count == 50)
        #expect(cursor.after == "109" && !cursor.finished)
        #expect(cursor.accept((50 ..< 110).map(String.init), random: true).isEmpty)
        #expect(cursor.finished)
    }
}
