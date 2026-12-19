import Foundation

/// 对已同步的本人搜索索引执行规则。无法完整表达的条件只能读同步器发布的快照。
nonisolated struct LocalSmartAlbumFilter {
    let predicate: String
    let arguments: [String]
    let tags: Set<String>

    init(_ rule: SmartAlbumRule) throws {
        let invalid = NativeSearchError.invalidQuery
        guard var root = try JSONSerialization.jsonObject(with: rule.conditions) as? [String: Any], !root.isEmpty else { throw invalid }
        var clauses = ["json_extract(doc,'$.isTrashed')=0"]
        var args = [String](), required = Set<String>()
        if let archive = root.removeValue(forKey: "isArchive") {
            guard let flag = archive as? Bool else { throw invalid }
            clauses.append("json_extract(doc,'$.visibility')=?")
            args.append(flag ? "archive" : "timeline")
        } else if ((root["directory"] as? [String: Any])?["path"] as? String)?.hasPrefix("/**/") != true {
            clauses.append("json_extract(doc,'$.visibility')='timeline'")
        }
        func literal(_ text: String) -> String {
            text.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "%", with: "\\%").replacingOccurrences(of: "_", with: "\\_")
        }
        func branch(_ object: [String: Any]) throws -> String {
            var parts = [String]()
            let width = "json_extract(doc,'$.width')", height = "json_extract(doc,'$.height')"
            let tall = "(\(width) BETWEEN 360 AND 1800 AND \(height) BETWEEN \(width)*2.14 AND \(width)*2.19)"
            for key in object.keys.sorted() {
                guard let value = object[key] else { throw invalid }
                switch key {
                case "tagIds":
                    if value is NSNull {
                        parts.append("id NOT IN (SELECT asset FROM relations WHERE kind='tag')")
                    } else {
                        guard let ids = value as? [String], !ids.isEmpty, ids.allSatisfy({ UUID(uuidString: $0) != nil }) else { throw invalid }
                        let tags = ids.map { $0.lowercased() }
                        required.formUnion(tags)
                        // 本地 tag 关系已由同步器按包含后代的查询结果建立。
                        parts.append("id IN (SELECT asset FROM relations WHERE kind='tag' AND text IN (\(tags.map { _ in "?" }.joined(separator: ","))))")
                        args += tags
                    }
                case "takenAfter", "takenBefore":
                    guard let text = value as? String, [10, 20, 25].contains(text.count),
                          let date = try? Date.ISO8601FormatStyle().parse(text.count == 10 ? text + "T00:00:00Z" : text) else { throw invalid }
                    let end = key == "takenBefore"
                    parts.append(end ? "capture <= CAST(? AS REAL)" : "capture >= CAST(? AS REAL)")
                    args.append(String(date.timeIntervalSince1970 + (end ? (text.count == 10 ? 86399.999 : 0.999) : 0)))
                case "directory":
                    guard let directory = value as? [String: Any], var path = directory["path"] as? String, path.hasPrefix("/"),
                          let recursive = directory["recursive"] as? Bool else { throw invalid }
                    while path.hasSuffix("/") { path.removeLast() }
                    path += "/"
                    let prefix = path.hasPrefix("/**/") && path.count > 4 ? "%" + literal(String(path.dropFirst(3))) : literal(path)
                    parts.append("json_extract(doc,'$.originalPath') LIKE ? ESCAPE '\\'")
                    args.append(prefix + "%")
                    if !recursive {
                        parts.append("json_extract(doc,'$.originalPath') NOT LIKE ? ESCAPE '\\'")
                        args.append(prefix + "%/%")
                    }
                case "fileName":
                    guard let file = value as? [String: Any], let op = file["operator"] as? String,
                          ["contains", "startsWith", "endsWith"].contains(op), let names = file["values"] as? [String],
                          (1 ... 20).contains(names.count), names.allSatisfy({ !$0.isEmpty }) else { throw invalid }
                    parts.append("(" + names.map { _ in "json_extract(doc,'$.originalFileName') LIKE ? ESCAPE '\\'" }.joined(separator: " OR ") + ")")
                    args += names.map { (op == "startsWith" ? "" : "%") + literal($0) + (op == "endsWith" ? "" : "%") }
                case "mediaType":
                    guard let type = value as? String, ["image", "video"].contains(type) else { throw invalid }
                    parts.append("json_extract(doc,'$.type')=?")
                    args.append(type.uppercased())
                case "model", "deviceModels":
                    let models = (value as? String).map { [$0] } ?? (value as? [String] ?? [])
                    guard !models.isEmpty else { throw invalid }
                    if models == [""] {
                        parts.append("json_extract(doc,'$.exifInfo.model') IS NULL")
                    } else {
                        parts.append("json_extract(doc,'$.exifInfo.model') COLLATE NOCASE IN (\(models.map { _ in "?" }.joined(separator: ",")))")
                        args += models
                    }
                case "geo":
                    guard let circle = value as? [Double], circle.count == 3, circle[2] > 0 else { throw invalid }
                    parts.append("within_circle(json_extract(doc,'$.exifInfo.latitude'),json_extract(doc,'$.exifInfo.longitude'),?,?,?)")
                    args += circle.map { String($0) }
                case "pixelSizes":
                    guard let sizes = value as? [String], (1 ... 32).contains(sizes.count) else { throw invalid }
                    var alternatives = [String]()
                    for size in sizes {
                        if size == "tall-portrait" { alternatives.append(tall); continue }
                        let rotate = size.hasSuffix(":rotate")
                        let pair = size.dropLast(rotate ? 7 : 0).split(separator: "x", omittingEmptySubsequences: false)
                        guard pair.count == 2, let w = Int(pair[0]), let h = Int(pair[1]), w > 0, h > 0 else { throw invalid }
                        alternatives.append("(\(width)=CAST(? AS INTEGER) AND \(height)=CAST(? AS INTEGER))")
                        args += [String(w), String(h)]
                        if rotate {
                            alternatives.append("(\(height)=CAST(? AS INTEGER) AND \(width)=CAST(? AS INTEGER))")
                            args += [String(w), String(h)]
                        }
                    }
                    parts.append("(" + alternatives.joined(separator: " OR ") + ")")
                case "mediaCategory":
                    guard let category = value as? String, ["iphone-screenshot", "ipad-screenshot"].contains(category) else { throw invalid }
                    let phone = category == "iphone-screenshot"
                    let sizes = phone
                        ? "(1125,2436),(1179,2556),(1242,2208),(1170,2532),(1242,2688),(1284,2778),(1290,2796),(1206,2622),(1320,2868),(828,1792),(750,1334)"
                        : "(768,1024),(1668,2224),(1668,2388),(1536,2048),(1620,2160),(1640,2360),(1488,2266),(2048,2732),(1668,2420),(2064,2752)"
                    let screen = "(min(\(width),\(height)),max(\(width),\(height))) IN (\(sizes))"
                    parts.append("json_extract(doc,'$.type')='IMAGE' AND (" + screen + (phone ? " OR " + tall : "") + ")")
                case "isFavorite":
                    guard value as? Bool == true else { throw invalid }
                    parts.append("json_extract(doc,'$.isFavorite')=1")
                default: throw invalid
                }
            }
            guard !parts.isEmpty else { throw invalid }
            return "(" + parts.joined(separator: " AND ") + ")"
        }
        let groups = root.removeValue(forKey: "anyOf")
        if !root.isEmpty { clauses.append(try branch(root)) }
        if let groups {
            guard let alternatives = groups as? [[String: Any]], (1 ... 64).contains(alternatives.count) else { throw invalid }
            clauses.append("(" + (try alternatives.map(branch)).joined(separator: " OR ") + ")")
        }
        predicate = clauses.joined(separator: " AND ")
        arguments = args
        tags = required
    }
}
