import Testing
import UIKit
@testable import Unimich

@Suite("Short background time for in-flight photo uploads")
@MainActor struct PhotoBackupBackgroundWindowTests {
    @Test func noAssertionForPreparationOrMissingConsent() async throws {
        let time = UploadTestClock()
        let window = time.window()
        #expect(!time.grant(window))
        try await window.sending {
            await MainActor.run {
                #expect(!time.grant(window, allowed: false))
                #expect(time.expirations.isEmpty)
                time.deny = true
                #expect(!time.grant(window))
                #expect(!window.isDraining)
            }
        }
        window.finish()
        #expect(time.ended.isEmpty)
    }

    @Test func foregroundAndStaleExpiryDoNotCancelAnotherGrant() async throws {
        let time = UploadTestClock()
        let window = time.window()
        try await window.sending {
            try await MainActor.run {
                #expect(time.grant(window))
                #expect(time.grant(window))
                #expect(time.expirations.count == 1)
                #expect(throws: PhotoBackupBackgroundWindow.Deferred.self) { try window.checkAdmission() }
                window.finish()
                try window.checkAdmission()
                #expect(time.grant(window))
                time.expirations.first?()
                #expect(window.isDraining)
                #expect(time.expired == 0)
            }
        }
        window.finish()
        window.finish()
        time.expirations.last?()
        #expect(time.expired == 0)
        #expect(time.ended == [1, 2])
        #expect(!time.grant(window))
    }

    @Test func systemExpirationRejectsLateReceiptAndEndsOnce() async throws {
        let time = UploadTestClock()
        let window = time.window()
        await #expect(throws: CancellationError.self) {
            try await window.sending {
                await MainActor.run {
                    #expect(time.grant(window))
                    time.expirations.first?()
                    time.expirations.first?()
                }
                return 1
            }
        }
        #expect(!window.isDraining)
        #expect(time.expired == 1)
        #expect(time.ended == [1])
        #expect(throws: CancellationError.self) { try window.checkAdmission() }
        window.finish()
        try window.checkAdmission()
    }

    @Test func disablingSyncClosesTheWindowAndFencesItsTimer() async throws {
        let time = UploadTestClock()
        let window = time.window()
        await #expect(throws: CancellationError.self) {
            try await window.sending {
                await MainActor.run {
                    #expect(time.grant(window))
                    window.invalidate()
                    time.expirations.first?()
                    #expect(!time.grant(window))
                }
            }
        }
        #expect(time.expired == 0)
        #expect(time.ended == [1])
    }
}

@MainActor private final class UploadTestClock {
    var deny = false
    var expirations: [PhotoBackupBackgroundWindow.Expiry] = []
    var expired = 0
    var ended: [Int] = []

    func grant(_ window: PhotoBackupBackgroundWindow, allowed: Bool = true) -> Bool {
        window.begin(allowed: allowed, expire: { [weak self] in self?.expired += 1 })
    }

    func window() -> PhotoBackupBackgroundWindow {
        PhotoBackupBackgroundWindow(requestTime: { expiry in
            self.expirations.append(expiry)
            return self.deny ? .invalid : .init(rawValue: .init(self.expirations.count))
        }, endTime: { id in
            self.ended.append(Int(id.rawValue))
        })
    }
}
