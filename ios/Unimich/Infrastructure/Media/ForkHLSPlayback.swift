import AVFoundation
import Foundation

/// 一次详情打开持有的远端 HLS 租约；URL 只含随机打开 ID，不含认证凭据。
nonisolated struct ForkHLSPlayback: Sendable {
    let stream: AuthenticatedVideoStreamConfiguration
    let assetRoot: URL

    /// 只查询独立能力入口，不请求主列表或触发转码；404 表示旧服务端。
    /// - Parameters: baseURL 为当前已验证 API 根地址，authorization 为该账号现有 Bearer 认证。
    /// - Returns: 支持本协议且已开启 HLS 时为 true；认证或临时服务故障继续抛错。
    @concurrent static func supported(baseURL: URL, authorization: String,
                                      settings: URLSessionConfiguration = .ephemeral) async throws -> Bool
    {
        struct Capability: Decodable { let version: Int; let realtimeTranscoding: Bool }
        settings.httpCookieStorage = nil
        settings.urlCache = nil
        settings.timeoutIntervalForResource = 10
        let session = URLSession(configuration: settings, delegate: MediaRedirectAuthorizationDelegate(), delegateQueue: nil)
        defer { session.invalidateAndCancel() }
        let url = baseURL.appending(path: "fork/video-playback/capabilities")
        var request = URLRequest(url: url)
        request.timeoutInterval = 8
        request.setValue(authorization, forHTTPHeaderField: "Authorization")
        let (bytes, raw) = try await session.bytes(for: request)
        defer { bytes.task.cancel() }
        guard let response = raw as? HTTPURLResponse,
              response.url?.host == url.host, response.url?.scheme == url.scheme,
              response.url?.port == url.port else { throw AuthenticatedVideoStreamError.invalidResponse }
        if response.statusCode == 404 {
            return false
        }
        if [401, 403].contains(response.statusCode) {
            throw AuthenticatedVideoStreamError.unauthorized
        }
        guard response.statusCode == 200 else { throw AuthenticatedVideoStreamError.unavailable(statusCode: response.statusCode) }
        var data = Data()
        for try await byte in bytes {
            guard data.count < 4096 else { throw AuthenticatedVideoStreamError.invalidResponse }
            data.append(byte)
        }
        let capability = try JSONDecoder().decode(Capability.self, from: data)
        return capability.version == 1 && capability.realtimeTranscoding
    }

    /// 清晰度只作用于主清单；原地址继续用于 Cookie 范围和释放会话。
    func masterURL(mobileHD: Bool) -> URL {
        mobileHD ? stream.url.appending(queryItems: [URLQueryItem(name: "profile", value: "mobile-hd")]) : stream.url
    }

    /// 只接受当前资产移动 HEVC 的相对路径，服务端返回的文本不能决定请求主机。
    func mobilePlaylist(_ body: String, master: URL, high: Bool) -> URL? {
        mobilePlaylist(body, master: master, tier: high ? .unrestricted : .standard)
    }

    func mobilePlaylist(_ body: String, master: URL, tier: MobileHLSBufferPolicy.Tier) -> URL? {
        let (width, bandwidth, index) = switch tier {
        case .fallback: (480, 1_053_000, 21)
        case .standard: (720, 2_227_500, 18)
        case .unrestricted: (1080, 3_780_000, 19)
        }
        let lines = body.split(whereSeparator: \.isNewline)
        guard lines.first == "#EXTM3U", lines.count < 24 else { return nil }
        for (header, path) in zip(lines, lines.dropFirst()) {
            guard header.hasPrefix("#EXT-X-STREAM-INF:BANDWIDTH=\(bandwidth),"),
                  header.contains("CODECS=\"hvc1"), header.contains("x\(width),") || header.contains("RESOLUTION=\(width)x") else { continue }
            let parts = path.split(separator: "/")
            guard parts.count == 11, let session = UUID(uuidString: String(parts[8])) else { continue }
            let expected = "../../../../assets/\(stream.assetID)/video/stream/\(session.uuidString.lowercased())/\(index)/playlist.m3u8"
            guard path == expected else { continue }
            return URL(string: expected, relativeTo: master)?.absoluteURL
        }
        return nil
    }

    nonisolated struct Selection {
        let playlist: URL?
        let measuredFast: Bool?
        var originalPlaylist: URL?
        static let automatic = Selection(playlist: nil, measuredFast: nil)
    }

    func hasOriginal(_ body: String, high: URL) -> Bool {
        let session = high.deletingLastPathComponent().deletingLastPathComponent().lastPathComponent
        let path = "../../../../assets/\(stream.assetID)/video/stream/\(session)/20/playlist.m3u8"
        let lines = body.split(whereSeparator: \.isNewline)
        return zip(lines, lines.dropFirst()).contains { header, next in
            next == path && header.hasPrefix("#EXT-X-STREAM-INF:") && header.contains("RESOLUTION=3840x2160,")
                && header.contains("CODECS=\"hvc1")
        }
    }

    /// 仅测实际首片前 128 KiB 的响应体，不把服务器等待首字节的耗时算进下载速度。
    @concurrent func selectHD(recentFast: Bool?, currentHD: Bool? = nil, original: Bool = false, warmTier: MobileHLSBufferPolicy.Tier? = nil) async -> Selection {
        if recentFast == false {
            return .automatic
        }
        let master = original ? stream.url.appending(queryItems: [URLQueryItem(name: "profile", value: "mobile-original")]) : masterURL(mobileHD: true)
        let settings = URLSessionConfiguration.ephemeral
        settings.httpCookieStorage = nil
        settings.urlCache = nil
        if currentHD != nil || original { settings.allowsCellularAccess = false }
        settings.timeoutIntervalForResource = 3
        let rate = LockedState(0.0)
        let delegate = MediaRedirectAuthorizationDelegate(includeFastTransfers: true) { sample in rate.withLock { $0 = sample.bitsPerSecond } }
        let client = URLSession(configuration: settings, delegate: delegate, delegateQueue: nil)
        defer { client.invalidateAndCancel() }
        do {
            var request = URLRequest(url: master)
            request.setValue(stream.authorization, forHTTPHeaderField: "Authorization")
            let (bytes, response) = try await client.bytes(for: request)
            defer { bytes.task.cancel() }
            guard (response as? HTTPURLResponse)?.statusCode == 200 else { return .automatic }
            var data = Data()
            for try await byte in bytes {
                guard data.count < 8192 else { return .automatic }
                data.append(byte)
            }
            let body = String(decoding: data, as: UTF8.self)
            if let warmTier {
                return Selection(playlist: mobilePlaylist(body, master: master, tier: warmTier), measuredFast: nil)
            }
            guard let high = mobilePlaylist(body, master: master, high: true),
                  let low = mobilePlaylist(body, master: master, high: false),
                  high.deletingLastPathComponent().deletingLastPathComponent() == low.deletingLastPathComponent().deletingLastPathComponent() else { return .automatic }
            if original, hasOriginal(body, high: high) {
                let source = high.deletingLastPathComponent().deletingLastPathComponent()
                    .appending(path: "20/playlist.m3u8")
                return Selection(playlist: high, measuredFast: nil, originalPlaylist: source)
            }
            if let currentHD { return Selection(playlist: currentHD ? high : low, measuredFast: nil) }
            if recentFast == true {
                return Selection(playlist: high, measuredFast: nil)
            }
            try Task.checkCancellation()
            request.url = high.deletingLastPathComponent().appending(path: "seg_0.m4s")
            request.setValue("bytes=0-131071", forHTTPHeaderField: "Range")
            let (sample, reply) = try await client.data(for: request)
            let measured = rate.withLock { $0 }
            guard (reply as? HTTPURLResponse)?.statusCode == 206, (65536 ... 131_072).contains(sample.count),
                  measured.isFinite, measured > 0 else { return .automatic }
            let fast = measured >= 5_200_000
            return Selection(playlist: fast ? high : low, measuredFast: fast)
        } catch { return .automatic }
    }

    /// 移动 HEVC 每批生成八片。首帧后用同一租约预热第二批，HEAD 不下载分片正文。
    @concurrent func warmSecondBatch(high: Bool) async {
        guard let playlist = await selectHD(recentFast: nil, currentHD: high).playlist,
              !Task.isCancelled else { return }
        await warm(playlist: playlist, segment: 8, cellular: false)
    }

    // 只触发服务器准备下一档，不下载视频正文，也不另开播放器。
    @concurrent func warmAdaptive(tier: MobileHLSBufferPolicy.Tier, segment: Int) async {
        guard let playlist = await selectHD(recentFast: nil, warmTier: tier).playlist,
              !Task.isCancelled else { return }
        await warm(playlist: playlist, segment: segment, cellular: true)
    }

    @concurrent private func warm(playlist: URL, segment: Int, cellular: Bool) async {
        let settings = URLSessionConfiguration.ephemeral
        settings.httpCookieStorage = nil
        settings.urlCache = nil
        settings.allowsCellularAccess = cellular
        settings.timeoutIntervalForResource = cellular ? 3 : 8
        let client = URLSession(configuration: settings, delegate: MediaRedirectAuthorizationDelegate(), delegateQueue: nil)
        defer { client.invalidateAndCancel() }
        let request = warmRequest(playlist: playlist, segment: segment)
        _ = try? await client.data(for: request)
    }

    func warmRequest(playlist: URL, segment: Int) -> URLRequest {
        var request = URLRequest(url: playlist.deletingLastPathComponent().appending(path: "seg_\(segment).m4s"))
        request.httpMethod = "HEAD"
        request.setValue(stream.authorization, forHTTPHeaderField: "Authorization")
        return request
    }

    /// 将同一次打开的主列表直接交给 AVFoundation；两个 Cookie 分别限制到 Fork 和官方资产路径。
    /// - Returns: 原生自适应 HLS 资产或本次实测选定的高清分支。
    func asset(mobileHD: Bool, selected: URL? = nil, wifiOnly: Bool = false) throws -> AVURLAsset {
        let masterCookie = try AuthenticatedVideoStreamSource.playbackCookie(configuration: stream)
        let mediaCookie = try AuthenticatedVideoStreamSource.playbackCookie(configuration: .init(
            assetID: stream.assetID, url: assetRoot.appending(path: "video/playback"), authorization: stream.authorization
        ))
        return AVURLAsset(url: selected ?? masterURL(mobileHD: mobileHD), options: [AVURLAssetAllowsCellularAccessKey: !wifiOnly, AVURLAssetHTTPCookiesKey: [masterCookie, mediaCookie],
                                                                                    AVURLAssetOverrideMIMETypeKey: "application/vnd.apple.mpegurl"])
    }

    /// 关闭详情后尽力释放本次租约；调用方先验证账号和地址仍有效，失败由服务端租约过期回收。
    @concurrent func release() async {
        let settings = URLSessionConfiguration.ephemeral
        settings.httpCookieStorage = nil
        settings.urlCache = nil
        settings.timeoutIntervalForResource = 5
        let session = URLSession(configuration: settings)
        defer { session.invalidateAndCancel() }
        var request = URLRequest(url: stream.url.deletingLastPathComponent())
        request.httpMethod = "DELETE"
        request.timeoutInterval = 4
        request.setValue(stream.authorization, forHTTPHeaderField: "Authorization")
        _ = try? await session.data(for: request)
    }
}
