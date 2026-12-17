import Foundation

nonisolated enum TimelineCaptureDateFormatting {
    static func monthAndYear(from date: Date) -> String {
        var style = Date.FormatStyle().month(.wide).year()
        style.timeZone = TimeZone(secondsFromGMT: 0)!
        return date.formatted(style)
    }

    private struct FormatterKey: Hashable {
        let dateStyle: DateFormatter.Style
        let timeStyle: DateFormatter.Style
        let localeIdentifier: String
    }

    private static let formatters = LockedState<[FormatterKey: DateFormatter]>([:])

    static func string(
        from date: Date,
        dateStyle: DateFormatter.Style,
        timeStyle: DateFormatter.Style,
        locale: Locale = .autoupdatingCurrent
    ) -> String {
        let key = FormatterKey(
            dateStyle: dateStyle,
            timeStyle: timeStyle,
            localeIdentifier: locale.identifier
        )
        return formatters.withLock { formatters in
            if let formatter = formatters[key] {
                return formatter.string(from: date)
            }
            let formatter = DateFormatter()
            var calendar = Calendar.autoupdatingCurrent
            calendar.timeZone = TimeZone(secondsFromGMT: 0)!
            formatter.calendar = calendar
            formatter.locale = locale
            formatter.timeZone = calendar.timeZone
            formatter.dateStyle = dateStyle
            formatter.timeStyle = timeStyle
            formatters[key] = formatter
            return formatter.string(from: date)
        }
    }
}

nonisolated enum TimelineOrder: Hashable, Sendable {
    case ascending
    case descending
}

nonisolated enum TimelineOrderBy: Hashable, Sendable {
    case takenAt
    case createdAt
}

nonisolated enum TimelineVisibility: Codable, Hashable, Sendable {
    case archive
    case timeline
    case hidden
    case locked
    case unknown(String)
}

nonisolated struct TimelineQuery: Hashable, Sendable {
    var albumID: String?
    var order: TimelineOrder = .descending
    var orderBy: TimelineOrderBy = .takenAt
    var visibility: TimelineVisibility? = .timeline
    var includesTrashed = false
    var includesStacks = false
    var includesPartners = true
    var isFavorite: Bool?
    var personID: String?
    var userID: String?
}

nonisolated struct TimelineBucketID: Codable, Hashable, Identifiable, RawRepresentable, Sendable {
    let rawValue: String

    var id: String {
        rawValue
    }

    var displayDate: Date? {
        if let date = try? Date(rawValue, strategy: .iso8601) {
            return date
        }
        let formatter = DateFormatter()
        formatter.calendar = Calendar(identifier: .gregorian)
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = TimeZone(secondsFromGMT: 0)
        formatter.dateFormat = "yyyy-MM-dd"
        return formatter.date(from: rawValue)
    }
}

nonisolated struct TimelineBucketSummary: Codable, Hashable, Identifiable, Sendable {
    let id: TimelineBucketID
    let assetCount: Int

    var displayInterval: DateInterval? {
        guard let start = id.displayDate else { return nil }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        guard let end = calendar.date(byAdding: .day, value: 1, to: start) else { return nil }
        return DateInterval(start: start, end: end)
    }
}

nonisolated enum TimelineMediaKind: Codable, Hashable, Sendable {
    case image
    case video
    case audio
    case other
}

nonisolated struct TimelineStackSummary: Codable, Hashable, Sendable {
    let id: String
    let assetCount: Int
}

nonisolated struct TimelinePlace: Codable, Hashable, Identifiable, Sendable {
    let city: String?
    let country: String?

    init?(city: String?, country: String?) {
        let city = city?.trimmingCharacters(in: .whitespacesAndNewlines)
        let country = country?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.city = city?.isEmpty == false ? city : nil
        self.country = country?.isEmpty == false ? country : nil
        guard self.city != nil || self.country != nil else { return nil }
    }

    var id: Self {
        self
    }

    var name: String {
        city ?? country ?? ""
    }

    var directoryID: String {
        "\(country ?? "")\u{1f}\(city ?? "")"
    }
}

nonisolated struct LibraryFeaturePreferences: Codable, Sendable {
    let foldersEnabled: Bool
    let sharedLinksEnabled: Bool
    let memoriesEnabled: Bool
    let peopleEnabled: Bool
    // 旧索引没有侧栏设置，沿用原入口直至刷新当前账号的偏好。
    var sidebarMemories: Bool?
    var sidebarSharedLinks: Bool?
    var sidebarPeople: Bool?
    var sidebarTags: Bool?

    var showsMemories: Bool { memoriesEnabled && sidebarMemories != false }
    var showsSharedLinks: Bool { sharedLinksEnabled && sidebarSharedLinks != false }
    var showsPeople: Bool { peopleEnabled && sidebarPeople != false }
}

nonisolated struct LibraryPerson: Codable, Identifiable, Hashable, Sendable {
    var birthDate: String? = nil
    let id: String
    let name: String
    let updatedAt: Date

    var displayName: String {
        name.isEmpty ? "Unnamed" : name
    }
}

nonisolated struct LibraryPartner: Codable, Identifiable, Sendable {
    let id: String
    let name: String
    let hasProfileImage: Bool
    let profileChangedAt: Date
}

/// 统一图库的展示快照；id 保留 API 身份，设备照片另持有跨上传稳定的 presentationID。
nonisolated struct TimelineAssetSummary: Codable, Hashable, Identifiable, Sendable {
    let id: String
    let ownerID: String
    /// Absolute capture instant; use captureLocalDate for calendar/UI values.
    let capturedAt: Date
    let uploadedAt: Date
    let localOffsetHours: Double
    let mediaKind: TimelineMediaKind
    let durationMilliseconds: Int?
    let aspectRatio: Double
    let isFavorite: Bool
    let visibility: TimelineVisibility
    let livePhotoVideoID: String?
    var stack: TimelineStackSummary?
    let projectionType: String?
    let thumbhash: String?
    let thumbnailRevision: Date
    var usesUploadDate: Bool? = nil
    var place: TimelinePlace? = nil
    var deviceIdentity: DeviceGalleryIdentity? = nil
    var deviceCaptureDate: Date? = nil
    var deviceOffsetHours: Double? = nil

    var presentationID: String {
        deviceIdentity?.presentationID ?? id
    }

    var isDeviceOnly: Bool {
        id.hasPrefix("photos-local|")
    }

    /// Immich's capture-local wall clock encoded on a UTC calendar. The
    /// supplied offset belongs to this capture, including its DST state.
    var captureLocalDate: Date {
        // The timeline API sends float-backed hours. Timezone offsets are
        // whole seconds; discard representation noise at midnight boundaries.
        (deviceCaptureDate ?? capturedAt).addingTimeInterval(((deviceOffsetHours ?? localOffsetHours) * 3600).rounded())
    }

    var timelineLocalDate: Date {
        usesUploadDate == true ? uploadedAt : captureLocalDate
    }

    func isOrdered(before other: Self) -> Bool {
        if usesUploadDate == true, other.usesUploadDate == true {
            return uploadedAt == other.uploadedAt ? id < other.id : uploadedAt < other.uploadedAt
        }
        return isCaptured(before: other)
    }

    /// Match Immich: group by capture-local day, then order by the actual
    /// instant within that day, even when the clock repeats an hour.
    func isCaptured(before other: Self) -> Bool {
        let day = floor(captureLocalDate.timeIntervalSince1970 / 86400)
        let otherDay = floor(other.captureLocalDate.timeIntervalSince1970 / 86400)
        if day != otherDay {
            return day < otherDay
        }
        let instant = deviceCaptureDate ?? capturedAt
        let otherInstant = other.deviceCaptureDate ?? other.capturedAt
        if instant != otherInstant {
            return instant < otherInstant
        }
        return presentationID < other.presentationID
    }
}

/// 照片原始白平衡，缓存只保存原值，语言切换时再本地化。
nonisolated struct AssetWhiteBalance: Codable, Hashable, Sendable {
    let mode: String?
    let temperature: Int?
    let fineTune: String?
}

nonisolated struct AssetDetail: Hashable, Identifiable, Sendable {
    let id: String
    /// Already Immich localDateTime; never apply the summary offset again.
    let capturedAt: Date
    let originalFileName: String
    let originalMimeType: String?
    let width: Int?
    let height: Int?
    let description: String?
    let cameraMake: String?
    let cameraModel: String?
    let lensModel: String?
    let fileSizeBytes: Int?
    let iso: Int?
    let focalLength: Double?
    let aperture: Double?
    let exposureTime: String?
    let latitude: Double?
    let longitude: Double?
    let city: String?
    let state: String?
    let country: String?
    var whiteBalance: AssetWhiteBalance?
    var cachedPlace: PlaceLocation?
    var capture: AssetCapture?
    var histogram: AssetHistogram?
    var captureOrientation: String?
    var isEdited = false
    // 仅随在线详情保留，不写入时间线的离线元数据缓存。
    var people: [LibraryPerson] = []

    static func hasCameraMetadata(make: String?, model: String?) -> Bool {
        [make, model].contains { $0?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false }
    }
}

nonisolated struct TimelineCaptureDay: Codable, Hashable, Identifiable, Sendable {
    let year: Int
    let month: Int
    let day: Int
    let id: String

    init(capturedAt: Date) {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        let components = calendar.dateComponents([.year, .month, .day], from: capturedAt)
        let year = components.year ?? 1
        let month = components.month ?? 1
        let day = components.day ?? 1
        self.year = year
        self.month = month
        self.day = day
        id = "\(Self.padded(year, width: 4))-\(Self.padded(month, width: 2))-\(Self.padded(day, width: 2))"
    }

    var displayDate: Date? {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        return calendar.date(from: DateComponents(
            timeZone: calendar.timeZone,
            year: year,
            month: month,
            day: day
        ))
    }

    private static func padded(_ value: Int, width: Int) -> String {
        let text = String(value)
        guard text.count < width else { return text }
        return String(repeating: "0", count: width - text.count) + text
    }
}

nonisolated struct TimelineDayGroup: Identifiable, Sendable {
    let id: TimelineCaptureDay
    var assets: [TimelineAssetSummary]
}

nonisolated struct TimelineMemoryAssetSummary: Codable, Hashable, Identifiable, Sendable {
    let id: String
    let revision: Date
    let mediaKind: TimelineMediaKind
}

nonisolated struct TimelineMemorySummary: Codable, Hashable, Identifiable, Sendable {
    let id: String
    let memoryAt: Date
    let sourceYear: Int
    let assets: [TimelineMemoryAssetSummary]
    let availableOn: Date?
    let timelineAssets: [TimelineAssetSummary]?

    init(id: String, memoryAt: Date, sourceYear: Int, assets: [TimelineMemoryAssetSummary], availableOn: Date? = nil,
         timelineAssets: [TimelineAssetSummary]? = nil)
    {
        self.id = id
        self.memoryAt = memoryAt
        self.sourceYear = sourceYear
        self.assets = assets
        self.availableOn = availableOn
        self.timelineAssets = timelineAssets
    }

    func upcomingDayLabel(relativeTo date: Date, calendar: Calendar = .autoupdatingCurrent) -> String? {
        guard let availableOn,
              let days = calendar.dateComponents(
                  [.day], from: calendar.startOfDay(for: date), to: calendar.startOfDay(for: availableOn)
              ).day,
              days > 0
        else { return nil }
        return days == 1 ? "Tomorrow" : "In \(days) days"
    }

    func filteringAssets(of kind: TimelineMediaKind) -> TimelineMemorySummary? {
        let filtered = assets.filter { $0.mediaKind == kind }
        guard !filtered.isEmpty else { return nil }
        return .init(id: id, memoryAt: memoryAt, sourceYear: sourceYear, assets: filtered, availableOn: availableOn)
    }
}

nonisolated enum TimelineMemoryCatalog {
    static let maximumUpcomingDays = 3

    static func nearestUpcoming(
        _ memories: [TimelineMemorySummary],
        relativeTo referenceDate: Date,
        calendar: Calendar = .autoupdatingCurrent
    ) -> [TimelineMemorySummary] {
        for offset in 0 ... maximumUpcomingDays {
            guard let day = calendar.date(byAdding: .day, value: offset, to: referenceDate) else { continue }
            let groups = onThisDay(memories, relativeTo: day, calendar: calendar)
            if !groups.isEmpty {
                return groups
            }
        }
        return []
    }

    static func onThisDay(
        _ memories: [TimelineMemorySummary],
        relativeTo referenceDate: Date,
        calendar: Calendar = .autoupdatingCurrent
    ) -> [TimelineMemorySummary] {
        let reference = calendar.dateComponents([.year, .month, .day], from: referenceDate)
        guard let referenceYear = reference.year,
              let referenceMonth = reference.month,
              let referenceDay = reference.day
        else { return [] }

        var groups: [DayKey: MemoryGroup] = [:]
        for memory in memories {
            let components = calendar.dateComponents([.month, .day], from: memory.memoryAt)
            guard components.month == referenceMonth,
                  components.day == referenceDay,
                  memory.sourceYear < referenceYear
            else { continue }

            let key = DayKey(year: memory.sourceYear, month: referenceMonth, day: referenceDay)
            let sourceDate = calendar.date(from: DateComponents(
                timeZone: calendar.timeZone,
                year: memory.sourceYear,
                month: referenceMonth,
                day: referenceDay
            )) ?? memory.memoryAt
            var group = groups[key] ?? MemoryGroup(
                id: memory.id,
                memoryAt: sourceDate,
                sourceYear: memory.sourceYear,
                assets: [],
                assetIDs: []
            )
            for asset in memory.assets where group.assetIDs.insert(asset.id).inserted {
                group.assets.append(asset)
            }
            groups[key] = group
        }

        return groups.values
            .filter { !$0.assets.isEmpty }
            .map {
                .init(
                    id: $0.id,
                    memoryAt: $0.memoryAt,
                    sourceYear: $0.sourceYear,
                    assets: $0.assets,
                    availableOn: calendar.startOfDay(for: referenceDate)
                )
            }
            .sorted { $0.memoryAt > $1.memoryAt }
    }

    private struct DayKey: Hashable {
        let year: Int
        let month: Int
        let day: Int
    }

    private struct MemoryGroup {
        let id: String
        let memoryAt: Date
        let sourceYear: Int
        var assets: [TimelineMemoryAssetSummary]
        var assetIDs: Set<String>
    }
}

nonisolated struct TimelineLogicalPageID: Hashable, Identifiable, Sendable {
    let bucketID: TimelineBucketID
    let chunkIndex: Int

    var id: String {
        "\(bucketID.rawValue)#\(chunkIndex)"
    }
}

nonisolated struct TimelineLogicalPage: Hashable, Identifiable, Sendable {
    static let capacity = 64

    let id: TimelineLogicalPageID
    let assetIDs: [String]
}

nonisolated enum TimelineBucketLoadState: Equatable, Sendable {
    case unloaded
    case loading
    case loaded
    case failed(message: String)
}

nonisolated struct TimelineSection: Identifiable, Sendable {
    let summary: TimelineBucketSummary
    var assets: [TimelineAssetSummary]
    var loadState: TimelineBucketLoadState
    var contentRevision: UInt64

    var id: TimelineBucketID {
        summary.id
    }

    var dayGroups: [TimelineDayGroup] {
        var groups: [TimelineDayGroup] = []
        groups.reserveCapacity(min(assets.count, 31))
        var currentDay: TimelineCaptureDay?
        var currentAssets: [TimelineAssetSummary] = []

        for asset in assets {
            let day = TimelineCaptureDay(capturedAt: asset.timelineLocalDate)
            if currentDay == day {
                currentAssets.append(asset)
                continue
            }
            if let currentDay {
                groups.append(.init(id: currentDay, assets: currentAssets))
            }
            currentDay = day
            currentAssets = [asset]
        }
        if let currentDay {
            groups.append(.init(id: currentDay, assets: currentAssets))
        }
        return groups
    }

    var logicalPages: [TimelineLogicalPage] {
        stride(from: 0, to: assets.count, by: TimelineLogicalPage.capacity).enumerated().map { chunkIndex, start in
            let end = min(start + TimelineLogicalPage.capacity, assets.count)
            return TimelineLogicalPage(
                id: .init(bucketID: id, chunkIndex: chunkIndex),
                assetIDs: assets[start ..< end].map(\.id)
            )
        }
    }
}

nonisolated enum PhotosTimelineLoadState: Equatable, Sendable {
    case idle
    case loading
    case loaded
    case empty
    case failed(message: String)
}

nonisolated enum PhotosTimelineRefreshState: Equatable, Sendable {
    case idle
    case refreshing
    case failed(message: String)
}

nonisolated enum PhotosMemoryLaneState: Equatable, Sendable {
    case idle
    case loading
    case loaded
    case hidden
}

nonisolated struct TimelineVisibleAnchor: Equatable, Sendable {
    let bucketID: TimelineBucketID
    let assetID: String?
}

nonisolated struct TimelineResidencyPlan: Equatable, Sendable {
    let newestAssets: [TimelineAssetSummary]
    let viewportAssets: [TimelineAssetSummary]
    let prefetchAssets: [TimelineAssetSummary]

    static let empty = TimelineResidencyPlan(
        newestAssets: [],
        viewportAssets: [],
        prefetchAssets: []
    )
}

nonisolated enum TimelineReadError: LocalizedError, Equatable, Sendable {
    case routeUnavailable
    case staleGeneration
    case invalidResponse

    var errorDescription: String? {
        switch self {
        case .routeUnavailable:
            "Waiting for a reachable Immich endpoint."
        case .staleGeneration:
            "The timeline request was replaced by a newer connection."
        case .invalidResponse:
            "The Immich timeline response could not be understood."
        }
    }
}
