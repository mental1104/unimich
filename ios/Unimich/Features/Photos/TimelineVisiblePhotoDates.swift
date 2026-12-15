import Foundation
import SwiftUI

/// 只描述当前实际可读视口的墙上日期，不受预热窗口或后台目录日期影响。
nonisolated struct TimelineVisiblePhotoDates: Equatable, Sendable {
    let start: Date
    let end: Date

    init?(dates: [Date]) {
        guard let first = dates.min(), let last = dates.max() else { return nil }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        start = calendar.startOfDay(for: first)
        end = calendar.startOfDay(for: last)
    }
}

struct TimelineVisiblePhotoDateLabel: View, Equatable {
    let dates: TimelineVisiblePhotoDates

    // 日期范围在连续滚动时频繁变化，主线程只初始化一次区间格式器。
    private static let formatter: DateIntervalFormatter = {
        let formatter = DateIntervalFormatter()
        formatter.locale = .autoupdatingCurrent
        formatter.timeZone = TimeZone(secondsFromGMT: 0)
        formatter.dateStyle = .medium
        formatter.timeStyle = .none
        return formatter
    }()

    var body: some View {
        let title = Self.formatter.string(from: dates.start, to: dates.end)
        Text(title)
            .font(.subheadline.weight(.semibold))
            .lineLimit(2)
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .background(.ultraThinMaterial, in: .capsule)
            .accessibilityIdentifier("timeline-visible-date-range")
            .allowsHitTesting(false)
        #if DEBUG
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { frame in
                LiveDeviceAcceptanceProbe.current?.visibleDateLabel(frame: frame)
            }
        #endif
    }
}
