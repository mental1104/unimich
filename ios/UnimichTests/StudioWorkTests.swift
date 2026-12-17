import Foundation
import Testing
@testable import Unimich

struct StudioWorkTests {
    @Test func archiveSeparatesAccountsAlbumsAndGoals() throws {
        let namespace = UUID().uuidString
        let other = StudioArchive(namespace: UUID().uuidString)
        let archive = StudioArchive(namespace: namespace)
        let album = UUID().uuidString
        let directory = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
            .appending(path: "Studio").appending(path: namespace)
        defer { try? FileManager.default.removeItem(at: directory) }
        var work = StudioWork()
        work.note = "test"
        work.count = 1
        try archive.write(work, album: album, picking: true)
        #expect(try archive.read(album, picking: true).note == "test")
        #expect(try archive.read(album, picking: false).note.isEmpty)
        #expect(try archive.read(UUID().uuidString, picking: true).note.isEmpty)
        #expect(try other.read(album, picking: true).note.isEmpty)
        #expect(throws: LibraryWriteError.self) { try archive.read("../", picking: true) }
    }

    @Test func completeNonOverlappingGroupsOnly() {
        let items = StudioItem.completeGroups([["a"], ["a", "x"], ["b", "a", "b"], ["b", "c"], ["d", "c"]], allowed: ["a", "b", "c", "d"])
        #expect(items.map(\.id) == ["a,b", "c,d"])
        #expect(items.first?.ids == ["b", "a"])
    }

    @Test func completionAndReopening() {
        let a = StudioItem(ids: ["a", "b"])
        let b = StudioItem(ids: ["c", "d"])
        var work = StudioWork()
        work.toggleClosed([])
        #expect(!work.closed)
        work.record("d", for: a, in: [a, b])
        #expect(work.results.isEmpty)
        work.record("a", for: a, in: [a, b])
        work.toggleClosed([a, b])
        #expect(!work.closed && work.progress([a, b]).next?.id == b.id)
        work.record("skip", for: b, in: [a, b])
        #expect(work.progress([a, b]).ready && !work.closed)
        work.toggleClosed([a, b])
        work.record("b", for: a, in: [a, b])
        #expect(work.closed && work.result(for: a) == "a")
        #expect(work.progress([a]).changed)
        #expect(work.progress([a, .init(ids: ["c", "e"])]).changed)
        work.toggleClosed([a])
        #expect(!work.closed && work.progress([a]).ready)
    }

    @Test func rejectInvalidGeometry() {
        let analysis = StudioFrame.Analysis(width: 600, height: 400, points: [])
        #expect(analysis.matches(width: 300, height: 200))
        #expect(!analysis.matches(width: 200, height: 300))
        #expect(!StudioFrame.Point(x: -0.1, y: 0.4, kind: "eye", confidence: 1).valid)
    }
}
