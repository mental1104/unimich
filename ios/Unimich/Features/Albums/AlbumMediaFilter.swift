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
    let editAnnotations: () -> Void
    @State private var savedRating: Int?
    @State private var failed = false

    var body: some View {
        let manager = media.management
        let edit = manager.albumEdits.entries[asset.id]
        let current = edit?.rating ?? savedRating
        Menu {
            Button("标签和备注", systemImage: "tag", action: editAnnotations)
            Divider()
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
        .accessibilityLabel("照片星级、标签和备注")
        .alert("无法保存星级", isPresented: $failed) { Button("好") {} }
    }
}

struct AlbumAnnotationEditor: View {
    let asset: TimelineAssetSummary
    let media: MediaLibraryController
    let account: MediaAccountScope
    let fallbackNote: String?
    @Environment(\.dismiss) private var dismiss
    @State private var loading = true
    @State private var catalog: [NativeSearchTag] = []
    @State private var original = Set<String>()
    @State private var selected = Set<String>()
    @State private var initialNote = ""
    @State private var note = ""
    @State private var search = ""
    @State private var failed = false
    @State private var missingIndex = false

    private var changed: Bool { selected != original || note != initialNote }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("添加备注", text: $note, axis: .vertical)
                        .lineLimit(3...8)
                } header: {
                    Text("备注")
                } footer: {
                    if missingIndex && fallbackNote == nil {
                        Text("当前没有本机详情。填写备注会在同步时替换云端描述。")
                    } else {
                        Text("先保存在本机，联网后同步到照片描述。")
                    }
                }
                Section("标签") {
                    if catalog.isEmpty {
                        Text("本机暂无标签，请联网同步照片详情和标签。").foregroundStyle(.secondary)
                    } else {
                        TextField("搜索标签", text: $search).autocorrectionDisabled()
                        ForEach(catalog.filter { search.isEmpty || $0.value.localizedCaseInsensitiveContains(search) }) { tag in
                            Button {
                                if !selected.insert(tag.id).inserted { selected.remove(tag.id) }
                            } label: {
                                HStack {
                                    Text(verbatim: tag.value).foregroundStyle(.primary)
                                    Spacer()
                                    if selected.contains(tag.id) { Image(systemName: "checkmark") }
                                }
                                .contentShape(Rectangle())
                            }
                            .accessibilityAddTraits(selected.contains(tag.id) ? .isSelected : [])
                        }
                    }
                }
                if media.management.albumEdits.entries[asset.id]?.pending == true {
                    Button("待同步，重试", systemImage: "arrow.triangle.2.circlepath") {
                        media.management.albumEdits.resume(media.management)
                    }
                }
            }
            .disabled(loading)
            .overlay { if loading { ProgressView() } }
            .navigationTitle("标签和备注")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) { Button("保存", action: save).disabled(loading || !changed) }
            }
            .alert("无法保存，请确认当前账号", isPresented: $failed) { Button("好") {} }
            .interactiveDismissDisabled(changed)
            .task {
                let local = try? await media.localSearch.annotations(asset.id, account: account)
                guard !Task.isCancelled, media.management.savedAccountScope == account else { return }
                let edit = media.management.albumEdits.entries[asset.id]
                missingIndex = local == nil
                initialNote = edit?.note ?? local?.0 ?? fallbackNote ?? ""
                note = initialNote
                catalog = local?.2 ?? []
                var ids = local?.1 ?? []
                for (id, attached) in edit?.tags ?? [:] {
                    if attached { ids.insert(id) } else { ids.remove(id) }
                }
                original = ids
                selected = ids
                loading = false
            }
        }
    }

    private func save() {
        let manager = media.management
        guard manager.savedAccountScope == account else { failed = true; return }
        let changes = Dictionary(uniqueKeysWithValues: original.symmetricDifference(selected).map { ($0, selected.contains($0)) })
        do {
            try manager.albumEdits.stage(asset, note: note == initialNote ? nil : note, tags: changes)
            manager.albumEdits.resume(manager)
            dismiss()
        } catch { failed = true }
    }
}
