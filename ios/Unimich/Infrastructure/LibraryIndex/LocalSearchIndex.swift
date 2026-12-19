import Darwin
import Foundation
import SQLite3

nonisolated struct LocalSearchIndexStatus: Sendable {
    let generation: UUID
    let count: Int
    let updatedAt: Date
}

/// Owns a separate account database. Staging never replaces accepted results until every source reaches a valid EOF.
actor LocalSearchIndex {
    private let directory: URL
    private struct Stage {
        let scope: MediaAccountScope
        let run: UUID
        let file: URL
        let database: LocalSearchDatabase
        let permit: LocalMediaSavePermit
    }

    private var stage: Stage?
    private var acceptedSources = Set<LocalSearchIndexSource>()
    init(directory: URL? = nil) {
        self.directory = directory ?? URL.applicationSupportDirectory.appending(path: "Remmich/LibraryIndex/Accounts", directoryHint: .isDirectory)
    }

    private func file(_ scope: MediaAccountScope) -> URL {
        directory.appending(path: scope.cacheNamespace, directoryHint: .isDirectory).appending(path: "search.sqlite")
    }

    // 文件夹只取本账号的直接子项，共享结果没有原始路径。
    static func folderAssets(at url: URL, path: String) throws -> [TimelineAssetSummary] {
        let db = try LocalSearchDatabase(url, create: false)
        let prefix = path + "/"
        let rows = try db.rows("""
        SELECT summary FROM assets
        WHERE substr(json_extract(doc,'$.originalPath'),1,length(?))=?
          AND instr(substr(json_extract(doc,'$.originalPath'),length(?)+1),'/')=0
          AND json_extract(doc,'$.visibility')='timeline' AND json_extract(doc,'$.isTrashed')=0
        ORDER BY capture DESC,id
        """, [prefix, prefix, prefix])
        return try rows.map { try JSONDecoder().decode(TimelineAssetSummary.self, from: Data($0[0].utf8)) }
    }

    private func current(_ permit: LocalMediaSavePermit) throws {
        guard try permit.writeIfCurrent({}) else { throw CancellationError() }
    }

    private func owned(_ run: UUID) throws -> Stage {
        try Task.checkCancellation()
        guard let stage, stage.run == run else { throw CancellationError() }
        try current(stage.permit); return stage
    }

    #if DEBUG
        /// Explicit device-cohort IDs may use a fresh, same-owner official asset response.
        /// This never inserts into or certifies the canonical timeline index.
        nonisolated static func acceptanceAssetSummary(_ data: Data, id: UUID, ownerID: UUID, kind: TimelineMediaKind) throws -> TimelineAssetSummary {
            guard let item = try JSONSerialization.jsonObject(with: data) as? [String: Any],
                  item["isOffline"] as? Bool == false else { throw LocalSearchFailure.invalidSnapshot }
            let summary = try LocalSearchRecord(item).summary
            guard UUID(uuidString: summary.id) == id, UUID(uuidString: summary.ownerID) == ownerID,
                  [TimelineMediaKind.image, .video].contains(kind), summary.mediaKind == kind else { throw LocalSearchFailure.invalidSnapshot }
            return summary
        }
    #endif

    func begin(scope: MediaAccountScope, run: UUID, permit: LocalMediaSavePermit) throws {
        try Task.checkCancellation(); try current(permit)
        guard AccountStorageLayout.isValidNamespace(scope.cacheNamespace) else { throw LocalSearchFailure.invalidSnapshot }
        if let old = stage {
            stage = nil; try? FileManager.default.removeItem(at: old.file)
        }
        if FileManager.default.fileExists(atPath: file(scope).path) {
            _ = try status(LocalSearchDatabase(file(scope), create: false))
        }
        let accepted = file(scope), staging = accepted.deletingLastPathComponent().appending(path: "search-staging-\(run.uuidString).sqlite")
        var db: LocalSearchDatabase?
        guard try permit.writeIfCurrent({
            try FileManager.default.createDirectory(at: staging.deletingLastPathComponent(), withIntermediateDirectories: true)
            db = try LocalSearchDatabase(staging, create: true)
        }), let db else { throw CancellationError() }
        acceptedSources = []
        stage = Stage(scope: scope, run: run, file: staging, database: db, permit: permit)
        try db.execute("CREATE TABLE assets(id TEXT PRIMARY KEY NOT NULL,doc TEXT NOT NULL,summary TEXT NOT NULL,capture REAL NOT NULL,captureWall REAL NOT NULL,exposureSeconds REAL,ocr TEXT NOT NULL DEFAULT '',albumCount INTEGER NOT NULL DEFAULT 0); CREATE TABLE tags(id TEXT PRIMARY KEY,value TEXT NOT NULL); CREATE TABLE relations(kind TEXT NOT NULL,id TEXT PRIMARY KEY,asset TEXT NOT NULL,text TEXT NOT NULL); CREATE TABLE status(generation TEXT NOT NULL,count INTEGER NOT NULL,updated REAL NOT NULL);")
    }

    /// Returns IDs only to the in-process cursor validator; these are never logged.
    func appendMetadata(_ data: Data, run: UUID) throws -> [String] {
        let s = try owned(run)
        guard let page = try JSONSerialization.jsonObject(with: data) as? [String: Any], let assets = page["assets"] as? [String: Any], let items = assets["items"] as? [[String: Any]], items.count <= 1000 else { throw LocalSearchFailure.invalidSnapshot }
        var ids: [String] = []
        try s.database.execute("BEGIN IMMEDIATE")
        do {
            for item in items {
                try Task.checkCancellation()
                let record = try LocalSearchRecord(item)
                try s.database.execute("INSERT INTO assets(id,doc,summary,capture,captureWall,exposureSeconds) VALUES(?,?,?,CAST(? AS REAL),CAST(? AS REAL),CAST(? AS REAL))", [record.summary.id, record.document, String(decoding: JSONEncoder().encode(record.summary), as: UTF8.self), String(record.summary.capturedAt.timeIntervalSince1970), String(record.captureWall.timeIntervalSince1970), record.exposureSeconds.map { String($0) }])
                ids.append(record.summary.id)
            }
            try current(s.permit); try s.database.execute("COMMIT")
        } catch { try? s.database.execute("ROLLBACK"); throw error }
        return ids
    }

    func appendTags(_ data: Data, run: UUID) throws -> [String] {
        let s = try owned(run)
        guard let tags = try JSONSerialization.jsonObject(with: data) as? [[String: Any]], tags.count <= 100_000 else { throw LocalSearchFailure.invalidSnapshot }
        var ids: [String] = []
        for tag in tags {
            guard let id = tag["id"] as? String, UUID(uuidString: id) != nil, let value = tag["value"] as? String else { throw LocalSearchFailure.invalidSnapshot }
            try s.database.execute("INSERT INTO tags(id,value) VALUES(?,?)", [id.lowercased(), value]); ids.append(id.lowercased())
        }
        return ids
    }

    /// Upserts/deletes follow stream order, including deletes; only a valid terminal frame allows publication.
    func appendRelations(_ events: [LocalSearchRelation], run: UUID) throws {
        let s = try owned(run); try s.database.execute("BEGIN IMMEDIATE")
        do {
            for event in events {
                if event.deleted {
                    try s.database.execute("DELETE FROM relations WHERE id=?", [event.key])
                } else {
                    try s.database.execute("INSERT INTO relations(kind,id,asset,text) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET asset=excluded.asset,text=excluded.text", [event.kind, event.key, event.assetID, event.text])
                }
            }
            try current(s.permit); try s.database.execute("COMMIT")
        } catch { try? s.database.execute("ROLLBACK"); throw error }
    }

    /// Restart only the incomplete OCR source; accepted metadata and album/tag flags stay staged.
    func resetOCRRelations(run: UUID) throws {
        let s = try owned(run)
        try current(s.permit)
        try s.database.execute("DELETE FROM relations WHERE kind='ocr'")
        acceptedSources.remove(.relations)
    }

    func acceptSource(_ source: LocalSearchIndexSource, run: UUID) throws {
        _ = try owned(run); acceptedSources.insert(source)
    }

    func publish(run: UUID) throws -> LocalSearchIndexStatus {
        guard acceptedSources == Set(LocalSearchIndexSource.allCases) else { throw LocalSearchFailure.invalidSnapshot }
        var s: Stage? = try owned(run)
        guard let scope = s?.scope, let path = s?.file, let permit = s?.permit else { throw CancellationError() }
        let generation = UUID(), updated = Date()
        try s!.database.execute("CREATE INDEX relations_asset ON relations(asset,kind); UPDATE assets SET ocr=coalesce((SELECT group_concat(text,' ') FROM relations WHERE asset=assets.id AND kind='ocr'),''); UPDATE assets SET albumCount=(SELECT count(*) FROM relations WHERE asset=assets.id AND kind='album'); CREATE INDEX capture_sort ON assets(capture DESC,id); ")
        let count = try Int(s!.database.rows("SELECT count(*) FROM assets").first?.first ?? "") ?? 0
        try s!.database.execute("INSERT INTO status(generation,count,updated) VALUES(?,CAST(? AS INTEGER),CAST(? AS REAL))", [generation.uuidString, String(count), String(updated.timeIntervalSince1970)])
        let accepted = try status(s!.database)
        try current(permit); try Task.checkCancellation()
        stage = nil; s = nil // close SQLite before atomically replacing its single-file accepted database
        guard try permit.writeIfCurrent({ guard rename(path.path, file(scope).path) == 0 else { throw LocalSearchFailure.database } }) else { throw CancellationError() }
        return accepted
    }

    func abort(run: UUID) {
        guard let s = stage, s.run == run else { return }
        stage = nil; try? FileManager.default.removeItem(at: s.file)
    }

    func status(scope: MediaAccountScope, permit: LocalMediaSavePermit) throws -> LocalSearchIndexStatus? {
        try current(permit)
        guard FileManager.default.fileExists(atPath: file(scope).path) else { return nil }
        let db = try LocalSearchDatabase(file(scope), create: false)
        return try status(db)
    }

    private func status(_ db: LocalSearchDatabase) throws -> LocalSearchIndexStatus {
        guard try db.rows("PRAGMA user_version").first?.first == "1" else { throw LocalSearchFailure.invalidSnapshot }
        let rows = try db.rows("SELECT generation,count,updated FROM status")
        guard rows.count == 1, rows[0].count == 3, let gen = UUID(uuidString: rows[0][0]), let count = Int(rows[0][1]), count >= 0, let seconds = Double(rows[0][2]), seconds.isFinite else { throw LocalSearchFailure.invalidSnapshot }
        return .init(generation: gen, count: count, updatedAt: Date(timeIntervalSince1970: seconds))
    }

    // 使用实时成员关系，撤销共享后不能等到下一次重建搜索库才隐藏。
    private func browsingSource(_ db: LocalSearchDatabase, scope: MediaAccountScope) throws -> String {
        let catalog = file(scope).deletingLastPathComponent().appending(path: "catalog.sqlite")
        guard FileManager.default.fileExists(atPath: catalog.path) else { return "assets" }
        try db.execute("ATTACH DATABASE ? AS library", [catalog.path])
        guard try !db.rows("SELECT 1 FROM library.sqlite_master WHERE type='view' AND name='shared_visible'").isEmpty else { return "assets" }
        try db.execute("""
        CREATE TEMP VIEW browsable AS SELECT * FROM main.assets
        UNION ALL
        SELECT v.asset_id,json_object('visibility','timeline','isTrashed',0,'type',upper(v.kind),
          'exifInfo',json(v.doc),'people',(SELECT json_group_array(json_object('id',p.value)) FROM json_each(v.doc,'$.people') p)),
          v.payload,v.captured_at,v.captured_at+3600*v.local_offset_hours,NULL,'',1
        FROM library.shared_visible v
        WHERE NOT EXISTS(SELECT 1 FROM main.assets a WHERE a.id=v.asset_id)
        """)
        return "browsable AS assets"
    }

    func search(_ query: NativeSearchQuery, continuation: NativeSearchContinuation?, scope: MediaAccountScope, permit: LocalMediaSavePermit, allPeople: Bool = false) throws -> NativeSearchPage {
        try Task.checkCancellation(); try current(permit)
        guard FileManager.default.fileExists(atPath: file(scope).path) else { throw LocalSearchFailure.unavailable }
        let db = try LocalSearchDatabase(file(scope), create: false), accepted = try status(db)
        var offset = 0
        if let continuation {
            guard case let .cursor(token) = continuation else { throw LocalSearchFailure.changedSnapshot }
            let parts = token.split(separator: ":")
            guard parts.count == 3, parts[0] == "local", parts[1] == Substring(accepted.generation.uuidString), let next = Int(parts[2]), next >= 0 else { throw LocalSearchFailure.changedSnapshot }
            offset = next
        }
        let source = try browsingSource(db, scope: scope)
        let tags = try db.rows("SELECT id,value FROM tags")
        let paths = Dictionary(uniqueKeysWithValues: tags.map { ($0[0], $0[1]) })
        let sql = try LocalSearchSQL(query, tagPaths: paths, allPeople: allPeople)
        let rows = try db.rows("SELECT summary FROM \(source) WHERE \(sql.predicate) ORDER BY capture DESC,id LIMIT 101 OFFSET ?", sql.arguments + [String(offset)])
        let assets = try rows.prefix(100).map { try JSONDecoder().decode(TimelineAssetSummary.self, from: Data($0[0].utf8)) }
        try current(permit); try Task.checkCancellation()
        return .init(assets: assets, continuation: rows.count > 100 ? .cursor("local:\(accepted.generation.uuidString):\(offset + 100)") : nil)
    }
}

nonisolated enum LocalSearchIndexSource: CaseIterable, Hashable, Sendable { case timeline, archive, tags, relations }

/// Actor-confined synchronous SQLite handle. No connection escapes LocalSearchIndex.
private final nonisolated class LocalSearchDatabase {
    private var handle: OpaquePointer?
    init(_ file: URL, create: Bool) throws {
        let flags = create ? SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE | SQLITE_OPEN_NOMUTEX : SQLITE_OPEN_READONLY | SQLITE_OPEN_NOMUTEX
        guard sqlite3_open_v2(file.path, &handle, flags, nil) == SQLITE_OK else { sqlite3_close(handle); handle = nil; throw LocalSearchFailure.database }
        sqlite3_busy_timeout(handle, 3000)
        if create {
            try execute("PRAGMA journal_mode=DELETE; PRAGMA synchronous=FULL; PRAGMA user_version=1;")
        }
    }

    deinit { sqlite3_close(handle) }
    func execute(_ sql: String, _ args: [String?] = []) throws {
        if args.isEmpty {
            guard sqlite3_exec(handle, sql, nil, nil, nil) == SQLITE_OK else { throw LocalSearchFailure.database }; return
        }
        let statement = try prepare(sql, args); defer { sqlite3_finalize(statement) }
        guard sqlite3_step(statement) == SQLITE_DONE else { throw LocalSearchFailure.database }
    }

    func rows(_ sql: String, _ args: [String] = []) throws -> [[String]] {
        let statement = try prepare(sql, args.map { Optional($0) }); defer { sqlite3_finalize(statement) }
        var result: [[String]] = []
        while true {
            try Task.checkCancellation()
            let code = sqlite3_step(statement)
            if code == SQLITE_DONE {
                return result
            }
            guard code == SQLITE_ROW else { throw LocalSearchFailure.database }
            result.append((0 ..< sqlite3_column_count(statement)).map { index in sqlite3_column_text(statement, index).map { String(cString: $0) } ?? "" })
        }
    }

    private func prepare(_ sql: String, _ args: [String?]) throws -> OpaquePointer {
        var statement: OpaquePointer?
        guard sqlite3_prepare_v2(handle, sql, -1, &statement, nil) == SQLITE_OK, let statement else { throw LocalSearchFailure.database }
        guard Int(sqlite3_bind_parameter_count(statement)) == args.count else { sqlite3_finalize(statement); throw LocalSearchFailure.database }
        for (index, arg) in args.enumerated() {
            let code: Int32 = if let arg {
                arg.withCString { sqlite3_bind_text(statement, Int32(index + 1), $0, -1, unsafeBitCast(-1, to: sqlite3_destructor_type.self)) }
            } else {
                sqlite3_bind_null(statement, Int32(index + 1))
            }
            guard code == SQLITE_OK else { sqlite3_finalize(statement); throw LocalSearchFailure.database }
        }
        return statement
    }
}

extension LocalSearchIndex {
    func peopleBatch(after: String, generation: UUID, scope: MediaAccountScope, permit: LocalMediaSavePermit) throws -> [(String, [String])] {
        try current(permit)
        let db = try LocalSearchDatabase(file(scope), create: false)
        guard try status(db).generation == generation else { throw CancellationError() }
        let rows = try db.rows("""
        SELECT id,(SELECT json_group_array(lower(json_extract(p.value,'$.id')))
                   FROM json_each(doc,'$.people') p WHERE coalesce(json_extract(p.value,'$.isHidden'),0)=0)
        FROM assets WHERE id>? AND json_type(doc,'$.people')='array' ORDER BY id LIMIT 1000
        """, [after])
        try current(permit)
        return try rows.map { row in
            let ids = try JSONDecoder().decode([String].self, from: Data(row[1].utf8))
            return (row[0], ids.filter { UUID(uuidString: $0) != nil })
        }
    }

    func choices(scope: MediaAccountScope, permit: LocalMediaSavePermit, query: NativeSearchQuery) throws -> [NativeSearchSuggestionKind: [String]] {
        try current(permit)
        let db = try LocalSearchDatabase(file(scope), create: false)
        _ = try status(db)
        let source = try browsingSource(db, scope: scope)
        var result = [NativeSearchSuggestionKind: [String]]()
        let keys: [(NativeSearchSuggestionKind, String)] = [(.country, "country"), (.state, "state"), (.city, "city"),
                                                            (.cameraMake, "make"), (.cameraModel, "model"), (.cameraLensModel, "lensModel")]
        for (kind, key) in keys {
            var filter = NativeSearchQuery()
            filter.archivedOnly = query.archivedOnly
            filter.media = query.media
            filter.personIDs = query.personIDs
            if kind == .city || kind == .state { filter.country = query.country }
            if kind == .city { filter.state = query.state }
            if kind == .cameraModel || kind == .cameraLensModel { filter.cameraMake = query.cameraMake }
            if kind == .cameraLensModel { filter.cameraModel = query.cameraModel }
            let sql = try LocalSearchSQL(filter, tagPaths: [:])
            let value = "json_extract(doc,'$.exifInfo.\(key)')"
            result[kind] = try db.rows("SELECT DISTINCT \(value) FROM \(source) WHERE \(sql.predicate) AND trim(\(value)) <> '' ORDER BY 1 COLLATE NOCASE", sql.arguments).map { $0[0] }
        }
        try current(permit)
        return result
    }

    func tags(scope: MediaAccountScope, permit: LocalMediaSavePermit) throws -> [NativeSearchTag] {
        try current(permit)
        let db = try LocalSearchDatabase(file(scope), create: false)
        _ = try status(db)
        let rows = try db.rows("SELECT id,value FROM tags ORDER BY value COLLATE NOCASE")
        try current(permit)
        return rows.map { .init(id: $0[0], value: $0[1]) }
    }
}

extension LocalSearchIndex {
    /// 在独立副本补齐关系，保留照片详情同步时间。整批成功且原账号仍有效时才替换。
    func addMissingTags(_ tags: [NativeSearchTag], members: [String: Set<String>], generation: UUID,
                        scope: MediaAccountScope, permit: LocalMediaSavePermit) throws -> LocalSearchIndexStatus {
        try current(permit)
        let accepted = file(scope)
        let copy = accepted.deletingLastPathComponent().appending(path: "search-staging-\(UUID().uuidString).sqlite")
        defer { try? FileManager.default.removeItem(at: copy) }
        guard stage == nil else { throw LocalSearchFailure.changedSnapshot }
        try FileManager.default.copyItem(at: accepted, to: copy)
        let updated: LocalSearchIndexStatus
        do {
            let db = try LocalSearchDatabase(copy, create: true)
            guard try status(db).generation == generation else { throw LocalSearchFailure.changedSnapshot }
            try db.execute("BEGIN IMMEDIATE")
            for tag in tags {
                try Task.checkCancellation()
                guard let ids = members[tag.id] else { throw LocalSearchFailure.invalidSnapshot }
                try db.execute("INSERT INTO tags(id,value) VALUES(?,?)", [tag.id, tag.value])
                for id in ids {
                    try db.execute("INSERT INTO relations(kind,id,asset,text) VALUES('tag',?,?,?)", ["tag:" + tag.id + ":" + id, id, tag.id])
                }
            }
            try db.execute("UPDATE status SET generation=?", [UUID().uuidString])
            try db.execute("COMMIT")
            updated = try status(db)
        }
        try Task.checkCancellation()
        guard try permit.writeIfCurrent({ guard rename(copy.path, accepted.path) == 0 else { throw LocalSearchFailure.database } })
        else { throw CancellationError() }
        return updated
    }

    func annotations(_ id: String, scope: MediaAccountScope, permit: LocalMediaSavePermit) throws -> (String, Set<String>) {
        try current(permit)
        let db = try LocalSearchDatabase(file(scope), create: false)
        _ = try status(db)
        let rows = try db.rows("SELECT coalesce(json_extract(doc,'$.exifInfo.description'),'') FROM assets WHERE id=?", [id])
        guard let note = rows.first?.first else { throw LocalSearchFailure.unavailable }
        let tags = try db.rows("SELECT text FROM relations WHERE asset=? AND kind='tag'", [id])
        try current(permit)
        return (note, Set(tags.map { $0[0].lowercased() }))
    }

    func ratings(_ ids: [String], scope: MediaAccountScope, permit: LocalMediaSavePermit) throws -> [String: Int] {
        try current(permit)
        guard !ids.isEmpty, FileManager.default.fileExists(atPath: file(scope).path) else { return [:] }
        let db = try LocalSearchDatabase(file(scope), create: false)
        let rows = try db.rows("""
        SELECT id,coalesce(json_extract(doc,'$.exifInfo.rating'),0) FROM assets
        WHERE id IN (SELECT value FROM json_each(?))
        """, [String(decoding: try JSONEncoder().encode(ids), as: UTF8.self)])
        try current(permit)
        return Dictionary(uniqueKeysWithValues: rows.map { ($0[0], Int($0[1]) ?? 0) })
    }

    func smartPage(_ rule: SmartAlbumRule, cursor: String?, scope: MediaAccountScope,
                   permit: LocalMediaSavePermit, selection: AlbumMediaFilter = .init(),
                   edits: [String: LocalAlbumEdit] = [:]) throws -> (assets: [TimelineAssetSummary], cursor: String?) {
        try current(permit)
        try Task.checkCancellation()
        let filter = try LocalSmartAlbumFilter(rule)
        guard FileManager.default.fileExists(atPath: file(scope).path) else { throw LocalSearchFailure.unavailable }
        let db = try LocalSearchDatabase(file(scope), create: false)
        let generation = try status(db).generation.uuidString
        var anchor: String?
        if let cursor {
            let prefix = "\(generation):after:"
            guard cursor.hasPrefix(prefix) else { throw LocalSearchFailure.changedSnapshot }
            let id = String(cursor.dropFirst(prefix.count))
            guard !id.isEmpty, try !db.rows("SELECT 1 FROM assets WHERE id=?", [id]).isEmpty else {
                throw LocalSearchFailure.changedSnapshot
            }
            anchor = id
        }
        if !filter.tags.isEmpty {
            let available = try Set(db.rows("SELECT id FROM tags").map { $0[0] })
            guard filter.tags.isSubset(of: available) else { throw LocalSearchFailure.unavailable }
        }
        try db.registerCircle()
        // 先筛选再分页。仅将有本机覆盖值的 ID 分成包含/排除两组，避免逐行解码整个修改表。
        var conditions = ""
        var arguments = filter.arguments + [scope.userID.lowercased()]
        if selection.kind != .all {
            conditions += " AND json_extract(doc,'$.type')=?"
            arguments.append(selection.kind == .photos ? "IMAGE" : "VIDEO")
        }
        func constrain(_ predicate: String, matches: (LocalAlbumEdit) -> Bool?) throws {
            let overrides = edits.compactMapValues(matches)
            if overrides.isEmpty {
                conditions += " AND (\(predicate))"
            } else {
                conditions += " AND ((\(predicate) AND id NOT IN (SELECT value FROM json_each(?))) OR id IN (SELECT value FROM json_each(?)))"
                for value in [false, true] {
                    let ids = overrides.compactMap { $0.value == value ? $0.key : nil }
                    arguments.append(String(decoding: try JSONEncoder().encode(ids), as: UTF8.self))
                }
            }
        }
        if selection.favorites {
            try constrain("json_extract(doc,'$.isFavorite')=1") { $0.favorite }
        }
        if !selection.ratings.isEmpty {
            arguments.append(String(decoding: try JSONEncoder().encode(selection.ratings), as: UTF8.self))
            try constrain("coalesce(json_extract(doc,'$.exifInfo.rating'),0) IN (SELECT value FROM json_each(?))") {
                $0.rating.map(selection.ratings.contains)
            }
        }
        // 智能相簿只读本人的索引，不合入共享时间线，也不按页面请求网络。
        // 分两次利用 capture_sort，避免大批同秒照片重复扫描。时间留在 SQLite 内比较，保留亚秒精度。
        func page(_ clause: String, _ values: [String], limit: Int) throws -> [[String]] {
            try db.rows("""
            SELECT summary,id FROM assets WHERE (\(filter.predicate)) AND lower(json_extract(doc,'$.ownerId'))=?\(conditions) \(clause)
            ORDER BY capture DESC,id LIMIT ?
            """, arguments + values + [String(limit)])
        }
        var rows: [[String]]
        if let anchor {
            rows = try page("AND capture=(SELECT capture FROM assets WHERE id=?) AND id>?", [anchor, anchor], limit: 101)
            if rows.count < 101 {
                let remaining = 101 - rows.count
                rows += try page("AND capture<(SELECT capture FROM assets WHERE id=?)", [anchor], limit: remaining)
            }
        } else {
            rows = try page("", [], limit: 101)
        }
        let assets = try rows.prefix(100).map { try JSONDecoder().decode(TimelineAssetSummary.self, from: Data($0[0].utf8)) }
        try current(permit)
        try Task.checkCancellation()
        return (assets, rows.count > 100 ? "\(generation):after:\(rows[99][1])" : nil)
    }
}

extension LocalSearchDatabase {
    nonisolated func registerCircle() throws {
        let code = sqlite3_create_function_v2(handle, "within_circle", 5, SQLITE_UTF8 | SQLITE_DETERMINISTIC, nil, { context, _, values in
            guard let values, sqlite3_value_type(values[0]) != SQLITE_NULL, sqlite3_value_type(values[1]) != SQLITE_NULL else {
                sqlite3_result_int(context, 0)
                return
            }
            let lat = sqlite3_value_double(values[0]), lon = sqlite3_value_double(values[1])
            let center = sqlite3_value_double(values[2]), longitude = sqlite3_value_double(values[3])
            let radians = Double.pi / 180
            let a = sin((lat - center) * radians / 2), b = sin((lon - longitude) * radians / 2)
            let h = a * a + cos(lat * radians) * cos(center * radians) * b * b
            let distance = 12742017.6 * asin(sqrt(min(1, h)))
            sqlite3_result_int(context, abs(lat) <= 90 && abs(lon) <= 180 && distance <= sqlite3_value_double(values[4]) ? 1 : 0)
        }, nil, nil, nil)
        guard code == SQLITE_OK else { throw LocalSearchFailure.database }
    }
}
