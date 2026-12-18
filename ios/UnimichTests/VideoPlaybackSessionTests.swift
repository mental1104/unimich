import AVFoundation
import Testing
@testable import Unimich

struct VideoPlaybackSessionTests {
    @Test func mobileBufferDropsEarlyAndWaitsForRecovery() {
        var policy = MobileHLSBufferPolicy()
        #expect(policy.tier.peak == 1_200_000 && policy.target == 15)
        policy.update(position: 3, ahead: 3, height: 720, throughput: 2_000_000)
        policy.update(position: 4, ahead: 1, height: 720, throughput: 2_000_000)
        #expect(policy.tier.peak == 1_200_000 && policy.target == 20)
        for second in 5 ... 11 {
            policy.update(position: Double(second), ahead: 10, height: 480, throughput: 8_000_000)
            #expect(policy.tier == .fallback)
        }
        policy.update(position: 12, ahead: 12, height: 480, throughput: 3_000_000)
        #expect(policy.tier == .standard)
        for t in 13 ... 17 {
            policy.update(position: Double(t), ahead: 13, height: 720, throughput: 6_000_000)
        }
        policy.update(position: 18, ahead: 13, height: 720, throughput: 6_000_000)
        #expect(policy.tier.peak == 0 && policy.target == 15)
        #expect(!policy.warmHigh(height: 480))
        #expect(policy.warmHigh(height: 720))
        #expect(policy.warmSegment(from: .fallback, position: 43.2, ahead: 15.8, duration: 100, height: 480) == 43)
        #expect(policy.warmSegment(from: .standard, position: 43.2, ahead: 15.8, duration: 100, height: 720) == 58)
        policy.update(position: 19, ahead: 3, height: 1080, throughput: 10_000_000)
        #expect(policy.tier == .standard)
    }

    @Test func fastRecoveryRequiresTwoTransfersAndWaitsForHD() {
        var policy = MobileHLSBufferPolicy()
        for t in 30 ... 38 {
            let second = Double(t)
            policy.update(position: second, ahead: 14, height: t < 38 ? 480 : 720, throughput: 1_800_000,
                          bytes: Int64(t * 180_000), active: second * 0.04)
            if t < 33 { #expect(policy.tier == .fallback) }
            if t >= 33 && t < 38 { #expect(policy.tier == .standard) }
        }
        #expect(policy.tier == .unrestricted)
        #expect(policy.warmSegment(from: .standard, position: 38, ahead: 14, duration: 100, height: 720) == 38)
        for t in 39 ... 50 {
            policy.update(position: Double(t), ahead: 15, height: 720, throughput: 6_000_000)
        }
        #expect(policy.warmSegment(from: .standard, position: 50, ahead: 15, duration: 100, height: 720) == 50)
    }

    @Test func rapidRecoveryUsesRecentBytesAfterSeek() {
        var policy = MobileHLSBufferPolicy()
        for second in [8, 31, 32, 33, 34, 35, 36, 37, 38] {
            policy.update(position: Double(second), ahead: 13, height: 480, throughput: 1_800_000,
                          bytes: Int64(second * 400_000), active: Double(second) * 0.2)
            #expect(policy.tier == (second == 38 ? .unrestricted : .fallback))
        }
    }

    @Test func recoveryIgnoresOnlyTheFirstShortHDRange() {
        var policy = MobileHLSBufferPolicy()
        for t in 0 ... 19 {
            policy.update(position: Double(t), ahead: 14, height: 480, throughput: 8_000_000)
        }
        var emergency = policy
        emergency.update(position: 20, ahead: 1, height: 720, throughput: 8_000_000)
        #expect(emergency.tier == .fallback)
        policy.update(position: 20, ahead: 2.5, height: 720, throughput: 2_400_000)
        #expect(policy.tier == .unrestricted)
        var falling = policy
        falling.update(position: 21, ahead: 1.8, height: 720, throughput: 1_000_000)
        #expect(falling.tier == .fallback)
        policy.update(position: 21, ahead: 16, height: 720, throughput: 3_000_000)
        #expect(policy.tier == .unrestricted)
    }

    @Test func fullBufferAloneNeverPromotesWeakConnection() {
        var policy = MobileHLSBufferPolicy()
        for t in 0 ... 65 {
            let throughput = (11 ... 14).contains(t) ? 3_000_000.0 : 1_810_000.0
            policy.update(position: Double(t), ahead: 15, height: 480, throughput: throughput)
            #expect(policy.tier == .fallback)
        }
    }

    @Test func shortBandwidthBurstDoesNotOpenHD() {
        var policy = MobileHLSBufferPolicy()
        for t in 0 ... 36 {
            let high = (28 ... 31).contains(t)
            policy.update(position: Double(t), ahead: 14, height: 720,
                          throughput: high ? 8_000_000 : 2_400_000)
        }
        #expect(policy.tier == .standard)
    }

    @Test func slowTransfersKeepStandardCeiling() {
        var policy = MobileHLSBufferPolicy()
        for t in 0 ... 45 {
            policy.update(position: Double(t), ahead: min(Double(t), 15), height: 480, throughput: 2_400_000,
                          bytes: Int64(t * 210_000), active: Double(t) * 0.7)
        }
        #expect(policy.tier == .standard)
    }

    @Test func stableModerateLinkWarmsOnlyAnUpgradeWithinTheMovie() {
        var policy = MobileHLSBufferPolicy()
        for second in 0 ... 14 {
            policy.update(position: Double(second), ahead: 14.5, height: 480, throughput: 2_270_000)
        }
        #expect(policy.tier == .standard)
        #expect(policy.warmSegment(from: .fallback, position: 14, ahead: 14.5, duration: 90, height: 480) == 27)
        #expect(policy.warmSegment(from: .standard, position: 14, ahead: 14.5, duration: 90, height: 480) == nil)
        #expect(policy.warmSegment(from: .unrestricted, position: 14, ahead: 14.5, duration: 90, height: 480) == nil)
        #expect(policy.warmSegment(from: .fallback, position: 14, ahead: 14.5, duration: 30, height: 480) == nil)
        #expect(policy.warmSegment(from: .fallback, position: 14, ahead: 14.5, duration: 90, height: 720) == nil)
    }

    @Test func secondBatchWarmsOnceAfterFallbackStarts() {
        var policy = MobileHLSBufferPolicy()
        func warm(position: Double, height: Double, duration: Double) -> Bool {
            policy.shouldWarmSecondBatch(position: position, height: height, duration: duration)
        }
        #expect(!warm(position: 0, height: 480, duration: 90))
        #expect(!warm(position: 1, height: 720, duration: 90))
        #expect(!warm(position: 1, height: 480, duration: 8))
        #expect(!warm(position: 5, height: 480, duration: 90))
        #expect(warm(position: 1, height: 480, duration: 90))
        #expect(!warm(position: 2, height: 480, duration: 90))
    }

    @Test func onlyDirectWiFiPrefersOriginal() {
        #expect(!OriginalVideoNetworkPolicy.prefersOriginal(mobile: false, connected: true, wifi: true, cellular: false, tunnel: false))
        for connected in [false, true] {
            for wifi in [false, true] {
                for cellular in [false, true] {
                    for tunnel in [false, true] {
                        let result = OriginalVideoNetworkPolicy.prefersOriginal(
                            mobile: true, connected: connected, wifi: wifi, cellular: cellular, tunnel: tunnel
                        )
                        #expect(result == ([connected, wifi, cellular, tunnel] == [true, true, false, false]))
                    }
                }
            }
        }
    }

    @MainActor @Test func originalSelectionDoesNotRequireRecentThumbnailDownloads() {
        let media = MediaLibraryController()
        #expect(!media.prefersOriginalVideo)
        media.videoNetworkPathChanged(directWiFi: true, metered: true)
        #expect(media.prefersOriginalVideo)
        #expect(!media.prefersHigherPanoramaQuality(originalBitrate: 5_000_000))
        media.videoNetworkPathChanged(directWiFi: false, metered: false)
        #expect(!media.prefersOriginalVideo)
        media.videoNetworkPathChanged(directWiFi: true, metered: false)
        #expect(media.prefersOriginalVideo)
    }

    @Test func hlsRecoveryExcludesAuthorizationNetworkAndPhotosFailures() {
        #expect(VideoPlaybackSession.canRecoverHLSFormatFailure(NSError(domain: "CoreMediaErrorDomain", code: 1_718_449_215)))
        #expect(VideoPlaybackSession.canRecoverHLSFormatFailure(AuthenticatedVideoStreamError.emptyHLSInitialization))
        #expect(VideoPlaybackSession.canRecoverHLSFormatFailure(AuthenticatedVideoStreamError.hlsInitializationTimedOut))
        #expect(VideoPlaybackSession.canRecoverHLSFormatFailure(NSError(domain: AVFoundationErrorDomain, code: -11828,
                                                                        userInfo: [NSUnderlyingErrorKey: NSError(domain: "CoreMediaErrorDomain", code: -12318)])))
        #expect(!VideoPlaybackSession.canRecoverHLSFormatFailure(AuthenticatedVideoStreamError.unauthorized))
        #expect(!VideoPlaybackSession.canRecoverHLSFormatFailure(URLError(.notConnectedToInternet)))
        #expect(!VideoPlaybackSession.canRecoverHLSFormatFailure(LocalPhotoDisplayEvidencePending.photoSourceNotConfirmed))
        #expect(!VideoPlaybackSession.canRecoverHLSFormatFailure(NSError(domain: "Unrelated", code: -12318)))
    }

    @Test func pendingPhotosSourceIsRetryableWithoutClaimingVideoIsMissing() {
        #expect(VideoPlaybackSession.normalizedFailure(for: LocalPhotoDisplayEvidencePending.photoSourceNotConfirmed) == .photoSourcePending)
        #expect(VideoPlaybackSession.normalizedFailure(for: LocalPhotoDisplayEvidencePending.rejectedDisplayIdentity) == .photoSourcePending)
        #expect(VideoPlaybackFailure.photoSourcePending.allowsRetry)
    }

    @Test func missingEndpointOffersRetryWithoutOriginalFallback() {
        #expect(VideoPlaybackSession.normalizedFailure(for: TimelineReadError.routeUnavailable) == .connectionRequired)
        #expect(VideoPlaybackFailure.connectionRequired.allowsRetry)
        #expect(!VideoPlaybackSession.canRecoverHLSFormatFailure(TimelineReadError.routeUnavailable))
    }

    @Test func bufferedSecondsUsesTheRangeContainingThePlayhead() {
        let first = CMTimeRange(
            start: CMTime(seconds: 0, preferredTimescale: 600),
            duration: CMTime(seconds: 5, preferredTimescale: 600)
        )
        let active = CMTimeRange(
            start: CMTime(seconds: 10, preferredTimescale: 600),
            duration: CMTime(seconds: 12, preferredTimescale: 600)
        )

        let seconds = VideoPlaybackSession.bufferedSecondsAhead(
            timeRanges: [NSValue(timeRange: first), NSValue(timeRange: active)],
            currentSeconds: 14
        )

        #expect(abs(seconds - 8) < 0.001)
    }

    @Test func bufferedSecondsIsZeroOutsideLoadedRanges() {
        let range = CMTimeRange(
            start: CMTime(seconds: 10, preferredTimescale: 600),
            duration: CMTime(seconds: 5, preferredTimescale: 600)
        )

        #expect(VideoPlaybackSession.bufferedSecondsAhead(
            timeRanges: [NSValue(timeRange: range)],
            currentSeconds: 3
        ) == 0)
        #expect(VideoPlaybackSession.bufferedSecondsAhead(
            timeRanges: [NSValue(timeRange: range)],
            currentSeconds: .nan
        ) == 0)
    }

    @Test func bufferedEndUsesTheRangeContainingThePlayhead() {
        let earlier = CMTimeRange(
            start: CMTime(seconds: 0, preferredTimescale: 600),
            duration: CMTime(seconds: 4, preferredTimescale: 600)
        )
        let active = CMTimeRange(
            start: CMTime(seconds: 8, preferredTimescale: 600),
            duration: CMTime(seconds: 10, preferredTimescale: 600)
        )

        #expect(VideoPlaybackSession.bufferedEndSeconds(
            timeRanges: [NSValue(timeRange: earlier), NSValue(timeRange: active)],
            currentSeconds: 12
        ) == 18)
    }

    @Test func transportFailuresKeepTheirUserRelevantCategory() {
        #expect(VideoPlaybackSession.normalizedFailure(
            for: AuthenticatedVideoStreamError.unauthorized
        ) == .authentication)
        #expect(VideoPlaybackSession.normalizedFailure(
            for: AuthenticatedVideoStreamError.invalidRange
        ) == .invalidRange)
        #expect(VideoPlaybackSession.normalizedFailure(
            for: AuthenticatedVideoStreamError.network(retryable: true)
        ) == .network(retryable: true))
        #expect(VideoPlaybackSession.normalizedFailure(
            for: AuthenticatedVideoStreamError.cancelled
        ) == nil)
    }

    @Test func nativePlaybackErrorsSeparateDecoderAndConnectivityFailures() {
        let decoder = NSError(
            domain: AVFoundationErrorDomain,
            code: AVError.decoderNotFound.rawValue
        )
        let offline = NSError(
            domain: NSURLErrorDomain,
            code: URLError.notConnectedToInternet.rawValue
        )

        #expect(VideoPlaybackSession.normalizedFailure(for: decoder) == .unsupportedMedia)
        #expect(VideoPlaybackSession.normalizedFailure(for: offline) == .network(retryable: true))
    }

    @Test func firstFrameReadinessDoesNotRegressDuringControllerRelayout() {
        #expect(!ViewerVideoReadiness.resolved(current: false, reported: false))
        #expect(ViewerVideoReadiness.resolved(current: false, reported: true))
        #expect(ViewerVideoReadiness.resolved(current: true, reported: false))
    }

    @Test @MainActor func failedPlaybackSurvivesSuspension() {
        let session = VideoPlaybackSession(assetID: "video")

        session.markFirstFrameTimedOut(generation: session.generation)
        session.suspend()

        #expect(session.phase == .failed(.firstFrameTimedOut))
    }

    @Test @MainActor func interruptedPreparationReturnsToPreparing() async {
        let session = VideoPlaybackSession(assetID: "video")

        session.suspend()
        #expect(session.phase == .suspended)

        await session.resumeFromSuspension()
        #expect(session.phase == .preparing)
    }

    @Test func retryPolicyRejectsPermanentFailures() {
        #expect(VideoPlaybackFailure.network(retryable: true).allowsRetry)
        #expect(!VideoPlaybackFailure.network(retryable: false).allowsRetry)
        #expect(!VideoPlaybackFailure.authentication.allowsRetry)
        #expect(!VideoPlaybackFailure.unavailable.allowsRetry)
        #expect(!VideoPlaybackFailure.unsupportedMedia.allowsRetry)
        #expect(VideoPlaybackFailure.playbackServiceReset.allowsRetry)
        #expect(VideoPlaybackFailure.invalidRange.allowsRetry)
        #expect(VideoPlaybackFailure.audioSession.allowsRetry)
        #expect(VideoPlaybackFailure.firstFrameTimedOut.allowsRetry)
        #expect(!VideoPlaybackFailure.unknown.allowsRetry)
    }
}
