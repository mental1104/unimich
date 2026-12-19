import Foundation
import Testing
@testable import Unimich

@Suite("Read-only smart album catalog")
struct SmartAlbumCatalogTests {
    @Test func smartAlbumMatchesLocalRulesWithoutMemberSnapshot() async throws {
        let dir = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: dir) }
        let user = UUID().uuidString, tag = UUID().uuidString.lowercased()
        let session = AccountSession(apiURL: AccountSession.fixture.apiURL, accessToken: "fixture", userID: user,
                                     userEmail: "test@example.invalid", name: "Test", isAdmin: false, serverVersion: AccountSession.fixture.serverVersion)
        let scope = MediaAccountScope(session: session), index = LocalSearchIndex(directory: dir)
        let permit = LocalMediaSavePermit(), run = UUID(), date = "2026-12-17T00:00:00Z"
        let first = UUID().uuidString.lowercased()
        func row(_ id: String, path: String, owner: String) -> [String: Any] {
            ["id": id, "ownerId": owner, "type": "IMAGE", "isFavorite": false, "visibility": "timeline",
             "isTrashed": false, "originalFileName": "1_%.jpg", "originalPath": path, "width": 1179, "height": 2556,
             "createdAt": date, "fileCreatedAt": date, "localDateTime": date, "exifInfo": ["latitude": 0.0, "longitude": 179.999, "description": "Offline note"], "people": []]
        }
        var items = [row(first, path: "/root/Test_/1_%.jpg", owner: user),
                     row(UUID().uuidString, path: "/root/Test_/sub/1_%.jpg", owner: user),
                     row(UUID().uuidString, path: "/root/Test_/1_%.jpg", owner: UUID().uuidString)]
        let tied = (0 ..< 201).map { _ in UUID().uuidString.lowercased() }
        items += tied.map { row($0, path: "/other/1_%.jpg", owner: user) }
        try await index.begin(scope: scope, run: run, permit: permit)
        _ = try await index.appendMetadata(JSONSerialization.data(withJSONObject: ["assets": ["items": items]]), run: run)
        _ = try await index.appendTags(JSONSerialization.data(withJSONObject: [["id": tag, "value": "Example"]]), run: run)
        try await index.appendRelations([.init(kind: "tag", key: "fixture", assetID: first, text: tag, deleted: false)], run: run)
        for source in LocalSearchIndexSource.allCases { try await index.acceptSource(source, run: run) }
        let original = try await index.publish(run: run)
        let annotations = try await index.annotations(first, scope: scope, permit: permit)
        #expect(annotations.0 == "Offline note")
        #expect(annotations.1 == [tag])
        func rule(_ values: [String: Any]) throws -> SmartAlbumRule {
            try .init(id: "smart:test", name: "Test", group: "", coverID: nil, sharedAlbumID: nil, createdAt: .now, updatedAt: .now,
                      conditions: JSONSerialization.data(withJSONObject: values))
        }
        let branch: [String: Any] = ["directory": ["path": "/**/Test_", "recursive": false],
                                      "fileName": ["operator": "startsWith", "values": ["1_%"]],
                                      "geo": [0, -179.999, 300], "takenBefore": date, "pixelSizes": ["2556x1179:rotate"]]
        let grouped = try rule(["mediaType": "image", "anyOf": [branch, ["model": "missing"]]])
        let tagged = try rule(["tagIds": [tag], "mediaCategory": "iphone-screenshot"])
        for filter in [grouped, tagged] {
            let page = try await index.smartPage(filter, cursor: nil, scope: scope, permit: permit)
            #expect(page.assets.map(\.id) == [first] && page.cursor == nil)
            let asset = try #require(page.assets.first)
            let tile = SmartAlbumView.descriptor(asset, width: 77.5, scale: 3)
            #expect(SmartAlbumView.columnCount == 5)
            #expect(tile.assetID == first && tile.updatedAt == asset.thumbnailRevision)
            #expect(tile.targetPixels?.width == 233 && tile.targetPixels?.height == 233)
        }
        let images = try rule(["mediaType": "image"])
        let page1 = try await index.smartPage(images, cursor: nil, scope: scope, permit: permit)
        let cursor1 = try #require(page1.cursor)
        let page2 = try await index.smartPage(images, cursor: cursor1, scope: scope, permit: permit)
        let cursor2 = try #require(page2.cursor)
        let page3 = try await index.smartPage(images, cursor: cursor2, scope: scope, permit: permit)
        let ids = (page1.assets + page2.assets + page3.assets).map(\.id)
        #expect(ids.count == 203 && ids == ids.sorted() && Set(ids).count == 203)
        #expect(Set(tied).isSubset(of: Set(ids)))
        #expect(page3.cursor == nil)
        let selection = AlbumMediaFilter(kind: .photos, ratings: [4, 5], favorites: true)
        let none = try await index.smartPage(tagged, cursor: nil, scope: scope, permit: permit, selection: selection)
        #expect(none.assets.isEmpty)
        let edited = try await index.smartPage(tagged, cursor: nil, scope: scope, permit: permit, selection: selection,
                                               edits: [first: .init(rating: 5, favorite: true)])
        #expect(edited.assets.map(\.id) == [first])
        let newID = UUID().uuidString.lowercased()
        let added = try rule(["tagIds": [newID]])
        await #expect(throws: LocalSearchFailure.self) {
            _ = try await index.smartPage(added, cursor: nil, scope: scope, permit: permit)
        }
        let refreshed = try await index.addMissingTags([.init(id: newID, value: "Added")], members: [newID: [first]],
                                                        generation: original.generation, scope: scope, permit: permit)
        #expect(refreshed.generation != original.generation && refreshed.updatedAt == original.updatedAt)
        await #expect(throws: LocalSearchFailure.self) {
            _ = try await index.smartPage(images, cursor: cursor1, scope: scope, permit: permit)
        }
        let after = try await index.smartPage(added, cursor: nil, scope: scope, permit: permit)
        #expect(after.assets.map(\.id) == [first])
        #expect(throws: NativeSearchError.self) { try LocalSmartAlbumFilter(rule(["unknown": true])) }
        await #expect(throws: LocalSearchFailure.self) {
            _ = try await index.smartPage(grouped, cursor: "stale:100", scope: scope, permit: permit)
        }
    }

    private let fixture = """
    {"folders":[{"id":"folder","name":"Group (2)"}],"presets":[
      {"id":"11111111-1111-4111-8111-111111111111","name":"One","folderId":"folder","sharedAlbumId":"mirror",
       "coverAssetId":"11111111-1111-4111-8111-111111111113",
       "conditions":{"takenAfter":"2026-01-03T15:12:34+08:00","takenBefore":"2026-01-03T15:12:38+08:00","geo":[0,0,200]}},
      {"id":"11111111-1111-4111-8111-111111111112","name":"Two","folderId":null,"sharedAlbumId":"inactive",
       "conditions":{"query":{"type":"smart","value":"synthetic"},"anyOf":[{"model":"A"},{"make":"B"}]}}
    ]}
    """

    @Test @MainActor func offlineMembersPageFromReopenedIndexInSyncOrder() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let url = folder.appending(path: "catalog.sqlite")
        let scope = MediaAccountScope(session: .fixture)
        let store = SQLiteLibraryIndexStore(databaseURL: url)
        try await store.prepare(scope: scope)
        let catalog = try SmartAlbumCatalog(data: Data(fixture.utf8))
        let rule = try #require(catalog.rules.first)
        _ = try await store.saveSmartDirectory(catalog, scope: scope)
        let assets = (0 ... 100).map { i in
            TimelineAssetSummary(id: String(i), ownerID: scope.userID, capturedAt: .now, uploadedAt: .now,
                                 localOffsetHours: 0, mediaKind: .image, durationMilliseconds: nil, aspectRatio: 1,
                                 isFavorite: false, visibility: .timeline, livePhotoVideoID: nil, stack: nil,
                                 projectionType: nil, thumbhash: nil, thumbnailRevision: .now)
        }
        try await store.saveSmartMembers(assets, rule: rule, scope: scope)
        let reopened = SQLiteLibraryIndexStore(databaseURL: url)
        let first = try await reopened.smartPage(rule, offset: 0, scope: scope)
        #expect(first.cursor == "100")
        let second = try await reopened.smartPage(rule, offset: 100, scope: scope)
        #expect(second.cursor == nil)
        #expect((first.assets + second.assets).map(\.id) == assets.map(\.id))
    }

    @Test @MainActor func offlineSmartAlbumDistinguishesEmptyFromUnsyncedAndRetiresDeletedRules() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let url = folder.appending(path: "catalog.sqlite")
        let store = SQLiteLibraryIndexStore(databaseURL: url)
        let scope = MediaAccountScope(session: .fixture)
        try await store.prepare(scope: scope)
        let catalog = try SmartAlbumCatalog(data: Data(fixture.utf8))
        let rule = try #require(catalog.rules.first)
        #expect(try await store.saveSmartDirectory(catalog, scope: scope).count == 2)
        try await store.saveSmartMembers([], rule: rule, scope: scope)
        let reopened = SQLiteLibraryIndexStore(databaseURL: url)
        #expect(try await reopened.smartPage(rule, offset: 0, scope: scope).assets.isEmpty)
        #expect(try await reopened.saveSmartDirectory(catalog, scope: scope).count == 1)
        _ = try await reopened.saveSmartDirectory(.init(), scope: scope)
        await #expect(throws: TimelineReadError.routeUnavailable) {
            _ = try await reopened.smartPage(rule, offset: 0, scope: scope)
        }
    }

    @Test func directoryHidesBoundMirrorsButOnlySharesActiveOnes() throws {
        let catalog = try SmartAlbumCatalog(data: Data(fixture.utf8))
        let state = try JSONDecoder().decode(ForkAlbumDirectory.State.self, from: Data("""
        {"categories":[{"id":"a","name":"First"},{"id":"b","name":"Second"}],
         "groups":[{"groupName":"Group","categoryId":"a"},{"groupName":"Group (2)","categoryId":"b"}],
         "labels":{"Group (2)":"Group"}}
        """.utf8))
        let directory = ForkAlbumDirectory(state: state, albums: [.init(id: "ordinary", customGroupName: "Group")]).including(catalog)
        #expect(directory.groups(in: "b") == ["Group (2)"])
        #expect(directory.groupLabel("Group (2)") == "Group")
        #expect(directory.includes(albumID: catalog.rules[0].id, category: "b", group: "Group (2)"))
        #expect(!directory.includes(albumID: "ordinary", category: "b", group: nil))
        #expect(directory.searchText(albumID: catalog.rules[0].id) == "Second Group")
        func ordinary(_ id: String) -> AlbumSummary {
            .init(id: id, name: id, description: "", thumbnailAssetID: nil, assetCount: 2,
                  updatedAt: .distantPast, createdAt: .distantPast, startDate: nil, endDate: nil,
                  isShared: id != "inactive", ownerName: nil, ownerID: "another-owner")
        }
        let result = catalog.combined(with: ["mirror", "incoming", "inactive"].map(ordinary), owner: "me")
        #expect(result.map(\.id) == ["incoming"] + catalog.rules.map(\.id))
        #expect(result.filter(\.isShared).map(\.id) == ["incoming", catalog.rules[0].id])
        #expect(result.filter { $0.isOwned(by: "me") }.count == 2)
    }

    @Test func travelAndUnifiedRulesPreserveTheirConditionsAndCursors() throws {
        let catalog = try SmartAlbumCatalog(data: Data(fixture.utf8))
        let raw = try catalog.rules[0].request(cursor: "page")
        #expect(raw.path == ["search", "metadata"])
        let request = try #require(JSONSerialization.jsonObject(with: raw.body) as? [String: Any])
        #expect(request["cursor"] as? String == "page")
        let filter = try #require(request["filter"] as? [String: Any])
        #expect((filter["trashedAt"] as? [String: Any])?["eq"] is NSNull)
        let groups = try #require(filter["forkGroups"] as? [String: [[String: Any]]])
        let branch = try #require(groups["any"]?.first)
        #expect(branch["takenAfter"] as? String == "2026-01-03T15:12:34+08:00")
        #expect(branch["takenBefore"] as? String == "2026-01-03T15:12:38+08:00")
        #expect(branch["geo"] as? [Int] == [0, 0, 200])
        let unified = try catalog.rules[1].request(cursor: "cursor")
        #expect(unified.path == ["fork", "search", "unified"])
        let body = try #require(JSONSerialization.jsonObject(with: unified.body) as? [String: Any])
        #expect(body["query"] as? String == "synthetic")
        #expect(body["unifiedCursor"] as? String == "cursor")
        let unifiedFilter = try #require(body["filter"] as? [String: Any])
        #expect((unifiedFilter["trashedAt"] as? [String: Any])?["eq"] is NSNull)
        let branches = try #require(unifiedFilter["or"] as? [[String: [String: String]]])
        #expect(branches == [["model": ["eq": "A"]], ["make": ["eq": "B"]]])
    }

    @Test func referenceUsesScopedSimilaritySearchAndItsOwnCursor() throws {
        let id = "11111111-1111-4111-8111-111111111114"
        let rule = try SmartAlbumRule(id: "smart:sample", name: "Similar", group: "", coverID: nil, sharedAlbumID: nil,
                                      createdAt: .distantPast, updatedAt: .distantPast,
                                      conditions: JSONSerialization.data(withJSONObject: ["queryAssetId": id, "model": "Example"]))
        let request = try rule.request(cursor: "after")
        #expect(request.path == ["fork", "search", "smart"])
        let body = try #require(JSONSerialization.jsonObject(with: request.body) as? [String: Any])
        #expect(body["queryAssetId"] as? String == id)
        #expect(body["cursor"] as? String == "after")
        #expect(body["unifiedCursor"] == nil && body["forkAlbumBrowse"] == nil)
        let filter = try #require(body["filter"] as? [String: Any])
        #expect((filter["model"] as? [String: String])?["eq"] == "Example")
    }

    @Test func unifiedAtomsRetainExactTimeGeographyAndLiteralPath() throws {
        let rule = SmartAlbumRule(id: "smart:test", name: "Test", group: "", coverID: nil, sharedAlbumID: nil,
                                  createdAt: .distantPast, updatedAt: .distantPast, conditions: Data("""
                                  {"query":{"type":"smart","value":"lake"},"directory":{"path":"/**/A_B","recursive":false},
                                   "takenAfter":"2026-01-01","takenBefore":"2026-01-02T03:04:05+08:00","geo":[1,2,200],"tagIds":null,
                                   "exifConditions":[{"field":"iso","operator":"gt","value":100}],"mediaType":"image"}
                                  """.utf8))
        let request = try rule.request(cursor: nil)
        let body = try #require(JSONSerialization.jsonObject(with: request.body) as? [String: Any])
        let filter = try #require(body["filter"] as? [String: [String: Any]])
        #expect(filter["originalPath"]?["notLike"] as? String == "%/A\\_B/%/%")
        #expect(filter["takenAt"]?["gte"] as? String == "2026-01-01T00:00:00.000Z")
        #expect(filter["takenAt"]?["lte"] as? String == "2026-01-02T03:04:05.999+08:00")
        #expect(filter["iso"]?["gt"] as? Int == 100)
        #expect(filter["hasTags"]?["eq"] as? Bool == false)
        #expect(filter["forkGeo"]?["within"] as? [Int] == [1, 2, 200])
    }

    @Test func malformedOrConflictingConditionsCannotBecomeAnUnfilteredRequest() throws {
        for conditions in ["{}", #"{"query":{"value":""}}"#, #"{"city":"A","anyOf":[{"city":"B"}]}"#] {
            let rule = SmartAlbumRule(id: "smart:test", name: "Test", group: "", coverID: nil,
                                      sharedAlbumID: nil, createdAt: .distantPast, updatedAt: .distantPast,
                                      conditions: Data(conditions.utf8))
            #expect(throws: LibraryWriteError.self) { try rule.request(cursor: nil) }
        }
        #expect(throws: LibraryWriteError.self) {
            try SmartAlbumPage(data: Data(#"{"assets":{"items":[]},"semanticStatus":"failed"}"#.utf8))
        }
    }

    @Test func pageDecodesAsViewerCompatibleAssetsWithoutAnIndexWrite() throws {
        let data = Data("""
        {"assets":{"nextCursor":"more","items":[{"id":"11111111-1111-4111-8111-111111111111",
          "ownerId":"11111111-1111-4111-8111-111111111114","type":"VIDEO","isFavorite":true,
          "visibility":"timeline","isTrashed":false,"originalFileName":"test.mov","originalPath":"test.mov",
          "fileCreatedAt":"2026-01-03T07:12:34.000Z","createdAt":"2026-01-03T07:15:34.000Z",
          "localDateTime":"2026-01-03T15:12:34.000Z","duration":2400,"people":[]}]}}
        """.utf8)
        let page = try SmartAlbumPage(data: data)
        #expect(page.assets.count == 1 && page.cursor == "more")
        #expect(page.assets[0].localOffsetHours == 8 && page.assets[0].mediaKind == .video)
        #expect(page.assets[0].durationMilliseconds == 2400)
    }
}
