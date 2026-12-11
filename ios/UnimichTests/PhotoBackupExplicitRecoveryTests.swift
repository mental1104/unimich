import Foundation
import Testing
@testable import Unimich

@Suite("Explicit current original recovery")
struct PhotoBackupExplicitRecoveryTests {
    @Test func changedSourceUsesCurrentVersionWithoutRewritingHistory() throws {
        let old = PhotoBackupSource(localID: "synthetic", modifiedAt: Date(timeIntervalSince1970: 1), kind: .livePhoto)
        let current = PhotoBackupSource(localID: old.localID, modifiedAt: Date(timeIntervalSince1970: 2), kind: .livePhoto)
        var failed = PhotoBackupJob(source: old)
        try failed.begin(); failed.fail(.sourceChanged)
        var journal = PhotoBackupJournal(namespace: "synthetic")
        let scan = try PhotoBackupLibraryScan.plan([.init(source: current, capturedAt: nil)])
        try journal.applyLibraryScan(scan, allowCloud: false)
        journal = try .init(header: journal.header, jobs: [failed])
        let selected = try journal.resumeLibraryForVerification(scan, only: failed.id)
        #expect(selected.count == 1 && !selected.contains(failed.id))
        #expect(journal.jobs[0].stage == .failed && journal.jobs[0].source == old)
        #expect(journal.jobs[1].source == current && journal.jobs[1].stage == .queued)
        // 没有新回执或新版本再次失败，不能退役旧失败。
        try journal.retireVerifiedSupersededFailures(selected)
        #expect(journal.jobs[0].stage == .failed)
        try journal.update(journal.jobs[1].id) { value in
            try value.begin(); try value.exported(); try value.recordMotion(UUID())
            try value.recordPrimary(UUID(), duplicate: true, checksum: Data(repeating: 1, count: 20).base64EncodedString())
            try value.confirmVerifiedReceipt()
        }
        try journal.retireVerifiedSupersededFailures(selected)
        #expect(journal.jobs[0].stage == .cancelled && journal.jobs[0].failure == .sourceChanged)
        #expect(journal.jobs[0].attempts == 1 && journal.jobs[1].stage == .completed)
        #expect(PhotoBackupUnattemptedSummary(jobs: journal.jobs).blockedLocalIDs.isEmpty)
        try journal.validate(namespace: "synthetic")
    }

    @Test func missingSourceAndCancelledReplacementRemainProtected() throws {
        let old = PhotoBackupSource(localID: "synthetic", modifiedAt: Date(timeIntervalSince1970: 1), kind: .video)
        let current = PhotoBackupSource(localID: old.localID, modifiedAt: Date(timeIntervalSince1970: 2), kind: .video)
        var failed = PhotoBackupJob(source: old); try failed.begin(); failed.fail(.sourceChanged)
        var cancelled = PhotoBackupJob(source: current); cancelled.cancel()
        var journal = PhotoBackupJournal(namespace: "synthetic")
        let scan = try PhotoBackupLibraryScan.plan([.init(source: current, capturedAt: nil)])
        try journal.applyLibraryScan(scan, allowCloud: false)
        journal = try .init(header: journal.header, jobs: [failed, cancelled])
        #expect(throws: PhotoBackupStateError.self) { try journal.resumeLibraryForVerification(scan, only: failed.id) }
        #expect(try journal.resumeLibraryForVerification(.plan([]), only: failed.id).isEmpty)
        #expect(journal.jobs[0].stage == .failed && journal.jobs[0].failure == .sourceMissing && journal.jobs[1].stage == .cancelled)
    }
}
