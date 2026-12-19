import Foundation
import Observation

/// 仅保存本账号主动修改的字段。0 表示明确清空星级，nil 表示未修改。
nonisolated struct LocalAlbumEdit: Codable, Equatable, Sendable {
    var rating: Int?
    var favorite: Bool?
    var ratingPending = false
    var favoritePending = false
    // 可选字段兼容已有离线队列。空字符串表示清空备注，标签只记录用户动过的 ID。
    var note: String?
    var notePending: Bool?
    var tags: [String: Bool]?
    var pendingTags: Set<String>?
    var version = UUID()
    var confirmedAt: Date?
    var pending: Bool { ratingPending || favoritePending || notePending == true || pendingTags?.isEmpty == false }

    enum Change {
        case rating(Int), favorite(Bool), note(String), tag(String, Bool)
    }

    var changes: [Change] {
        var result: [Change] = []
        if ratingPending, let rating { result.append(.rating(rating)) }
        if favoritePending, let favorite { result.append(.favorite(favorite)) }
        if notePending == true, let note { result.append(.note(note)) }
        for id in (pendingTags ?? []).sorted() {
            if let value = tags?[id] { result.append(.tag(id, value)) }
        }
        return result
    }
}

@MainActor @Observable
final class LocalAlbumEdits {
    private(set) var entries: [String: LocalAlbumEdit] = [:]
    private(set) var revision = 0
    private(set) var scope: MediaAccountScope?
    private let defaults: UserDefaults
    @ObservationIgnored private var worker: Task<Void, Never>?
    @ObservationIgnored private var run = UUID()
    @ObservationIgnored private var resumeRequested = false

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    static func key(_ namespace: String) -> String { "album-edits-v1-" + namespace }

    func configure(_ account: MediaAccountScope?) {
        worker?.cancel()
        worker = nil
        resumeRequested = false
        run = UUID()
        guard account != scope else { return }
        scope = account
        entries = account.flatMap { defaults.data(forKey: Self.key($0.cacheNamespace)) }
            .flatMap { try? JSONDecoder().decode([String: LocalAlbumEdit].self, from: $0) } ?? [:]
        revision &+= 1
    }

    private func persist() {
        guard let scope, let data = try? JSONEncoder().encode(entries) else { return }
        defaults.set(data, forKey: Self.key(scope.cacheNamespace))
    }

    func stage(_ asset: TimelineAssetSummary, rating: Int? = nil, favorite: Bool? = nil,
               note: String? = nil, tags: [String: Bool] = [:]) throws {
        guard let scope, !asset.isDeviceOnly, asset.ownerID == scope.userID, UUID(uuidString: asset.id) != nil,
              rating != nil || favorite != nil || note != nil || !tags.isEmpty, (-1...5).contains(rating ?? 0) else { throw LibraryWriteError.unavailable }
        var edit = entries[asset.id] ?? LocalAlbumEdit()
        if let rating { edit.rating = rating; edit.ratingPending = true }
        if let favorite { edit.favorite = favorite; edit.favoritePending = true }
        if let note { edit.note = note; edit.notePending = true }
        for (id, attached) in tags {
            try ManagedTag.requireID(id)
            if edit.tags == nil { edit.tags = [:] }
            if edit.pendingTags == nil { edit.pendingTags = [] }
            edit.tags?[id.lowercased()] = attached
            edit.pendingTags?.insert(id.lowercased())
        }
        edit.version = UUID()
        edit.confirmedAt = nil
        entries[asset.id] = edit
        persist()
        revision &+= 1
    }

    /// 只有晚于写回的完整索引才可替代本地显示值。
    func acceptedSnapshot(account: MediaAccountScope, startedAt: Date) {
        guard scope == account else { return }
        let oldCount = entries.count
        entries = entries.filter { $0.value.pending || ($0.value.confirmedAt ?? .distantFuture) >= startedAt }
        if entries.count != oldCount { persist(); revision &+= 1 }
    }

    func resume(_ manager: LibraryManagementController) {
        guard let scope, manager.savedAccountScope == scope, let client = manager.client,
              entries.values.contains(where: \.pending) else { return }
        // 同一地址恢复联网时旧请求可能仍在等待超时，合并期间收到的唤醒，不能丢失恢复事件。
        guard worker == nil else { resumeRequested = true; return }
        let run = run, generation = manager.generation
        worker = Task { [weak self, weak manager] in
            guard let self else { return }
            defer {
                if self.run == run {
                    worker = nil
                    let retry = resumeRequested
                    resumeRequested = false
                    if retry, let manager { resume(manager) }
                }
            }
            var attempted = Set<UUID>()
            while let (id, edit) = entries.first(where: { $0.value.pending && !attempted.contains($0.value.version) }) {
                guard let manager, manager.generation == generation, self.run == run, !Task.isCancelled else { return }
                attempted.insert(edit.version)
                @MainActor func current() -> Bool {
                    self.run == run && manager.generation == generation && !Task.isCancelled && self.entries[id]?.version == edit.version
                }
                for change in edit.changes {
                    guard current() else { break }
                    do {
                        switch change {
                        case let .rating(value):
                            let fresh = try await client.assetMetadata(id)
                            guard current(), fresh.ownerId == scope.userID, !fresh.isTrashed,
                                  ["timeline", "archive"].contains(fresh.visibility) else { continue }
                            let patch = AssetMetadataPatch(rating: value == 0 ? .clear : .set(value))
                            if !patch.isConfirmed(by: fresh) {
                                _ = try await client.updateAssetMetadata(id, patch: patch)
                            }
                        case let .favorite(value):
                            try await manager.updateFavorite(id, expectedOwner: scope.userID, value: value)
                        case let .note(value):
                            let fresh = try await client.albumAnnotations(id)
                            guard current() else { continue }
                            if fresh.exifInfo?.description != value {
                                try await client.update(id, description: value)
                                guard current(), try await client.albumAnnotations(id).exifInfo?.description == value else { continue }
                            }
                        case let .tag(tagID, attached):
                            let fresh = try await client.albumAnnotations(id)
                            guard current(), let tags = fresh.tags else { continue }
                            if tags.contains(where: { $0.id.lowercased() == tagID }) != attached {
                                try await client.setAssetTag(id, tagID: tagID, attached: attached)
                                guard current(), let verified = try await client.albumAnnotations(id).tags,
                                      verified.contains(where: { $0.id.lowercased() == tagID }) == attached else { continue }
                            }
                        }
                        guard current() else { break }
                        acknowledge(id, change: change)
                    } catch {
                        if Task.isCancelled || error is URLError { return }
                        // 某个字段被拒绝时保留意图，其余字段仍可独立确认。
                    }
                }
            }
        }
    }

    private func acknowledge(_ id: String, change: LocalAlbumEdit.Change) {
        guard var edit = entries[id] else { return }
        switch change {
        case .rating: edit.ratingPending = false
        case .favorite: edit.favoritePending = false
        case .note: edit.notePending = false
        case let .tag(tagID, _): edit.pendingTags?.remove(tagID)
        }
        if !edit.pending { edit.confirmedAt = .now }
        entries[id] = edit
        persist()
    }
}
