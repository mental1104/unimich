import Foundation
import Testing
@testable import Unimich

/// 首帧停滞只允许早期无画面状态；已显示画面、正常进度和非法时钟不触发换源。
@Suite("HLS startup stall admission")
nonisolated struct VideoHLSStartupStallTests {
    @Test(arguments: [0.0, 0.155, 0.49])
    func noFrameNearStartCanRecover(_ position: Double) {
        #expect(VideoPlaybackSession.canRecoverHLSStartupStall(position: position, hasFrame: false))
        #expect(!VideoPlaybackSession.canRecoverHLSStartupStall(position: position, hasFrame: true))
    }

    @Test(arguments: [0.5, 3.0, -1.0, Double.nan, Double.infinity])
    func progressedOrInvalidClockDoesNotRecover(_ position: Double) {
        #expect(!VideoPlaybackSession.canRecoverHLSStartupStall(position: position, hasFrame: false))
    }
}

extension VideoHLSStartupStallTests {
    @Test func originalStagingRequiresHighBitrateAndResolution() {
        #expect(VideoPlaybackSession.shouldStageOriginal(longEdge: 3840, bitrate: 25_000_000))
        #expect(!VideoPlaybackSession.shouldStageOriginal(longEdge: 1920, bitrate: 60_000_000))
        for rate: Double? in [nil, 24_999_999, .infinity, .nan] {
            #expect(!VideoPlaybackSession.shouldStageOriginal(longEdge: 4096, bitrate: rate))
        }
    }

    @Test func nativePrerollOnlyForHighBitrateOriginals() {
        #expect(VideoPlaybackSession.useNativePreroll(bitrate: 70_000_000))
        #expect(VideoPlaybackSession.useNativePreroll(bitrate: 115_400_000))
        for rate: Double? in [nil, 56_000_000, 69_999_999, .infinity, .nan] {
            #expect(!VideoPlaybackSession.useNativePreroll(bitrate: rate))
        }
    }

    @Test func cachedBytesCannotReplacePlayerBuffer() {
        for loaded: Double in [0, 0.642, 1.99, 3.556, 5.99, .nan, .infinity] {
            #expect(!VideoPlaybackSession.canHandoff(position: 12, stable: 10, ahead: 8.05, loaded: loaded, rateRatio: 2))
        }
    }

    @Test func originalHandoffRequiresStableHeadroom() {
        #expect(VideoPlaybackSession.canHandoff(position: 5, stable: 3, ahead: 8, loaded: 6, rateRatio: 1.5))
        #expect(!VideoPlaybackSession.canHandoff(position: 4, stable: 3, ahead: 8, loaded: 6, rateRatio: 2))
        #expect(!VideoPlaybackSession.canHandoff(position: 5, stable: 2, ahead: 8, loaded: 6, rateRatio: 2))
        #expect(!VideoPlaybackSession.canHandoff(position: 5, stable: 3, ahead: 7, loaded: 6, rateRatio: 2))
        #expect(!VideoPlaybackSession.canHandoff(position: 5, stable: 3, ahead: 8, loaded: 6, rateRatio: 1.4))
    }
}

extension VideoHLSStartupStallTests {
    @Test func handoffRequiresSynchronizedClocks() {
        #expect(VideoPlaybackSession.clocksAligned(lag: 0.06))
        #expect(VideoPlaybackSession.clocksAligned(lag: -0.06))
        #expect(!VideoPlaybackSession.clocksAligned(lag: 0.07))
        #expect(!VideoPlaybackSession.clocksAligned(lag: -0.07))
        #expect(!VideoPlaybackSession.clocksAligned(lag: .nan))
        #expect(!VideoPlaybackSession.clocksAligned(lag: .infinity))
    }
}
