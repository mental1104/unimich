import Foundation
import ImmichAPI
import Testing
import UIKit
@testable import Unimich

@Suite("Photo capture review", .serialized)
@MainActor struct AssetCaptureTests {
    private let region = #"{"kind":"af_box","referenceWidth":800,"referenceHeight":400,"centerX":200,"centerY":150,"width":100,"height":100}"#

    /// 从生成客户端返回的合成响应读取，确保账号缓存回读地点时保留在线分析，同时不持久化直方图。
    @Test func offlinePlanRotatesAndRemovesRetiredThemes() {
        let topic = ExploreTopics.Topic(zh: nil, en: nil, ids: ["2", "3"], total: 3)
        let topics = ExploreTopics(themes: ["a": topic, "b": topic, "c": topic], themesUnavailable: false)
        var snapshot = ExploreOffline(themes: ["old": ["4"], "a": ["1", "2"]])
        let first = snapshot.plan(topics, budget: 2)
        let next = snapshot.plan(topics, budget: 2)
        #expect(first == ["a", "b"] && next == ["c", "a"])
        #expect(snapshot.themes["old"] == nil)
        #expect(snapshot.members(theme: "a", anchor: nil, topics: topics, stories: []) == ["1", "2", "3"])
    }

    @Test func graphFindsSharedNeighborsWithoutRestoringRejectedLinks() {
        let people = ["a", "b", "c", "d"].map { LibraryPerson(id: $0, name: $0, updatedAt: .distantPast) }
        let graph = PeopleGraph(people: people, facts: [.init(from: "a", to: "c", kind: "near", count: 8)],
                                preferences: ["a:b": "confirmed", "b:c": "confirmed", "a:c": "rejected"])
        #expect(graph.path(people[0], people[2]).map(\.id) == ["a", "b", "c"])
        #expect(graph.common("c", "a").map(\.id) == ["b"])
        #expect(graph.path(people[0], people[3]).isEmpty)
    }

    @Test func readsCaptureAndHistogram() async throws {
        let histogram = histogramJSON()
        let detail = try await readDetail(exif: """
        {"orientation":"8","whiteBalance":{"mode":"Auto1"},
         "capture":{"temperatureK":5270,"wbFineTuneRaw":"0 / 0","autoIso":false,"compensationEv":0,
          "focusAcquired":false,"afStable":true,"afConfidence":0,"regions":[\(region)]},
         "histogram":\(histogram)}
        """)
        #expect(detail.whiteBalance == AssetWhiteBalance(mode: "Auto1", temperature: 5270, fineTune: "0 / 0"))
        #expect(detail.capture?.compensationEv == 0)
        #expect(detail.capture?.autoIso == false)
        #expect(detail.capture?.focusAcquired == false)
        #expect(detail.capture?.afStable == true)
        #expect(detail.capture?.afConfidence == 0)
        #expect(detail.captureRegion?.center == CGPoint(x: 0.375, y: 0.75))
        #expect(detail.histogram?.lumaBins[0] == 2)
        #expect(detail.canMarkLuma)
    }

    @Test func malformedAndAbsentFieldsPreserveOtherFacts() async throws {
        let old = try await readDetail(exif: #"{"iso":250}"#)
        #expect(old.capture == nil && old.histogram == nil && old.iso == 250)
        let badGraph = try await readDetail(exif: #"{"capture":{"focusMode":"af_c"},"histogram":{"lumaBins":[1]}}"#)
        #expect(badGraph.capture?.focusMode == "af_c" && badGraph.histogram == nil)
        let badCapture = try await readDetail(exif: """
        {"capture":{"regions":"bad"},"histogram":\(histogramJSON())}
        """)
        #expect(badCapture.capture == nil && badCapture.histogram != nil)
        let badCount = try await readDetail(exif: """
        {"histogram":\(histogramJSON(count: 3)),"iso":640}
        """)
        #expect(badCount.histogram == nil && badCount.iso == 640)
    }

    @Test func projectsUnrotatedCameraCoordinates() throws {
        let area = try JSONDecoder().decode(AssetCaptureRegion.self, from: Data(region.utf8))
        let expected: [(CGFloat, CGFloat)] = [
            (0.25, 0.375), (0.75, 0.375), (0.75, 0.625), (0.25, 0.625),
            (0.375, 0.25), (0.625, 0.25), (0.625, 0.75), (0.375, 0.75),
        ]
        for (i, pair) in expected.enumerated() {
            let swapped = i >= 4
            let display = swapped ? CGSize(width: 400, height: 800) : CGSize(width: 800, height: 400)
            let target = try #require(AssetCaptureTarget(region: area, orientation: i + 1, displaySize: display))
            #expect(target.center == CGPoint(x: pair.0, y: pair.1))
            #expect(target.size == CGSize(width: swapped ? 0.25 : 0.125, height: swapped ? 0.125 : 0.25))
            #expect(!target.isSubject)
        }
        #expect(AssetCaptureTarget(region: area, orientation: 8, displaySize: CGSize(width: 800, height: 400)) == nil)
        #expect(AssetCaptureTarget(region: area, orientation: 0, displaySize: CGSize(width: 800, height: 400)) == nil)
    }

    @Test func distinguishesCodesSubjectAndEditedFrames() async throws {
        let code = #"{"kind":"af_point","pointCode":"F11"}"#
        let subject = #"{"kind":"subject","referenceWidth":800,"referenceHeight":400,"centerX":45,"centerY":50,"diameter":72}"#
        let point = try await readDetail(exif: """
        {"orientation":"6","capture":{"regions":[\(code)]}}
        """)
        #expect(point.captureRegion == nil)
        #expect(point.capture?.regions?.first?.pointCode == "F11")
        let exif = """
        {"orientation":"6","capture":{"regions":[\(subject)]},"histogram":\(histogramJSON())}
        """
        let phone = try await readDetail(exif: exif)
        #expect(phone.captureRegion?.isSubject == true && phone.captureRegion?.circular == true)
        let edited = try await readDetail(exif: exif, edited: true)
        #expect(edited.captureRegion == nil && !edited.canMarkLuma)
        #expect(edited.histogram != nil && edited.capture != nil)
    }

    @Test func preservesPreferencesAndClearsPerPhotoState() async throws {
        var session = AssetReviewSession()
        for source in ["original", "embedded", "preview"] {
            let detail = try await readDetail(exif: """
            {"orientation":"6","capture":{"regions":[\(region)]},"histogram":\(histogramJSON(source: source))}
            """)
            session.pane = .histogram
            session.reference = detail
            session.selectionID = detail.id
            session.band = 0 ... 42
            #expect(session.overlay(for: detail, source: .preview)?.mark?.range == session.band)
            #expect(session.overlay(for: detail, source: .original)?.mark?.range == session.band)
            #expect(session.overlay(for: detail, source: .fullSize)?.mark?.range == session.band)
            #expect(session.overlay(for: detail, source: nil)?.mark == nil)
            #expect(session.overlay(for: detail, source: .thumbnail)?.mark == nil)
            session.selectionID = "another"
            #expect(session.overlay(for: detail, source: .preview)?.mark == nil)
            session.zoomID = UUID()
            session.clearSelection()
            #expect(session.zoomID == nil && session.band == nil && session.pane == .histogram)
            #expect(session.reference?.id == detail.id)
        }
    }

    @Test func marksOnlySelectedOpaquePreviewPixelsWithoutChangingOrientation() async throws {
        let bytes = Data([255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 0, 0])
        let provider = try #require(CGDataProvider(data: bytes as CFData))
        let space = try #require(CGColorSpace(name: CGColorSpace.sRGB))
        let format = CGBitmapInfo.byteOrder32Big.union(CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue))
        let bitmap = try #require(CGImage(width: 3, height: 1, bitsPerComponent: 8, bitsPerPixel: 32,
                                          bytesPerRow: 12, space: space, bitmapInfo: format, provider: provider,
                                          decode: nil, shouldInterpolate: false, intent: .defaultIntent))
        let image = UIImage(cgImage: bitmap, scale: 1, orientation: .left)
        let mask = await AssetReviewMask.render(image: image, mark: .init(range: 0 ... 54, colorSpace: "srgb"))
        #expect(mask?.imageOrientation == .left)
        let data = try #require(mask?.cgImage?.dataProvider?.data)
        let result = try #require(CFDataGetBytePtr(data))
        #expect(result[3] > 0 && result[7] == 0 && result[11] == 0)
    }

    private func histogramJSON(source: String = "preview", count: Int = 2) -> String {
        let bins = "[" + (["2"] + Array(repeating: "0", count: 255)).joined(separator: ",") + "]"
        return """
        {"pixelSource":"\(source)","colorSpace":"srgb","algorithmVersion":1,
         "width":1,"height":2,"pixelCount":\(count),
         "lumaBins":\(bins),"redBins":\(bins),"greenBins":\(bins),"blueBins":\(bins)}
        """
    }

    @Test func graphUsesOnlyVisibleServerPairsAndKeepsConfirmedLinks() async throws {
        let people = ["a", "b", "c", "d"].map { LibraryPerson(id: $0, name: $0, updatedAt: .distantPast) }
        let facts = [GraphEvidence(from: "b", to: "a", kind: "time", count: 2),
                     GraphEvidence(from: "a", to: "b", kind: "together", count: 3),
                     GraphEvidence(from: "a", to: "c", kind: "near", count: 8),
                     GraphEvidence(from: "a", to: "hidden", kind: "together", count: 5)]
        let graph = PeopleGraph(people: people, facts: facts, preferences: ["self": "a", "a:c": "rejected", "a:d": "confirmed"])
        #expect(graph.me == "a")
        #expect(graph.links("a").map(\.id) == ["d", "b"])
        #expect(graph.links("a").first?.confirmed == true)
        #expect(graph.links("b").first?.facts.count == 2)
        #expect(graph.links("c").isEmpty)
    }

    @Test func personNamesStayOnlineAndHiddenFacesAreExcluded() async throws {
        let detail = try await readDetail(exif: "{}", people: """
        [
          {"id":"10000000-0000-4000-8000-000000000001","name":" Alex ","isHidden":false,"birthDate":null,"thumbnailPath":""},
          {"id":"10000000-0000-4000-8000-000000000002","name":"Hidden","isHidden":true,"birthDate":null,"thumbnailPath":""}
        ]
        """)
        #expect(detail.people.map(\.name) == ["Alex"])
    }

    private func readDetail(exif: String, edited: Bool = false, people: String = "[]") async throws -> AssetDetail {
        let root = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let session = AccountSession.fixture
        let store = SQLiteLibraryIndexStore(databaseURL: root.appending(path: "index.sqlite"))
        let timeline = ImmichTimelineRepository(readLoader: { request, operation in
            #expect(operation == "getAssetInfo" && request.httpMethod == "GET")
            let url = try #require(request.url)
            let json = """
            {
              "id":"photo","people":\(people),"originalPath":"/synthetic/sample.jpg","checksum":"sample","exifInfo":\(exif),
              "createdAt":"2026-11-01T00:00:00Z","fileCreatedAt":"2026-11-01T00:00:00Z","fileModifiedAt":"2026-11-01T00:00:00Z",
              "hasMetadata":true,"isArchived":false,"isEdited":\(edited),"isFavorite":false,"isOffline":false,"isTrashed":false,
              "localDateTime":"2026-11-01T00:00:00Z","originalFileName":"sample.jpg","ownerId":"synthetic","width":400,"height":800,
              "type":"IMAGE","updatedAt":"2026-11-01T00:00:00Z","visibility":"timeline"
            }
            """
            return try (Data(json.utf8), #require(HTTPURLResponse(url: url, statusCode: 200,
                                                                  httpVersion: nil, headerFields: ["Content-Type": "application/json"])))
        })
        await timeline.configure(session: session, activeEndpoint: session.apiURL)
        let reader = CachedAssetDetailReader(source: timeline, store: store)
        await reader.configure(session: session)
        let detail = try await reader.assetDetail(id: "photo")
        let cached = await reader.cachedAssetDetail(id: "photo")
        #expect(cached != nil && cached?.histogram == nil && cached?.capture == nil && cached?.people.isEmpty == true)
        if let person = detail.people.first {
            let owner = MediaAccountScope(session: session)
            try await store.saveCollectionPayload([person], key: LibraryIndexCard.people.rawValue, scope: owner)
            let missing = try await store.indexedPeople(assetID: "photo", scope: owner)
            #expect(missing.isEmpty)
            let snapshot = GraphSnapshot(visible: [person.id], preferences: ["self": person.id], evidence: [])
            try await store.saveCollectionPayload(snapshot, key: GraphSnapshot.key, scope: owner)
            let visible = try await store.indexedPeople(assetID: "photo", scope: owner)
            #expect(visible == [person])
            let item = TimelineAssetSummary(id: "photo", ownerID: session.userID, capturedAt: .now, uploadedAt: .now,
                                            localOffsetHours: 0, mediaKind: .image, durationMilliseconds: nil, aspectRatio: 1,
                                            isFavorite: false, visibility: .timeline, livePhotoVideoID: nil, projectionType: nil,
                                            thumbhash: nil, thumbnailRevision: .now)
            try await store.saveCollectionMonth([item], key: LibraryIndexCard.recentlyTaken.rawValue,
                                                bucket: .init(rawValue: "2026-01-01"), scope: owner)
            let matches = try await store.indexedPersonAssets(person.id, scope: owner)
            #expect(matches.map(\.id) == ["photo"])
            let empty = GraphSnapshot(visible: [], preferences: [:], evidence: [])
            try await store.saveCollectionPayload(empty, key: GraphSnapshot.key, scope: owner)
            let ignored = try await store.indexedPeople(assetID: "photo", scope: owner)
            #expect(ignored.isEmpty)
        }
        return detail
    }
}
