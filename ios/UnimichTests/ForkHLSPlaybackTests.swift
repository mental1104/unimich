import Foundation
import Testing
@testable import Unimich

/// 能力探测不得触发主列表；旧服务端与临时故障必须保持不同语义。
struct ForkHLSPlaybackTests {
    @Test(arguments: ["enabled", "disabled", "legacy", "future", "unauthorized", "busy", "oversize"])
    func capabilityNeverReadsMedia(_ mode: String) async throws {
        let settings = URLSessionConfiguration.ephemeral
        settings.protocolClasses = [HLSCapabilityFixture.self]
        let url = try #require(URL(string: "https://hls-capability.invalid/\(mode)/api"))
        do {
            let enabled = try await ForkHLSPlayback.supported(baseURL: url, authorization: "Bearer fixture", settings: settings)
            #expect(!["unauthorized", "busy", "oversize"].contains(mode))
            #expect(enabled == (mode == "enabled"))
        } catch AuthenticatedVideoStreamError.unauthorized {
            #expect(mode == "unauthorized")
        } catch AuthenticatedVideoStreamError.unavailable(statusCode: 503) {
            #expect(mode == "busy")
        } catch AuthenticatedVideoStreamError.invalidResponse {
            #expect(mode == "oversize")
        }
    }

    @Test func mobileHDOnlyChangesTheMasterPlaylist() throws {
        let root = try #require(URL(string: "https://test.invalid/api/assets/a"))
        let url = try #require(URL(string: "https://test.invalid/api/fork/video-playback/a/session/main.m3u8"))
        let playback = ForkHLSPlayback(stream: .init(assetID: "a", url: url, authorization: "Bearer test"), assetRoot: root)
        #expect(playback.masterURL(mobileHD: true).absoluteString == url.absoluteString + "?profile=mobile-hd")
        #expect(playback.masterURL(mobileHD: false) == url)
        #expect(playback.stream.url == url)
    }

    @Test func mobileRateProbeIsConfinedToThisAssetsHEVCPlaylist() throws {
        let root = try #require(URL(string: "https://test.invalid/base/api/assets/a"))
        let url = try #require(URL(string: "https://test.invalid/base/api/fork/video-playback/a/session/main.m3u8"))
        let playback = ForkHLSPlayback(stream: .init(assetID: "a", url: url, authorization: "Bearer test"), assetRoot: root)
        let session = "11111111-2222-4333-8444-555555555555"
        let header = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=3780000,RESOLUTION=1080x1920,CODECS=\"hvc1.1.6.L123.B0,mp4a.40.2\"\n"
        let relative = "../../../../assets/a/video/stream/\(session)/19/playlist.m3u8"
        let master = playback.masterURL(mobileHD: true)
        let valid = header + relative
        let hdURL = try #require(playback.mobilePlaylist(valid, master: master, high: true))
        let original = valid.replacingOccurrences(of: "1080x1920", with: "3840x2160").replacingOccurrences(of: "/19/", with: "/20/")
        #expect(playback.hasOriginal(original, high: hdURL))
        #expect(!playback.hasOriginal(valid, high: hdURL))
        #expect(!playback.hasOriginal(original.replacingOccurrences(of: session, with: "another"), high: hdURL))
        #expect(!playback.hasOriginal(original.replacingOccurrences(of: "/a/", with: "/b/"), high: hdURL))
        #expect(playback.mobilePlaylist(valid, master: master, high: true)?.absoluteString == root.absoluteString + "/video/stream/\(session)/19/playlist.m3u8")
        #expect(playback.mobilePlaylist(valid.replacingOccurrences(of: "1080x1920", with: "1920x1080"), master: master, high: true) != nil)
        let low = valid.replacingOccurrences(of: "3780000", with: "2227500").replacingOccurrences(of: "1080x1920", with: "720x1280").replacingOccurrences(of: "/19/", with: "/18/")
        #expect(playback.mobilePlaylist(low, master: master, high: false)?.absoluteString == root.absoluteString + "/video/stream/\(session)/18/playlist.m3u8")
        let fallback = low.replacingOccurrences(of: "2227500", with: "1053000")
            .replacingOccurrences(of: "720x1280", with: "480x854").replacingOccurrences(of: "/18/", with: "/21/")
        let fallbackURL = try #require(playback.mobilePlaylist(fallback, master: master, tier: .fallback))
        #expect(playback.warmRequest(playlist: fallbackURL, segment: 27).url?.lastPathComponent == "seg_27.m4s")
        #expect(playback.mobilePlaylist(low, master: master, tier: .fallback) == nil)
        let warm = playback.warmRequest(playlist: try #require(playback.mobilePlaylist(low, master: master, high: false)), segment: 8)
        #expect(warm.httpMethod == "HEAD")
        #expect(warm.value(forHTTPHeaderField: "Authorization") == "Bearer test")
        #expect(warm.url?.absoluteString == root.absoluteString + "/video/stream/\(session)/18/seg_8.m4s")
        #expect(playback.mobilePlaylist(valid, master: master, high: false) == nil)
        for other in ["https://other.invalid/x", "//other.invalid/x", relative + "?token=other", relative.replacingOccurrences(of: "/a/", with: "/b/"), relative.replacingOccurrences(of: "/19/", with: "/18/")] {
            #expect(playback.mobilePlaylist(header + other, master: master, high: true) == nil)
        }
        #expect(playback.mobilePlaylist(valid.replacingOccurrences(of: "3780000", with: "6075000"), master: master, high: true) == nil)
    }

    @Test func transientVideoFailuresRemainRetryable() {
        for code in [429, 500, 502, 503, 504, 599] {
            #expect(VideoPlaybackSession.normalizedFailure(for: AuthenticatedVideoStreamError.unavailable(statusCode: code)) == .network(retryable: true))
        }
        #expect(VideoPlaybackSession.normalizedFailure(for: AuthenticatedVideoStreamError.hlsInitializationTimedOut) == .network(retryable: true))
    }
}

/// 只接受能力路径及现有认证；任何媒体读取都会令测试失败。
private final nonisolated class HLSCapabilityFixture: URLProtocol, @unchecked Sendable {
    override class func canInit(with request: URLRequest) -> Bool {
        request.url?.host == "hls-capability.invalid"
    }

    override class func canonicalRequest(for request: URLRequest) -> URLRequest {
        request
    }

    /// 返回可控能力、认证与过载响应，不构造播放会话。
    override func startLoading() {
        guard let url = request.url, url.path.hasSuffix("/api/fork/video-playback/capabilities"),
              request.value(forHTTPHeaderField: "Authorization") == "Bearer fixture"
        else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL)); return
        }
        let mode = url.pathComponents[1]
        let status = switch mode { case "legacy": 404; case "unauthorized": 401; case "busy": 503; default: 200 }
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!
        let body = mode == "oversize" ? String(repeating: "x", count: 4097)
            : "{\"version\":\(mode == "future" ? 2 : 1),\"realtimeTranscoding\":\(mode == "disabled" ? "false" : "true")}"
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
