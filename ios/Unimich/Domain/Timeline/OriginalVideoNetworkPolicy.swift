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

/// 弱网只调节同一份多档清单。降档看缓冲是否快耗尽，升档需要持续余量，避免来回切换。
nonisolated struct MobileHLSBufferPolicy {
    enum Tier {
        case fallback, standard, unrestricted

        var peak: Double {
            switch self {
            case .fallback: 1_200_000
            case .standard: 2_400_000
            case .unrestricted: 0
            }
        }
    }

    // 从 480p 恢复时系统通常先试 720p，即使此时已解除上限。
    func warmHigh(height: Double) -> Bool {
        tier == .unrestricted && height >= 720
    }

    // HLS 每片约一秒。为切档时相邻的独立帧提前准备一个批次，避免请求越过片尾。
    func warmSegment(from previous: Tier, position: Double, ahead: Double, duration: Double, height: Double) -> Int? {
        guard previous != tier, tier != .fallback, previous != .unrestricted,
              height > 0, height < (tier == .standard ? 720 : 1080),
              position >= 0, ahead >= 10, duration.isFinite, position + ahead + 3 < duration,
              position + ahead < Double(Int32.max) else { return nil }
        // 弱网直接解除上限时，AVPlayer 可能从当前帧重取高清片，而非接在旧缓冲后。
        if recoveryStart != nil || (previous == .fallback && tier == .unrestricted && height < 720) { return Int(position) }
        return max(0, Int(position + ahead) - 1)
    }

    private var startedSecondBatch = false

    mutating func shouldWarmSecondBatch(position: Double, height: Double, duration: Double) -> Bool {
        guard !startedSecondBatch, tier == .fallback, position > 0, position < 3,
              height > 0, height <= 480, duration > 9 else { return false }
        startedSecondBatch = true
        return true
    }

    private(set) var tier: Tier = .fallback
    private(set) var target = 15.0
    private var previous: (position: Double, ahead: Double, height: Double)?
    private var lastDrop = -30.0
    private var transfer: (bytes: Int64, active: Double, position: Double)?
    private var standardSince: Double?
    private var fastSince: Double?
    private var lastBurst: Double?
    private var recoveryStart: Double?
    private var fastUntil = -1.0

    // accessLog 按事件累计。只用近期实际传输时间，不把预缓冲填满后的空闲时间计入带宽。
    private mutating func sample(bytes: Int64, active: Double, position: Double) {
        guard bytes >= 0, active.isFinite, active >= 0 else { return }
        guard let transfer, bytes >= transfer.bytes, active >= transfer.active,
              position - transfer.position <= 6 else {
            lastBurst = nil
            self.transfer = (bytes, active, position)
            return
        }
        let count = bytes - transfer.bytes
        let seconds = active - transfer.active
        guard count >= 160_000, seconds > 0 else { return }
        let rate = Double(count) * 8 / seconds
        // 连续两次高速传输才提前尝试相邻档，避免累计均值掩盖隧道恢复。
        if rate >= 18_000_000 {
            if tier == .fallback, let lastBurst, position - lastBurst <= 4 { recoveryStart = position }
            lastBurst = position
        } else {
            lastBurst = nil
        }
        fastUntil = rate >= 5_200_000 ? position + 4 : -1
        self.transfer = (bytes, active, position)
    }

    mutating func update(position: Double, ahead: Double, height: Double, throughput: Double,
                         bytes: Int64 = -1, active: Double = -1) {
        guard position.isFinite, ahead.isFinite, ahead >= 0 else { return }
        let elapsed = position - (previous?.position ?? position)
        guard previous == nil || elapsed < 0 || elapsed >= 0.5 else { return }
        defer { previous = (position, ahead, height) }
        guard let previous, elapsed > 0, elapsed < 2 else {
            transfer = nil
            lastBurst = nil
            recoveryStart = nil
            fastUntil = -1
            standardSince = nil
            fastSince = nil
            if elapsed < 0 { lastDrop = position }
            return
        }
        let change = ahead - previous.ahead
        sample(bytes: bytes, active: active, position: position)
        let fast = position <= fastUntil || (throughput.isFinite && throughput >= 5_200_000)
        let sustainable = fast || (throughput.isFinite && throughput >= 2_200_000)
        standardSince = sustainable ? (standardSince ?? position) : nil
        fastSince = fast ? (fastSince ?? position) : nil
        // 从保底档重取高清时，首个新画面可能仅上报新档的短缓冲。
        // 只忽略这一次跨档突变，下一次采样仍正常降档，紧急水位始终生效。
        if (tier == .unrestricted || recoveryStart != nil), previous.height > 0,
           (previous.height < 720 && height >= 720 || recoveryStart != nil && previous.height < 1080 && height >= 1080),
           previous.ahead >= 10, ahead >= 1.5, ahead < 8 { return }
        if position >= 3, ahead < 1.5 || (ahead < 8 && change < -0.3 && tier != .fallback) {
            tier = ahead < 1.5 || height < 1000 ? .fallback : .standard
            recoveryStart = nil
            lastBurst = nil
            target = 20
            lastDrop = position
            return
        }
        guard position - lastDrop >= 8 else { return }
        if let start = recoveryStart {
            if position - start > 25 {
                recoveryStart = nil
            } else if tier == .fallback, position >= 12, ahead >= 12, fast {
                tier = .standard
                return
            } else if tier == .standard, height >= 720, height < 1080,
                      position - start >= 6, ahead >= 12, fast, throughput >= 4_000_000 {
                // 720p 已重新填满缓冲且最近传输仍够快，按当前帧准备下一档。
                tier = .unrestricted
                target = 15
                return
            } else if tier == .standard, height < 720 {
                return
            }
        }
        if tier == .fallback {
            // 缓冲充足不代表下一档能持续下载。AVPlayer 切档后可能短暂超出建议峰值。
            guard position >= 12, ahead >= 12, let standardSince, position - standardSince >= 5 else { return }
            tier = .standard
        }
        if position >= 18, ahead >= 10, let fastSince, position - fastSince >= 5 {
            tier = .unrestricted
            target = 15
        }
    }
}
