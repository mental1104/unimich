import Foundation

/// 只在原生客户端选择普通云端视频的播放方式。路径未知、混用蜂窝或经过隧道时保留 HLS。
nonisolated enum OriginalVideoNetworkPolicy {
    static func prefersOriginal(mobile: Bool, connected: Bool, wifi: Bool, cellular: Bool, tunnel: Bool) -> Bool {
        mobile && connected && wifi && !cellular && !tunnel
    }
}

/// 全景视频仍用近期吞吐量选择 HLS 档位，普通视频不依赖缩略图请求的测速结果。
nonisolated struct VideoNetworkSample: Sendable {
    let endpoint: URL
    let privatePeer: Bool
    let bitsPerSecond: Double
    let recordedAt: Date

    static func isPrivatePeer(_ address: String) -> Bool {
        let value = address.lowercased().replacingOccurrences(of: "::ffff:", with: "")
        let parts = value.split(separator: ".").compactMap { Int($0) }
        if parts.count == 4, parts.allSatisfy({ (0 ... 255).contains($0) }) {
            return parts[0] == 10 || (parts[0] == 172 && (16 ... 31).contains(parts[1]))
                || (parts[0] == 192 && parts[1] == 168)
        }
        return value.contains(":") && (value.hasPrefix("fc") || value.hasPrefix("fd"))
    }

    static func sameOrigin(_ lhs: URL, _ rhs: URL) -> Bool {
        func port(_ value: URL) -> Int? {
            value.port ?? (value.scheme == "https" ? 443 : value.scheme == "http" ? 80 : nil)
        }
        return lhs.scheme?.lowercased() == rhs.scheme?.lowercased() && lhs.host?.lowercased() == rhs.host?.lowercased()
            && port(lhs) == port(rhs)
    }

    func prefersOriginal(endpoint current: URL, unmeteredWiFi: Bool, originalBitrate: Double?, now: Date) -> Bool {
        let age = now.timeIntervalSince(recordedAt)
        guard unmeteredWiFi, privatePeer, Self.sameOrigin(endpoint, current), (0 ... 30).contains(age),
              let originalBitrate, originalBitrate.isFinite, originalBitrate > 0, bitsPerSecond.isFinite else { return false }
        return bitsPerSecond >= max(20_000_000, originalBitrate * 2.5)
    }
}
