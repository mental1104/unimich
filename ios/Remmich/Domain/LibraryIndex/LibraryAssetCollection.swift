import Foundation

/// 资源集合的领域查询及展示属性；不依赖 SwiftUI，应用与独立契约检查共用。
nonisolated enum LibraryAssetCollection: String, CaseIterable, Identifiable {
    case recentlyTaken = "Recently taken"
    case recentlyAdded = "Recently added"
    case favorites = "Favorites"
    case archive = "Archive"
    case trash = "Trash"

    var id: Self {
        self
    }

    var showsCardCount: Bool {
        self != .recentlyTaken && self != .recentlyAdded
    }

    var separatesMedia: Bool {
        self == .recentlyTaken || self == .recentlyAdded || self == .favorites
    }

    var symbol: String {
        switch self {
        case .recentlyTaken: "clock"
        case .recentlyAdded: "square.and.arrow.down"
        case .favorites: "heart"
        case .archive: "archivebox"
        case .trash: "trash"
        }
    }

    var query: TimelineQuery {
        var query = TimelineQuery(includesStacks: true, includesPartners: false)
        switch self {
        case .recentlyTaken: break
        case .recentlyAdded:
            query.orderBy = .createdAt
            query.visibility = nil
        case .favorites:
            query.visibility = nil
            query.isFavorite = true
        case .archive:
            query.visibility = .archive
        case .trash:
            query.visibility = nil
            query.includesTrashed = true
        }
        return query
    }
}
