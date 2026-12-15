import Foundation

nonisolated enum BrowseScope: Equatable, Sendable {
    case timeline, videos, random, favorites, album(String), person(String), region(String)

    var key: String {
        switch self {
        case .timeline: "photos"
        case .videos: "videos"
        case .random: "random"
        case .favorites: "favorites"
        case let .album(id): "album:" + id.lowercased()
        case let .person(id): "person:" + id.lowercased()
        case .region: "map"
        }
    }

    static func hasAlbumExclusions(_ data: Data) throws -> Bool {
        let fields = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        return ["albumIds", "rules", "excludedIds"].contains { (fields?[$0] as? [Any])?.isEmpty == false }
    }

    var synchronized: Bool {
        switch self { case .album, .person: true; default: false }
    }

    var supportsShuffle: Bool {
        if case .region = self {
            return false
        }
        return true
    }

    var isAlbum: Bool {
        if case .album = self {
            return true
        }
        return false
    }
}

nonisolated struct BrowseFilters: Equatable, Codable, Sendable {
    enum Sort: String, Codable, CaseIterable { case latest, oldest, random }
    enum Media: String, Codable, CaseIterable { case all, photos = "IMAGE", videos = "VIDEO" }
    var ratings: Set<Int> = [5, 4, 3, 0]
    var sort = Sort.latest
    var media = Media.all
    var favorites = false
    var stacks = true
    var scenes = true

    init(_ scope: BrowseScope) {
        if scope == .videos {
            media = .videos
        }
        if scope == .favorites {
            favorites = true
        }
        if scope == .random {
            sort = .random; media = .photos
        }
        if scope == .timeline {
            media = .photos
        }
        if case .person = scope {
            stacks = false
        }
    }

    /// 随机搜索显式传 false 会剔除所有堆叠成员。展开时省略此字段，时间线仍使用布尔值。
    var randomStackParameter: Bool? {
        stacks ? true : nil
    }

    var encodedRatings: String {
        (ratings.isEmpty ? Set(0 ... 5) : ratings).sorted(by: >).map(String.init).joined(separator: ",")
    }

    mutating func restore(_ fields: [String: String], scope: BrowseScope) {
        if let raw = fields["ratings"] {
            let values = raw.components(separatedBy: ",")
            let stars = Set(values.compactMap(Int.init))
            if raw == "all" {
                ratings = []
            } else if stars.count == values.count, stars.isSubset(of: Set(0 ... 5)) {
                ratings = stars
            }
        }
        if let raw = fields["sort"], let order = Sort(rawValue: raw), scope.supportsShuffle || order != .random {
            sort = order
        }
        if scope.isAlbum {
            if let raw = fields["media"], let type = Media(rawValue: raw) {
                media = type
            }
            if let raw = fields["albumFilter"] {
                favorites = raw == "favorite"
            }
        }
    }

    func snapshot(for scope: BrowseScope) -> [String: String] {
        guard scope.synchronized else { return [:] }
        var result = ["ratings": ratings.isEmpty ? "all" : encodedRatings, "sort": sort.rawValue]
        if scope.isAlbum {
            result["media"] = media.rawValue
            result["albumFilter"] = favorites ? "favorite" : "all"
        }
        return result
    }

    func parameters(scope: BrowseScope, user: String) -> [String: String] {
        var query = ["order": sort == .oldest ? "asc" : "desc", "withStacked": String(stacks)]
        if media != .all {
            query["assetType"] = media.rawValue
        }
        if favorites {
            query["isFavorite"] = "true"
        }
        if case let .album(id) = scope {
            query["albumId"] = id
            if favorites {
                query["userId"] = user
            }
            if !ratings.isEmpty, ratings.count < 6 {
                query["albumRatings"] = encodedRatings
            }
        } else {
            query["ratings"] = encodedRatings
            if !favorites {
                query["visibility"] = "timeline"
            }
            switch scope {
            case let .person(id):
                query["personId"] = id
                if !favorites {
                    query["withPartners"] = "true"
                }
            case let .region(box):
                query["bbox"] = box
            default:
                if !favorites {
                    query["withPartners"] = "true"
                }
            }
        }
        return query
    }
}

nonisolated struct BrowseCursor: Sendable {
    private var boundaries = Set<String>()
    private var seen = Set<String>()
    var after: String?
    var finished = false

    /// 游标按原始页推进，跨页重叠只影响展示，不能截断后续结果。
    mutating func accept(_ ids: [String], random: Bool) -> [Int] {
        if random {
            let last = ids.last
            finished = ids.count < 60
            if let last, !boundaries.insert(last).inserted {
                finished = true
            }
            after = last
        }
        return ids.indices.filter { seen.insert(ids[$0]).inserted }
    }
}
