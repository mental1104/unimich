import Foundation

/// 主入口只描述可见栏目。视频、分类和旧时间范围仍由各自的视图控制器保留滚动与导航状态。
nonisolated enum AppDestination: String, CaseIterable, Identifiable, Sendable {
    case photos
    case albums
    case people
    case map
    case explore

    var id: Self {
        self
    }

    var title: String {
        switch self {
        case .photos: "Photos"
        case .albums: "Albums"
        case .people: "People"
        case .map: "Map"
        case .explore: "Explore"
        }
    }

    var systemImage: String {
        switch self {
        case .photos: "photo.on.rectangle.angled"
        case .albums: "rectangle.stack"
        case .people: "person.2"
        case .map: "map"
        case .explore: "safari"
        }
    }
}

nonisolated enum PhotoTimelineFilter: String, CaseIterable, Sendable {
    case all, photos, videos

    var title: String {
        switch self {
        case .all: "All"
        case .photos: "Photos"
        case .videos: "Videos"
        }
    }

    func includes(_ kind: TimelineMediaKind) -> Bool {
        switch self {
        case .all: true
        case .photos: kind == .image
        case .videos: kind == .video
        }
    }

    private static func key(_ scope: MediaAccountScope) -> String {
        "Timeline.mediaFilter.v1." + scope.cacheNamespace
    }

    static func saved(for scope: MediaAccountScope, defaults: UserDefaults = .standard) -> Self {
        Self(rawValue: defaults.string(forKey: key(scope)) ?? "") ?? .all
    }

    func save(for scope: MediaAccountScope, defaults: UserDefaults = .standard) {
        defaults.set(rawValue, forKey: Self.key(scope))
    }
}
