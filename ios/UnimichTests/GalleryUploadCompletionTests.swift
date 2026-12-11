import Testing
@testable import Unimich

@Suite("Gallery upload completion")
struct GalleryUploadCompletionTests {
    @Test func requiresConfirmedAvailableAndIdleQueue() {
        #expect(GalleryUploadCompletion.isComplete(counts: ["synced": 3], hasConfirmedUploads: true,
                                                   hasOutstandingJobs: false, isChecking: false, isAvailable: true))
        #expect(!GalleryUploadCompletion.isComplete(counts: [:], hasConfirmedUploads: false,
                                                    hasOutstandingJobs: false, isChecking: false, isAvailable: true))
        #expect(!GalleryUploadCompletion.isComplete(counts: ["synced": 3], hasConfirmedUploads: true,
                                                    hasOutstandingJobs: false, isChecking: true, isAvailable: true))
        #expect(!GalleryUploadCompletion.isComplete(counts: ["synced": 3], hasConfirmedUploads: true,
                                                    hasOutstandingJobs: true, isChecking: false, isAvailable: true))
        #expect(!GalleryUploadCompletion.isComplete(counts: ["synced": 3], hasConfirmedUploads: true,
                                                    hasOutstandingJobs: false, isChecking: false, isAvailable: false))
    }

    @Test(arguments: ["pending", "uploading", "paused", "failed", "checking", "linked"])
    func unresolvedPhotoBlocksCompletion(_ key: String) {
        #expect(!GalleryUploadCompletion.isComplete(counts: ["synced": 3, key: 1], hasConfirmedUploads: true,
                                                    hasOutstandingJobs: false, isChecking: false, isAvailable: true))
    }
}
