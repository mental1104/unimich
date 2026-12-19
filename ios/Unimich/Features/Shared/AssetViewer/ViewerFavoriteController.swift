import Foundation
import Observation
import Photos

/// 单张显式收藏；从本机图库、待写回记录和时间线读取状态。切换账号/来源后的结果不能回填旧页面。
@MainActor @Observable
final class ViewerFavoriteController {
    private(set) var values: [String: Bool] = [:]
    private(set) var busy = false
    var error: String?
    private var context = UUID()
    private var requests: [String: UUID] = [:]

    func value(for asset: TimelineAssetSummary) -> Bool {
        values[asset.id] ?? asset.isFavorite
    }

    func canChange(_ asset: TimelineAssetSummary, manager: LibraryManagementController, local: SavedPhotosLibrary?) -> Bool {
        if let local {
            return local.canFavorite(timelineID: asset.id)
        }
        return manager.savedAccountScope?.userID == asset.ownerID && !asset.isDeviceOnly
    }

    func reset() {
        context = UUID(); requests.removeAll(); values.removeAll(); busy = false; error = nil
    }

    func refresh(_ asset: TimelineAssetSummary, manager: LibraryManagementController, local: SavedPhotosLibrary?) {
        guard !busy else { return }
        if let local {
            values[asset.id] = local.item(timelineID: asset.id)?.asset.isFavorite ?? asset.isFavorite; return
        }
        values[asset.id] = manager.albumEdits.entries[asset.id]?.favorite ?? asset.isFavorite
    }

    func toggle(_ asset: TimelineAssetSummary, manager: LibraryManagementController, local: SavedPhotosLibrary?) async {
        guard !busy, canChange(asset, manager: manager, local: local) else { return }
        let owner = context, generation = manager.generation, request = UUID()
        let desired = !value(for: asset)
        requests[asset.id] = request; busy = true; error = nil
        defer {
            if owner == context {
                busy = false
            }
        }
        do {
            if let local {
                try await local.setFavorite(timelineID: asset.id, value: desired)
            } else {
                try manager.albumEdits.stage(asset, favorite: desired)
                manager.albumEdits.resume(manager)
            }
            guard !Task.isCancelled, owner == context, generation == manager.generation, requests[asset.id] == request else { return }
            values[asset.id] = desired
        } catch {
            guard owner == context, generation == manager.generation, !Task.isCancelled else { return }
            self.error = "Couldn’t update favorite. Try again."
        }
    }
}
