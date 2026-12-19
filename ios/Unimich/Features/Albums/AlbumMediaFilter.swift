import SwiftUI

nonisolated struct AlbumMediaFilter: Equatable, Sendable {
    enum Kind: String, CaseIterable, Sendable { case all = "全部", photos = "照片", videos = "视频" }
    var kind = Kind.all
    var ratings = Set<Int>()
    var favorites = false
    var active: Bool { self != Self() }

    func matches(_ asset: TimelineAssetSummary, rating: Int?, edit: LocalAlbumEdit?) -> Bool {
        guard kind == .all || (kind == .photos && asset.mediaKind == .image) || (kind == .videos && asset.mediaKind == .video),
              !favorites || (edit?.favorite ?? asset.isFavorite) else { return false }
        if ratings.isEmpty { return true }
        guard let value = edit?.rating ?? rating else { return false }
        return ratings.contains(value)
    }

    @MainActor func apply(_ assets: [TimelineAssetSummary], media: MediaLibraryController) async -> [TimelineAssetSummary] {
        guard active else { return assets }
        let edits = media.management.albumEdits.entries
        let values = ratings.isEmpty ? [:] : await media.localSearch.ratings(assets.map(\.id))
        guard !Task.isCancelled else { return [] }
        return assets.filter { matches($0, rating: values[$0.id], edit: edits[$0.id]) }
    }

    static func label(_ rating: Int) -> String {
        rating == -1 ? "拒绝" : rating == 0 ? "未评分" : String(repeating: "★", count: rating)
    }
}

struct AlbumFilterMenu: View {
    @Binding var filter: AlbumMediaFilter
    var body: some View {
        Menu {
            Picker("媒体类型", selection: $filter.kind) {
                ForEach(AlbumMediaFilter.Kind.allCases, id: \.self) { Text(verbatim: $0.rawValue).tag($0) }
            }.pickerStyle(.inline)
            Toggle("仅显示喜欢", systemImage: "heart", isOn: $filter.favorites)
            Section("星级（可多选）") {
                ForEach([5, 4, 3, 2, 1, 0, -1], id: \.self) { value in
                    Toggle(AlbumMediaFilter.label(value), isOn: Binding(get: { filter.ratings.contains(value) }, set: {
                        if $0 { filter.ratings.insert(value) } else { filter.ratings.remove(value) }
                    }))
                }
            }
            Button("清除筛选") { filter = .init() }.disabled(!filter.active)
        } label: {
            Image(systemName: filter.active ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease.circle")
                .font(.title3).frame(width: 44, height: 44)
        }
        .menuActionDismissBehavior(.disabled)
        .accessibilityLabel("筛选照片和视频")
    }
}

struct ViewerRatingMenu: View {
    let asset: TimelineAssetSummary
    let media: MediaLibraryController
    @State private var savedRating: Int?
    @State private var failed = false

    var body: some View {
        let manager = media.management
        let edit = manager.albumEdits.entries[asset.id]
        let current = edit?.rating ?? savedRating
        Menu {
            if edit?.pending == true {
                Button("待同步，重试", systemImage: "arrow.triangle.2.circlepath") { manager.albumEdits.resume(manager) }
            }
            ForEach([5, 4, 3, 2, 1, 0, -1], id: \.self) { value in
                Button {
                    do {
                        try manager.albumEdits.stage(asset, rating: value)
                        manager.albumEdits.resume(manager)
                    } catch { failed = true }
                } label: {
                    let title = value == 0 ? "清除星级" : AlbumMediaFilter.label(value)
                    if current == value { Label(title, systemImage: "checkmark") } else { Text(verbatim: title) }
                }
            }
        } label: {
            Image(systemName: current == -1 ? "xmark.circle" : (current ?? 0) > 0 ? "star.fill" : "star")
                .overlay(alignment: .bottomTrailing) {
                    if let current, current > 0 {
                        Text("\(current)").font(.caption2.bold()).padding(2).background(.regularMaterial, in: Circle()).offset(x: 6, y: 6)
                    }
                }
                .overlay(alignment: .topTrailing) {
                    if edit?.pending == true { Circle().fill(.orange).frame(width: 7, height: 7) }
                }
                .frame(width: 44, height: 44)
        }
        .task(id: asset.id) { savedRating = await media.localSearch.ratings([asset.id])[asset.id] }
        .accessibilityLabel("照片星级")
        .alert("无法保存星级", isPresented: $failed) { Button("好") {} }
    }
}
