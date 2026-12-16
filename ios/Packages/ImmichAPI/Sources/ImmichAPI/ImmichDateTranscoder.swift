import Foundation
import OpenAPIRuntime

/// Immich emits both RFC 3339 timestamps and timeline timestamps whose missing zone is
/// intentionally interpreted as UTC by the official clients.
final class ImmichDateTranscoder: DateTranscoder, @unchecked Sendable {
    private let lock = NSLock()
    private let fractionalFormatter: ISO8601DateFormatter
    private let wholeSecondsFormatter: ISO8601DateFormatter

    init() {
        let fractionalFormatter = ISO8601DateFormatter()
        fractionalFormatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        self.fractionalFormatter = fractionalFormatter

        let wholeSecondsFormatter = ISO8601DateFormatter()
        wholeSecondsFormatter.formatOptions = [.withInternetDateTime]
        self.wholeSecondsFormatter = wholeSecondsFormatter
    }

    func encode(_ date: Date) throws -> String {
        lock.withLock {
            fractionalFormatter.string(from: date)
        }
    }

    /// 时间桶批量返回固定的 UTC 毫秒格式。值类型解析不需要争用共享 formatter 的锁。
    private static let utcMilliseconds = Date.ISO8601FormatStyle(includingFractionalSeconds: true)

    private static func timelineDate(_ value: String) -> Date? {
        guard value.utf8.withContiguousStorageIfAvailable({ bytes in
            guard bytes.count == 24,
                  bytes[4] == UInt8(ascii: "-"), bytes[7] == UInt8(ascii: "-"),
                  bytes[10] == UInt8(ascii: "T"), bytes[13] == UInt8(ascii: ":"),
                  bytes[16] == UInt8(ascii: ":"), bytes[19] == UInt8(ascii: "."),
                  bytes[23] == UInt8(ascii: "Z") else { return false }
            for i in bytes.indices {
                switch i {
                case 4, 7, 10, 13, 16, 19, 23: continue
                default: guard (48 ... 57).contains(bytes[i]) else { return false }
                }
            }
            // FormatStyle 会自动进位越界日期，边界值交给原解析器校验。
            func pair(_ i: Int) -> Int {
                Int(bytes[i] - 48) * 10 + Int(bytes[i + 1] - 48)
            }
            let month = pair(5)
            let day = pair(8)
            return (19 ... 29).contains(pair(0)) && (1 ... 12).contains(month)
                && (1 ... 31).contains(day) && (day <= 28 || month != 2)
                && (day < 31 || ![4, 6, 9, 11].contains(month))
                && pair(11) < 24 && pair(14) < 60 && pair(17) < 60
        }) == true, let date = try? utcMilliseconds.parse(value) else { return nil }
        // 保留旧解析器的 Unix 毫秒舍入路径，避免同一张图的版本因浮点尾差失效。
        return Date(timeIntervalSince1970: (date.timeIntervalSince1970 * 1000).rounded() / 1000)
    }

    func decode(_ dateString: String) throws -> Date {
        if let date = Self.timelineDate(dateString) {
            return date
        }
        let candidate = Self.assumingUTCWhenMissing(from: dateString)
        let decoded = lock.withLock {
            fractionalFormatter.date(from: candidate) ?? wholeSecondsFormatter.date(from: candidate)
        }
        guard let decoded else {
            throw DecodingError.dataCorrupted(
                .init(
                    codingPath: [],
                    debugDescription: "Expected an Immich ISO 8601 date-time."
                )
            )
        }
        return decoded
    }

    private static func assumingUTCWhenMissing(from value: String) -> String {
        var normalized = value
        if normalized.count > 10 {
            let separator = normalized.index(normalized.startIndex, offsetBy: 10)
            if normalized[separator] == " " {
                normalized.replaceSubrange(separator ... separator, with: "T")
            }
        }
        if normalized.hasSuffix("z") {
            normalized.removeLast()
            normalized.append("Z")
        }
        guard let timeSeparator = normalized.firstIndex(of: "T") else {
            return normalized
        }
        let time = normalized[normalized.index(after: timeSeparator)...]
        let hasExplicitZone = normalized.hasSuffix("Z") || time.contains("+") || time.contains("-")
        return hasExplicitZone ? normalized : normalized + "Z"
    }
}
