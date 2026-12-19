import Foundation
import Observation

@MainActor @Observable final class LocalSearchController {
    weak var albumEdits: LocalAlbumEdits?
    private(set) var status: LocalSearchIndexStatus?
    private(set) var syncing = false
    private(set) var rowsSynced = 0
    private(set) var progressMessage = "Syncing photo details…"
    private(set) var error: String?
    @ObservationIgnored private var failureCode = "none"
    @ObservationIgnored private let index: LocalSearchIndex
    @ObservationIgnored private var scope: MediaAccountScope?
    @ObservationIgnored private var client: LibraryMutationClient?
    @ObservationIgnored private var owner = UUID()
    @ObservationIgnored private var permit = LocalMediaSavePermit()
    @ObservationIgnored private var task: Task<Void, Never>?
    init(index: LocalSearchIndex = LocalSearchIndex()) {
        self.index = index
    }

    func configure(scope: MediaAccountScope?, client: LibraryMutationClient?, owner: UUID) {
        guard self.scope != scope || self.owner != owner else { self.client = client; return }
        task?.cancel(); task = nil; permit.invalidate(); permit = LocalMediaSavePermit()
        if self.scope != scope {
            status = nil
        }
        self.scope = scope; self.client = client; self.owner = owner; syncing = false; rowsSynced = 0; error = nil
    }

    // 旧索引可能早于智能相簿标签。仅在相簿同步时补缺，不重新下载整个图库和 OCR。
    func fillMissingTags(_ required: Set<String>, account: MediaAccountScope) async throws {
        guard scope == account, let client, task == nil else { return }
        let owner = owner, permit = permit
        guard let baseline = try await index.status(scope: account, permit: permit) else { return }
        let known = try await index.tags(scope: account, permit: permit)
        let missing = required.subtracting(known.map { $0.id.lowercased() })
        guard !missing.isEmpty else { return }
        try requireCurrent(owner, client: client)
        let tags = try await client.managedTags().filter { missing.contains($0.id.lowercased()) }
        var additions: [String: Set<String>] = [:]
        for tag in tags {
            let id = tag.id.lowercased()
            guard UUID(uuidString: id) != nil else { throw LocalSearchFailure.invalidSnapshot }
            var members = Set<String>()
            for archived in [false, true] {
                var cursor: String?, seen = Set<String>()
                repeat {
                    try requireCurrent(owner, client: client)
                    guard task == nil else { return }
                    let page = try await client.localSearchMetadataPage(archived: archived, cursor: cursor, tagID: id)
                    try requireCurrent(owner, client: client)
                    guard let root = try JSONSerialization.jsonObject(with: page.data) as? [String: Any],
                          let assets = root["assets"] as? [String: Any], let items = assets["items"] as? [[String: Any]] else {
                        throw LocalSearchFailure.invalidSnapshot
                    }
                    for item in items {
                        guard let asset = item["id"] as? String, UUID(uuidString: asset) != nil else { throw LocalSearchFailure.invalidSnapshot }
                        members.insert(asset.lowercased())
                    }
                    cursor = page.next
                    if let cursor {
                        guard seen.insert(cursor).inserted, seen.count < 2000 else { throw LocalSearchFailure.invalidSnapshot }
                    }
                } while cursor != nil
            }
            additions[id] = members
        }
        guard !additions.isEmpty, task == nil else { return }
        try requireCurrent(owner, client: client)
        let values = tags.map { NativeSearchTag(id: $0.id.lowercased(), value: $0.value) }
        let accepted = try await index.addMissingTags(values, members: additions, generation: baseline.generation, scope: account, permit: permit)
        try requireCurrent(owner, client: client)
        status = accepted
    }

    func annotations(_ id: String, account: MediaAccountScope) async throws -> (String, Set<String>, [NativeSearchTag]) {
        guard scope == account else { throw CancellationError() }
        let permit = permit
        let (note, selected) = try await index.annotations(id, scope: account, permit: permit)
        let catalog = try await index.tags(scope: account, permit: permit)
        guard scope == account, self.permit === permit else { throw CancellationError() }
        return (note, selected, catalog)
    }

    func ratings(_ ids: [String]) async -> [String: Int] {
        guard let scope else { return [:] }
        let values = try? await index.ratings(ids, scope: scope, permit: permit)
        return self.scope == scope ? values ?? [:] : [:]
    }

    func smartPage(_ rule: SmartAlbumRule, cursor: String?, account: MediaAccountScope, selection: AlbumMediaFilter = .init()) async throws -> (assets: [TimelineAssetSummary], cursor: String?) {
        guard scope == account else { throw CancellationError() }
        return try await index.smartPage(rule, cursor: cursor, scope: account, permit: permit, selection: selection,
                                         edits: selection.active ? albumEdits?.entries ?? [:] : [:])
    }

    func choices(_ query: NativeSearchQuery) async throws -> [NativeSearchSuggestionKind: [String]] {
        guard let scope else { throw LocalSearchFailure.unavailable }
        return try await index.choices(scope: scope, permit: permit, query: query)
    }

    func fillPeople(in store: SQLiteLibraryIndexStore, account: MediaAccountScope, after: String, generation: UUID) async throws -> String? {
        guard scope == account else { throw CancellationError() }
        let rows = try await index.peopleBatch(after: after, generation: generation, scope: account, permit: permit)
        try Task.checkCancellation()
        guard scope == account, status?.generation == generation else { throw CancellationError() }
        try await store.fillPeople(Dictionary(uniqueKeysWithValues: rows), scope: account)
        return rows.count == 1000 ? rows.last?.0 : nil
    }

    func tags() async throws -> [NativeSearchTag] {
        guard let scope else { throw LocalSearchFailure.unavailable }
        return try await index.tags(scope: scope, permit: permit)
    }

    func reader(cloud: ImmichTimelineRepository?, allPeople: Bool = false) -> (any NativeSearchReading)? {
        guard let scope else { return nil }
        return LocalSearchReader(scope: scope, index: index, permit: permit, cloud: cloud, allPeople: allPeople)
    }

    /// Cached local results remain usable during refresh and while disconnected.
    func prepare(force: Bool = false, readOnly: Bool = false) async {
        guard let scope else { return }
        let owner = owner, permit = permit
        do {
            let accepted = try await index.status(scope: scope, permit: permit)
            guard self.owner == owner,!Task.isCancelled else { return }
            status = accepted
        } catch is CancellationError { return } catch {
            if self.owner == owner {
                self.error = LocalSearchFailure.database.localizedDescription
            }
        }
        guard self.owner == owner, self.scope == scope, !Task.isCancelled else { return }
        if readOnly { return }
        if !force, let status, Date().timeIntervalSince(status.updatedAt) < 900 {
            return
        }
        if let task {
            await task.value; return
        }
        guard let client else { return }
        #if DEBUG
            if let flag = ProcessInfo.processInfo.arguments.firstIndex(of: "-remmich-checkpoint-repair") {
                var receipt: [String: Any] = ["verified": false, "restoredOriginalMetadataAcks": false]
                do {
                    let arguments = ProcessInfo.processInfo.arguments
                    guard flag + 1 < arguments.count, let run = UUID(uuidString: arguments[flag + 1]) else { throw LocalSearchFailure.invalidSnapshot }
                    let url = URL.documentsDirectory.appendingPathComponent("remmich-checkpoint-repair-\(run.uuidString).json")
                    let data = try Data(contentsOf: url)
                    guard data.count <= 4096 else { throw LocalSearchFailure.invalidSnapshot }
                    let input = try JSONDecoder().decode(LocalSearchCheckpointRepair.self, from: data)
                    guard input.run == run else { throw LocalSearchFailure.invalidSnapshot }
                    try requireCurrent(owner, client: client)
                    let removed = try await client.undoGoalAlbumBackfill(input)
                    try requireCurrent(owner, client: client)
                    receipt = ["run": run.uuidString, "verified": true, "removedTaskCreatedAlbumCheckpoint": removed,
                               "restoredOriginalMetadataAcks": true, "originalMetadataAckCount": 2]
                } catch {
                    receipt["failure"] = "expectedSessionOrCheckpointNotVerified"
                }
                if let data = try? JSONSerialization.data(withJSONObject: receipt, options: [.sortedKeys]) {
                    try? data.write(to: URL.documentsDirectory.appendingPathComponent("remmich-checkpoint-repair-result.json"), options: .atomic)
                }
                return
            }
            if let flag = ProcessInfo.processInfo.arguments.firstIndex(of: "-remmich-ocr-transfer-probe") {
                let arguments = ProcessInfo.processInfo.arguments
                guard flag + 1 < arguments.count, let run = UUID(uuidString: arguments[flag + 1]) else { return }
                let url = URL.documentsDirectory.appendingPathComponent("remmich-ocr-transfer-result-\(run.uuidString).json")
                let started = Date(), counter = OCRTransferProbeCounter()
                var receipt: [String: Any] = ["run": run.uuidString, "state": "running", "verified": false, "startedAt": started.timeIntervalSince1970]
                func save() {
                    if let data = try? JSONSerialization.data(withJSONObject: receipt, options: [.sortedKeys]) {
                        try? data.write(to: url, options: .atomic)
                    }
                }
                save()
                do {
                    try requireCurrent(owner, client: client)
                    try await client.localSearchRelations(onDownloaded: { await counter.sawDownload() }) { batch in await counter.append(batch) }
                    try requireCurrent(owner, client: client)
                    receipt["verified"] = true; receipt["state"] = "passed"
                } catch {
                    receipt["state"] = "failed"
                    if let error = error as? URLError {
                        receipt["failureCode"] = "url:\(error.code.rawValue)"
                    } else if case let LibraryWriteError.http(code) = error {
                        receipt["failureCode"] = "http:\(code)"
                    } else {
                        receipt["failureCode"] = error is CancellationError ? "cancelled" : "verification"
                    }
                }
                let totals = await counter.totals()
                receipt["events"] = totals.events; receipt["downloaded"] = totals.downloaded
                receipt["elapsedSeconds"] = Date().timeIntervalSince(started); save()
                return
            }
        #endif
        syncing = true; error = nil; failureCode = "none"; rowsSynced = 0; progressMessage = "Syncing photo details…"
        writeDiagnostics()
        let run = UUID(), startedAt = Date()
        let work = Task { [weak self] in
            guard let self else { return }
            do {
                try await index.begin(scope: scope, run: run, permit: permit)
                try requireCurrent(owner, client: client)
                var seen = Set<String>()
                for archived in [false, true] {
                    var cursor: String?, cursors = Set<String>(), pages = 0
                    repeat {
                        try requireCurrent(owner, client: client)
                        let page = try await client.localSearchMetadataPage(archived: archived, cursor: cursor)
                        try requireCurrent(owner, client: client)
                        let ids = try await index.appendMetadata(page.data, run: run)
                        try requireCurrent(owner, client: client)
                        guard ids.count == page.count, ids.allSatisfy({ seen.insert($0).inserted }), seen.count <= 1_000_000 else { throw LocalSearchFailure.invalidSnapshot }
                        rowsSynced = seen.count; pages += 1
                        guard pages <= 2000 else { throw LocalSearchFailure.invalidSnapshot }
                        cursor = page.next
                        if let cursor {
                            guard cursors.insert(cursor).inserted else { throw LocalSearchFailure.invalidSnapshot }
                        }
                    } while cursor != nil
                    try await index.acceptSource(archived ? .archive : .timeline, run: run)
                    try requireCurrent(owner, client: client)
                }
                progressMessage = "Syncing tags…"; writeDiagnostics()
                let tagData = try await client.localSearchTags()
                try requireCurrent(owner, client: client)
                let tags = try await index.appendTags(tagData, run: run)
                try requireCurrent(owner, client: client)
                for tag in tags {
                    for archived in [false, true] {
                        var cursor: String?, cursors = Set<String>(), pages = 0
                        repeat {
                            try requireCurrent(owner, client: client)
                            let page = try await client.localSearchMetadataPage(archived: archived, cursor: cursor, tagID: tag)
                            try requireCurrent(owner, client: client)
                            guard let root = try JSONSerialization.jsonObject(with: page.data) as? [String: Any], let assets = root["assets"] as? [String: Any], let items = assets["items"] as? [[String: Any]] else { throw LocalSearchFailure.invalidSnapshot }
                            let events = try items.map { item -> LocalSearchRelation in
                                guard let id = item["id"] as? String, UUID(uuidString: id) != nil else { throw LocalSearchFailure.invalidSnapshot }
                                return .init(kind: "tag", key: "tag:" + tag + ":" + id.lowercased(), assetID: id.lowercased(), text: tag, deleted: false)
                            }
                            try await index.appendRelations(events, run: run)
                            try requireCurrent(owner, client: client)
                            pages += 1; guard pages <= 2000 else { throw LocalSearchFailure.invalidSnapshot }
                            cursor = page.next
                            if let cursor {
                                guard cursors.insert(cursor).inserted else { throw LocalSearchFailure.invalidSnapshot }
                            }
                        } while cursor != nil
                    }
                }
                try await index.acceptSource(.tags, run: run)
                try requireCurrent(owner, client: client)
                progressMessage = "Syncing album membership…"; writeDiagnostics()
                // Album sync streams can advance server backfill checkpoints without a client ACK.
                // Query the exact hasAlbums search predicate instead, leaving the shared sync session untouched.
                for archived in [false, true] {
                    var cursor: String?, cursors = Set<String>(), pages = 0
                    repeat {
                        try requireCurrent(owner, client: client)
                        let page = try await client.localSearchMetadataPage(archived: archived, cursor: cursor, hasAlbums: true)
                        try requireCurrent(owner, client: client)
                        guard let root = try JSONSerialization.jsonObject(with: page.data) as? [String: Any],
                              let assets = root["assets"] as? [String: Any], let items = assets["items"] as? [[String: Any]] else { throw LocalSearchFailure.invalidSnapshot }
                        let events = try items.map { item -> LocalSearchRelation in
                            guard let id = item["id"] as? String, UUID(uuidString: id) != nil else { throw LocalSearchFailure.invalidSnapshot }
                            return .init(kind: "album", key: "album:any:" + id.lowercased(), assetID: id.lowercased(), text: "", deleted: false)
                        }
                        try await index.appendRelations(events, run: run)
                        try requireCurrent(owner, client: client)
                        pages += 1; guard pages <= 2000 else { throw LocalSearchFailure.invalidSnapshot }
                        cursor = page.next
                        if let cursor {
                            guard cursors.insert(cursor).inserted else { throw LocalSearchFailure.invalidSnapshot }
                        }
                    } while cursor != nil
                }
                let index = index
                for attempt in 0 ..< 2 {
                    try requireCurrent(owner, client: client)
                    progressMessage = attempt == 0 ? "Downloading recognized text…" : "Retrying recognized text download…"
                    writeDiagnostics()
                    do {
                        try await client.localSearchRelations(onDownloaded: { [weak self] in
                            try await self?.reportOCRIndexing(owner, client: client)
                        }) { batch in try await index.appendRelations(batch, run: run) }
                        break
                    } catch {
                        try requireCurrent(owner, client: client)
                        let transient = (error as? URLError).map { [.networkConnectionLost, .timedOut, .cannotConnectToHost].contains($0.code) } ?? false
                        guard attempt == 0, transient else { throw error }
                        try await index.resetOCRRelations(run: run)
                        try requireCurrent(owner, client: client)
                        try await Task.sleep(for: .seconds(2))
                    }
                }
                try requireCurrent(owner, client: client)
                try await index.acceptSource(.relations, run: run)
                try requireCurrent(owner, client: client)
                let accepted = try await index.publish(run: run)
                try requireCurrent(owner, client: client)
                albumEdits?.acceptedSnapshot(account: scope, startedAt: startedAt)
                status = accepted; error = nil
            } catch is CancellationError { await index.abort(run: run) }
            catch {
                await index.abort(run: run)
                if self.owner == owner {
                    if case let LibraryWriteError.http(code) = error {
                        failureCode = "http:\(code)"
                    } else if let error = error as? URLError {
                        failureCode = "url:\(error.code.rawValue)"
                    } else if error is DecodingError {
                        failureCode = "decode"
                    } else if error is LocalSearchFailure {
                        failureCode = "snapshot"
                    } else {
                        failureCode = "other:\((error as NSError).code)"
                    }
                    self.error = (error as? LocalSearchFailure)?.localizedDescription
                        ?? (status == nil ? "The local search index could not be completed. Retry the sync." : "The search index could not refresh. Previously synced results are still available.")
                }
            }
            if self.owner == owner {
                syncing = false; task = nil; writeDiagnostics()
            }
        }
        task = work
        await withTaskCancellationHandler { await work.value } onCancel: { work.cancel() }
    }

    private func reportOCRIndexing(_ owner: UUID, client: LibraryMutationClient) throws {
        try requireCurrent(owner, client: client)
        progressMessage = "Indexing recognized text…"
        writeDiagnostics()
    }

    private func requireCurrent(_ owner: UUID, client: LibraryMutationClient) throws {
        try Task.checkCancellation()
        guard self.owner == owner, self.client === client else { throw CancellationError() }
    }

    private func writeDiagnostics() {
        #if DEBUG
            let value: [String: Any] = ["ready": status != nil, "count": status?.count ?? 0, "rowsSynced": rowsSynced, "syncing": syncing, "hasError": error != nil, "phase": progressMessage, "failureCode": failureCode, "updatedAt": status?.updatedAt.timeIntervalSince1970 ?? 0, "recordedAt": Date().timeIntervalSince1970]
            if let data = try? JSONSerialization.data(withJSONObject: value, options: [.sortedKeys]) {
                try? data.write(to: URL.documentsDirectory.appendingPathComponent("remmich-local-search-diagnostics.json"), options: .atomic)
            }
        #endif
    }
}

/// A reader is bound to one account permit. Retired sessions cannot read or supplement a new account.
private final nonisolated class LocalSearchReader: NativeSearchReading, NativeSearchSupplementing, Sendable {
    let scope: MediaAccountScope
    let index: LocalSearchIndex
    let permit: LocalMediaSavePermit
    let cloud: ImmichTimelineRepository?
    let allPeople: Bool
    init(scope: MediaAccountScope, index: LocalSearchIndex, permit: LocalMediaSavePermit, cloud: ImmichTimelineRepository?, allPeople: Bool) {
        self.allPeople = allPeople
        self.scope = scope; self.index = index; self.permit = permit; self.cloud = cloud
    }

    func search(_ query: NativeSearchQuery, continuation: NativeSearchContinuation?) async throws -> NativeSearchPage {
        try await index.search(query, continuation: continuation, scope: scope, permit: permit, allPeople: allPeople)
    }

    func supplement(_ query: NativeSearchQuery) async throws -> [TimelineAssetSummary] {
        guard try permit.writeIfCurrent({}), let cloud, query.queryAssetID != nil || !query.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return [] }
        var smart = query; smart.mode = .smart
        let page = try await cloud.search(smart, continuation: nil)
        try Task.checkCancellation(); guard try permit.writeIfCurrent({}) else { throw CancellationError() }
        return Array(page.assets.prefix(200))
    }
}

#if DEBUG
    private actor OCRTransferProbeCounter {
        private var events = 0
        private var downloaded = false
        func sawDownload() {
            downloaded = true
        }

        func append(_ batch: [LocalSearchRelation]) {
            events += batch.count
        }

        func totals() -> (events: Int, downloaded: Bool) {
            (events, downloaded)
        }
    }
#endif
