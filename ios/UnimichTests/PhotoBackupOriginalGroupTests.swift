import Foundation
import Testing
@testable import Unimich

@Suite("Original resources preserve Photos presentation identity")
struct PhotoBackupOriginalGroupTests {
    /// 首次导出失败尚无上传副作用；冷恢复后最多允许一次同版本重新核对。
    @Test func sourceRefreshSurvivesColdLoadAndNeverRetiresARepeatedAttempt() throws {
        let source = PhotoBackupSource(localID: "cloud-version", modifiedAt: Date(timeIntervalSince1970: 1), kind: .photo)
        var job = PhotoBackupJob(source: source)
        try job.begin()
        let retired = job.retireChangedBeforeUpload()
        #expect(retired)
        #expect(job.stage == .cancelled && job.canRefreshBeforeUpload)
        #expect(job.displayFailureMessage != PhotoBackupFailure.sourceChanged.message)
        var journal = PhotoBackupJournal(namespace: "synthetic-refresh")
        try journal.applyLibraryScan(.plan([]), allowCloud: true)
        try journal.setNativeForegroundBackupEnabled(true)
        journal = try PhotoBackupJournal(header: journal.header, jobs: [JSONDecoder().decode(PhotoBackupJob.self, from: JSONEncoder().encode(job))])
        #expect(try journal.resumeRefreshedNativeSources([source]) == [job.id])
        try journal.update(job.id) { value in
            try value.begin()
            let repeated = value.retireChangedBeforeUpload()
            #expect(!repeated)
            value.fail(.sourceChanged)
        }
        #expect(try journal.resumeRefreshedNativeSources([source]).isEmpty)
        #expect(journal.jobs[0].stage == .failed && journal.jobs[0].attempts == 2)
    }

    /// 任何上传阶段、部分回执或跨版本用户取消都不能借换源自动重放。
    @Test func sourceRefreshRespectsUploadReceiptsAndUserCancellation() throws {
        let source = PhotoBackupSource(localID: "cloud-live", modifiedAt: Date(timeIntervalSince1970: 1), kind: .livePhoto)
        var uploaded = PhotoBackupJob(source: source)
        try uploaded.begin(); try uploaded.exported(); try uploaded.recordMotion(UUID())
        let afterUpload = uploaded.retireChangedBeforeUpload()
        #expect(!afterUpload)
        let receipt = uploaded.motionAssetID
        uploaded.pause(); uploaded.queueForVerification(); try uploaded.begin()
        let afterResume = uploaded.retireChangedBeforeUpload()
        #expect(!afterResume && uploaded.motionAssetID == receipt)
        var safe = PhotoBackupJob(source: source)
        try safe.begin()
        let beforeUpload = safe.retireChangedBeforeUpload()
        #expect(beforeUpload)
        var cancelled = PhotoBackupJob(source: .init(localID: source.localID, modifiedAt: Date(timeIntervalSince1970: 2), kind: .livePhoto))
        cancelled.cancel()
        var journal = PhotoBackupJournal(namespace: "synthetic-refresh-cancel")
        try journal.applyLibraryScan(.plan([]), allowCloud: true)
        try journal.setNativeForegroundBackupEnabled(true)
        journal = try PhotoBackupJournal(header: journal.header, jobs: [safe, cancelled])
        #expect(try journal.resumeRefreshedNativeSources([source]).isEmpty)
        #expect(journal.jobs[0].stage == .cancelled && journal.jobs[1].stage == .cancelled)
    }

    @Test func stillPresentedPairPersistsItsOriginalMotionAndCannotDowngradeOnResume() throws {
        let source = PhotoBackupSource(localID: "synthetic-still", modifiedAt: Date(timeIntervalSince1970: 100), kind: .photo)
        var job = PhotoBackupJob(source: source)
        try job.begin(); try job.exported(hasOriginalPairedVideo: true)
        let motion = UUID()
        try job.recordMotion(motion)
        job.pause()
        var cold = try JSONDecoder().decode(PhotoBackupJob.self, from: JSONEncoder().encode(job))
        try cold.validate()
        #expect(cold.source == source && cold.id == job.id && cold.motionAssetID == motion && cold.requiresMotion)
        cold.queueForVerification(); try cold.begin()
        #expect(throws: PhotoBackupStateError.self) { try cold.exported() }
        try cold.exported(hasOriginalPairedVideo: true)
        #expect(cold.stage == .uploadingMotion && cold.source.kind == .photo)
    }

    @Test func rawUnknownDimensionsRemainUnknownAndBothReceiptsAreRequired() throws {
        let pair = try Self.pair()
        #expect(pair.raw.pixelWidth == 0 && pair.raw.pixelHeight == 0)
        let source = PhotoBackupSource(localID: "synthetic-raw-pair", modifiedAt: Date(timeIntervalSince1970: 100), kind: .photo)
        var job = PhotoBackupJob(source: source)
        try job.begin(); try job.exported(originalImagePair: pair)
        try job.recordImage(.init(assetID: UUID(), checksum: Data(repeating: 1, count: 20).base64EncodedString(), duplicate: true), role: .raw)
        #expect(throws: PhotoBackupStateError.self) { try job.imagesUploaded() }
        try job.recordImage(.init(assetID: UUID(), checksum: Data(repeating: 2, count: 20).base64EncodedString(), duplicate: false), role: .jpeg)
        try job.imagesUploaded(); try job.confirmVerifiedImages()
        let cold = try JSONDecoder().decode(PhotoBackupJob.self, from: JSONEncoder().encode(job))
        try cold.validate()
        #expect(cold.requiresImagePair && cold.source == source && cold.primaryAssetID == nil)
        #expect(cold.completedPhysicalSource?.kind == .rawJPEG && cold.imagePair == pair)
    }

    @Test func ordinaryLegacyJobHasNoImplicitAdditionalOriginals() throws {
        let source = PhotoBackupSource(localID: "synthetic-legacy", modifiedAt: Date(timeIntervalSince1970: 100), kind: .photo)
        let job = PhotoBackupJob(source: source)
        let cold = try JSONDecoder().decode(PhotoBackupJob.self, from: JSONEncoder().encode(job))
        #expect(!cold.requiresMotion && !cold.requiresImagePair && cold.hasOriginalPairedVideo == nil && cold.originalImagePair == nil)
    }

    @Test func interruptedNativeContinuationRetainsReceiptsAndRequiresSavedConsent() throws {
        let source = PhotoBackupSource(localID: "synthetic-interrupted", modifiedAt: Date(timeIntervalSince1970: 100), kind: .livePhoto)
        var journal = PhotoBackupJournal(namespace: "synthetic-namespace")
        try journal.applyLibraryScan(.plan([.init(source: source, capturedAt: nil)]), allowCloud: true)
        try journal.setNativeForegroundBackupEnabled(true)
        let id = try #require(journal.jobs.first?.id), motion = UUID()
        try journal.update(id) { job in
            try job.begin(); try job.exported(); try job.recordMotion(motion); job.pause()
        }
        #expect(try journal.resumeInterruptedNativeWork([source]) == [id])
        #expect(journal.jobs.first?.motionAssetID == motion && journal.jobs.first?.attempts == 1 && journal.jobs.first?.stage == .queued)
        try journal.update(id) { job in job.pause() }
        #expect(journal.jobs.first?.failure == .interrupted)
        #expect(try journal.resumeInterruptedNativeWork([source]) == [id])
        try journal.update(id) { job in try job.begin(); job.pause() }
        try journal.setNativeForegroundBackupEnabled(false)
        #expect(throws: PhotoBackupStateError.self) { try journal.resumeInterruptedNativeWork([source]) }
        #expect(journal.jobs.first?.stage == .paused && journal.jobs.first?.motionAssetID == motion)
    }

    @Test func completedRecoveredPairDoesNotCreateANewTaskAfterClassifierUpgrade() throws {
        let source = PhotoBackupSource(localID: "synthetic-upgrade", modifiedAt: Date(timeIntervalSince1970: 100), kind: .photo)
        let pair = try Self.pair()
        var journal = PhotoBackupJournal(namespace: "synthetic-namespace")
        try journal.applyLibraryScan(.plan([.init(source: source, capturedAt: nil)]), allowCloud: true)
        try journal.setNativeForegroundBackupEnabled(true)
        let id = try #require(journal.jobs.first?.id)
        try journal.update(id) { job in
            try job.begin(); try job.exported(originalImagePair: pair)
            try job.recordImage(.init(assetID: UUID(), checksum: Data(repeating: 1, count: 20).base64EncodedString(), duplicate: true), role: .raw)
            try job.recordImage(.init(assetID: UUID(), checksum: Data(repeating: 2, count: 20).base64EncodedString(), duplicate: true), role: .jpeg)
            try job.imagesUploaded(); try job.confirmVerifiedImages()
        }
        let classified = PhotoBackupSource(localID: source.localID, modifiedAt: source.modifiedAt, kind: .rawJPEG, rawJPEG: pair)
        #expect(try journal.applyNativeAutomaticLibraryScan(.plan([.init(source: classified, capturedAt: nil)])) == 0)
        #expect(journal.jobs.count == 1 && journal.jobs.first?.id == id)
    }

    private static func pair() throws -> PhotoBackupRawJPEGSource {
        try .init(originals: [
            .init(kind: .alternatePhoto, uniformTypeIdentifier: "com.adobe.raw-image", originalFilename: "synthetic.dng", pixelWidth: 0, pixelHeight: 0),
            .init(kind: .photo, uniformTypeIdentifier: "public.jpeg", originalFilename: "synthetic.jpg", pixelWidth: 64, pixelHeight: 64),
        ], hasAdjustments: false, adjustmentTime: nil)
    }
}
