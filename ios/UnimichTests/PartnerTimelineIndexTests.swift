import Foundation
import SQLite3
import Testing
@testable import Unimich

/// 真实SQLite/原索引同步器的伙伴查询作用域回归；只有合成服务端读取可控，不注入已接受索引或私有映射。
@Suite("Partner timeline accepted policy")
nonisolated struct PartnerTimelineIndexTests {
    @Test(.timeLimit(.minutes(1))) @MainActor func openingDeltaKeepsBrowsingAndNeverPublishesFullHistory() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        var buckets = try partnerIndexBuckets(partnerEnabled: true)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        _ = try await LibraryIndexSynchronizer(source: source, store: store).fullSyncAndVerify(scope: fixture.scope)
        let suite = "PartnerIndex-\(UUID().uuidString)"; let preferences = try #require(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        _ = AccountCachePreferences.adoptingThumbnailRetention(from: preferences, scope: fixture.scope)
        AccountCachePreferences(enabled: false).save(to: preferences, scope: fixture.scope)
        let controller = LibraryIndexController(source: source, store: store, cacheRootURL: fixture.root.appending(path: "cache"), preferences: preferences)
        defer { controller.suspend() }
        let session = partnerIndexSession()
        let first = try #require(await controller.prepareOpeningTimeline(session: session, limit: 2))
        var windows = [TimelineBootstrapSnapshot]()
        controller.acceptedWindowDidChange = { _, page in windows.append(page) }
        controller.acceptedBootstrapDidChange = { _ in Issue.record("Unexpected full catalog") }
        let reads = await store.snapshotReadCount
        controller.start(session: session, endpoint: session.apiURL)
        _ = await controller.finishBackgroundSync(kind: .refresh)
        buckets = try partnerIndexBuckets(partnerEnabled: false)
        await source.replace(buckets: buckets, enabled: true)
        controller.assetsChanged(ids: [partnerIndexRemoteAsset], months: ["2019-06"])
        _ = await controller.finishBackgroundSync(kind: .refresh)
        let second = try #require(windows.last)
        #expect(second.generation > first.generation)
        #expect(second.assetsByBucket.values.joined().count == 2)
        buckets["2026-12-01"] = try [partnerIndexAsset("arrival", month: "2026-12")]
        await source.replace(buckets: buckets, enabled: true)
        let gate = PartnerIndexGate()
        await source.holdFreshOld(gate)
        defer { Task { await gate.close() } }
        controller.assetsChanged(ids: ["arrival"], months: ["2026-12", "2019-06"])
        let observation = Task { _ = await controller.finishBackgroundSync(kind: .refresh); await gate.operationFinished() }
        try await withTaskCancellationHandler {
            try #require(await gate.waitForEntry())
            let next = try #require(await controller.extendOpeningTimeline(session: session, mediaScope: .photos))
            #expect(next.assetsByBucket.values.joined().contains { $0.id == partnerIndexOwnAsset })
            await gate.release()
            await observation.value
        } onCancel: {
            Task { await gate.close() }
        }
        let latest = try #require(windows.last)
        #expect(latest.assetsByBucket.values.joined().count == 3)
        #expect(controller.indexedAssetCount == 4)
        #expect(latest.generation > second.generation)
        #expect(latest.assetsByBucket.values.joined().contains { $0.id == "arrival" })
        let last = try #require(await controller.extendOpeningTimeline(session: session, mediaScope: .photos))
        #expect(Set(last.assetsByBucket.values.joined().map(\.id)).count == 4)
        #expect(await store.snapshotReadCount == reads)
    }

    @Test func openingRevisionSurvivesReopenAndRejectsStalePages() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let scope = fixture.scope
        var buckets = try partnerIndexBuckets(partnerEnabled: true)
        let source = PartnerIndexSource(scope: scope, buckets: buckets, enabled: true)
        let writer = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let initial = try await LibraryIndexSynchronizer(source: source, store: writer).fullSyncAndVerify(scope: scope)
        let path = await writer.databaseFiles(scope: scope).catalog.path
        // 模拟已有的 v2 数据库；未选中的 2026 年行和分组若被改写，SQLite 直接拒绝提交。
        try executeIndexSQL(path, """
        ALTER TABLE generations DROP COLUMN revision;
        CREATE TRIGGER untouched_asset BEFORE UPDATE ON assets WHEN OLD.year_key = '2026'
        BEGIN SELECT RAISE(ABORT, 'unrelated asset'); END;
        CREATE TRIGGER untouched_group BEFORE UPDATE ON grouped_catalogs WHEN OLD.group_key = '2026'
        BEGIN SELECT RAISE(ABORT, 'unrelated group'); END;
        """)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        let first = try await store.syncState(scope: scope)
        #expect(first.acceptedGeneration == initial.generation)
        buckets = try partnerIndexBuckets(partnerEnabled: false)
        await source.replace(buckets: buckets, enabled: true)
        let delta = try await sync.synchronizeRecent(scope: scope, openingState: first, changedMonths: ["2019-06"])
        #expect(delta.updatedOpeningIndex && delta.generation > initial.generation)
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let state = try await cold.syncState(scope: scope)
        #expect(state.acceptedGeneration == delta.generation)
        #expect(try await cold.loadPartnerTimelineCertificate(scope: scope)?.generation == delta.generation)
        await #expect(throws: CancellationError.self) {
            _ = try await cold.cachePage(scope: scope, generation: initial.generation, afterID: nil)
        }
        await #expect(throws: CancellationError.self) {
            _ = try await cold.openingTimelineWindow(scope: scope, limit: 4, expectedGeneration: initial.generation)
        }
        let page = try await cold.cachePage(scope: scope, generation: delta.generation, afterID: nil)
        #expect(page.assets.count == 3)
        #expect(page.assets.contains { $0.id == partnerIndexOwnAsset })
        let abandoned = try await cold.beginGeneration(scope: scope)
        #expect(abandoned > delta.generation)
        _ = try await cold.finishMaintenance(scope: scope, compact: false)
        let accepted = try #require(try await cold.snapshot(scope: scope))
        #expect(accepted.generation == delta.generation)
        #expect(accepted.assets.count == 3)
        #expect(!accepted.groups.isEmpty)
    }

    @Test func interruptedRevisionRollsBackRowsGroupsAndCursor() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let scope = fixture.scope
        let source = try PartnerIndexSource(scope: scope, buckets: partnerIndexBuckets(partnerEnabled: true), enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: scope)
        let first = try #require(try await store.snapshot(scope: scope))
        let path = await store.databaseFiles(scope: scope).catalog.path
        // 在行与分组已更新、版本即将提交时中止，模拟磁盘写入失败。
        try executeIndexSQL(path, """
        CREATE TRIGGER reject_revision BEFORE UPDATE OF revision ON generations
        BEGIN SELECT RAISE(ABORT, 'interrupted revision'); END;
        """)
        try await source.replace(buckets: partnerIndexBuckets(partnerEnabled: false), enabled: true)
        await #expect(throws: LibraryIndexStoreError.self) {
            _ = try await sync.synchronizeRecent(scope: scope, openingState: first.syncState, changedMonths: ["2019-06"])
        }
        try executeIndexSQL(path, "DROP TRIGGER reject_revision")
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let restored = try #require(try await cold.snapshot(scope: scope))
        #expect(restored.generation == first.generation)
        #expect(restored.assets == first.assets)
        #expect(restored.groups == first.groups)
        let retry = try await LibraryIndexSynchronizer(source: source, store: cold)
            .synchronizeRecent(scope: scope, openingState: restored.syncState, changedMonths: ["2019-06"])
        #expect(retry.isComplete && retry.generation > first.generation)
        let page = try await cold.cachePage(scope: scope, generation: retry.generation, afterID: nil)
        #expect(page.assets.contains { $0.id == partnerIndexOwnAsset })
    }

    private func executeIndexSQL(_ path: String, _ sql: String) throws {
        var db: OpaquePointer?
        defer { sqlite3_close(db) }
        try #require(sqlite3_open_v2(path, &db, SQLITE_OPEN_READWRITE, nil) == SQLITE_OK)
        try #require(sqlite3_exec(db, sql, nil, nil, nil) == SQLITE_OK)
    }

    @Test func openingConflictWithUnselectedHistoryCannotReplaceThatRow() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        var buckets = try partnerIndexBuckets(partnerEnabled: true)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        let first = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let state = try await store.syncState(scope: fixture.scope)
        buckets[partnerIndexRecentMonth] = try [partnerIndexAsset(partnerIndexRemoteAsset.uppercased(), month: "2026-11")]
        await source.replace(buckets: buckets, enabled: true)
        let result = try await sync.unchangedOpening(scope: fixture.scope, state: state, generation: first.generation,
                                                     changedMonths: ["2026-11"], applyChanges: true, validate: nil)
        #expect(result == nil)
        #expect(try await store.syncState(scope: fixture.scope).acceptedGeneration == first.generation)
        let old = try await store.acceptedMonth("2019-06", scope: fixture.scope, generation: first.generation)
        #expect(old.map(\.id) == [partnerIndexRemoteAsset])
    }

    @Test func openingIncrementMatchesFullCatalog() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        var buckets = try partnerIndexBatchedBuckets(partnerEnabled: true)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let state = try await store.syncState(scope: fixture.scope)
        let reads = await store.snapshotReadCount
        let moved = try #require(buckets[partnerIndexRecentMonth]?.first?.id)
        buckets[partnerIndexRecentMonth] = try [partnerIndexAsset("video", month: "2026-11", kind: .video)]
        try buckets["2026-10-01", default: []].append(partnerIndexAsset(moved, month: "2026-10"))
        await source.replace(buckets: buckets, enabled: true)
        let result = try await sync.synchronizeRecent(scope: fixture.scope, openingState: state, changedIDs: [moved], changedMonths: ["2026-10"])
        #expect(result.updatedOpeningIndex)
        #expect(result.indexedVideoCount == 1)
        #expect(await store.snapshotReadCount == reads)
        let delta = try #require(try await store.snapshot(scope: fixture.scope))
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let rebuilt = try #require(try await store.snapshot(scope: fixture.scope))
        #expect(delta.assets == rebuilt.assets)
        #expect(Set(delta.groups) == Set(rebuilt.groups))
        #expect(delta.syncState.lastSuccessfulWatermark == rebuilt.syncState.lastSuccessfulWatermark)
    }

    @Test func unchangedCertifiedRefreshReusesAcceptedRows() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let buckets = try partnerIndexBuckets(partnerEnabled: true)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        let first = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let second = try await sync.synchronizeRecent(scope: fixture.scope)
        #expect(second.isComplete)
        #expect(first.generation == second.generation)
        #expect(second.cleanup.removedAssetRows == 0)
        #expect(second.appliedPartnerPolicy == first.appliedPartnerPolicy)
        #expect(second.indexedAssetCount == first.indexedAssetCount)
    }

    @Test func openingChecksRecentMembershipAndRejectsStalePolicy() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        var buckets = try partnerIndexBuckets(partnerEnabled: true)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        let first = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let state = try await store.syncState(scope: fixture.scope)
        await source.clearReads()
        let result = try await sync.unchangedOpening(scope: fixture.scope, state: state, generation: first.generation, validate: nil)
        #expect(result?.generation == first.generation)
        #expect(await !source.reads().contains("normal:\(partnerIndexOldMonth)"))
        buckets[partnerIndexRecentMonth] = try [partnerIndexAsset("different", month: "2026-11")]
        await source.replace(buckets: buckets, enabled: true)
        try await source.retirePartnerTimelineIndexReads(scope: fixture.scope)
        let changed = try await sync.unchangedOpening(scope: fixture.scope, state: state, generation: first.generation, validate: nil)
        #expect(changed == nil)
        try await source.replace(buckets: partnerIndexBuckets(partnerEnabled: true), enabled: false)
        let revoked = try await sync.unchangedOpening(scope: fixture.scope, state: state, generation: first.generation, validate: nil)
        #expect(revoked == nil)
    }

    @Test func duplicateOpeningNotificationSkipsUnrelatedHistory() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        var buckets = try partnerIndexBuckets(partnerEnabled: true)
        buckets["2018-01-01"] = try (0 ..< 4096).map { try partnerIndexAsset("history-\($0)", month: "2018-01") }
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        let first = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let state = try await store.syncState(scope: fixture.scope)
        await source.clearReads()
        let reads = await store.snapshotReadCount
        for _ in 0 ..< 5 {
            let start = ContinuousClock.now
            let result = try await sync.synchronizeRecent(scope: fixture.scope, openingState: state, changedIDs: [partnerIndexRemoteAsset])
            print("Opening duplicate elapsed \(start.duration(to: .now))")
            #expect(result.generation == first.generation)
        }
        #expect(await store.snapshotReadCount == reads)
        let keys = try await store.acceptedBucketKeys(for: Set((0 ..< 801).map { "history-\($0)" }), scope: fixture.scope, generation: first.generation)
        #expect(keys == ["2018-01-01"])
        #expect(await source.reads().filter { $0 == "fresh:\(partnerIndexOldMonth)" }.count == 5)
        #expect(await !source.reads().contains("fresh:2018-01-01"))

        // 同一 SQLite 库交替走普通增量与分页增量，每次只替换旧月的一项，比较快照次数而不依赖运行时间。
        for iteration in 0 ..< 6 {
            let paged = iteration.isMultiple(of: 2)
            let id = "replacement-\(iteration)"
            buckets[partnerIndexOldMonth] = try [partnerIndexAsset(id, month: "2019-06")]
            await source.replace(buckets: buckets, enabled: true)
            let base = try await store.syncState(scope: fixture.scope)
            let before = await store.snapshotReadCount
            let start = ContinuousClock.now
            let started = Date().timeIntervalSince1970
            let result = try await sync.synchronizeRecent(scope: fixture.scope, openingState: paged ? base : nil, changedMonths: ["2019-06"])
            print("Index delta paged=\(paged) start=\(started) end=\(Date().timeIntervalSince1970) elapsed=\(start.duration(to: .now))")
            #expect(result.updatedOpeningIndex == paged)
            #expect(result.indexedAssetCount == 4099)
            #expect(await store.snapshotReadCount == before + (paged ? 0 : 1))
            let updated = try await store.acceptedMonth("2019-06", scope: fixture.scope, generation: result.generation)
            #expect(updated.map(\.id) == [id])
        }
    }

    @Test func cacheTimestampDoesNotInvalidateAnOtherwiseUnchangedIndex() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: true), enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        let first = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let state = try await store.syncState(scope: fixture.scope)
        try await store.setLastCacheSyncAt(.now, scope: fixture.scope)
        let current = try await sync.unchangedOpening(scope: fixture.scope, state: state, generation: first.generation, validate: nil)
        #expect(current?.generation == first.generation)
        try await store.setPaused(true, scope: fixture.scope)
        let paused = try await sync.unchangedOpening(scope: fixture.scope, state: state, generation: first.generation, validate: nil)
        #expect(paused == nil)
    }

    @Test func notifiedMonthsAndOriginalBucketsUseFreshMembership() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        var buckets = try partnerIndexBatchedBuckets(partnerEnabled: true)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        let first = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let state = try await store.syncState(scope: fixture.scope)
        await source.clearReads()
        let unchanged = try await sync.unchangedOpening(scope: fixture.scope, state: state, generation: first.generation,
                                                        changedIDs: [partnerIndexRemoteAsset], changedMonths: ["2026-09", "2026-11"], validate: nil)
        #expect(unchanged?.generation == first.generation)
        let reads = await source.reads()
        #expect(reads.contains("fresh:\(partnerIndexOldMonth)"))
        #expect(reads.contains("fresh:2026-09-01"))
        #expect(reads.filter { $0 == "fresh:\(partnerIndexRecentMonth)" }.count == 1)
        #expect(!reads.contains("fresh:2026-05-01"))
        let missing = try await sync.unchangedOpening(scope: fixture.scope, state: state, generation: first.generation,
                                                      changedIDs: ["unknown"], validate: nil)
        #expect(missing == nil)
        // 旧缓存和总数相同，只替换通知月份中的一项，必须发布新代际。
        buckets["2026-09-01"] = try [partnerIndexAsset("replacement", month: "2026-09")]
        await source.replace(buckets: buckets, enabled: true)
        let readsBefore = await store.snapshotReadCount
        let changed = try await sync.synchronizeRecent(scope: fixture.scope, openingState: state, changedMonths: ["2026-09"])
        #expect(await store.snapshotReadCount == readsBefore)
        #expect(changed.generation != first.generation)
        let rows = try await store.acceptedMonth("2026-09", scope: fixture.scope, generation: changed.generation)
        #expect(rows.map(\.id) == ["replacement"])
    }

    @Test func duplicateNotificationChecksFreshMonthBeforeReusingGeneration() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: true), enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        let first = try await sync.fullSyncAndVerify(scope: fixture.scope)
        await source.clearReads()
        let duplicate = try await sync.synchronizeRecent(scope: fixture.scope, changedIDs: [partnerIndexRemoteAsset])
        #expect(await source.reads().contains("fresh:\(partnerIndexOldMonth)"))
        #expect(duplicate.generation == first.generation)
        #expect(duplicate.preservesOpeningWindow(generation: first.generation))
        #expect(!duplicate.preservesOpeningWindow(generation: nil))
        var incomplete = duplicate
        incomplete.deferredBucketReadCount = 1
        #expect(!incomplete.preservesOpeningWindow(generation: first.generation))

        try await source.replace(buckets: partnerIndexBuckets(partnerEnabled: false), enabled: true)
        let changed = try await sync.synchronizeRecent(scope: fixture.scope, changedMonths: ["2019-06"])
        #expect(changed.generation != first.generation)
        #expect(!changed.preservesOpeningWindow(generation: first.generation))
        let snapshot = try #require(try await store.snapshot(scope: fixture.scope))
        #expect(snapshot.assets.contains { $0.id == partnerIndexOwnAsset })
        #expect(!snapshot.assets.contains { $0.id == partnerIndexRemoteAsset })
    }

    /// 第三个旧月总数不变但成员换人，开启和关闭都必须fresh重读；证书、旧GET退休及accepted真实目录一致。
    @Test(arguments: [false, true])
    func equalCountHistoricalMembersChangeWithThePolicy(_ initiallyEnabled: Bool) async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBuckets(partnerEnabled: initiallyEnabled)
        let next = try partnerIndexBuckets(partnerEnabled: !initiallyEnabled)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: initiallyEnabled)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        await source.replace(buckets: next, enabled: !initiallyEnabled)
        await source.clearReads()
        let result = try await sync.synchronizeRecent(scope: fixture.scope)
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let afterValue = try await cold.snapshot(scope: fixture.scope); let after = try #require(afterValue)
        #expect(after.assets.count == before.assets.count && after.generation > before.generation)
        let expected = !initiallyEnabled ? partnerIndexRemoteAsset : partnerIndexOwnAsset
        #expect(after.assets.filter { $0.bucketKey == partnerIndexOldMonth }.map(\.id) == [expected])
        let certificateValue = try await cold.loadPartnerTimelineCertificate(scope: fixture.scope); let certificate = try #require(certificateValue)
        let policy = try await source.partnerTimelinePolicy(scope: fixture.scope)
        #expect(certificate.matches(generation: after.generation, policy: policy, scope: fixture.scope))
        #expect(result.appliedPartnerPolicy == policy)
        let reads = await source.reads()
        let retired = try #require(reads.firstIndex(of: "retire")); let factory = try #require(reads.firstIndex(of: "fresh-factory"))
        #expect(retired < factory && reads.contains("fresh:\(partnerIndexOldMonth)"))
        #expect(!reads.contains("normal:\(partnerIndexOldMonth)"))
        let bootstrap = LibraryTimelineBootstrapBuilder.build(from: after)
        #expect(bootstrap.photos.assetsByBucket[.init(rawValue: partnerIndexOldMonth)]?.map(\.id) == [expected])
    }

    /// 新scope月份出现及旧月最后成员消失都走原替换/accept，不能只更新最新月或保留被撤销成员。
    @Test func replacesNewAndDisappearingMonthsAtomically() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: false), enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database); let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        var next = try partnerIndexBuckets(partnerEnabled: true)
        next.removeValue(forKey: partnerIndexOldMonth)
        next["2018-04-01"] = try [partnerIndexAsset(partnerIndexRemoteAsset, month: "2018-04", owner: partnerIndexPartner)]
        await source.replace(buckets: next, enabled: true)
        _ = try await sync.synchronizeRecent(scope: fixture.scope)
        let value = try await SQLiteLibraryIndexStore(databaseURL: fixture.database).snapshot(scope: fixture.scope)
        let snapshot = try #require(value)
        #expect(!snapshot.assets.contains { $0.bucketKey == partnerIndexOldMonth })
        #expect(snapshot.assets.first { $0.id == partnerIndexRemoteAsset }?.bucketKey == "2018-04-01")
        #expect(!snapshot.groups.contains { $0.level == "month" && $0.key == "2019-06" })
        #expect(snapshot.syncState.historicalCursor == nil)
    }

    /// 半桶、重复ID、错误月份在accept前失败；真实旧目录及旧代际凭据保留，不能给新策略签发成功。
    @Test(arguments: ["partial", "duplicate", "wrong-month"])
    func invalidFreshMonthsKeepTheOldAcceptedGeneration(_ variant: String) async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: false), enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database); let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        var next = try partnerIndexBuckets(partnerEnabled: true)
        if variant == "duplicate" {
            // 独立summary要求两项，坏payload也给两项；必须靠唯一性门拒绝，不能只因count不同通过测试。
            try next[partnerIndexOldMonth, default: []].append(partnerIndexAsset(partnerIndexSecondAsset, month: "2019-06"))
        }
        await source.replace(buckets: next, enabled: true)
        let broken: [TimelineAssetSummary]
        if variant == "partial" {
            broken = []
        } else if variant == "duplicate" {
            let value = try #require(next[partnerIndexOldMonth]?.first); broken = [value, value]
        } else {
            broken = try [partnerIndexAsset(partnerIndexRemoteAsset, month: "2018-04", owner: partnerIndexPartner)]
        }
        await source.overrideOldMonth(broken)
        do { _ = try await sync.synchronizeRecent(scope: fixture.scope); Issue.record("Incomplete partner months must not be accepted.") }
        catch PartnerTimelinePolicyError.incompleteMonths {}
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let afterValue = try await cold.snapshot(scope: fixture.scope); let after = try #require(afterValue)
        #expect(after.generation == before.generation && after.assets.map(\.id) == before.assets.map(\.id))
        #expect(try await cold.loadPartnerTimelineCertificate(scope: fixture.scope)?.generation == before.generation)
    }

    /// 使用现有validateContext在证书已落盘而accept尚未发生处模拟进程中断；另一变体在accept后全新构造恢复。
    @Test(arguments: ["before-accept", "after-accept"])
    func coldRestorationUsesTheAcceptedGenerationInsteadOfMemory(_ interruption: String) async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: false), enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database); let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        let changed = try partnerIndexBuckets(partnerEnabled: true)
        await source.replace(buckets: changed, enabled: true)
        if interruption == "before-accept" {
            do {
                _ = try await sync.synchronizeRecent(scope: fixture.scope, validateContext: {
                    // 读取实际原子JSON，而非测试计数器；只有新证书确实落盘后才触发模拟中断。
                    if let certificate = try await store.loadPartnerTimelineCertificate(scope: fixture.scope), certificate.generation != before.generation {
                        throw CancellationError()
                    }
                })
                Issue.record("The simulated pre-accept interruption must stop the run.")
            } catch is CancellationError {}
            let interruptedValue = try await store.snapshot(scope: fixture.scope); let interrupted = try #require(interruptedValue)
            #expect(interrupted.generation == before.generation)
            #expect(try await store.loadPartnerTimelineCertificate(scope: fixture.scope)?.generation != before.generation)
        } else {
            _ = try await sync.synchronizeRecent(scope: fixture.scope)
        }
        let coldStore = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let coldSource = PartnerIndexSource(scope: fixture.scope, buckets: changed, enabled: true)
        let coldSync = LibraryIndexSynchronizer(source: coldSource, store: coldStore)
        _ = try await coldSync.synchronizeRecent(scope: fixture.scope)
        let value = try await coldStore.snapshot(scope: fixture.scope); let recovered = try #require(value)
        #expect(recovered.assets.filter { $0.bucketKey == partnerIndexOldMonth }.map(\.id) == [partnerIndexRemoteAsset])
        let reads = await coldSource.reads()
        #expect(reads.contains("fresh:\(partnerIndexOldMonth)") == (interruption == "before-accept"))
        let certificateValue = try await coldStore.loadPartnerTimelineCertificate(scope: fixture.scope); let certificate = try #require(certificateValue)
        let recoveredPolicy = try await coldSource.partnerTimelinePolicy(scope: fixture.scope)
        #expect(certificate.matches(generation: recovered.generation, policy: recoveredPolicy, scope: fixture.scope))
    }

    /// 损坏/缺失/错误代际凭据不能变成策略匹配，未知偏好也不能默认成false来复用旧月份。
    @Test(arguments: ["missing", "corrupt", "future-version", "wrong-generation", "unknown"])
    func unconfirmedCertificatesForceCompleteMetadataReads(_ variant: String) async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: false), enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database); let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let files = await store.databaseFiles(scope: fixture.scope)
        let path = files.catalog.deletingLastPathComponent().appending(path: "partner-timeline-policy.json")
        if variant == "missing" {
            try FileManager.default.removeItem(at: path)
        } else if variant == "corrupt" {
            try Data("invalid synthetic certificate".utf8).write(to: path, options: .atomic)
        } else if variant == "future-version" {
            let decoded = try JSONSerialization.jsonObject(with: Data(contentsOf: path))
            var object = try #require(decoded as? [String: Any]); object["formatVersion"] = 2
            try JSONSerialization.data(withJSONObject: object).write(to: path, options: .atomic)
        } else if variant == "wrong-generation" {
            let decoded = try JSONSerialization.jsonObject(with: Data(contentsOf: path))
            var object = try #require(decoded as? [String: Any]); object["generation"] = 999_999
            try JSONSerialization.data(withJSONObject: object).write(to: path, options: .atomic)
        } else {
            await source.makePreferenceUnknown()
        }
        await source.clearReads()
        let result = try await sync.synchronizeRecent(scope: fixture.scope)
        #expect(await source.reads().contains("fresh:\(partnerIndexOldMonth)"))
        #expect((result.appliedPartnerPolicy == nil) == (variant == "unknown"))
    }

    /// 证书不能通过公开写入口附到任意未知/已accepted代际，避免绕过“building后再accept”的持久顺序。
    @Test(arguments: ["accepted", "unknown"])
    func certificateCannotBeAttachedToAnUnstagedGeneration(_ variant: String) async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: false), enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        _ = try await LibraryIndexSynchronizer(source: source, store: store).fullSyncAndVerify(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        let target = variant == "accepted" ? before.generation : before.generation + 100
        let policy = try await source.partnerTimelinePolicy(scope: fixture.scope)
        do {
            try await store.stagePartnerTimelineCertificate(.init(generation: target, policy: policy), scope: fixture.scope)
            Issue.record("A policy certificate must target an actual building generation.")
        } catch let LibraryIndexStoreError.invalidGeneration(actual) { #expect(actual == target) }
        #expect(try await store.loadPartnerTimelineCertificate(scope: fixture.scope)?.generation == before.generation)
    }

    /// 月读取在实际门内时策略再次变化，bookend必须在accept之前拒绝；之后重试只有读，不发送任何伙伴写。
    @Test(.timeLimit(.minutes(1))) func changedBookendCannotAcceptMixedPolicies() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database); let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        try await source.replace(buckets: partnerIndexBuckets(partnerEnabled: true), enabled: true)
        let gate = PartnerIndexGate(); await source.holdFreshOld(gate)
        let operation = Task { try await sync.synchronizeRecent(scope: fixture.scope) }
        let observer = Task { _ = await operation.result; await gate.operationFinished() }
        do {
            try await withTaskCancellationHandler {
                try #require(await gate.waitForEntry())
                await source.replace(buckets: original, enabled: false); await gate.release()
                do { _ = try await operation.value; Issue.record("Changed partner policy must fail before accept.") }
                catch PartnerTimelinePolicyError.changedPolicy {}
            } onCancel: { operation.cancel(); Task { await gate.close() } }
        } catch { operation.cancel(); await gate.close(); _ = await operation.result; await observer.value; throw error }
        await observer.value
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let afterValue = try await cold.snapshot(scope: fixture.scope); let after = try #require(afterValue)
        #expect(after.generation == before.generation && !after.assets.contains { $0.id == partnerIndexRemoteAsset })
        #expect(try await cold.loadPartnerTimelineCertificate(scope: fixture.scope)?.generation == before.generation)
    }

    /// 普通旧run挂起时服务端策略变更，管理观察器的有限调度不能丢；旧run bookend失败后原唯一worker补一轮。
    @Test(.timeLimit(.minutes(1))) @MainActor func inflightRefreshRunsAgainWithoutRepeatingThePartnerWrite() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: false), enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        _ = try await LibraryIndexSynchronizer(source: source, store: store).fullSyncAndVerify(scope: fixture.scope)
        let suite = "PartnerIndex-\(UUID().uuidString)"; let preferences = try #require(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        // 本例只验证索引 worker；使用已完成迁移且明确关闭缩略图的隔离账号偏好。
        _ = AccountCachePreferences.adoptingThumbnailRetention(from: preferences, scope: fixture.scope)
        AccountCachePreferences(enabled: false).save(to: preferences, scope: fixture.scope)
        let controller = LibraryIndexController(source: source, store: store, cacheRootURL: fixture.root.appending(path: "cache"), preferences: preferences)
        let manager = LibraryManagementController(); manager.configure(session: partnerIndexSession(), endpoint: partnerIndexSession().apiURL)
        let gate = PartnerIndexGate(); await source.holdNormalNewest(gate)
        defer { controller.suspend(); manager.configure(session: nil, endpoint: nil); Task { await gate.close() } }
        try await withTaskCancellationHandler {
            controller.start(session: partnerIndexSession(), endpoint: partnerIndexSession().apiURL)
            let observation = Task { _ = await controller.finishBackgroundSync(kind: .refresh); await gate.operationFinished() }
            try #require(await gate.waitForEntry())
            try await source.replace(buckets: partnerIndexBuckets(partnerEnabled: true), enabled: true)
            manager.publishPartnerTimelineChange(ifGeneration: manager.generation)
            controller.syncNow(metadataDates: [], partnerTimelineRefresh: manager.takePartnerTimelineRefreshRequest(), manager: manager)
            await gate.release()
            for _ in 0 ..< 3 {
                _ = await controller.finishBackgroundSync(kind: .refresh)
                if !controller.hasActiveSyncWork {
                    break
                }
            }
            #expect(controller.status == .upToDate && !controller.hasActiveSyncWork)
            let value = try await store.snapshot(scope: fixture.scope); let accepted = try #require(value)
            #expect(accepted.assets.contains { $0.id == partnerIndexRemoteAsset })
            #expect(!accepted.assets.contains { $0.id == partnerIndexOwnAsset })
            let policy = try await source.partnerTimelinePolicy(scope: fixture.scope)
            #expect(controller.acceptedPartnerTimelinePolicy == policy)
            #expect(manager.revision == 1)
            await observation.value
        } onCancel: { Task { @MainActor in controller.suspend(); await gate.close() } }
    }

    /// 真实Controller在fresh旧月期间换账号或只换端点；旧任务不能给新scope写证书/accept，也不发布旧伙伴成员。
    @Test(.timeLimit(.minutes(1)), arguments: ["account", "endpoint"])
    @MainActor func retiredContextCannotAcceptTheOldPolicy(_ reason: String) async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        _ = try await LibraryIndexSynchronizer(source: source, store: store).fullSyncAndVerify(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        let suite = "PartnerRetirement-\(UUID().uuidString)"; let preferences = try #require(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        // 本例只验证索引 worker；使用已完成迁移且明确关闭缩略图的隔离账号偏好。
        _ = AccountCachePreferences.adoptingThumbnailRetention(from: preferences, scope: fixture.scope)
        AccountCachePreferences(enabled: false).save(to: preferences, scope: fixture.scope)
        let controller = LibraryIndexController(source: source, store: store, cacheRootURL: fixture.root.appending(path: "cache"), preferences: preferences)
        let gate = PartnerIndexGate(); try await source.replace(buckets: partnerIndexBuckets(partnerEnabled: true), enabled: true)
        await source.holdFreshOld(gate)
        defer { controller.suspend(); Task { await gate.close() } }
        try await withTaskCancellationHandler {
            controller.start(session: partnerIndexSession(), endpoint: partnerIndexSession().apiURL)
            let observation = Task { _ = await controller.finishBackgroundSync(kind: .refresh); await gate.operationFinished() }
            try #require(await gate.waitForEntry())
            let nextSession = partnerIndexSession(user: reason == "account" ? partnerIndexSecondOwner : partnerIndexOwner)
            let nextScope = MediaAccountScope(session: nextSession)
            let nextBuckets = try reason == "account" ? [partnerIndexRecentMonth: [partnerIndexAsset(partnerIndexSecondAsset, month: "2026-11", owner: partnerIndexSecondOwner)]] : original
            await source.activate(scope: nextScope, buckets: nextBuckets, enabled: false)
            controller.start(session: nextSession, endpoint: reason == "endpoint" ? nextSession.apiURL.appending(path: "fallback") : nextSession.apiURL)
            await gate.release()
            for _ in 0 ..< 3 {
                _ = await controller.finishBackgroundSync(kind: .refresh)
                if !controller.hasActiveSyncWork {
                    break
                }
            }
            let nextValue = try await store.snapshot(scope: nextScope); let next = try #require(nextValue)
            #expect(!next.assets.contains { $0.id == partnerIndexRemoteAsset })
            #expect(controller.acceptedPartnerTimelinePolicy?.namespace == nextScope.cacheNamespace)
            if reason == "account" {
                let oldValue = try await store.snapshot(scope: fixture.scope); let old = try #require(oldValue)
                #expect(old.generation == before.generation)
                #expect(next.assets.allSatisfy { $0.ownerID == partnerIndexSecondOwner })
            }
            await observation.value
        } onCancel: { Task { @MainActor in controller.suspend(); await gate.close() } }
    }

    /// 真Queue恢复持久running GET，先退休后fresh/证书/accept；迟到回调不可重建job，cache/export保留。
    @Test func durableRetirementRejectsLateCallbacks() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: false), enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database); let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let queued = try PartnerIndexQueueFixture(root: fixture.root.appending(path: "queue"))
        await source.useRetirement { try await queued.queue.retirePartnerTimelineIndexPass(namespace: fixture.scope.cacheNamespace) }
        try await source.replace(buckets: partnerIndexBuckets(partnerEnabled: true), enabled: true); await source.clearReads()
        _ = try await sync.synchronizeRecent(scope: fixture.scope)
        let retired = try LibraryTransferJournal.load(from: queued.journal)
        #expect(Set(retired.jobs.map(\.id)) == [queued.cacheID, queued.exportID])
        let file = queued.root.appending(path: "late-synthetic.body"); try Data("old policy response".utf8).write(to: file)
        let response = try #require(HTTPURLResponse(url: queued.old.url, statusCode: 200, httpVersion: nil, headerFields: [:]))
        await queued.queue.received(id: queued.old.id, nativeTaskID: 7, attemptID: queued.old.attemptID, transport: .foreground,
                                    response: response, fileURL: file, errorCode: nil)
        await queued.queue.completed(id: queued.old.id, nativeTaskID: 7, attemptID: queued.old.attemptID, transport: .foreground, errorCode: nil)
        let cold = try LibraryTransferJournal.load(from: queued.journal)
        #expect(Set(cold.jobs.map(\.id)) == [queued.cacheID, queued.exportID] && !FileManager.default.fileExists(atPath: file.path))
        #expect(cold.passes["index"] == nil && cold.passes["cache"] != nil && cold.passes["export"] != nil)
        let reads = await source.reads(); let retiredAt = try #require(reads.firstIndex(of: "retire")); let freshAt = try #require(reads.firstIndex(of: "fresh-summary"))
        #expect(retiredAt < freshAt)
        let snapshotValue = try await store.snapshot(scope: fixture.scope); let snapshot = try #require(snapshotValue)
        #expect(try await store.loadPartnerTimelineCertificate(scope: fixture.scope)?.generation == snapshot.generation)
    }

    /// 真journal父目录被私有普通文件阻塞时必须抛I/O错误；不能给未持久清退签发新证书或accept。
    @Test func failedRetirementCannotPrepareCertificate() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let source = try PartnerIndexSource(scope: fixture.scope, buckets: partnerIndexBuckets(partnerEnabled: false), enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database); let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        let queued = try PartnerIndexQueueFixture(root: fixture.root.appending(path: "queue"))
        // 只破坏本例Queue元数据目录；createDirectory不能覆盖普通文件，不依赖运行用户权限或原子rename实现。
        try FileManager.default.removeItem(at: queued.root); try Data("synthetic blocked directory".utf8).write(to: queued.root)
        await source.useRetirement { try await queued.queue.retirePartnerTimelineIndexPass(namespace: fixture.scope.cacheNamespace) }
        try await source.replace(buckets: partnerIndexBuckets(partnerEnabled: true), enabled: true)
        do { _ = try await sync.synchronizeRecent(scope: fixture.scope); Issue.record("Failed durable retirement must stop indexing.") }
        catch is CocoaError {}
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let afterValue = try await cold.snapshot(scope: fixture.scope); let after = try #require(afterValue)
        #expect(after.generation == before.generation && !after.assets.contains { $0.id == partnerIndexRemoteAsset })
        #expect(try await cold.loadPartnerTimelineCertificate(scope: fixture.scope)?.generation == before.generation)
    }

    /// 首屏与后续历史批分别提交；冷启动增量也只补下一批，完整UI凭据只能在最后一批发布。
    @Test func partialPolicyCheckpointContinuesAcrossBatchesAndColdRestoration() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let buckets = try partnerIndexBatchedBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store, batchSize: 2)
        let first = try await sync.synchronizeRecent(scope: fixture.scope)
        let firstCertificateValue = try await store.loadPartnerTimelineCertificate(scope: fixture.scope)
        let firstCertificate = try #require(firstCertificateValue)
        let policy = try await source.partnerTimelinePolicy(scope: fixture.scope)
        #expect(first.indexedAssetCount == 2 && first.expectedAssetCount == 8 && first.hasMoreHistory)
        #expect(first.appliedPartnerPolicy == nil)
        #expect(firstCertificate.allowsIncrementalReuse(generation: first.generation, policy: policy, scope: fixture.scope))
        #expect(!firstCertificate.matches(generation: first.generation, policy: policy, scope: fixture.scope))

        await source.clearReads()
        let second = try await sync.resumeHistorical(scope: fixture.scope)
        let secondReads = await source.reads()
        #expect(second.indexedAssetCount == 4 && second.hasMoreHistory)
        #expect(secondReads.filter { $0.hasPrefix("normal:") }.count == 2)
        #expect(!secondReads.contains("fresh-factory") && !secondReads.contains("retire"))

        let coldStore = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let coldSource = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: false)
        let coldSync = LibraryIndexSynchronizer(source: coldSource, store: coldStore, batchSize: 2)
        let resumed = try await coldSync.synchronizeRecent(scope: fixture.scope)
        let resumedReads = await coldSource.reads()
        #expect(resumed.indexedAssetCount == 6 && resumed.hasMoreHistory)
        #expect(resumedReads.filter { $0.hasPrefix("normal:") }.count == 4)
        #expect(!resumedReads.contains("normal:\(partnerIndexOldMonth)"))
        let complete = try await coldSync.resumeHistorical(scope: fixture.scope)
        let completeCertificateValue = try await coldStore.loadPartnerTimelineCertificate(scope: fixture.scope)
        let completeCertificate = try #require(completeCertificateValue)
        #expect(complete.indexedAssetCount == 8 && complete.isComplete)
        #expect(complete.appliedPartnerPolicy == policy)
        #expect(completeCertificate.matches(generation: complete.generation, policy: policy, scope: fixture.scope))
    }

    /// 旧partial无凭据时只重核已有月份并补小批，保留原完成记录及续传游标，不退回首屏或吞掉未知月份。
    @Test func legacyPartialWithoutCheckpointReverifiesAcceptedMonthsAndKeepsProgress() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let buckets = try partnerIndexBatchedBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store, batchSize: 2)
        _ = try await sync.synchronizeRecent(scope: fixture.scope)
        _ = try await sync.resumeHistorical(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        let files = await store.databaseFiles(scope: fixture.scope)
        try FileManager.default.removeItem(at: files.catalog.deletingLastPathComponent().appending(path: "partner-timeline-policy.json"))
        await source.clearReads()

        let resumed = try await sync.resumeHistorical(scope: fixture.scope)
        let afterValue = try await store.snapshot(scope: fixture.scope); let after = try #require(afterValue)
        let reads = await source.reads()
        let checkpointValue = try await store.loadPartnerTimelineCertificate(scope: fixture.scope)
        let checkpoint = try #require(checkpointValue)
        let policy = try await source.partnerTimelinePolicy(scope: fixture.scope)
        #expect(before.assets.count == 4 && resumed.indexedAssetCount == 6 && resumed.hasMoreHistory)
        #expect(Set(before.assets.map(\.id)).isSubset(of: Set(after.assets.map(\.id))))
        #expect(before.syncState.historicalCursor != after.syncState.historicalCursor)
        #expect(reads.contains("retire") && reads.filter { $0.hasPrefix("fresh:") }.count == 6)
        #expect(!reads.contains("fresh:\(partnerIndexOldMonth)"))
        #expect(checkpoint.allowsIncrementalReuse(generation: after.generation, policy: policy, scope: fixture.scope))
        #expect(!checkpoint.matches(generation: after.generation, policy: policy, scope: fixture.scope))
    }

    /// partial策略改变必须fresh重核所有复制旧月，撤销的伙伴成员不能带入新accepted；未知历史仍分批读取。
    @Test func changedPartialPolicyCannotCarryRevokedPartnerRowsIntoTheNextGeneration() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBatchedBuckets(partnerEnabled: true, recentPartner: true)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store, batchSize: 2)
        _ = try await sync.synchronizeRecent(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        #expect(before.assets.contains { $0.id == partnerIndexSecondAsset })
        let next = try partnerIndexBatchedBuckets(partnerEnabled: false)
        await source.replace(buckets: next, enabled: false)
        await source.clearReads()

        let result = try await sync.synchronizeRecent(scope: fixture.scope)
        let afterValue = try await store.snapshot(scope: fixture.scope); let after = try #require(afterValue)
        let reads = await source.reads()
        #expect(result.indexedAssetCount == 4 && result.hasMoreHistory && result.appliedPartnerPolicy == nil)
        #expect(!after.assets.contains { $0.id == partnerIndexSecondAsset || $0.ownerID == partnerIndexPartner })
        #expect(reads.contains("retire") && reads.contains("fresh:\(partnerIndexRecentMonth)") && reads.contains("fresh:2026-10-01"))
        #expect(reads.filter { $0.hasPrefix("fresh:") }.count == 4 && !reads.contains("fresh:\(partnerIndexOldMonth)"))
    }

    /// checkpoint已写但accept前中断时不能拿building代际授权旧行；冷恢复须重核旧partial后再继续。
    @Test func partialCheckpointBeforeAcceptCannotAuthorizeAnOlderGeneration() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBatchedBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store, batchSize: 2)
        _ = try await sync.synchronizeRecent(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        let changed = try partnerIndexBatchedBuckets(partnerEnabled: true, recentPartner: true)
        await source.replace(buckets: changed, enabled: true)
        do {
            _ = try await sync.synchronizeRecent(scope: fixture.scope, validateContext: {
                if let checkpoint = try await store.loadPartnerTimelineCertificate(scope: fixture.scope), checkpoint.generation != before.generation {
                    throw CancellationError()
                }
            })
            Issue.record("A staged partial checkpoint must not accept an interrupted generation.")
        } catch is CancellationError {}
        let interruptedValue = try await store.snapshot(scope: fixture.scope); let interrupted = try #require(interruptedValue)
        let stagedValue = try await store.loadPartnerTimelineCertificate(scope: fixture.scope); let staged = try #require(stagedValue)
        let policy = try await source.partnerTimelinePolicy(scope: fixture.scope)
        #expect(interrupted.generation == before.generation)
        #expect(!staged.allowsIncrementalReuse(generation: interrupted.generation, policy: policy, scope: fixture.scope))

        let coldStore = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let coldSource = PartnerIndexSource(scope: fixture.scope, buckets: changed, enabled: true)
        let recovered = try await LibraryIndexSynchronizer(source: coldSource, store: coldStore, batchSize: 2).resumeHistorical(scope: fixture.scope)
        let reads = await coldSource.reads()
        #expect(recovered.indexedAssetCount == 4 && recovered.hasMoreHistory)
        #expect(reads.contains("retire") && reads.contains("fresh:\(partnerIndexRecentMonth)"))
        #expect(!reads.contains("fresh:\(partnerIndexOldMonth)"))
    }

    /// 分批迁移/作用域变化仍拒绝半桶、重复ID和错月，失败不覆盖已接受代际、游标或其checkpoint。
    @Test(arguments: ["partial", "duplicate", "wrong-month"])
    func invalidPartialRepairKeepsTheAcceptedGenerationAndCheckpoint(_ variant: String) async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBatchedBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let diagnostics = PartnerIndexDiagnosticRecorder()
        let sync = LibraryIndexSynchronizer(source: source, store: store, batchSize: 2, failureReporter: { await diagnostics.record($0) })
        _ = try await sync.synchronizeRecent(scope: fixture.scope)
        let beforeValue = try await store.snapshot(scope: fixture.scope); let before = try #require(beforeValue)
        var next = try partnerIndexBatchedBuckets(partnerEnabled: true, recentPartner: true)
        if variant == "duplicate" {
            try next[partnerIndexRecentMonth, default: []].append(partnerIndexAsset("ffffffff-ffff-4fff-8fff-ffffffffffff", month: "2026-11"))
        }
        let member = try #require(next[partnerIndexRecentMonth]?.first)
        let broken: [TimelineAssetSummary] = if variant == "partial" {
            []
        } else if variant == "duplicate" {
            [member, member]
        } else {
            try [partnerIndexAsset(member.id, month: "2018-04", owner: member.ownerID)]
        }
        await source.replace(buckets: next, enabled: true)
        await source.overrideFreshMonth(partnerIndexRecentMonth, with: broken)
        do { _ = try await sync.synchronizeRecent(scope: fixture.scope); Issue.record("An invalid partial month must not be accepted.") }
        catch PartnerTimelinePolicyError.incompleteMonths {}
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let afterValue = try await cold.snapshot(scope: fixture.scope); let after = try #require(afterValue)
        let checkpointValue = try await cold.loadPartnerTimelineCertificate(scope: fixture.scope); let checkpoint = try #require(checkpointValue)
        let failures = await diagnostics.events(); let failure = try #require(failures.last)
        let expectedReason: LibraryIndexFailureDiagnostic.Reason = variant == "partial" ? .countMismatch : variant == "duplicate" ? .duplicateIDs : .wrongMonth
        #expect(after.generation == before.generation && after.assets.map(\.id) == before.assets.map(\.id))
        #expect(after.syncState.historicalCursor == before.syncState.historicalCursor && checkpoint.generation == before.generation)
        #expect(failures.count == 1 && failure.stage == .selectedMonth && failure.reason == expectedReason)
    }

    /// 摘要先于可重放成员更新时，使用同作用域fresh响应补齐新增媒体，不放宽完整性检查。
    @Test func shortReplayedMonthIsRecheckedOnceBeforeDeferringNewAssets() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        var changed = original
        let newID = "20000000-0000-4000-8000-000000000099"
        try changed[partnerIndexRecentMonth, default: []].append(partnerIndexAsset(newID, month: "2026-11"))
        await source.replace(buckets: changed, enabled: false)
        await source.overrideSummaryResponse(changed.map { .init(id: .init(rawValue: $0.key), assetCount: $0.value.count) })
        await source.clearReads()
        let result = try await sync.synchronizeRecent(scope: fixture.scope)
        let after = try #require(try await store.snapshot(scope: fixture.scope))
        #expect(after.assets.contains { $0.id == newID })
        #expect(result.deferredBucketReadCount == 0)
        let reads = await source.reads()
        #expect(reads.count { $0 == "fresh-factory" } == 1)
        #expect(reads.count { $0 == "fresh:\(partnerIndexRecentMonth)" } == 1)
        #expect(!reads.contains("retire"))
    }

    @Test(arguments: [false, true], [false, true])
    func shortSameMonthPublishesArrivalsAndRetainsItsIncompleteCheckpoint(_ legacy: Bool, _ overfull: Bool) async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let kept = "20000000-0000-4000-8000-000000000010"
        let omitted = "20000000-0000-4000-8000-000000000011"
        let photo = "20000000-0000-4000-8000-000000000012"
        let video = "20000000-0000-4000-8000-000000000013"
        let original = try [partnerIndexRecentMonth: [partnerIndexAsset(kept, month: "2026-11"), partnerIndexAsset(omitted, month: "2026-11")]]
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        if legacy {
            let layout = AccountStorageLayout(storageDirectory: fixture.database.deletingLastPathComponent())
            try FileManager.default.removeItem(at: layout.directory(namespace: fixture.scope.cacheNamespace).appendingPathComponent("partner-timeline-policy.json"))
        }
        let returned = try [partnerIndexAsset(kept, month: "2026-11"), partnerIndexAsset(photo, month: "2026-11"),
                            partnerIndexAsset(video, month: "2026-11", kind: .video)]
        await source.replace(buckets: [partnerIndexRecentMonth: returned], enabled: false)
        // 本例验证当前成员响应数量失配；先退休旧缓存，避免旧同数量快照遮住待测输入。
        try await source.retirePartnerTimelineIndexReads(scope: fixture.scope)
        await source.overrideSummaryResponse([.init(id: .init(rawValue: partnerIndexRecentMonth), assetCount: overfull ? 2 : 4)])
        let result = try await sync.synchronizeRecent(scope: fixture.scope)
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let snapshot = try #require(try await cold.snapshot(scope: fixture.scope))
        #expect(snapshot.assets.contains { $0.id == photo && $0.kind == .image })
        #expect(snapshot.assets.contains { $0.id == video && $0.kind == .video })
        #expect(snapshot.assets.contains { $0.id == omitted } == !legacy)
        #expect(!result.isComplete && result.deferredBucketReadCount == 1)
        let certificate = try #require(try await cold.loadPartnerTimelineCertificate(scope: fixture.scope))
        #expect(certificate.incompleteBucketKeys == [partnerIndexRecentMonth] && certificate.formatVersion == 3)

        // Once two later months exist, equal retained counts must not allow the short month
        // to drop out of ordinary prefix-two selection or be mistaken for a complete catalog.
        let next = try [partnerIndexRecentMonth: returned,
                        "2026-12-01": [partnerIndexAsset("20000000-0000-4000-8000-000000000014", month: "2026-12")],
                        "2027-01-01": [partnerIndexAsset("20000000-0000-4000-8000-000000000015", month: "2027-01")]]
        await source.replace(buckets: next, enabled: false)
        try await source.retirePartnerTimelineIndexReads(scope: fixture.scope)
        await source.overrideSummaryResponse(next.map { .init(id: .init(rawValue: $0.key), assetCount: $0.key == partnerIndexRecentMonth ? (overfull ? 2 : 4) : $0.value.count) })
        await source.clearReads()
        let pending = try await LibraryIndexSynchronizer(source: source, store: cold).synchronizeRecent(scope: fixture.scope)
        #expect(!pending.isComplete && pending.deferredBucketReadCount == 1)
        #expect(await source.reads().contains("normal:\(partnerIndexRecentMonth)"))
        await source.replace(buckets: next, enabled: false)
        let repaired = try await LibraryIndexSynchronizer(source: source, store: cold).synchronizeRecent(scope: fixture.scope)
        #expect(repaired.isComplete)
        #expect(try await cold.snapshot(scope: fixture.scope)?.assets.contains { $0.id == omitted } == false)
    }

    /// accept前中断的同策略凭据不能永久阻塞新照片；只采用fresh行，不用错误代际授权遗漏旧行。
    @Test func interruptedSamePolicyCheckpointRecoversArrivalsWithAShortHistoricalMonth() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store)
        _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
        let before = try #require(try await store.snapshot(scope: fixture.scope))
        let interrupted = try await store.beginGeneration(scope: fixture.scope)
        let policy = try await source.partnerTimelinePolicy(scope: fixture.scope)
        try await store.stagePartnerTimelineCertificate(.init(partialGeneration: interrupted, policy: policy), scope: fixture.scope)
        var changed = original
        let newID = "20000000-0000-4000-8000-000000000098"
        try changed[partnerIndexRecentMonth, default: []].append(partnerIndexAsset(newID, month: "2026-11"))
        await source.replace(buckets: changed, enabled: false)
        await source.overrideOldMonth([])
        await source.clearReads()
        let cold = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let result = try await LibraryIndexSynchronizer(source: source, store: cold).synchronizeRecent(scope: fixture.scope)
        let after = try #require(try await cold.snapshot(scope: fixture.scope))
        #expect(after.generation > before.generation && after.assets.contains { $0.id == newID })
        #expect(!after.assets.contains { $0.bucketKey == partnerIndexOldMonth })
        #expect(!result.isComplete && result.deferredBucketReadCount == 1)
        let certificate = try #require(try await cold.loadPartnerTimelineCertificate(scope: fixture.scope))
        #expect(certificate.generation == after.generation && certificate.incompleteBucketKeys == [partnerIndexOldMonth])
        let reads = await source.reads()
        #expect(reads.contains("retire") && reads.contains("fresh:\(partnerIndexOldMonth)"))
        #expect(!reads.contains("normal:\(partnerIndexOldMonth)"))
        do {
            _ = try await LibraryIndexSynchronizer(source: source, store: cold).fullSyncAndVerify(scope: fixture.scope)
            Issue.record("A fresh short month must still fail complete verification.")
        } catch PartnerTimelinePolicyError.incompleteMonths {}
    }

    @Test func certifiedPartialCatalogAcceptsNewCompleteMonthsWithoutReplacingAShortMonth() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let original = try partnerIndexBatchedBuckets(partnerEnabled: false)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: original, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let sync = LibraryIndexSynchronizer(source: source, store: store, batchSize: 2)
        _ = try await sync.synchronizeRecent(scope: fixture.scope)
        let before = try #require(try await store.snapshot(scope: fixture.scope))
        var changed = original
        let newID = "20000000-0000-4000-8000-000000000001"
        try changed[partnerIndexRecentMonth, default: []].append(partnerIndexAsset(newID, month: "2026-11"))
        await source.replace(buckets: changed, enabled: false)
        try await source.retirePartnerTimelineIndexReads(scope: fixture.scope)
        let summaries = changed.keys.sorted().map {
            TimelineBucketSummary(id: .init(rawValue: $0), assetCount: changed[$0]!.count + ($0 == "2026-10-01" ? 1 : 0))
        }
        await source.overrideSummaryResponse(summaries)
        let result = try await sync.synchronizeRecent(scope: fixture.scope)
        let after = try #require(try await store.snapshot(scope: fixture.scope))
        #expect(after.generation > before.generation)
        #expect(after.assets.contains { $0.id == newID })
        #expect(after.assets.filter { $0.bucketKey == "2026-10-01" } == before.assets.filter { $0.bucketKey == "2026-10-01" })
        #expect(result.deferredBucketReadCount == 1 && result.hasPendingBucketChanges && !result.isComplete)
        let certificate = try #require(try await store.loadPartnerTimelineCertificate(scope: fixture.scope))
        let policy = try await source.partnerTimelinePolicy(scope: fixture.scope)
        #expect(certificate.allowsIncrementalReuse(generation: after.generation, policy: policy, scope: fixture.scope))
        #expect(!certificate.matches(generation: after.generation, policy: policy, scope: fixture.scope))
        do {
            _ = try await sync.fullSyncAndVerify(scope: fixture.scope)
            Issue.record("Explicit full verification must still reject a short month.")
        } catch PartnerTimelinePolicyError.incompleteMonths {}
        #expect(try await store.snapshot(scope: fixture.scope)?.generation == after.generation)
    }

    /// v1完整证书仍可读；v2只有明确acceptedMonths字段才能作为partial作用域凭据，永远不变成整库成功。
    @Test func partialCheckpointDoesNotMasqueradeAsACompleteOrLegacyCertificate() throws {
        let scope = MediaAccountScope(session: partnerIndexSession())
        let policy = try PartnerTimelinePolicy(scope: scope, incoming: [])
        let complete = PartnerTimelineCertificate(generation: 7, policy: policy)
        let decodedComplete = try JSONDecoder().decode(PartnerTimelineCertificate.self, from: JSONEncoder().encode(complete))
        #expect(decodedComplete.matches(generation: 7, policy: policy, scope: scope))
        let partial = PartnerTimelineCertificate(partialGeneration: 7, policy: policy)
        let decodedPartial = try JSONDecoder().decode(PartnerTimelineCertificate.self, from: JSONEncoder().encode(partial))
        #expect(decodedPartial.allowsIncrementalReuse(generation: 7, policy: policy, scope: scope))
        #expect(!decodedPartial.matches(generation: 7, policy: policy, scope: scope))
        #expect(!decodedPartial.allowsIncrementalReuse(generation: 8, policy: policy, scope: scope))
        let value = try JSONSerialization.jsonObject(with: JSONEncoder().encode(complete))
        var missingCoverage = try #require(value as? [String: Any]); missingCoverage["formatVersion"] = 2
        let invalid = try JSONDecoder().decode(PartnerTimelineCertificate.self, from: JSONSerialization.data(withJSONObject: missingCoverage))
        #expect(!invalid.validates(scope: scope))
    }

    /// 每月分别完整但跨月复用同一ID时，匿名诊断须定位merge门，不能误报网络或某个半桶。
    @Test func duplicateAcrossCompleteMonthsReportsOnlyAggregateMergeFailure() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        var buckets = try partnerIndexBatchedBuckets(partnerEnabled: false)
        let latest = try #require(buckets[partnerIndexRecentMonth]?.first)
        buckets[partnerIndexOldMonth] = try [partnerIndexAsset(latest.id, month: "2019-06")]
        let source = PartnerIndexSource(scope: fixture.scope, buckets: buckets, enabled: false)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let diagnostics = PartnerIndexDiagnosticRecorder()
        let sync = LibraryIndexSynchronizer(source: source, store: store, failureReporter: { await diagnostics.record($0) })
        do { _ = try await sync.fullSyncAndVerify(scope: fixture.scope); Issue.record("Cross-month duplicate IDs must not be accepted.") }
        catch PartnerTimelinePolicyError.incompleteMonths {}
        let failures = await diagnostics.events(); let failure = try #require(failures.last)
        #expect(failures.count == 1 && failure.stage == .mergedCatalog && failure.reason == .duplicateIDs)
        #expect(failure.expectedCount == 8 && failure.actualCount == 8 && failure.uniqueIDCount == 7)
    }

    /// 重复summary会夸大整库预期但每月成员仍完整；最终门诊断必须与月份门分开，不accept伪完整目录。
    @Test func invalidSummaryTotalReportsOnlyAggregateFinalFailure() async throws {
        let fixture = try PartnerIndexFixture(); defer { fixture.cleanup() }
        let member = try partnerIndexAsset(partnerIndexOwnAsset, month: "2026-11")
        let source = PartnerIndexSource(scope: fixture.scope, buckets: [partnerIndexRecentMonth: [member]], enabled: false)
        let summary = TimelineBucketSummary(id: .init(rawValue: partnerIndexRecentMonth), assetCount: 1)
        await source.overrideSummaryResponse([summary, summary])
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let diagnostics = PartnerIndexDiagnosticRecorder()
        let sync = LibraryIndexSynchronizer(source: source, store: store, failureReporter: { await diagnostics.record($0) })
        do { _ = try await sync.fullSyncAndVerify(scope: fixture.scope); Issue.record("An inconsistent final total must not be accepted.") }
        catch PartnerTimelinePolicyError.incompleteMonths {}
        let failures = await diagnostics.events(); let failure = try #require(failures.last)
        #expect(failures.count == 1 && failure.stage == .finalCatalog && failure.reason == .countMismatch)
        #expect(failure.expectedCount == 2 && failure.actualCount == 1 && failure.mismatchedBucketCount == 0)
    }
}

/// 注入回归只存合成的固定分类/整数，不调用生产文件sink或真实Application Support。
private actor PartnerIndexDiagnosticRecorder {
    private var captured: [LibraryIndexFailureDiagnostic] = []
    func record(_ event: LibraryIndexFailureDiagnostic) {
        captured.append(event)
    }

    func events() -> [LibraryIndexFailureDiagnostic] {
        captured
    }
}

private nonisolated let partnerIndexOwner = "11111111-1111-4111-8111-111111111111"
private nonisolated let partnerIndexPartner = "22222222-2222-4222-8222-222222222222"
private nonisolated let partnerIndexSecondOwner = "77777777-7777-4777-8777-777777777777"
private nonisolated let partnerIndexOwnAsset = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
private nonisolated let partnerIndexRemoteAsset = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
private nonisolated let partnerIndexSecondAsset = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
private nonisolated let partnerIndexRecentMonth = "2026-11-01"
private nonisolated let partnerIndexOldMonth = "2019-06-01"

/// month为独立UTC年月，id/owner为合成身份；静态无stack照片只提供索引元数据，不读图片或Photos。
private nonisolated func partnerIndexAsset(_ id: String, month: String, owner: String = partnerIndexOwner, kind: TimelineMediaKind = .image) throws -> TimelineAssetSummary {
    let formatter = ISO8601DateFormatter(); formatter.formatOptions = [.withInternetDateTime]
    let date = try #require(formatter.date(from: "\(month)-10T12:00:00Z"))
    return .init(id: id, ownerID: owner, capturedAt: date, uploadedAt: Date(timeIntervalSince1970: 1_800_000_000),
                 localOffsetHours: 0, mediaKind: kind, durationMilliseconds: kind == .video ? 3000 : nil, aspectRatio: 4.0 / 3.0,
                 isFavorite: false, visibility: .timeline, livePhotoVideoID: nil, stack: nil, projectionType: nil,
                 thumbhash: nil, thumbnailRevision: Date(timeIntervalSince1970: 1_800_000_000))
}

/// 三个月保证2019旧月在正常prefix2以外；开关只替换旧月的一个ID/owner，总数故意完全相同。
private nonisolated func partnerIndexBuckets(partnerEnabled: Bool) throws -> [String: [TimelineAssetSummary]] {
    try [partnerIndexRecentMonth: [partnerIndexAsset("dddddddd-dddd-4ddd-8ddd-dddddddddddd", month: "2026-11")],
         "2026-10-01": [partnerIndexAsset("eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee", month: "2026-10")],
         partnerIndexOldMonth: [partnerIndexAsset(partnerEnabled ? partnerIndexRemoteAsset : partnerIndexOwnAsset, month: "2019-06", owner: partnerEnabled ? partnerIndexPartner : partnerIndexOwner)]]
}

/// 八个月保证首屏、热续批、冷恢复和最后完整accept互不重叠；全部是独立合成单张月份。
private nonisolated func partnerIndexBatchedBuckets(partnerEnabled: Bool, recentPartner: Bool = false) throws -> [String: [TimelineAssetSummary]] {
    var values = try partnerIndexBuckets(partnerEnabled: partnerEnabled)
    for (month, id) in [("2026-09", "10000000-0000-4000-8000-000000000001"),
                        ("2026-08", "10000000-0000-4000-8000-000000000002"),
                        ("2026-07", "10000000-0000-4000-8000-000000000003"),
                        ("2026-06", "10000000-0000-4000-8000-000000000004"),
                        ("2026-05", "10000000-0000-4000-8000-000000000005")]
    {
        values["\(month)-01"] = try [partnerIndexAsset(id, month: month)]
    }
    if recentPartner {
        values[partnerIndexRecentMonth] = try [partnerIndexAsset(partnerIndexSecondAsset, month: "2026-11", owner: partnerIndexPartner)]
    }
    return values
}

/// 固定.invalid账号仅用于scope和原索引Controller，不触达网络/Keychain。
private nonisolated func partnerIndexSession(user: String = partnerIndexOwner) -> AccountSession {
    .init(apiURL: URL(string: "https://partner-index.invalid/api")!, accessToken: "synthetic-partner-token", userID: user,
          userEmail: "synthetic@example.invalid", name: "Synthetic", isAdmin: false, serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil))
}

/// 每例只拥有自己的SQLite及账号目录；冷恢复使用新的store/source对象，不从热内存返回证书。
private nonisolated struct PartnerIndexFixture: Sendable {
    let root: URL
    let database: URL
    let scope = MediaAccountScope(session: partnerIndexSession())
    /// 只建立本例随机子目录，不复用真实索引或缓存目录。
    init() throws {
        root = FileManager.default.temporaryDirectory.appending(path: "PartnerPolicy-\(UUID().uuidString)", directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true); database = root.appending(path: "index.sqlite3")
    }

    /// 只移除本例私有临时目录，不操作真实账号或现存索引。
    func cleanup() {
        try? FileManager.default.removeItem(at: root)
    }
}

/// 通过原journal领域方法建立隔离旧传输，不碰私有Queue映射、真实native会话或网络。
private nonisolated struct PartnerIndexQueueFixture: Sendable {
    let root: URL
    let journal: URL
    let old: LibraryTransferJournal.Job
    let cacheID: UUID
    let exportID: UUID
    let queue: LibraryTransferQueue

    /// root由本例所有；三类任务由同一合成owner正常创建并原子持久化，旧index记录用于递送迟到回调。
    init(root: URL) throws {
        self.root = root; journal = root.appending(path: "journal.json")
        let session = partnerIndexSession(); let owner = LibraryTransferOwner(session: session, endpoint: session.apiURL)
        var value = LibraryTransferJournal(); _ = value.activate(owner)
        var old = try value.job(url: session.apiURL.appending(path: "timeline/buckets"), kind: .index, owner: owner)
        old.state = .running; old.nativeTaskID = 7; old.attemptID = UUID(); old.transport = .foreground; value.update(old); self.old = old
        cacheID = try value.job(url: session.apiURL.appending(path: "assets/synthetic/thumbnail"), kind: .thumbnail, owner: owner).id
        exportID = try value.job(url: session.apiURL.appending(path: "assets/synthetic/original"), kind: .export, owner: owner).id
        try value.save(to: journal); queue = LibraryTransferQueue(rootURL: root, nativeTasksProvider: { [] })
    }
}

/// 严格区分普通缓存与fresh端口；真实退休端口会更新合成缓存，正例不能靠普通reader误读新数据通过。
private actor PartnerIndexSource: TimelineReading, ManagementTimelineProviding, PartnerTimelinePolicyReading {
    private var scope: MediaAccountScope
    private var buckets: [String: [TimelineAssetSummary]]
    private var cached: [String: [TimelineAssetSummary]]
    private var enabled: Bool?
    private var overrides: [String: [TimelineAssetSummary]] = [:]
    private var summaryOverride: [TimelineBucketSummary]?
    private var captured: [String] = []
    private var generation = 0
    private var normalGate: PartnerIndexGate?
    private var freshGate: PartnerIndexGate?
    private var retirement: (@Sendable () async throws -> Void)?

    /// 初始化远端与旧缓存为同一快照；后续replace只改远端，必须调用真实退休端口才清旧缓存。
    init(scope: MediaAccountScope, buckets: [String: [TimelineAssetSummary]], enabled: Bool) {
        self.scope = scope; self.buckets = buckets; cached = buckets; self.enabled = enabled
    }

    /// 模拟服务端单向偏好/成员改变，保持旧缓存不变，供同计数回归。
    func replace(buckets: [String: [TimelineAssetSummary]], enabled: Bool) {
        self.buckets = buckets; self.enabled = enabled; overrides = [:]; summaryOverride = nil
    }

    /// 只破坏fresh成员响应，summary仍来自正确远端数量，不能让坏输入自己修正预期。
    func overrideOldMonth(_ values: [TimelineAssetSummary]) {
        overrides[partnerIndexOldMonth] = values
    }

    /// 独立破坏本轮指定fresh月的payload，预期数量仍由真实合成远端字典计算。
    func overrideFreshMonth(_ month: String, with values: [TimelineAssetSummary]) {
        overrides[month] = values
    }

    /// 单独控制错误摘要输入，成员payload仍由独立合成远端字典提供。
    func overrideSummaryResponse(_ values: [TimelineBucketSummary]) {
        summaryOverride = values
    }

    /// 缺字段必须保持未知，每轮都不可凭证书计数复用。
    func makePreferenceUnknown() {
        enabled = nil
    }

    /// 真实账户/端点退休使旧factory失效，并替换新scope的实际远端/缓存资料。
    func activate(scope: MediaAccountScope, buckets: [String: [TimelineAssetSummary]], enabled: Bool) {
        generation += 1; self.scope = scope; self.buckets = buckets; cached = buckets; self.enabled = enabled; overrides = [:]
    }

    /// 设置普通最新月的非合作实际门闩；不通过sleep伪造在途状态。
    func holdNormalNewest(_ gate: PartnerIndexGate) {
        normalGate = gate
    }

    /// 设置fresh旧月的实际门闩，供取消/路由与账号退休测试。
    func holdFreshOld(_ gate: PartnerIndexGate) {
        freshGate = gate
    }

    /// 返回读取顺序，便于独立证明退休早于fresh而非仅比最终值。
    func reads() -> [String] {
        captured
    }

    /// 清理仅测试端口日志，不修改任何被测目录或凭据。
    func clearReads() {
        captured = []
    }

    /// 测试可连接真Queue退休端口，只替换依赖来源，不替换同步器/证书或accept逻辑。
    func useRetirement(_ operation: @escaping @Sendable () async throws -> Void) {
        retirement = operation
    }

    /// 返回真实服务端策略，检查scope；没有媒体或HTTP写入端口。
    func partnerTimelinePolicy(scope: MediaAccountScope) throws -> PartnerTimelinePolicy {
        guard scope == self.scope else { throw CancellationError() }; captured.append("policy")
        return try .init(scope: scope, incoming: [.init(id: partnerIndexPartner, name: "Synthetic partner", email: nil, inTimeline: enabled)])
    }

    /// 保留产品端口语义：先退休旧GET，再让之后普通缓存读取属于新scope，原factory由独立代际保护。
    func retirePartnerTimelineIndexReads(scope: MediaAccountScope) async throws {
        guard scope == self.scope else { throw CancellationError() }
        let owner = generation; try await retirement?()
        guard owner == generation, scope == self.scope else { throw CancellationError() }; captured.append("retire"); cached = buckets
    }

    /// 普通端口只返回当前缓存，完整query仍须包含官方withPartners语义。
    func bucketSummaries(query: TimelineQuery) throws -> [TimelineBucketSummary] {
        try requireQuery(query); captured.append("normal-summary"); return summaryOverride ?? summaries(cached)
    }

    /// 普通响应在入门之前捕获，之后远端变化不能把它伪装成新policy数据。
    func assets(in bucketID: TimelineBucketID, query: TimelineQuery) async throws -> [TimelineAssetSummary] {
        try requireQuery(query); captured.append("normal:\(bucketID.rawValue)"); let values = cached[bucketID.rawValue, default: []]
        let owner = generation
        if bucketID.rawValue == partnerIndexRecentMonth, let gate = normalGate {
            normalGate = nil; await gate.enterAndWait()
        }
        guard owner == generation else { throw CancellationError() }; return values
    }

    /// 测试不生成回忆，避免任何间接插入照片的替代路径。
    func memories() -> [TimelineMemorySummary] {
        []
    }

    /// factory必须记录并绑定当前代际，不能将普通reader直接返回冒充fresh。
    func managementTimelineReader() -> any TimelineReading {
        captured.append("fresh-factory"); return Fresh(source: self, owner: generation)
    }

    /// fresh摘要来自当前真实服务端字典，不受错误payload覆盖影响。
    private func freshSummaries(_ query: TimelineQuery, owner: Int) throws -> [TimelineBucketSummary] {
        try requireQuery(query); guard owner == generation else { throw CancellationError() }; captured.append("fresh-summary"); return summaryOverride ?? summaries(buckets)
    }

    /// fresh响应也在门前捕获，并在门后检查factory代际；故意不合作Task取消以验证同步器自身门禁。
    private func freshAssets(_ bucket: TimelineBucketID, query: TimelineQuery, owner: Int) async throws -> [TimelineAssetSummary] {
        try requireQuery(query); guard owner == generation else { throw CancellationError() }; captured.append("fresh:\(bucket.rawValue)")
        let values = overrides[bucket.rawValue] ?? buckets[bucket.rawValue, default: []]
        if bucket.rawValue == partnerIndexOldMonth, let gate = freshGate {
            freshGate = nil; await gate.enterAndWait()
        }
        guard owner == generation else { throw CancellationError() }; return values
    }

    /// query必须是索引已有默认范围，不改变收藏/归档/stack或借搜索旁路补成员。
    private func requireQuery(_ query: TimelineQuery) throws {
        guard query.albumID == nil, query.userID == nil, query.includesPartners, !query.includesTrashed,
              !query.includesStacks, query.visibility == .timeline, query.isFavorite == nil else { throw URLError(.badURL) }
    }

    /// 数量由独立服务端字典确定，不使用被测accepted结果生成预期。
    private func summaries(_ values: [String: [TimelineAssetSummary]]) -> [TimelineBucketSummary] {
        values.map { .init(id: .init(rawValue: $0.key), assetCount: $0.value.count) }
    }

    /// 只把fresh调用转回有代际检查的源actor；所有值仍来自合成HTTP/元数据边界。
    private nonisolated struct Fresh: TimelineReading {
        let source: PartnerIndexSource; let owner: Int
        /// query原样交给当前factory代际的服务端摘要端口。
        func bucketSummaries(query: TimelineQuery) async throws -> [TimelineBucketSummary] {
            try await source.freshSummaries(query, owner: owner)
        }

        /// bucketID/query不变，真实源检查代际前后及完整payload。
        func assets(in bucketID: TimelineBucketID, query: TimelineQuery) async throws -> [TimelineAssetSummary] {
            try await source.freshAssets(bucketID, query: query, owner: owner)
        }

        /// 空回忆不会为被测索引补造任何媒体。
        func memories() -> [TimelineMemorySummary] {
            []
        }
    }
}

/// 有限真实入场/释放门；结束/超时清理也唤醒观察者，不以时间流逝作为请求已进入的证明。
private actor PartnerIndexGate {
    private var entered = false
    private var closed = false
    private var released = false
    private var held: CheckedContinuation<Void, Never>?
    private var observer: CheckedContinuation<Bool, Never>?
    /// 实际读到达后才唤醒观察者，早释放/清理均不会遗留不可达等待。
    func enterAndWait() async {
        guard !closed else { return }; entered = true; observer?.resume(returning: true); observer = nil
        if !released {
            await withCheckedContinuation { held = $0 }
        }
    }

    /// true代表业务读取确实入场；业务先结束或清理时false，禁止靠sleep推测。
    func waitForEntry() async -> Bool {
        if entered {
            return true
        }; if closed {
            return false
        }; return await withCheckedContinuation { observer = $0 }
    }

    /// 操作若提前失败也唤醒观察者，不等待整分钟超时才发现路径未达到。
    func operationFinished() {
        if !entered {
            closed = true; observer?.resume(returning: false); observer = nil
        }
    }

    /// 明确释放一次当前读取，重复释放安全且早释放会被记录。
    func release() {
        released = true; held?.resume(); held = nil
    }

    /// 失败/取消清理同时释放读者与观察者。
    func close() {
        closed = true; observer?.resume(returning: false); observer = nil; release()
    }
}

extension PartnerTimelineIndexTests {
    @Test @MainActor func sharedMetadataRequiresCurrentAlbumAndAcceptedTimeline() async throws {
        let fixture = try PartnerIndexFixture()
        defer { fixture.cleanup() }
        let scope = fixture.scope
        let buckets = try partnerIndexBuckets(partnerEnabled: true)
        let source = PartnerIndexSource(scope: scope, buckets: buckets, enabled: true)
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        _ = try await LibraryIndexSynchronizer(source: source, store: store).fullSyncAndVerify(scope: scope)
        let ids = [partnerIndexRemoteAsset]
        let person = UUID().uuidString.lowercased()
        let row = SharedIndexItem(id: ids[0], owner: partnerIndexPartner, latitude: 23, longitude: 110,
                                  city: "Sample", state: nil, country: nil, make: nil, model: nil, lensModel: nil,
                                  people: [person], themes: ["lake", "private"])
        try await store.saveSharedIndex([row], requested: ids, scope: scope)
        #expect(try await store.libraryMapPoints(scope: scope).isEmpty)
        let album = try #require(try await PreviewAlbumReader().albums().first)
        let bucket = TimelineBucketID(rawValue: partnerIndexOldMonth)
        let members = try #require(buckets[partnerIndexOldMonth])
        let catalog = AlbumCatalog(summaries: [.init(id: bucket, assetCount: 1)], assetsByBucket: [bucket: members],
                                   revision: album.catalogRevision, fetchedAt: .now)
        try await store.saveAlbumList([album], scope: scope)
        try await store.saveAlbumCatalog(catalog, scope: scope, albumID: album.id)
        #expect(try await store.sharedMemberIDs(scope: scope) == ids)
        try await store.saveSharedIndex([row], requested: ids, scope: scope)
        #expect(try await store.libraryMapPoints(scope: scope).map(\.id) == ids)
        #expect(try await store.indexedPersonAssets(person, scope: scope).map(\.id) == ids)
        #expect(try await store.sharedThemes(scope: scope, detail: nil).count == 1)
        #expect(try await store.acceptedAssets(ids, scope: scope).isEmpty)
        let search = LocalSearchIndex(directory: fixture.root.appending(path: "Accounts"))
        let permit = LocalMediaSavePermit(), run = UUID()
        try await search.begin(scope: scope, run: run, permit: permit)
        for part in LocalSearchIndexSource.allCases { try await search.acceptSource(part, run: run) }
        _ = try await search.publish(run: run)
        var query = NativeSearchQuery()
        query.city = "Sample"
        query.personIDs = [person]
        let page = try await search.search(query, continuation: nil, scope: scope, permit: permit)
        #expect(page.assets.map(\.id) == ids)
        try await store.saveAlbumList([], scope: scope)
        #expect(try await store.libraryMapPoints(scope: scope).isEmpty)
        #expect(try await store.indexedPersonAssets(person, scope: scope).isEmpty)
        #expect(try await store.sharedThemes(scope: scope, detail: nil).isEmpty)
        #expect(try await search.search(query, continuation: nil, scope: scope, permit: permit).assets.isEmpty)
    }
}

extension PartnerTimelineIndexTests {
    @Test @MainActor func independentPartnerAccessSurvivesEmptyAlbumList() async throws {
        let fixture = try PartnerIndexFixture()
        defer { fixture.cleanup() }
        let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
        let source = PartnerIndexSource(scope: fixture.scope, buckets: try partnerIndexBuckets(partnerEnabled: true), enabled: true)
        _ = try await LibraryIndexSynchronizer(source: source, store: store).fullSyncAndVerify(scope: fixture.scope)
        try await store.saveAlbumList([], scope: fixture.scope)
        #expect(try await store.sharedTimelineChanges(scope: fixture.scope).isEmpty)
    }

    @Test @MainActor func equalCountSharedReplacementRepairsColdAndOpeningTimeline() async throws {
        for opening in [false, true] {
            let fixture = try PartnerIndexFixture()
            defer { fixture.cleanup() }
            let scope = fixture.scope
            let store = SQLiteLibraryIndexStore(databaseURL: fixture.database)
            var buckets = try partnerIndexBuckets(partnerEnabled: true)
            let source = PartnerIndexSource(scope: scope, buckets: buckets, enabled: false)
            let sync = LibraryIndexSynchronizer(source: source, store: store, batchSize: 2)
            let partial = try await sync.synchronizeRecent(scope: scope)
            #expect(partial.hasMoreHistory)
            let album = try #require(try await PreviewAlbumReader().albums().first)
            try await store.saveAlbumList([album], scope: scope)
            let id = UUID().uuidString.lowercased()
            let replacement = try partnerIndexAsset(id, month: "2019-06", owner: partnerIndexPartner)
            buckets[partnerIndexOldMonth] = [replacement]
            let bucket = TimelineBucketID(rawValue: partnerIndexOldMonth)
            let catalog = AlbumCatalog(summaries: [.init(id: bucket, assetCount: 1)], assetsByBucket: [bucket: [replacement]],
                                       revision: album.catalogRevision, fetchedAt: .now)
            try await store.saveAlbumCatalog(catalog, scope: scope, albumID: album.id)
            let item = SharedIndexItem(id: id, owner: partnerIndexPartner, latitude: nil, longitude: nil,
                                       city: nil, state: nil, country: nil, make: nil, model: nil, lensModel: nil,
                                       people: nil, themes: nil)
            try await store.saveSharedIndex([item], requested: [id], scope: scope)
            #expect(try await store.sharedTimelineChanges(scope: scope).isEmpty)
            _ = try await sync.fullSyncAndVerify(scope: scope)
            await source.replace(buckets: buckets, enabled: false)
            await source.clearReads()
            #expect(try await store.sharedTimelineChanges(scope: scope) == ["2019-06"])
            let state = try await store.syncState(scope: scope)
            _ = try await sync.synchronizeRecent(scope: scope, openingState: opening ? state : nil)
            let snapshot = try #require(await store.snapshot(scope: scope))
            #expect(snapshot.assets.filter { $0.bucketKey == partnerIndexOldMonth }.map(\.id) == [id])
            #expect(await source.reads().contains("fresh:" + partnerIndexOldMonth))
            #expect(try await store.sharedTimelineChanges(scope: scope).isEmpty)
            try await store.saveAlbumList([], scope: scope)
            #expect(try await store.sharedTimelineChanges(scope: scope) == ["2019-06"])
        }
    }
}
