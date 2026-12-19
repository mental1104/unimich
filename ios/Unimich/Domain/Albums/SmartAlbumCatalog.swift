import Foundation

/// 只读智能相簿不通过旧搜索编辑器编解码。保留所有未知字段，交给服务器的规则编译器验证。
nonisolated struct SmartAlbumRule: Codable, Hashable, Sendable, Identifiable {
    let id: String
    let name: String
    let group: String
    var coverID: String?
    let sharedAlbumID: String?
    let createdAt: Date
    let updatedAt: Date
    let conditions: Data

    func summary(sharedIDs: Set<String>, owner: String) -> AlbumSummary {
        AlbumSummary(id: id, name: name, description: "", thumbnailAssetID: coverID, assetCount: 0,
                     updatedAt: updatedAt, createdAt: createdAt, startDate: nil, endDate: nil,
                     isShared: sharedAlbumID.map { sharedIDs.contains($0) } ?? false,
                     ownerName: nil, ownerID: owner)
    }

    /// forkGroups.any 接收原始条件结构，由与 Web/共享相同的服务端解析器处理秒级时间、地理范围和目录。
    /// 文字、参考图、归档和相簿成员约束只能放在根部；无法完整表达时阻止查询，绝不退化成全库。
    func request(cursor: String?) throws -> (path: [String], body: Data) {
        guard var common = try JSONSerialization.jsonObject(with: conditions) as? [String: Any],
              !common.isEmpty else { throw LibraryWriteError.malformedResponse }
        var root: [String: Any] = ["size": 100, "withExif": true, "forkAlbumBrowse": [String: String]()]
        var filter: [String: Any] = [:]
        let recursive = ((common["directory"] as? [String: Any])?["path"] as? String)?.hasPrefix("/**/") == true
        if let archive = common.removeValue(forKey: "isArchive") {
            guard let value = archive as? Bool else { throw LibraryWriteError.malformedResponse }
            filter["visibility"] = ["eq": value ? "archive" : "timeline"]
        } else if recursive {
            filter["visibility"] = ["in": ["timeline", "archive"]]
        } else {
            filter["visibility"] = ["eq": "timeline"]
        }
        if let status = common.removeValue(forKey: "albumStatus") {
            guard let value = status as? String, ["in", "notIn"].contains(value) else { throw LibraryWriteError.malformedResponse }
            filter["hasAlbums"] = ["eq": value == "in"]
        }
        if let text = common.removeValue(forKey: "query") {
            guard let value = (text as? [String: Any])?["value"] as? String, !value.isEmpty else { throw LibraryWriteError.malformedResponse }
            root["query"] = value
        }
        if let reference = common.removeValue(forKey: "queryAssetId") {
            guard let value = reference as? String, UUID(uuidString: value) != nil, root["query"] == nil else { throw LibraryWriteError.malformedResponse }
            root["queryAssetId"] = value
        }
        let textual = root["query"] != nil
        let groups: [[String: Any]]
        if let branches = common.removeValue(forKey: "anyOf") {
            guard let branches = branches as? [[String: Any]], (1 ... 64).contains(branches.count),
                  branches.allSatisfy({ !$0.isEmpty }) else { throw LibraryWriteError.malformedResponse }
            // A ∧ (B ∨ C) = (A ∧ B) ∨ (A ∧ C)，相同字段不得被后一组悄悄覆盖。
            groups = try branches.map { branch in
                try common.merging(branch) { _, _ in throw LibraryWriteError.malformedResponse }
            }
        } else {
            groups = common.isEmpty ? [] : [common]
        }
        if textual || root["queryAssetId"] != nil {
            // 统一搜索先校验标准筛选树，不接受 forkGroups。保持分组和文件名候选的并集。
            let branches = try groups.flatMap { try Self.unifiedBranches($0) }
            if branches.count == 1 {
                try filter.merge(branches[0]) { _, _ in throw LibraryWriteError.malformedResponse }
            } else if !branches.isEmpty {
                filter["or"] = branches
            }
        } else if !groups.isEmpty {
            filter["forkGroups"] = ["any": groups]
        }
        guard filter.count > 1 || root["query"] != nil || root["queryAssetId"] != nil ||
            (filter["visibility"] as? [String: String])?["eq"] == "archive"
        else {
            throw LibraryWriteError.malformedResponse
        }
        // 新式结构化搜索不自动排除回收站，避免已删除项目进入只读查看器。
        filter["trashedAt"] = ["eq": NSNull()]
        root["filter"] = filter
        if let cursor {
            root[textual ? "unifiedCursor" : "cursor"] = cursor
        }
        // 参考图使用支持游标的相似搜索。非随机浏览时统一搜索必须有文字。
        if root["queryAssetId"] != nil {
            root.removeValue(forKey: "forkAlbumBrowse")
            return try (["fork", "search", "smart"], JSONSerialization.data(withJSONObject: root, options: [.sortedKeys]))
        }
        return try (textual ? ["fork", "search", "unified"] : ["search", "metadata"],
                    JSONSerialization.data(withJSONObject: root, options: [.sortedKeys]))
    }

    private static func unifiedBranches(_ values: [String: Any]) throws -> [[String: Any]] {
        var atoms: [String: [String: Any]] = [:]
        var fileNames: [[String: String]] = []
        func put(_ field: String, _ op: String, _ value: Any) throws {
            guard atoms[field]?[op] == nil else { throw LibraryWriteError.malformedResponse }
            atoms[field, default: [:]][op] = value
        }
        func literal(_ value: String) -> String {
            value.replacingOccurrences(of: "\\", with: "\\\\")
                .replacingOccurrences(of: "_", with: "\\_").replacingOccurrences(of: "%", with: "\\%")
        }
        for (key, value) in values {
            switch key {
            case "takenAfter", "takenBefore":
                guard let text = value as? String, [10, 20, 25].contains(text.count) else { throw LibraryWriteError.malformedResponse }
                let end = key == "takenBefore"
                let boundary = text.count == 10
                    ? text + (end ? "T23:59:59.999Z" : "T00:00:00.000Z")
                    : String(text.prefix(19)) + (end ? ".999" : ".000") + String(text.dropFirst(19))
                try put("takenAt", end ? "lte" : "gte", boundary)
            case "geo": try put("forkGeo", "within", value)
            case "pixelSizes": try put("forkPixelSize", "in", value)
            case "mediaType":
                guard let text = value as? String else { throw LibraryWriteError.malformedResponse }
                try put("type", "eq", text.uppercased())
            case "mediaCategory":
                let flags = ["phone-video": "isPhoneVideo", "screenshot": "isScreenshot",
                             "iphone-screenshot": "forkIphoneScreenshot", "ipad-screenshot": "forkIpadScreenshot",
                             "delta-screenshot": "isDeltaScreenshot", "steam-screenshot": "isSteamScreenshot",
                             "switch-screenshot": "isSwitchScreenshot", "3ds-screenshot": "isNintendo3dsScreenshot"]
                guard let name = value as? String, let flag = flags[name] else { throw LibraryWriteError.malformedResponse }
                try put(flag, "eq", true)
            case "deviceModels": try put("model", "in", value)
            case "isFavorite", "isPanorama", "rating", "orientation", "resolution": try put(key, "eq", value)
            case "make", "model", "lensModel", "country", "state", "city":
                try put(key, "eq", (value as? String) == "" ? NSNull() : value)
            case "tagIds" where value is NSNull: try put("hasTags", "eq", false)
            case "personIds", "tagIds": try put(key, "any", value)
            case "exifConditions":
                guard let terms = value as? [[String: Any]], !terms.isEmpty else { throw LibraryWriteError.malformedResponse }
                for term in terms {
                    guard let field = term["field"] as? String, ["iso", "fNumber", "exposureTime", "focalLength"].contains(field),
                          let op = term["operator"] as? String, ["gt", "gte", "lt", "lte", "eq"].contains(op),
                          let number = term["value"] as? NSNumber else { throw LibraryWriteError.malformedResponse }
                    try put(field, op, number)
                }
            case "directory":
                guard let rule = value as? [String: Any], var path = rule["path"] as? String, path.hasPrefix("/"),
                      let recurse = rule["recursive"] as? Bool else { throw LibraryWriteError.malformedResponse }
                while path.last == "/" {
                    path.removeLast()
                }
                path += "/"
                let prefix = path.hasPrefix("/**/") && path.count > 4 ? "%" + literal(String(path.dropFirst(3))) : literal(path)
                try put("originalPath", "startsWith", prefix)
                if !recurse {
                    try put("originalPath", "notLike", prefix + "%/%")
                }
            case "fileName":
                guard let rule = value as? [String: Any], let op = rule["operator"] as? String,
                      ["contains", "startsWith", "endsWith"].contains(op), let names = rule["values"] as? [String],
                      (1 ... 20).contains(names.count), names.allSatisfy({ !$0.isEmpty }) else { throw LibraryWriteError.malformedResponse }
                fileNames = names.map { [op == "contains" ? "like" : op: literal($0)] }
            default: throw LibraryWriteError.malformedResponse
            }
        }
        let fields: [String: Any] = atoms
        if fileNames.isEmpty {
            return [fields]
        }
        return fileNames.map { name in
            var branch = fields
            branch["originalFileName"] = name
            return branch
        }
    }
}

nonisolated struct SmartAlbumCatalog: Codable, Sendable {
    var rules: [SmartAlbumRule]
    var folderOrder: [String]?

    init(rules: [SmartAlbumRule] = []) {
        self.rules = rules
    }

    init(data: Data) throws {
        guard let object = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let folders = object["folders"] as? [[String: Any]], let presets = object["presets"] as? [[String: Any]]
        else { throw LibraryWriteError.malformedResponse }
        var names: [String: String] = [:]
        for folder in folders {
            guard let id = folder["id"] as? String, let name = folder["name"] as? String,
                  names[id] == nil else { throw LibraryWriteError.malformedResponse }
            names[id] = name.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        folderOrder = folders.compactMap { ($0["id"] as? String).flatMap { names[$0] } }
        var seen = Set<String>()
        func date(_ value: Any?) -> Date {
            guard let text = value as? String else { return .distantPast }
            return (try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(text))
                ?? (try? Date.ISO8601FormatStyle().parse(text)) ?? .distantPast
        }
        rules = try presets.map { row in
            guard let id = row["id"] as? String, UUID(uuidString: id) != nil, seen.insert(id).inserted,
                  let name = row["name"] as? String, let conditions = row["conditions"] as? [String: Any]
            else { throw LibraryWriteError.malformedResponse }
            return try SmartAlbumRule(id: "smart:" + id, name: name, group: names[row["folderId"] as? String ?? ""] ?? "",
                                      coverID: row["coverAssetId"] as? String, sharedAlbumID: row["sharedAlbumId"] as? String,
                                      createdAt: date(row["createdAt"]), updatedAt: date(row["updatedAt"]),
                                      conditions: JSONSerialization.data(withJSONObject: conditions, options: [.sortedKeys]))
        }
    }

    /// 本人目录隐藏全部已绑定的镜像，只有仍在共享的规则进入共享页。收到的共享继续沿用原有权限。
    func combined(with albums: [AlbumSummary], owner: String) -> [AlbumSummary] {
        let sharedIDs = Set(albums.filter(\.isShared).map(\.id))
        let mirrors = Set(rules.compactMap(\.sharedAlbumID))
        return albums.filter { !mirrors.contains($0.id) } + rules.map { $0.summary(sharedIDs: sharedIDs, owner: owner) }
    }
}

nonisolated struct SmartAlbumPage: Sendable {
    let assets: [TimelineAssetSummary]
    let cursor: String?

    init(data: Data) throws {
        guard let value = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              value["semanticStatus"] as? String != "failed",
              let assets = value["assets"] as? [String: Any], let rows = assets["items"] as? [[String: Any]],
              rows.count <= 100 else { throw LibraryWriteError.malformedResponse }
        self.assets = try rows.map { try LocalSearchRecord($0).summary }
        cursor = assets["nextCursor"] as? String
    }
}
