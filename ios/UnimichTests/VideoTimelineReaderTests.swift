import Foundation
import Testing
@testable import Unimich

@Suite("Video-only timeline")
struct VideoTimelineReaderTests {
    @Test func pinchGroupsEntireVideoLibraryOneLevelAtATime() {
        #expect(TimelineLibraryRange.all.next(for: .coarser) == .day)
        #expect(TimelineLibraryRange.day.next(for: .coarser) == .week)
        #expect(TimelineLibraryRange.week.next(for: .coarser) == .month)
        #expect(TimelineLibraryRange.month.next(for: .coarser) == .year)
        #expect(TimelineLibraryRange.year.next(for: .coarser) == nil)
        #expect(TimelineLibraryRange.year.next(for: .finer) == .month)
        #expect(TimelineLibraryRange.day.next(for: .finer) == .all)
        #expect(TimelineLibraryRange.all.next(for: .finer) == nil)
    }

    @Test func pinchTraversesAssetLayoutsBeforeDateGroups() throws {
        var selection = TimelinePresentationSelection(range: .all, assetLayout: .square)

        selection = try #require(TimelinePresentationLadder.selection(after: .coarser, from: selection))
        #expect(selection == .init(range: .all, assetLayout: .naturalAspect))
        selection = try #require(TimelinePresentationLadder.selection(after: .coarser, from: selection))
        #expect(selection == .init(range: .day, assetLayout: .naturalAspect))
        selection = try #require(TimelinePresentationLadder.selection(after: .finer, from: selection))
        #expect(selection == .init(range: .all, assetLayout: .naturalAspect))
        selection = try #require(TimelinePresentationLadder.selection(after: .finer, from: selection))
        #expect(selection == .init(range: .all, assetLayout: .square))
        #expect(TimelinePresentationLadder.selection(after: .finer, from: selection) == nil)
    }

    @Test func groupsAllSearchPagesIntoMonthsWithoutDuplicates() async throws {
        let reader = VideoTimelineReader(source: VideoPageFixture())
        let summaries = try await reader.bucketSummaries(query: .init())
        #expect(summaries.map(\.id.rawValue) == ["2026-10-01", "2026-09-01"])
        #expect(summaries.map(\.assetCount) == [2, 1])
        let completeAssets = await reader.completeCatalogAssets()
        #expect(completeAssets.values.flatMap(\.self).count == 3)
        let october = try await reader.assets(
            in: TimelineBucketID(rawValue: "2026-10-01"), query: .init()
        )
        #expect(october.map(\.id) == ["newest", "older"])
        #expect(try await reader.memories().isEmpty)
    }

    @Test @MainActor func completeVideoSearchSeedsStableDayAndWeekCatalogs() async {
        let store = PhotosTimelineStore(reader: VideoTimelineReader(source: VideoPageFixture()))

        await store.load()

        let days = store.groupedCatalog(for: .day)
        let weeks = store.groupedCatalog(for: .week)
        #expect(days.entries.count == 3)
        #expect(days.loadedBucketIDs == Set(store.bucketSummaries.map(\.id)))
        #expect(!days.hasMoreOlderHistory)
        #expect(!weeks.entries.isEmpty)
        #expect(!weeks.hasMoreOlderHistory)
    }

    @Test @MainActor func acceptedIndexPublicationAvoidsDuplicateRemoteVideoCatalogRefresh() async {
        let source = VideoRefreshCountingFixture()
        let bucketID = TimelineBucketID(rawValue: "2026-10-01")
        let date = Date(timeIntervalSince1970: 1)
        let asset = TimelineAssetSummary(
            id: "indexed-video",
            ownerID: "owner",
            capturedAt: date,
            uploadedAt: date,
            localOffsetHours: 0,
            mediaKind: .video,
            durationMilliseconds: 1000,
            aspectRatio: 1,
            isFavorite: false,
            visibility: .timeline,
            livePhotoVideoID: nil,
            stack: nil,
            projectionType: nil,
            thumbhash: nil,
            thumbnailRevision: date
        )
        let store = PhotosTimelineStore(
            reader: VideoTimelineReader(source: source),
            persistentRefreshPolicy: .acceptedIndexPublication
        )
        store.bootstrap(.init(
            generation: 1,
            summaries: [.init(id: bucketID, assetCount: 1)],
            assetsByBucket: [bucketID: [asset]],
            groupedCatalogs: .init(),
            isComplete: true
        ))

        store.routeDidChange(isReachable: true)

        await source.waitUntilMemoryRequested()
        #expect(await source.memoryRequestCount == 1)
        #expect(await source.videoRequestCount == 0)
        #expect(store.sections.first?.assets.map(\.id) == ["indexed-video"])

        var discoveries = 0
        store.indexedGridRefreshRequested = { discoveries += 1 }
        store.routeDidChange(isReachable: false)
        await store.refreshFromGrid()
        #expect(discoveries == 1)
        #expect(await source.videoRequestCount == 0)
        #expect(store.refreshState == .idle)

        var extensions = 0
        var fullLoads = 0
        store.olderWindowRequested = { extensions += 1 }
        store.openingHistoryRequested = { fullLoads += 1 }
        store.bootstrap(.init(
            generation: 2,
            summaries: [.init(id: bucketID, assetCount: 1)],
            assetsByBucket: [bucketID: [asset]],
            groupedCatalogs: .init(),
            isComplete: true
        ), openingWindow: true)
        await store.refreshFromGrid()
        #expect(extensions == 1)
        #expect(fullLoads == 0)
        #expect(discoveries == 1)
        #expect(await source.videoRequestCount == 0)

        let emptySource = VideoRefreshCountingFixture()
        let emptyStore = PhotosTimelineStore(
            reader: VideoTimelineReader(source: emptySource),
            persistentRefreshPolicy: .acceptedIndexPublication
        )
        emptyStore.bootstrap(.init(
            generation: 1,
            summaries: [],
            assetsByBucket: [:],
            groupedCatalogs: .init(),
            isComplete: true
        ))

        emptyStore.routeDidChange(isReachable: true)

        await emptySource.waitUntilMemoryRequested()
        #expect(await emptySource.videoRequestCount == 0)
        #expect(emptyStore.loadState == .empty)
    }

    @Test @MainActor func deviceVideosArrivingFirstStillAllowCloudPaging() async throws {
        let source = VideoPageFixture()
        let page = try await source.videos(cursor: nil)
        var local = page.assets[0]
        local.deviceIdentity = .init(localID: "synthetic", modifiedAt: local.capturedAt)
        let remote = page.assets[1]
        let bucket = TimelineBucketID(rawValue: "2026-09-01")
        let store = PhotosTimelineStore(reader: VideoTimelineReader(source: source), persistentRefreshPolicy: .acceptedIndexPublication)
        store.updateDeviceAssets([local])
        for _ in 0 ..< 100 where store.loadState != .loaded {
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(store.loadState == .loaded)
        #expect(store.needsVideoOpening)
        store.bootstrap(.init(generation: 3, summaries: [.init(id: bucket, assetCount: 1)],
                              assetsByBucket: [bucket: [remote]], groupedCatalogs: .init(), isComplete: false), openingWindow: true)
        #expect(!store.needsVideoOpening)
        store.updateDeviceAssets([local])
        for _ in 0 ..< 100 where store.semanticAssetsSnapshot().count != 2 {
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(Set(store.semanticAssetsSnapshot().map(\.id)) == [local.id, remote.id])
        #expect(store.isOpeningWindow)
        store.updateDeviceAssets([])
        #expect(store.semanticAssetsSnapshot().map(\.id) == [remote.id])
        var pages = 0
        store.olderWindowRequested = { pages += 1 }
        await store.loadOlderSemanticPage()
        #expect(pages == 1)
        store.reset()
        #expect(store.needsVideoOpening)
        store.bootstrap(.init(generation: 4, summaries: [], assetsByBucket: [:], groupedCatalogs: .init(), isComplete: true))
        #expect(!store.needsVideoOpening)
    }

    @Test @MainActor func videoRefreshWaitsForRouteWithVisibleCatalog() async throws {
        let source = VideoPageFixture()
        let store = PhotosTimelineStore(reader: VideoTimelineReader(source: source))
        await store.load()
        let original = store.bucketSummaries
        #expect(!original.isEmpty)
        await source.failNext(.invalidResponse)
        await store.refreshFromGrid()
        guard case .failed = store.refreshState else {
            Issue.record("Invalid video responses must remain visible")
            return
        }
        await source.failNext(.routeUnavailable)
        await store.refreshFromGrid()
        #expect(store.refreshState == .idle)
        #expect(store.bucketSummaries == original)
        store.routeDidChange(isReachable: false)
        #expect(await source.starts == 3)
        store.routeDidChange(isReachable: true)
        for _ in 0 ..< 100 where await source.starts < 4 {
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(await source.starts == 4)
    }

    @Test func memoryStacksKeepEveryVideoAndExcludeOtherMedia() async throws {
        let reader = VideoTimelineReader(source: VideoMemoryFixture())
        let memories = try await reader.memories()

        #expect(memories.map(\.id) == ["memory"])
        #expect(memories[0].assets.map(\.id) == ["video-1", "video-2"])
    }
}

private actor VideoRefreshCountingFixture: VideoReading {
    private(set) var videoRequestCount = 0
    private(set) var memoryRequestCount = 0
    private var memoryWaiters: [CheckedContinuation<Void, Never>] = []

    func bucketSummaries(query _: TimelineQuery) async throws -> [TimelineBucketSummary] {
        []
    }

    func assets(in _: TimelineBucketID, query _: TimelineQuery) async throws -> [TimelineAssetSummary] {
        []
    }

    func videos(cursor _: String?) async throws -> VideoPage {
        videoRequestCount += 1
        return .init(assets: [], nextCursor: nil)
    }

    func memories() async throws -> [TimelineMemorySummary] {
        memoryRequestCount += 1
        memoryWaiters.forEach { $0.resume() }
        memoryWaiters.removeAll()
        return []
    }

    func waitUntilMemoryRequested() async {
        guard memoryRequestCount == 0 else { return }
        await withCheckedContinuation { memoryWaiters.append($0) }
    }
}

private actor VideoMemoryFixture: VideoReading {
    func bucketSummaries(query _: TimelineQuery) async throws -> [TimelineBucketSummary] {
        []
    }

    func assets(in _: TimelineBucketID, query _: TimelineQuery) async throws -> [TimelineAssetSummary] {
        []
    }

    func videos(cursor _: String?) async throws -> VideoPage {
        .init(assets: [], nextCursor: nil)
    }

    func memories() async throws -> [TimelineMemorySummary] {
        let revision = Date(timeIntervalSince1970: 1)
        return [.init(
            id: "memory",
            memoryAt: revision,
            sourceYear: 2025,
            assets: [
                .init(id: "image", revision: revision, mediaKind: .image),
                .init(id: "video-1", revision: revision, mediaKind: .video),
                .init(id: "video-2", revision: revision, mediaKind: .video),
            ]
        )]
    }
}

private actor VideoPageFixture: VideoReading {
    func bucketSummaries(query _: TimelineQuery) async throws -> [TimelineBucketSummary] {
        []
    }

    func assets(in _: TimelineBucketID, query _: TimelineQuery) async throws -> [TimelineAssetSummary] {
        []
    }

    func memories() async throws -> [TimelineMemorySummary] {
        []
    }

    private(set) var starts = 0
    private var nextError: TimelineReadError?

    func failNext(_ error: TimelineReadError) {
        nextError = error
    }

    func videos(cursor: String?) async throws -> VideoPage {
        if cursor == nil {
            starts += 1
        }
        if let nextError {
            self.nextError = nil
            throw nextError
        }
        if cursor == nil {
            return VideoPage(
                assets: [
                    asset("older", day: 2, month: 10),
                    asset("september", day: 28, month: 9),
                ],
                nextCursor: "page-2"
            )
        }
        return VideoPage(
            assets: [asset("newest", day: 7, month: 10), asset("older", day: 2, month: 10)],
            nextCursor: nil
        )
    }

    private func asset(_ id: String, day: Int, month: Int) -> TimelineAssetSummary {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        let date = calendar.date(from: DateComponents(year: 2026, month: month, day: day))!
        return TimelineAssetSummary(
            id: id,
            ownerID: "owner",
            capturedAt: date,
            uploadedAt: date,
            localOffsetHours: 0,
            mediaKind: .video,
            durationMilliseconds: 1000,
            aspectRatio: 1,
            isFavorite: false,
            visibility: .timeline,
            livePhotoVideoID: nil,
            stack: nil,
            projectionType: nil,
            thumbhash: nil,
            thumbnailRevision: date
        )
    }
}
