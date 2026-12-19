import Foundation
import Observation

/// 仅保存本账号主动修改的字段。0 表示明确清空星级，nil 表示未修改。
nonisolated struct LocalAlbumEdit: Codable, Equatable, Sendable {
    var rating: Int?
    var favorite: Bool?
    var ratingPending = false
    var favoritePending = false
    var version = UUID()
    var confirmedAt: Date?
    var pending: Bool { ratingPending || favoritePending }
}

@MainActor @Observable
final class LocalAlbumEdits {
    private(set) var entries: [String: LocalAlbumEdit] = [:]
    private(set) var revision = 0
    private(set) var scope: MediaAccountScope?
    private let defaults: UserDefaults
    @ObservationIgnored private var worker: Task<Void, Never>?
    @ObservationIgnored private var run = UUID()

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    static func key(_ namespace: String) -> String { "album-edits-v1-" + namespace }

    func configure(_ account: MediaAccountScope?) {
        worker?.cancel()
        worker = nil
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

    func stage(_ asset: TimelineAssetSummary, rating: Int? = nil, favorite: Bool? = nil) throws {
        guard let scope, !asset.isDeviceOnly, asset.ownerID == scope.userID, UUID(uuidString: asset.id) != nil,
              rating != nil || favorite != nil, (-1...5).contains(rating ?? 0) else { throw LibraryWriteError.unavailable }
        var edit = entries[asset.id] ?? LocalAlbumEdit()
        if let rating { edit.rating = rating; edit.ratingPending = true }
        if let favorite { edit.favorite = favorite; edit.favoritePending = true }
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
        guard worker == nil, let scope, manager.savedAccountScope == scope, let client = manager.client,
              entries.values.contains(where: \.pending) else { return }
        let run = run, generation = manager.generation
        worker = Task { [weak self, weak manager] in
            guard let self else { return }
            defer { if self.run == run { worker = nil } }
            var attempted = Set<UUID>()
            while let (id, edit) = entries.first(where: { $0.value.pending && !attempted.contains($0.value.version) }) {
                guard let manager, manager.generation == generation, self.run == run, !Task.isCancelled else { return }
                attempted.insert(edit.version)
                do {
                    if edit.ratingPending, let value = edit.rating {
                        let fresh = try await client.assetMetadata(id)
                        guard self.run == run, manager.generation == generation, !Task.isCancelled,
                              fresh.ownerId == scope.userID, !fresh.isTrashed, ["timeline", "archive"].contains(fresh.visibility),
                              entries[id]?.version == edit.version else { continue }
                        let patch = AssetMetadataPatch(rating: value == 0 ? .clear : .set(value))
                        if !patch.isConfirmed(by: fresh) {
                            _ = try await client.updateAssetMetadata(id, patch: patch)
                        }
                        acknowledge(id, version: edit.version, run: run, rating: true)
                    }
                    if edit.favoritePending, let value = edit.favorite, self.run == run, manager.generation == generation,
                       !Task.isCancelled, entries[id]?.version == edit.version {
                        try await manager.updateFavorite(id, expectedOwner: scope.userID, value: value)
                        acknowledge(id, version: edit.version, run: run, rating: false)
                    }
                } catch {
                    if Task.isCancelled || error is URLError { return }
                    // 保留失败项，下一次同步重试，不阻塞其他照片。
                }
            }
        }
    }

    private func acknowledge(_ id: String, version: UUID, run: UUID, rating: Bool) {
        guard self.run == run, var edit = entries[id], edit.version == version else { return }
        if rating { edit.ratingPending = false } else { edit.favoritePending = false }
        if !edit.pending { edit.confirmedAt = .now }
        entries[id] = edit
        persist()
    }
}
