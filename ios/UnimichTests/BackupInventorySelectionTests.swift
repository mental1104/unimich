import Foundation
import Testing
@testable import Unimich

struct BackupInventorySelectionTests {
    @Test func unchangedHistoryDoesNotInflatePendingCount() throws {
        let source = PhotoBackupSource(localID: "kept", modifiedAt: nil, kind: .photo)
        let saved = PhotoBackupNativeCheckpoint(namespace: "sample", token: Data([1]), candidates: [source], libraryCount: 100)
        let next = try saved.applying(affectedIDs: [], replacements: [], token: Data([2]), libraryCount: 100)
        let selected = next.selectingOriginals(deferring: [])
        #expect(selected.deferredCount == 0)
        #expect(selected.checkpoint == next)
        #expect(selected.checkpoint.candidates == [source])
    }

    @Test func ignoresRetiredVersionWithoutLosingOtherWork() throws {
        let old = PhotoBackupSource(localID: "edited", modifiedAt: nil, kind: .video)
        let current = PhotoBackupSource(localID: "edited", modifiedAt: Date(timeIntervalSince1970: 10), kind: .video)
        let other = PhotoBackupSource(localID: "queued", modifiedAt: nil, kind: .livePhoto)
        let saved = PhotoBackupNativeCheckpoint(namespace: "sample", token: Data([1]), candidates: [old, other], libraryCount: 50)
        let next = try saved.applying(affectedIDs: ["edited"], replacements: [current], token: Data([2]), libraryCount: 50)
        #expect(next.selectingOriginals(deferring: [old]).deferredCount == 0)
        let selection = next.selectingOriginals(deferring: [current])
        #expect(selection.deferredCount == 1)
        #expect(selection.checkpoint.candidates == [other])
        try selection.checkpoint.validate(namespace: "sample")
    }
}
