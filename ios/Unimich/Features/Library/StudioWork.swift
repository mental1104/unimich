import Foundation

nonisolated struct StudioItem: Identifiable, Sendable {
    let ids: [String]
    var id: String { ids.sorted().joined(separator: ",") }

    static func completeGroups(_ groups: [[String]], allowed: Set<String>) -> [Self] {
        var used = Set<String>()
        return groups.compactMap { group in
            var unique = Set<String>()
            let members = group.filter { unique.insert($0).inserted }
            guard members.count > 1, unique.isSubset(of: allowed), unique.isDisjoint(with: used) else { return nil }
            used.formUnion(unique)
            return Self(ids: members)
        }
    }
}

nonisolated struct StudioWork: Codable, Sendable {
    var results = [String: String]()
    var count = 0
    var note = ""
    var closed = false

    func result(for item: StudioItem) -> String? {
        guard let value = results[item.id], value == "skip" || item.ids.contains(value) else { return nil }
        return value
    }

    func progress(_ items: [StudioItem]) -> (done: Int, next: StudioItem?, ready: Bool, changed: Bool) {
        var next: StudioItem?
        var done = 0
        for item in items {
            if result(for: item) != nil {
                done += 1
            } else if next == nil {
                next = item
            }
        }
        let ready = !items.isEmpty && done == items.count
        return (done, next, ready, closed && (!ready || count != items.count))
    }

    mutating func record(_ value: String, for item: StudioItem, in items: [StudioItem]) {
        guard !closed, value == "skip" || item.ids.contains(value),
              items.contains(where: { $0.id == item.id }) else { return }
        results[item.id] = value
        count = items.count
    }

    mutating func toggleClosed(_ items: [StudioItem]) {
        guard closed || progress(items).ready else { return }
        closed.toggle()
        count = items.count
    }
}

nonisolated struct StudioSummary: Sendable {
    let count: Int
    let done: Int
    let closed: Bool

    init(_ work: StudioWork = StudioWork()) {
        count = work.count
        done = work.results.count
        closed = work.closed
    }
}

/// 每个目标独立保存。损坏或暂不可读的记录不允许被空白记录覆盖。
nonisolated struct StudioArchive: Sendable {
    let namespace: String

    private func file(_ album: String, picking: Bool) throws -> URL {
        guard UUID(uuidString: album) != nil else { throw LibraryWriteError.invalidID }
        let base = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
        return base.appending(path: "Studio").appending(path: namespace)
            .appending(path: album + (picking ? ".pick.json" : ".review.json"))
    }

    func read(_ album: String, picking: Bool) throws -> StudioWork {
        let url = try file(album, picking: picking)
        do {
            return try JSONDecoder().decode(StudioWork.self, from: Data(contentsOf: url))
        } catch CocoaError.fileReadNoSuchFile {
            return StudioWork()
        }
    }

    func write(_ work: StudioWork, album: String, picking: Bool) throws {
        let url = try file(album, picking: picking)
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try JSONEncoder().encode(work).write(to: url, options: [.atomic, .completeFileProtection])
    }

    @concurrent func summaries(_ albums: [String]) async throws -> [String: [StudioSummary]] {
        var result = [String: [StudioSummary]]()
        for id in albums {
            try Task.checkCancellation()
            result[id] = [false, true].map { StudioSummary((try? read(id, picking: $0)) ?? StudioWork()) }
        }
        return result
    }
}
