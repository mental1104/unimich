import Foundation
import SQLite3
import Testing
@testable import Unimich

@Suite(.serialized)
struct LibraryIndexStoreTests {
    @Test func discoveryOnlyResolvesAcceptedVisibleOwnedAssets() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "owner")
        let generation = try await store.beginGeneration(scope: scope)
        let assets = [Self.asset(id: "a"), Self.asset(id: "b", kind: .video), Self.asset(id: "x", visibility: "hidden"),
                      Self.asset(id: "y", trashed: true), Self.asset(id: "z", ownerID: "partner")]
        try await store.upsert(assets: assets, generation: generation, scope: scope)
        let ids = ["b", "x", "y", "z", "a", "deleted"]
        let staging = try await store.acceptedAssets(ids, scope: scope)
        #expect(staging.isEmpty)
        _ = try await store.acceptGeneration(generation, watermark: nil, historicalCursor: nil,
                                             expectedAssetCount: assets.count, scope: scope)
        let resolved = try await store.acceptedAssets(ids, scope: scope)
        #expect(resolved.map(\.id) == ["b", "a"])
        let result = try await store.offlineCoverage(scope: scope)
        let coverage = try #require(result)
        #expect(coverage.total == 2 && coverage.details == 0 && coverage.people == 0)
    }

    @Test func retainedNamesAndEmailsAreScopedAndDeletedWithTheirLocalData() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let first = SavedSessionRegistryTests.session("first")
        let second = SavedSessionRegistryTests.session("second")
        try await store.recordAccountIdentity(first)
        try await store.recordAccountIdentity(second)
        let firstScope = MediaAccountScope(session: first)
        let secondScope = MediaAccountScope(session: second)
        let sessions = KeychainSessionStore(records: SessionRecordFixture())
        try await sessions.save(first)
        try await sessions.delete()
        let reader = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let accounts = try await reader.storedAccounts()
        let retained = try #require(accounts.first { $0.namespace == firstScope.cacheNamespace })
        #expect(retained.accountName == first.name && retained.accountEmail == first.userEmail)
        let other = try #require(accounts.first { $0.namespace == secondScope.cacheNamespace })
        #expect(other.accountName == second.name && other.accountEmail == second.userEmail)
        #expect(try await sessions.savedSessions().isEmpty)
        try await reader.removeAccount(namespace: firstScope.cacheNamespace)
        #expect(try await reader.storedAccounts().map(\.namespace) == [secondScope.cacheNamespace])
    }

    @Test func unsupportedSchemaRequiresResetWithoutChangingExistingData() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "current")
        let files = await store.databaseFiles(scope: scope)
        try FileManager.default.createDirectory(at: files.catalog.deletingLastPathComponent(), withIntermediateDirectories: true)
        var handle: OpaquePointer?
        try #require(sqlite3_open(files.catalog.path, &handle) == SQLITE_OK)
        defer { sqlite3_close(handle) }
        try #require(sqlite3_exec(handle, "CREATE TABLE existing_data(value TEXT); INSERT INTO existing_data VALUES('kept'); PRAGMA user_version = 6", nil, nil, nil) == SQLITE_OK)
        await #expect(throws: LibraryIndexStoreError.self) {
            try await store.prepare(scope: scope)
        }
        var statement: OpaquePointer?
        try #require(sqlite3_prepare_v2(handle, "SELECT (SELECT user_version FROM pragma_user_version), value FROM existing_data", -1, &statement, nil) == SQLITE_OK)
        defer { sqlite3_finalize(statement) }
        try #require(sqlite3_step(statement) == SQLITE_ROW)
        #expect(sqlite3_column_int(statement, 0) == 6)
        #expect(try String(cString: #require(sqlite3_column_text(statement, 1))) == "kept")
    }

    @Test func accountSummariesUseAcceptedAssetsAndVerifiedThumbnailMetadataPairs() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let first = Self.scope(userID: "summary-first")
        let second = Self.scope(userID: "summary-second")
        let generation = try await store.beginGeneration(scope: first)
        try await store.upsert(assets: [Self.asset(id: "one"), Self.asset(id: "two"), Self.asset(id: "stale")], generation: generation, scope: first)
        _ = try await store.acceptGeneration(generation, watermark: nil, historicalCursor: nil, expectedAssetCount: 4, scope: first)
        try await store.setPaused(true, scope: first)
        let syncDate = Date(timeIntervalSince1970: 1234)
        try await store.setLastIndexSyncAt(syncDate, scope: first)
        try await store.setLastCacheSyncAt(syncDate, scope: first)
        let otherGeneration = try await store.beginGeneration(scope: second)
        try await store.upsert(assets: [Self.asset(id: "other")], generation: otherGeneration, scope: second)
        _ = try await store.acceptGeneration(otherGeneration, watermark: nil, historicalCursor: nil, expectedAssetCount: 1, scope: second)
        for (id, kind, verified, bytes) in [
            ("one", MediaDerivative.thumbnail, true, Int64(99)),
            ("two", .thumbnail, false, 500),
            ("one", .original, true, 50000),
            ("orphan", .thumbnail, true, 300),
            ("stale", .thumbnail, true, 800),
        ] {
            try await store.upsert(derivatives: [
                .init(assetID: id, derivative: kind, pixelSize: nil, sourceRevision: id == "stale" ? "old-revision" : Self.asset(id: id).updatedAt.ISO8601Format(), relativeFileKey: id + kind.rawValue,
                      byteCount: bytes, digest: "fixture", isVerified: verified, lastAccessedAt: .now, completedAt: .now),
            ], scope: first)
        }
        for id in ["one", "two", "orphan", "stale"] {
            try await store.upsert(assetDetail: .init(
                id: id, capturedAt: .now, originalFileName: "fixture.jpg", originalMimeType: nil,
                width: nil, height: nil, description: nil, cameraMake: nil, cameraModel: nil, lensModel: nil,
                fileSizeBytes: nil, iso: nil, focalLength: nil, aperture: nil, exposureTime: nil,
                latitude: nil, longitude: nil, city: nil, state: nil, country: nil
            ), scope: first)
        }
        let staging = try await store.beginGeneration(scope: first)
        try await store.upsert(assets: [Self.asset(id: "unaccepted")], generation: staging, scope: first)
        let accounts = try await store.storedAccounts()
        let summary = try #require(accounts.first { $0.namespace == first.cacheNamespace })
        #expect(summary.indexedAssetCount == 3 && summary.expectedAssetCount == 4 && summary.isIndexPaused)
        #expect(summary.thumbnailCount == 1 && summary.metadataCount == 3 && summary.cachedAssetCount == 1)
        #expect(summary.thumbnailBytes == 99)
        #expect(summary.lastIndexSyncAt == syncDate && summary.lastCacheSyncAt == syncDate)
        let other = try #require(accounts.first { $0.namespace == second.cacheNamespace })
        #expect(other.indexedAssetCount == 1 && other.expectedAssetCount == 1 && !other.isIndexPaused)
        #expect(other.thumbnailCount == 0 && other.metadataCount == 0 && other.thumbnailBytes == 0)
    }

    @Test func openingPhotosUseOnlyNewestAcceptedVisibleRowsAndTheirVerifiedThumbnails() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "opening-photos")
        let generation = try await store.beginGeneration(scope: scope)
        let assets = [
            Self.asset(id: "old", captureTime: 90),
            Self.asset(id: "new", captureTime: 100, kind: .video),
            Self.asset(id: "newest", captureTime: 110),
            Self.asset(id: "hidden", captureTime: 120, visibility: "hidden"),
            Self.asset(id: "trashed", captureTime: 130, trashed: true),
        ]
        try await store.upsert(assets: assets, generation: generation, scope: scope)
        #expect(try await store.openingTimelineWindow(scope: scope, limit: 2) == nil)
        _ = try await store.acceptGeneration(generation, watermark: nil, historicalCursor: nil,
                                             expectedAssetCount: assets.count, scope: scope)
        try await store.upsert(derivatives: assets.map {
            .init(assetID: $0.id, derivative: .thumbnail, pixelSize: nil, sourceRevision: $0.updatedAt.ISO8601Format(),
                  relativeFileKey: "\($0.id).jpg", byteCount: 100, digest: "fixture", isVerified: $0.id != "new",
                  lastAccessedAt: .now, completedAt: .now)
        }, scope: scope)
        let staging = try await store.beginGeneration(scope: scope)
        try await store.upsert(assets: [Self.asset(id: "staging", captureTime: 140)], generation: staging, scope: scope)
        let window = try #require(await store.openingTimelineWindow(scope: scope, limit: 2))
        #expect(window.generation == generation)
        #expect(window.assets.map(\.id) == ["newest", "new"])
        #expect(window.thumbnails.map(\.assetID) == ["newest"])
        let older = try #require(await store.openingTimelineWindow(scope: scope, limit: 2, afterID: "new", expectedGeneration: generation))
        #expect(older.assets.map(\.id) == ["old"])
        #expect(try await store.openingTimelineWindow(scope: scope, limit: 2, afterID: "old", expectedGeneration: generation) == nil)
        await #expect(throws: CancellationError.self) {
            try await store.openingTimelineWindow(scope: scope, limit: 2, afterID: "new", expectedGeneration: staging)
        }
        let videoWindow = try #require(await store.openingTimelineWindow(scope: scope, limit: 2, mediaScope: .videos))
        #expect(videoWindow.assets.map(\.id) == ["new"])
        #expect(videoWindow.thumbnails.isEmpty)
        let selected = try #require(await store.albumCoverWindow(scope: scope, assetIDs: ["newest", "newest", "new", "staging", "hidden", "trashed"]))
        #expect(selected.generation == generation)
        #expect(Set(selected.assets.map(\.id)) == ["newest", "new"])
        #expect(selected.thumbnails.map(\.assetID) == ["newest"])
        let covers = try await store.albumCoverThumbnails(scope: scope, assetIDs: ["newest", "new"])
        #expect(covers.map(\.assetID) == ["newest"])
        let otherScope = Self.scope(userID: "other-opening-covers")
        #expect(try await store.albumCoverThumbnails(scope: otherScope, assetIDs: ["newest"]).isEmpty)
    }

    @Test func equalTimestampsPageWithoutGapsAndCacheUsesAcceptedRows() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "pages")
        let generation = try await store.beginGeneration(scope: scope)
        let assets = (0 ..< 513).map { Self.asset(id: String($0)) }
        try await store.upsert(assets: assets, generation: generation, scope: scope)
        _ = try await store.acceptGeneration(generation, watermark: nil, historicalCursor: nil, expectedAssetCount: assets.count, scope: scope)
        var ids: [String] = []
        for count in [240, 240, 33] {
            let page = try await store.cachePage(scope: scope, generation: generation, afterID: ids.last)
            let window = try #require(await store.openingTimelineWindow(scope: scope, limit: 1000, afterID: ids.last, expectedGeneration: generation))
            #expect(window.assets.count == count)
            #expect(page.assets == window.assets)
            ids += page.assets.map(\.id)
        }
        #expect(ids == assets.map(\.id).sorted(by: >))
    }

    @Test func syncTimestampsPreservePersistedUnixSeconds() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "fractional-sync-time")
        try await store.prepare(scope: scope)
        let generation = try await store.beginGeneration(scope: scope)
        _ = try await store.acceptGeneration(
            generation, watermark: nil, historicalCursor: nil, expectedAssetCount: 0, scope: scope
        )
        // A reference-epoch ULP at this date is smaller than a Unix-epoch ULP.
        let timestamp = Date(timeIntervalSinceReferenceDate: Double(800_000_000).nextUp)
        try await store.setLastIndexSyncAt(timestamp, scope: scope)
        try await store.setLastCacheSyncAt(timestamp, scope: scope)
        let snapshot = try #require(try await store.snapshot(scope: scope))
        let indexTimestamp = try #require(snapshot.syncState.lastIndexSyncAt)
        let cacheTimestamp = try #require(snapshot.syncState.lastCacheSyncAt)
        #expect(indexTimestamp.timeIntervalSince1970 == timestamp.timeIntervalSince1970)
        #expect(cacheTimestamp.timeIntervalSince1970 == timestamp.timeIntervalSince1970)
    }

    @Test func createsCurrentSchemaAndReadsOnlyAcceptedGeneration() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "one")

        try await store.prepare(scope: scope)
        #expect(try await store.schemaVersion() == SQLiteLibraryIndexStore.currentSchemaVersion)
        let generation = try await store.beginGeneration(scope: scope)
        try await store.upsert(
            assets: [Self.asset(id: "asset-1")],
            generation: generation,
            scope: scope
        )
        #expect(try await store.snapshot(scope: scope) == nil)

        _ = try await store.acceptGeneration(
            generation,
            watermark: Date(timeIntervalSince1970: 500),
            historicalCursor: "cursor",
            expectedAssetCount: 4,
            scope: scope
        )
        let indexSyncAt = Date(timeIntervalSince1970: 600)
        let cacheSyncAt = Date(timeIntervalSince1970: 700)
        try await store.setLastIndexSyncAt(indexSyncAt, scope: scope)
        try await store.setLastCacheSyncAt(cacheSyncAt, scope: scope)
        let snapshot = try #require(try await store.snapshot(scope: scope))
        #expect(snapshot.generation == generation)
        #expect(snapshot.assets.map(\.id) == ["asset-1"])
        #expect(snapshot.syncState.indexedAssetCount == 1)
        #expect(snapshot.syncState.expectedAssetCount == 4)
        #expect(snapshot.syncState.historicalCursor == "cursor")
        #expect(snapshot.syncState.lastIndexSyncAt == indexSyncAt)
        #expect(snapshot.syncState.lastCacheSyncAt == cacheSyncAt)

        try await store.setLastCacheSyncAt(nil, scope: scope)
        let cacheClearedSnapshot = try #require(try await store.snapshot(scope: scope))
        #expect(cacheClearedSnapshot.syncState.lastIndexSyncAt == indexSyncAt)
        #expect(cacheClearedSnapshot.syncState.lastCacheSyncAt == nil)
    }

    @Test func collectionRefreshRespectsCancellationAndDuplicatePositions() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "owner")
        let key = LibraryIndexCard.recentlyAdded.timelineKey
        let bucket = TimelineBucketID(rawValue: "2026-09-01")
        let a = Self.asset(id: "a").timelineAssetSummary
        let b = Self.asset(id: "b").timelineAssetSummary
        let catalog = LibraryTimelineCatalog(summaries: [.init(id: bucket, assetCount: 3)], olderCursor: 1)
        try await store.saveCollectionMonth([b, a], key: key, bucket: bucket, scope: scope)
        let load: @Sendable (TimelineBucketSummary) async throws -> [TimelineAssetSummary] = { _ in [a, a, b] }
        let task = Task {
            try await store.refreshCollectionTimeline(catalog, key: key, scope: scope, reviewing: catalog.summaries,
                                                      removing: [], load: load)
            {
                withUnsafeCurrentTask { $0?.cancel() }
            }
        }
        await #expect(throws: CancellationError.self) { try await task.value }
        #expect(try await store.collectionAssets(key, bucket: bucket, scope: scope) == [b, a])
        #expect(try await store.collectionTimeline(key, scope: scope) == nil)
        try await store.refreshCollectionTimeline(catalog, key: key, scope: scope, reviewing: catalog.summaries,
                                                  removing: [], load: load, validate: {})
        #expect(try await store.collectionAssets(key, bucket: bucket, scope: scope) == [a, b])
    }

    @Test func collectionRefreshPublishesAllMonthsTogetherAndRollsBackAfterSpill() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "owner")
        let key = LibraryIndexCard.recentlyAdded.timelineKey
        let first = TimelineBucketID(rawValue: "2026-10-01")
        let last = TimelineBucketID(rawValue: "2026-09-01")
        let old = Self.asset(id: "old").timelineAssetSummary
        let tail = Self.asset(id: "tail").timelineAssetSummary
        let assets = (0 ..< 2050).map { Self.asset(id: "row-\($0)").timelineAssetSummary }
        let buckets = [TimelineBucketSummary(id: first, assetCount: assets.count), .init(id: last, assetCount: 1)]
        let next = LibraryTimelineCatalog(summaries: buckets, olderCursor: 2)
        try await store.saveCollectionTimeline(.init(summaries: [.init(id: first, assetCount: 1)], olderCursor: 0),
                                               key: key, scope: scope, replacing: [first: [old]], removing: [])
        await #expect(throws: TimelineReadError.routeUnavailable) {
            try await store.refreshCollectionTimeline(next, key: key, scope: scope, reviewing: buckets, removing: []) { bucket in
                guard bucket.id == first else { throw TimelineReadError.routeUnavailable }
                return assets
            } validate: {}
        }
        #expect(try await store.collectionAssets(key, bucket: first, scope: scope) == [old])
        #expect(try await store.collectionTimeline(key, scope: scope)?.olderCursor == 0)

        let file = await store.databaseFiles(scope: scope).catalog
        var handle: OpaquePointer?
        defer { sqlite3_close(handle) }
        try #require(sqlite3_open_v2(file.path, &handle, SQLITE_OPEN_READWRITE, nil) == SQLITE_OK)
        let sql = """
        CREATE TRIGGER fail_tail BEFORE INSERT ON library_assets WHEN NEW.asset_id='tail'
        BEGIN SELECT RAISE(ABORT,'rollback'); END;
        """
        try #require(sqlite3_exec(handle, sql, nil, nil, nil) == SQLITE_OK)
        let load: @Sendable (TimelineBucketSummary) async throws -> [TimelineAssetSummary] = { $0.id == first ? assets : [tail] }
        await #expect(throws: LibraryIndexStoreError.self) {
            try await store.refreshCollectionTimeline(next, key: key, scope: scope, reviewing: buckets, removing: [], load: load, validate: {})
        }
        #expect(try await store.collectionAssets(key, bucket: first, scope: scope) == [old])
        #expect(try await store.collectionAssets(key, bucket: last, scope: scope) == nil)
        #expect(try await store.collectionTimeline(key, scope: scope)?.olderCursor == 0)
        try #require(sqlite3_exec(handle, "DROP TRIGGER fail_tail", nil, nil, nil) == SQLITE_OK)
        try await store.refreshCollectionTimeline(next, key: key, scope: scope, reviewing: buckets, removing: [], load: load, validate: {})
        #expect(try await store.collectionAssets(key, bucket: first, scope: scope) == assets)
        #expect(try await store.collectionAssets(key, bucket: last, scope: scope) == [tail])
        #expect(try await store.collectionTimeline(key, scope: scope)?.olderCursor == 2)

        await #expect(throws: TimelineReadError.staleGeneration) {
            try await store.refreshCollectionTimeline(next, key: key, scope: scope, reviewing: [buckets[1]], removing: [first], load: load) {
                try await store.saveCollectionMonth([old], key: key, bucket: last, scope: scope)
            }
        }
        #expect(try await store.collectionAssets(key, bucket: last, scope: scope) == [old])
        #expect(try await store.collectionAssets(key, bucket: first, scope: scope)?.count == assets.count)
    }

    @Test func collectionMonthRetainsUnchangedRowsAndReconcilesSameCountChanges() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "owner")
        let key = LibraryIndexCard.recentlyAdded.timelineKey
        let bucket = TimelineBucketID(rawValue: "2026-09-01")
        let stable = Self.asset(id: "stable").timelineAssetSummary
        var a = Self.asset(id: "a").timelineAssetSummary
        let b = Self.asset(id: "b").timelineAssetSummary
        let c = Self.asset(id: "c").timelineAssetSummary
        try await store.saveCollectionMonth([stable, a, b], key: key, bucket: bucket, scope: scope)
        let file = await store.databaseFiles(scope: scope).catalog
        var handle: OpaquePointer?
        defer { sqlite3_close(handle) }
        try #require(sqlite3_open_v2(file.path, &handle, SQLITE_OPEN_READWRITE, nil) == SQLITE_OK)
        let sql = """
        CREATE TRIGGER preserve_member BEFORE DELETE ON library_assets WHEN OLD.asset_id='stable'
        BEGIN SELECT RAISE(ABORT,'unexpected removal'); END;
        CREATE TRIGGER preserve_summary BEFORE UPDATE ON catalog_assets WHEN OLD.asset_id='stable'
        BEGIN SELECT RAISE(ABORT,'unexpected rewrite'); END;
        """
        try #require(sqlite3_exec(handle, sql, nil, nil, nil) == SQLITE_OK)
        try await store.saveCollectionMonth([stable, a, b], key: key, bucket: bucket, scope: scope)
        a.stack = .init(id: "stack", assetCount: 3)
        try await store.saveCollectionMonth([stable, a, c], key: key, bucket: bucket, scope: scope)
        #expect(try await store.collectionAssets(key, bucket: bucket, scope: scope) == [stable, a, c])
        a.usesUploadDate = true
        try await store.saveCollectionMonth([stable, a, c], key: key, bucket: bucket, scope: scope)
        #expect(try await store.collectionAssets(key, bucket: bucket, scope: scope) == [stable, a, c])
        try await store.saveCollectionMonth([stable, c, a], key: key, bucket: bucket, scope: scope)
        #expect(try await store.collectionAssets(key, bucket: bucket, scope: scope) == [stable, c, a])
        await #expect(throws: LibraryIndexStoreError.self) {
            try await store.saveCollectionMonth([], key: key, bucket: bucket, scope: scope)
        }
        #expect(try await store.collectionAssets(key, bucket: bucket, scope: scope) == [stable, c, a])
    }

    @Test func collectionCatalogSurvivesTimelinePublicationAndKeepsExactQueryFields() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "owner")
        let other = Self.scope(userID: "other")
        let record = Self.asset(id: "cover")
        let bucket = TimelineBucketID(rawValue: record.bucketKey)
        let key = LibraryIndexCard.recentlyTaken.timelineKey
        var asset = record.timelineAssetSummary
        asset.stack = .init(id: "stack", assetCount: 2)
        asset.place = .init(city: "Shanghai", country: "China")
        var otherPlace = Self.asset(id: "other-place").timelineAssetSummary
        otherPlace.place = .init(city: "Paris", country: "France")
        try await store.saveCollectionTimeline(.init(summaries: [.init(id: bucket, assetCount: 2)], olderCursor: 0),
                                               key: key, scope: scope, replacing: [bucket: [asset, otherPlace]], removing: [])

        let generation = try await store.beginGeneration(scope: scope)
        try await store.upsert(assets: [record], generation: generation, scope: scope)
        _ = try await store.acceptGeneration(generation, watermark: nil, historicalCursor: nil, expectedAssetCount: 1, scope: scope)
        let saved = try await store.collectionAssets(key, bucket: bucket, scope: scope)
        #expect(saved == [asset, otherPlace])
        #expect(try await store.collectionAssets(key, bucket: bucket, scope: other) == nil)
        let places = try await store.collectionPlaceCovers(scope: scope, offset: 0, limit: 1)
        #expect(places?.count == 2 && places?.covers == [asset])
        let allPlaces = try await store.collectionPlaceCovers(scope: scope, offset: 0, limit: .max)
        #expect(allPlaces?.count == 2 && allPlaces?.covers == [asset, otherPlace])

        try await store.saveCollectionTimeline(.init(summaries: [], olderCursor: 0), key: key,
                                               scope: scope, replacing: [:], removing: [bucket])
        #expect(try await store.collectionAssets(key, bucket: bucket, scope: scope) == nil)
        let remainingPlaces = try await store.collectionPlaceCovers(scope: scope, offset: 0, limit: 1)?.count
        #expect(remainingPlaces == 0)
        #expect(try await store.snapshot(scope: scope)?.assets.map(\.id) == [record.id])
    }

    @Test func libraryDeltaChecksRecentAndChangedMonthsAndRotatesEarlierMonths() {
        let summaries = (1 ... 7).reversed().map {
            TimelineBucketSummary(id: .init(rawValue: "2026-0\($0)-01"), assetCount: 2)
        }
        let prior = summaries.dropLast().map(\.self)
        let first = LibraryTimelineCatalog.delta(from: .init(summaries: prior, olderCursor: 0), summaries: summaries, rebuild: false)
        #expect(first.buckets.map(\.id) == Array(summaries.prefix(4)).map(\.id) + [summaries[6].id])
        let next = LibraryTimelineCatalog.delta(from: .init(summaries: summaries, olderCursor: first.cursor),
                                                summaries: summaries, rebuild: false)
        #expect(next.buckets.map(\.id) == [summaries[0].id, summaries[1].id, summaries[4].id, summaries[5].id])
        #expect(LibraryTimelineCatalog.delta(from: nil, summaries: summaries, rebuild: true).buckets == summaries)
    }

    @Test func isolatesAccountsAndRetainsPriorAcceptedGeneration() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let first = Self.scope(userID: "one")
        let second = Self.scope(userID: "two")

        let accepted = try await store.beginGeneration(scope: first)
        try await store.upsert(
            assets: [Self.asset(id: "accepted", checksum: "accepted-revision")],
            generation: accepted,
            scope: first
        )
        _ = try await store.acceptGeneration(
            accepted,
            watermark: nil,
            historicalCursor: nil,
            expectedAssetCount: 1,
            scope: first
        )
        let interrupted = try await store.beginGeneration(scope: first)
        try await store.upsert(
            assets: [
                Self.asset(id: "accepted", checksum: "interrupted-revision"),
                Self.asset(id: "unaccepted"),
            ],
            generation: interrupted,
            scope: first
        )

        let other = try await store.beginGeneration(scope: second)
        try await store.upsert(assets: [Self.asset(id: "other")], generation: other, scope: second)
        _ = try await store.acceptGeneration(
            other,
            watermark: nil,
            historicalCursor: nil,
            expectedAssetCount: 1,
            scope: second
        )

        #expect(try await store.snapshot(scope: first)?.generation == accepted)
        #expect(try await store.snapshot(scope: first)?.assets.map(\.id) == ["accepted"])
        #expect(try await store.snapshot(scope: first)?.assets.first?.checksum == "accepted-revision")
        #expect(try await store.snapshot(scope: second)?.assets.map(\.id) == ["other"])
    }

    @Test func persistsGroupsAndDerivativeManifestSeparately() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "one")
        let generation = try await store.beginGeneration(scope: scope)
        let now = Date(timeIntervalSince1970: 1000)
        try await store.replace(
            groups: [
                .init(
                    mediaScope: .photos,
                    level: "day",
                    key: "2026-10-18",
                    intervalStart: now,
                    intervalEnd: now.addingTimeInterval(86400),
                    assetCount: 3,
                    owningBucketKeys: ["2026-10-01"],
                    coverAssetIDs: ["asset-1"],
                    mosaicSeed: UInt64.max
                ),
            ],
            generation: generation,
            scope: scope
        )
        try await store.upsert(
            derivatives: [
                .init(
                    assetID: "asset-1",
                    derivative: .preview,
                    pixelSize: .init(width: 1206, height: 1809),
                    sourceRevision: "revision",
                    relativeFileKey: "preview/asset-1.jpg",
                    byteCount: 428_000,
                    digest: "digest",
                    isVerified: true,
                    lastAccessedAt: now,
                    completedAt: now
                ),
            ],
            scope: scope
        )
        _ = try await store.acceptGeneration(
            generation,
            watermark: nil,
            historicalCursor: nil,
            expectedAssetCount: 0,
            scope: scope
        )

        let snapshot = try #require(try await store.snapshot(scope: scope))
        #expect(snapshot.groups.first?.mosaicSeed == UInt64.max)
        #expect(snapshot.derivatives.first?.byteCount == 428_000)
        try await store.clearDerivatives(scope: scope, kinds: [.preview])
        #expect(try await store.snapshot(scope: scope)?.derivatives.isEmpty == true)
        #expect(try await store.snapshot(scope: scope)?.groups.count == 1)
    }

    @Test func deltaCommitRetainsUntouchedAssetsAndRejectsStaleBases() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "delta")
        let first = try await store.beginGeneration(scope: scope)
        try await store.upsert(assets: [Self.asset(id: "retained"), Self.asset(id: "retired")], generation: first, scope: scope)
        _ = try await store.acceptGeneration(first, watermark: nil, historicalCursor: nil, expectedAssetCount: 2, scope: scope)
        let second = try await store.beginReconciliation(scope: scope)
        try await store.upsert(assets: [Self.asset(id: "new")], generation: second, scope: scope)
        #expect(try await store.snapshot(scope: scope)?.generation == first)
        _ = try await store.acceptDelta(second, base: first, retiredIDs: ["retired"], watermark: nil,
                                        historicalCursor: nil, expectedAssetCount: 2, scope: scope)
        let third = try await store.beginReconciliation(scope: scope)
        await #expect(throws: LibraryIndexStoreError.self) {
            _ = try await store.acceptDelta(third, base: first, retiredIDs: ["retained"], watermark: nil,
                                            historicalCursor: nil, expectedAssetCount: 1, scope: scope)
        }
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let snapshot = try await cold.snapshot(scope: scope)
        #expect(snapshot?.generation == second)
        #expect(snapshot?.assets.map(\.id).sorted() == ["new", "retained"])
        let covers = try #require(await cold.albumCoverWindow(scope: scope, assetIDs: ["retained", "retired", "new"]))
        #expect(covers.generation == second)
        #expect(covers.assets.map(\.id).sorted() == ["new", "retained"])
    }

    @Test func promotionAndMaintenanceKeepOnlyAcceptedGenerationData() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "bounded")

        let first = try await store.beginGeneration(scope: scope)
        try await store.upsert(
            assets: [Self.asset(id: "first")],
            generation: first,
            scope: scope
        )
        _ = try await store.acceptGeneration(
            first,
            watermark: nil,
            historicalCursor: "older",
            expectedAssetCount: 2,
            scope: scope
        )

        let second = try await store.beginGeneration(scope: scope)
        try await store.upsert(
            assets: [Self.asset(id: "second")],
            generation: second,
            scope: scope
        )
        let promotion = try await store.acceptGeneration(
            second,
            watermark: nil,
            historicalCursor: nil,
            expectedAssetCount: 2,
            scope: scope
        )
        #expect(promotion.removedGenerations == 1)
        #expect(promotion.removedAssetRows == 1)
        #expect(try await store.snapshot(scope: scope)?.assets.map(\.id) == ["first", "second"])

        let abandoned = try await store.beginGeneration(scope: scope)
        // 少量遗留记录只清理，不应触发整库重写。显式压缩仍应可用。
        try await store.upsert(
            assets: (0 ..< 256).map { Self.asset(id: "abandoned-\($0)") },
            generation: abandoned,
            scope: scope
        )
        let maintenance = try #require(
            try await store.finishMaintenanceIfNeeded(scope: scope)
        )
        #expect(maintenance.removedGenerations == 1)
        #expect(maintenance.removedAssetRows == 258)
        #expect(!maintenance.didCompact)
        #expect(try await store.finishMaintenanceIfNeeded(scope: scope) == nil)
        let compacted = try await store.finishMaintenance(scope: scope, compact: true)
        #expect(compacted.didCompact)
        #expect(compacted.metadataBytesAfter <= maintenance.metadataBytesBefore)
        #expect(try await store.snapshot(scope: scope)?.generation == second)
        #expect(try await store.snapshot(scope: scope)?.assets.map(\.id) == ["first", "second"])
    }

    @Test func listsAndRemovesOnlyTheSelectedStoredAccount() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let first = Self.scope(userID: "retained-one")
        let second = Self.scope(userID: "retained-two")
        let now = Date(timeIntervalSince1970: 1000)

        for (scope, assetID) in [(first, "first"), (second, "second")] {
            let generation = try await store.beginGeneration(scope: scope)
            try await store.upsert(
                assets: [Self.asset(id: assetID)],
                generation: generation,
                scope: scope
            )
            try await store.upsert(
                derivatives: [
                    .init(
                        assetID: assetID,
                        derivative: .thumbnail,
                        pixelSize: .init(width: 256, height: 256),
                        sourceRevision: "revision",
                        relativeFileKey: "thumbnail/\(assetID).jpg",
                        byteCount: 1024,
                        digest: "digest",
                        isVerified: true,
                        lastAccessedAt: now,
                        completedAt: now
                    ),
                ],
                scope: scope
            )
            _ = try await store.acceptGeneration(
                generation,
                watermark: nil,
                historicalCursor: nil,
                expectedAssetCount: 1,
                scope: scope
            )
        }

        let accounts = try await store.storedAccounts()
        #expect(accounts.count == 2)
        #expect(accounts.allSatisfy { $0.indexedAssetCount == 1 })
        #expect(accounts.allSatisfy { $0.derivativeCount == 1 && $0.derivativeBytes == 1024 })

        try await store.removeAccount(namespace: first.cacheNamespace)

        let remaining = try await store.storedAccounts()
        #expect(remaining.map(\.namespace) == [second.cacheNamespace])
        #expect(try await store.snapshot(scope: second)?.assets.map(\.id) == ["second"])
        #expect(try await store.snapshot(scope: second)?.derivatives.count == 1)
    }

    @Test func detailCleanupBatchesWritesAndIgnoresNullReferences() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let scope = Self.scope(userID: "detail-batch")
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        func detail(_ make: String) -> AssetDetail {
            .init(id: "asset", capturedAt: Date(timeIntervalSince1970: 100), originalFileName: "fixture.jpg",
                  originalMimeType: nil, width: nil, height: nil, description: nil, cameraMake: make, cameraModel: nil,
                  lensModel: nil, fileSizeBytes: nil, iso: nil, focalLength: nil, aperture: nil, exposureTime: nil,
                  latitude: nil, longitude: nil, city: nil, state: nil, country: nil)
        }
        try await store.upsert(assetDetail: detail("old"), scope: scope)
        let files = await store.databaseFiles(scope: scope)
        var handle: OpaquePointer?
        try #require(sqlite3_open_v2(files.cache.path, &handle, SQLITE_OPEN_READONLY, nil) == SQLITE_OK)
        defer { sqlite3_close(handle) }
        func count() throws -> Int32 {
            var statement: OpaquePointer?
            try #require(sqlite3_prepare_v2(handle, "SELECT COUNT(*) FROM asset_detail_strings", -1, &statement, nil) == SQLITE_OK)
            defer { sqlite3_finalize(statement) }
            try #require(sqlite3_step(statement) == SQLITE_ROW)
            return sqlite3_column_int(statement, 0)
        }
        for _ in 1 ..< 511 {
            try await store.upsert(assetDetail: detail("new"), scope: scope)
        }
        #expect(try count() == 2)
        try await store.upsert(assetDetail: detail("new"), scope: scope)
        #expect(try count() == 1)
        #expect(try await store.cachedAssetDetail(id: "asset", scope: scope)?.cameraMake == "new")
    }

    @Test func persistsRichAssetDetailPerAccount() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let scope = Self.scope(userID: "detail-owner")
        let detail = AssetDetail(
            id: "asset-detail", capturedAt: Date(timeIntervalSince1970: 100),
            originalFileName: "DSC_0001.JPG", originalMimeType: "image/jpeg",
            width: 8256, height: 5504, description: "A bird",
            cameraMake: "Nikon", cameraModel: "NIKON Z f",
            lensModel: "NIKKOR Z 180-600mm", fileSizeBytes: 18_300_000,
            iso: 800, focalLength: 600, aperture: 6.3, exposureTime: "1/2000",
            latitude: 31.2, longitude: 121.5, city: "Shanghai",
            state: "Shanghai", country: "China"
        )

        let writer = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        try await writer.upsert(assetDetail: detail, scope: scope)
        let reader = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        #expect(try await reader.cachedAssetDetail(id: detail.id, scope: scope) == detail)
        #expect(try await reader.cachedAssetDetailIDs(scope: scope) == [detail.id])
        #expect(try await reader.cachedAssetDetail(id: detail.id, scope: Self.scope(userID: "other")) == nil)

        try await reader.clearAssetDetails(scope: scope)
        #expect(try await reader.cachedAssetDetailIDs(scope: scope).isEmpty)
        try await writer.upsert(assetDetail: detail, scope: scope)

        try await reader.removeAccount(namespace: scope.cacheNamespace)
        #expect(try await reader.cachedAssetDetail(id: detail.id, scope: scope) == nil)
    }

    @Test func libraryCoverReadsUseScopedCameraMetadataAndAcceptedGeotaggedAssets() async throws {
        let fixture = try Fixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.databaseURL)
        let scope = Self.scope(userID: "owner")
        let other = Self.scope(userID: "other")
        let generation = try await store.beginGeneration(scope: scope)
        let assets = [
            Self.asset(id: "near", captureTime: 110),
            Self.asset(id: "distant", captureTime: 115),
            Self.asset(id: "focus", captureTime: 120, kind: .video),
            Self.asset(id: "coincident", captureTime: 122, kind: .video),
            Self.asset(id: "archive", captureTime: 130, visibility: "archive"),
            Self.asset(id: "partner", captureTime: 140, ownerID: "partner"),
        ]
        try await store.upsert(assets: assets, generation: generation, scope: scope)
        _ = try await store.acceptGeneration(generation, watermark: nil, historicalCursor: nil, expectedAssetCount: assets.count, scope: scope)
        let staging = try await store.beginGeneration(scope: scope)
        try await store.upsert(assets: [Self.asset(id: "staging", captureTime: 150)], generation: staging, scope: scope)

        for (id, owner, longitude, model) in [
            ("focus", scope, 179.8, "Z f"), ("coincident", scope, 179.8, "Z f"), ("near", scope, -179.9, " \n"), ("distant", scope, 12.0, "Cam"),
            ("archive", scope, 45.0, "Cam"), ("partner", scope, 46.0, "Cam"), ("staging", scope, 47.0, "Cam"), ("missing", other, 48.0, "Cam"),
        ] {
            try await store.upsert(assetDetail: .init(
                id: id, capturedAt: .now, originalFileName: "fixture.jpg", originalMimeType: nil,
                width: nil, height: nil, description: nil, cameraMake: nil, cameraModel: model, lensModel: nil,
                fileSizeBytes: nil, iso: nil, focalLength: nil, aperture: nil, exposureTime: nil,
                latitude: 25, longitude: longitude, city: nil, state: nil, country: nil
            ), scope: owner)
        }

        let flags = try await store.libraryCameraMetadata(assetIDs: ["near", "focus", "missing"], scope: scope)
        #expect(flags == ["near": false, "focus": true])
        let places = try await store.libraryPlacesCoverCoordinates(scope: scope)
        #expect(places.map(\.longitude).sorted() == [-179.9, 12.0, 179.8, 179.8])
        let point = try #require(LibraryMapArea(south: 24.999, north: 25.001, west: 179.799, east: 179.801))
        let atPoint = try await store.libraryMapAssets(in: point, scope: scope)
        let pins = try await store.libraryMapPoints(scope: scope)
        #expect(Set(pins.map(\.id)) == ["focus", "coincident", "near", "distant"])
        #expect(try await store.libraryMapAssets(in: point, scope: scope, members: ["focus"]).map(\.id) == ["focus"])
        #expect(atPoint.map(\.id) == ["coincident", "focus"])
        #expect(atPoint.allSatisfy { $0.mediaKind == .video })
        let dateLine = try #require(LibraryMapArea(south: 24, north: 26, west: 179, east: 181))
        let across = try await store.libraryMapAssets(in: dateLine, scope: scope)
        #expect(across.map(\.id) == ["coincident", "focus", "near"])
        let world = try #require(LibraryMapArea(south: -90, north: 90, west: -180, east: 180))
        let visible = try await store.libraryMapAssets(in: world, scope: scope)
        #expect(visible.map(\.id) == ["coincident", "focus", "distant", "near"])
        #expect(try await store.libraryMapAssets(in: world, scope: other).isEmpty)
        #expect(try await store.libraryPlacesCoverCoordinates(scope: other).isEmpty)
    }

    private static func scope(userID: String) -> MediaAccountScope {
        MediaAccountScope(session: .init(
            apiURL: URL(string: "https://example.com/api")!,
            accessToken: "token",
            userID: userID,
            userEmail: "\(userID)@example.com",
            name: userID,
            isAdmin: false,
            serverVersion: .init(major: 3, minor: 2, patch: 0, prerelease: nil)
        ))
    }

    private static func asset(id: String, checksum: String = "checksum", captureTime: TimeInterval = 100,
                              visibility: String = "timeline", trashed: Bool = false,
                              kind: LibraryIndexAssetKind = .image, ownerID: String = "owner") -> LibraryIndexAssetRecord
    {
        .init(
            id: id,
            ownerID: ownerID,
            kind: kind,
            livePhotoVideoID: nil,
            capturedAt: Date(timeIntervalSince1970: captureTime),
            uploadedAt: Date(timeIntervalSince1970: 101),
            updatedAt: Date(timeIntervalSince1970: 102),
            checksum: checksum,
            width: 4000,
            height: 3000,
            aspectRatio: 4.0 / 3.0,
            durationMilliseconds: nil,
            isFavorite: false,
            visibility: visibility,
            isTrashed: trashed,
            isOffline: false,
            bucketKey: "2026-10-01",
            dayKey: "2026-10-18",
            weekKey: "2026-W42",
            monthKey: "2026-10",
            yearKey: "2026"
        )
    }
}

private struct Fixture {
    let directory: URL
    let databaseURL: URL

    init() throws {
        directory = FileManager.default.temporaryDirectory
            .appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        databaseURL = directory.appending(path: "index.sqlite3")
    }

    func cleanup() {
        try? FileManager.default.removeItem(at: directory)
    }
}
