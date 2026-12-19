import Foundation
import SQLite3
import Testing
@testable import Unimich

private actor RecordingAlbumIndexSource: AlbumReading, TimelineReading {
    private let source: PreviewAlbumReader
    private(set) var directoryRequests = 0
    private(set) var bucketRequests = 0
    private var changedAlbumID: String?
    @MainActor init() {
        source = PreviewAlbumReader()
    }

    func albums() async throws -> [AlbumSummary] {
        directoryRequests += 1
        var albums = try await source.albums()
        if let index = albums.firstIndex(where: { $0.id == changedAlbumID }) {
            albums[index].lastModifiedAssetTimestamp = Date(timeIntervalSince1970: 2_000_000_000)
        }
        return albums
    }

    func markChanged(_ albumID: String) {
        changedAlbumID = albumID
    }

    func album(id: String) async throws -> AlbumSummary {
        try await source.album(id: id)
    }

    func bucketSummaries(query: TimelineQuery) async throws -> [TimelineBucketSummary] {
        bucketRequests += 1
        return try await source.bucketSummaries(query: query)
    }

    func assets(in bucketID: TimelineBucketID, query: TimelineQuery) async throws -> [TimelineAssetSummary] {
        try await source.assets(in: bucketID, query: query)
    }

    func memories() async throws -> [TimelineMemorySummary] {
        []
    }
}

@Suite("Album metadata persistence", .serialized)
@MainActor
struct AlbumCatalogPersistenceTests {
    @Test func priorityPageIsLocalBoundedAndScopedToSyncRun() async throws {
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: directory) }
        let scope = MediaAccountScope(session: .fixture)
        let db = SQLiteLibraryIndexStore(databaseURL: directory.appending(path: "index.sqlite3"))
        let suite = "album-priority-tests-\(UUID().uuidString)"
        let preferences = try #require(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        let controller = AlbumIndexController(source: nil, store: db, transfers: nil, preferences: preferences)
        controller.configure(scope: scope)
        let ids = (0..<300).map { "id-\($0)" }
        controller.notePage(ids, account: scope)
        #expect(!controller.isRunning)
        #expect(await controller.priorityIDs(account: scope, run: 1) == Array(ids.prefix(240)))
        controller.notePage(ids, account: scope)
        #expect(await controller.priorityIDs(account: scope, run: 1).isEmpty)
        controller.notePage(["next"], account: scope)
        #expect(await controller.priorityIDs(account: scope, run: 1) == ["next"])
        #expect(await controller.priorityIDs(account: scope, run: 2) == ["next"])
        controller.pause()
        #expect(await controller.priorityIDs(account: scope, run: 3).isEmpty)
        controller.clear()
        #expect(await controller.priorityIDs(account: scope, run: 4).isEmpty)
    }

    @Test func automaticDirectoryResumesOnceAndRespectsPauseAndClear() async throws {
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: directory) }
        let scope = MediaAccountScope(session: .fixture)
        let db = SQLiteLibraryIndexStore(databaseURL: directory.appending(path: "index.sqlite3"))
        try await db.prepare(scope: scope)
        let source = RecordingAlbumIndexSource()
        let suite = "album-index-tests-\(UUID().uuidString)"
        let preferences = try #require(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        let controller = AlbumIndexController(source: source, store: db, transfers: nil, preferences: preferences)
        controller.configure(scope: scope)
        var conditions = LibraryCacheResourceConditions(lowPowerMode: false, thermalState: .serious)
        controller.resourceConditions = { conditions }
        controller.start()
        controller.start()
        #expect(await controller.finish() == false)
        #expect(await source.directoryRequests == 0)
        conditions = .init(lowPowerMode: true, thermalState: .nominal)
        controller.resourceConditionsChanged()
        #expect(!controller.isRunning)
        conditions.lowPowerMode = false
        controller.resourceConditionsChanged()
        controller.resourceConditionsChanged()
        #expect(await controller.finish())
        #expect(await source.directoryRequests == 1)
        controller.start(refreshDirectory: true)
        conditions.thermalState = .critical
        controller.resourceConditionsChanged()
        #expect(!controller.isRunning)
        controller.clear()
        controller.configure(scope: scope)
        conditions.thermalState = .nominal
        controller.resourceConditionsChanged()
        #expect(!controller.isRunning)
        conditions.thermalState = .serious
        controller.start(refreshDirectory: true)
        controller.pause()
        conditions.thermalState = .nominal
        controller.resourceConditionsChanged()
        #expect(controller.isPaused && !controller.isRunning)
    }

    @Test func indexReusesOldUnchangedCatalogsAndRefreshesChangedAlbumsOrRebuild() async throws {
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: directory) }
        let scope = MediaAccountScope(session: .fixture)
        let db = SQLiteLibraryIndexStore(databaseURL: directory.appending(path: "index.sqlite3"))
        try await db.prepare(scope: scope)
        let source = RecordingAlbumIndexSource()
        let suite = "album-index-tests-\(UUID().uuidString)"
        let preferences = try #require(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        let controller = AlbumIndexController(source: source, store: db, transfers: nil, preferences: preferences)
        controller.configure(scope: scope)
        #expect(controller.elapsed(at: .now) == nil)
        #expect(controller.estimatedRemaining(at: .now) == nil)
        #expect(controller.lastUpdatedAt == nil)
        controller.start()
        #expect(await controller.finish())
        let elapsed = try #require(controller.elapsed(at: .now))
        #expect(elapsed >= 0)
        #expect(controller.elapsed(at: Date().addingTimeInterval(60)) == elapsed)
        #expect(controller.estimatedRemaining(at: .now) == nil)
        #expect(controller.lastUpdatedAt != nil)
        let albums = try await source.albums()
        let overview = try #require(await db.cachedAlbumOverview(scope: scope))
        #expect(overview.albums == albums)
        #expect(controller.indexedAlbumCount == albums.count)
        #expect(controller.membershipCount == PreviewFixtures.albums.reduce(0) { $0 + $1.assets.count })
        #expect(controller.totalItemCount == albums.reduce(0) { $0 + $1.assetCount })
        #expect(controller.processedItemCount == controller.membershipCount)
        for album in albums {
            let catalog = try #require(await db.albumCatalog(scope: scope, albumID: album.id))
            #expect(catalog.groupedCatalogs != nil)
            if let id = album.thumbnailAssetID,
               let asset = catalog.assetsByBucket.values.flatMap(\.self).first(where: { $0.id == id })
            {
                #expect(try await db.albumCoverRevision(scope: scope, albumID: album.id, assetID: id) == asset.thumbnailRevision)
                #expect(overview.coverRevisions[album.id] == asset.thumbnailRevision)
            }
        }
        let queries = await source.bucketRequests
        for album in albums {
            let saved = try #require(await db.albumCatalog(scope: scope, albumID: album.id))
            let old = AlbumCatalog(summaries: saved.summaries, assetsByBucket: saved.assetsByBucket,
                                   revision: saved.revision, fetchedAt: Date().addingTimeInterval(-86400), groupedCatalogs: saved.groupedCatalogs)
            try await db.saveAlbumCatalog(old, scope: scope, albumID: album.id)
        }
        controller.start(automatic: false)
        #expect(await controller.finish())
        #expect(await source.bucketRequests == queries)
        let changed = try #require(albums.first)
        await source.markChanged(changed.id)
        controller.start(automatic: false)
        #expect(await controller.finish())
        #expect(await source.bucketRequests == queries + 1)
        controller.pause()
        let restored = AlbumIndexController(source: source, store: db, transfers: nil, preferences: preferences)
        restored.configure(scope: scope)
        await restored.restore()
        #expect(restored.isPaused)
        #expect(restored.indexedAlbumCount == albums.count)
        #expect(restored.elapsed(at: .now) != nil)
        #expect(restored.lastUpdatedAt == controller.lastUpdatedAt)
        #expect(restored.totalItemCount == controller.totalItemCount)
        #expect(restored.processedItemCount == controller.processedItemCount)
        controller.resume()
        #expect(await controller.finish())
        controller.start(rebuild: true)
        #expect(await controller.finish())
        for album in albums {
            let rebuilt = try #require(await db.albumCatalog(scope: scope, albumID: album.id))
            #expect(rebuilt.groupedCatalogs != nil)
        }
        #expect(await source.bucketRequests == queries * 2 + 1)
    }

    @Test func readerReportsAssetCountsAsAlbumBucketsFinish() async throws {
        let source = PreviewAlbumReader()
        let albums = try await source.albums()
        let album = try #require(albums.first { $0.assetCount > 0 })
        var progress: [Int] = []
        let reader = AlbumTimelineReader(source: source, albumID: album.id) { count in
            progress.append(count)
        }
        let summaries = try await reader.bucketSummaries(query: .init())
        let assets = await reader.completeCatalogAssets()
        let concreteGroups = try #require(await reader.preparedGroupedCatalogs())
        let completeReader: any CompleteTimelineCatalogReading = reader
        let protocolGroups = try #require(await completeReader.preparedGroupedCatalogs())
        #expect(!concreteGroups.catalog(for: .day).entries.isEmpty)
        #expect(concreteGroups.catalog(for: .day).entries.map(\.stableKey) == protocolGroups.catalog(for: .day).entries.map(\.stableKey))
        #expect(progress.count == summaries.count)
        #expect(progress == progress.sorted())
        #expect(progress.last == assets.values.reduce(0) { $0 + $1.count })
    }

    @Test func catalogAndCacheHaveIndependentSchemas() async throws {
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: directory) }
        let store = SQLiteLibraryIndexStore(databaseURL: directory.appending(path: "old.sqlite3"))
        let scope = MediaAccountScope(session: .fixture)
        try await store.prepare(scope: scope)
        let files = await store.databaseFiles(scope: scope)
        #expect(files.catalog != files.cache)
        for (url, count) in [(files.catalog, 0), (files.cache, 3)] {
            var handle: OpaquePointer?
            try #require(sqlite3_open(url.path, &handle) == SQLITE_OK)
            defer { sqlite3_close(handle) }
            var statement: OpaquePointer?
            let sql = "SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name IN ('derivatives','asset_details','place_lookups')"
            try #require(sqlite3_prepare_v2(handle, sql, -1, &statement, nil) == SQLITE_OK)
            defer { sqlite3_finalize(statement) }
            #expect(sqlite3_step(statement) == SQLITE_ROW)
            #expect(sqlite3_column_int(statement, 0) == count)
        }
        #expect(try await store.albumList(scope: scope) == nil)
    }

    @Test func reopensCompleteCatalogWithoutNetworkAndDeletesItWithAccountData() async throws {
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: directory) }
        let url = directory.appending(path: "index.sqlite3")
        let db = SQLiteLibraryIndexStore(databaseURL: url)
        let scope = MediaAccountScope(session: .fixture)
        let other = MediaAccountScope(session: SavedSessionRegistryTests.session("other-album-owner"))
        try await db.prepare(scope: scope)
        let source = PreviewAlbumReader()
        let albums = try await source.albums()
        let album = try #require(albums.first)
        let query = TimelineQuery(albumID: album.id)
        let summaries = try await source.bucketSummaries(query: query)
        var assets: [TimelineBucketID: [TimelineAssetSummary]] = [:]
        for summary in summaries {
            assets[summary.id] = try await source.assets(in: summary.id, query: query)
        }
        let catalog = AlbumCatalog(summaries: summaries, assetsByBucket: assets, revision: album.catalogRevision, fetchedAt: Date().addingTimeInterval(-86400))
        try await db.saveAlbumList(albums, scope: scope)
        try await db.saveAlbumCatalog(catalog, scope: scope, albumID: album.id)

        let reopened = SQLiteLibraryIndexStore(databaseURL: url)
        #expect(try await reopened.albumList(scope: scope) == albums)
        let summary = try #require(await reopened.albumIndexSummary(scope: scope))
        #expect(summary.albumCount == albums.count)
        #expect(summary.indexedAlbumCount == 1)
        #expect(summary.membershipCount == assets.values.reduce(0) { $0 + $1.count })
        #expect(summary.totalItemCount == albums.reduce(0) { $0 + $1.assetCount })
        #expect(!summary.groupsPrepared)
        #expect(try await reopened.albumIndexSummary(scope: other) == nil)
        #expect(try await reopened.albumCatalog(scope: scope, albumID: album.id)?.assetsByBucket == assets)
        let firstBucket = try #require(assets.keys.sorted { $0.rawValue > $1.rawValue }.first { assets[$0]?.isEmpty == false })
        let expectedFirst = try #require(assets[firstBucket, default: []].first)
        let opening = try #require(await reopened.albumOpeningWindow(scope: scope, albumID: album.id, limit: 1))
        #expect(opening.snapshot.assetsByBucket.values.flatMap(\.self).map(\.id) == [expectedFirst.id])
        #expect(try await reopened.albumOpeningWindow(scope: other, albumID: album.id, limit: 1) == nil)
        #expect(try await reopened.albumCatalog(scope: other, albumID: album.id) == nil)
        let network = FailingAlbumCatalogSource()
        let reader = AlbumTimelineReader(source: network, albumID: album.id, revision: album.catalogRevision,
                                         persistence: reopened, scope: scope)
        #expect(try await reader.bucketSummaries(query: .init()) == summaries)
        #expect(await network.requests == 0)
        let preparedGroups = try #require(await reader.preparedGroupedCatalogs())
        let persistedGroups = try #require(await reopened.albumCatalog(scope: scope, albumID: album.id)?.groupedCatalogs)
        #expect(try await reopened.albumIndexSummary(scope: scope)?.groupsPrepared == true)
        #expect(preparedGroups.catalog(for: .day).entries.map(\.stableKey) == persistedGroups.catalog(for: .day).entries.map(\.stableKey))
        #expect(preparedGroups.catalog(for: .week).entries.map(\.assetCount) == persistedGroups.catalog(for: .week).entries.map(\.assetCount))
        #expect(await !(reader.needsRefresh(for: album.catalogRevision)))
        #expect(await reader.needsRefresh(for: "changed-revision"))

        do { _ = try await reader.bucketSummaries(query: .init()) }
        catch { /* Failed refresh must leave the saved complete snapshot intact. */ }
        #expect(try await reopened.albumCatalog(scope: scope, albumID: album.id)?.assetsByBucket == assets)
        try await db.removeAccount(namespace: scope.cacheNamespace)
        try await reopened.saveAlbumCatalog(catalog, scope: scope, albumID: album.id)
        #expect(try await reopened.albumCatalog(scope: scope, albumID: album.id) == nil)
        #expect(try await reopened.albumList(scope: scope) == nil)
    }
}

private actor FailingAlbumCatalogSource: TimelineReading {
    var requests = 0
    func bucketSummaries(query _: TimelineQuery) async throws -> [TimelineBucketSummary] {
        requests += 1
        throw TimelineReadError.routeUnavailable
    }

    func assets(in _: TimelineBucketID, query _: TimelineQuery) async throws -> [TimelineAssetSummary] {
        throw TimelineReadError.routeUnavailable
    }

    func memories() async throws -> [TimelineMemorySummary] {
        []
    }
}
