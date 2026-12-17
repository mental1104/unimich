import SwiftUI

struct NetworkAtlas: View {
    let graph: PeopleGraph
    let media: MediaLibraryController
    let focus: LibraryPerson?
    let select: (LibraryPerson) -> Void
    let compare: (LibraryPerson) -> Void
    @State private var search = ""
    @State private var page = 0
    @State private var ordered: [LibraryPerson] = []
    private let size = 10

    var body: some View {
        let people = search.isEmpty ? ordered : ordered.filter { $0.displayName.localizedStandardContains(search) }
        let shown = Array(people.dropFirst(page * size).prefix(size))
        TextField(studio("查找人物", "Find people"), text: $search)
            .textFieldStyle(.roundedBorder).onChange(of: search) { page = 0 }
        if !shown.isEmpty {
            chart(shown)
            HStack {
                Button { page -= 1 } label: { Image(systemName: "chevron.left") }.disabled(page == 0)
                Spacer()
                Text("\(page * size + 1) – \(page * size + shown.count) / \(people.count)").font(.caption.monospacedDigit())
                Spacer()
                Button { page += 1 } label: { Image(systemName: "chevron.right") }.disabled((page + 1) * size >= people.count)
            }.buttonStyle(.bordered)
            if let focus {
                Text(studio("选择下方人物查看与\(focus.displayName)的路径和合照", "Choose a person to compare with \(focus.displayName)"))
                    .font(.caption).foregroundStyle(.secondary)
            }
            ForEach(shown) { person in
                Button {
                    if let focus, focus.id != person.id { compare(person) } else { select(person) }
                } label: {
                    HStack {
                        portrait(person)
                        Text(person.displayName)
                        Spacer()
                        Text(graph.links(person.id).count.formatted()).foregroundStyle(.secondary)
                        Image(systemName: "chevron.right")
                    }
                }.buttonStyle(.plain)
            }
        }
        Color.clear.frame(height: 1).task {
            ordered = graph.people.sorted {
                let a = graph.links($0.id).count, b = graph.links($1.id).count
                return a == b ? $0.id < $1.id : a > b
            }
        }
    }

    private func portrait(_ person: LibraryPerson) -> some View {
        LibraryDirectoryPortrait(entry: .person(person), media: media, size: 40, cachedOnly: true)
            .background(Color(uiColor: .secondarySystemGroupedBackground), in: Circle())
    }

    private func chart(_ people: [LibraryPerson]) -> some View {
        GeometryReader { geo in
            let locations = people.indices.map { i in
                let angle = 2 * Double.pi * Double(i) / Double(people.count) - .pi / 2
                return CGPoint(x: geo.size.width / 2 + cos(angle) * (geo.size.width / 2 - 40),
                               y: geo.size.height / 2 + sin(angle) * (geo.size.height / 2 - 38))
            }
            Canvas { context, _ in
                for (i, person) in people.enumerated() {
                    for edge in graph.links(person.id) {
                        guard let j = people.firstIndex(where: { $0.id == edge.id }), i < j else { continue }
                        var path = Path()
                        path.move(to: locations[i])
                        path.addLine(to: locations[j])
                        context.stroke(path, with: .color(edge.confirmed ? .accentColor : .secondary.opacity(0.5)),
                                       style: StrokeStyle(lineWidth: edge.confirmed ? 2 : 1, dash: edge.confirmed ? [] : [4, 4]))
                    }
                }
            }
            ForEach(Array(people.enumerated()), id: \.element.id) { i, person in
                Button { select(person) } label: {
                    VStack(spacing: 3) {
                        portrait(person)
                        Text(person.displayName).font(.caption.bold()).lineLimit(1)
                            .padding(.horizontal, 5).background(.background, in: Capsule())
                    }.frame(width: 76)
                }.buttonStyle(.plain).position(locations[i]).accessibilityIdentifier("network-node")
            }
        }
        .frame(height: 330).background(.background, in: .rect(cornerRadius: 22))
    }
}

struct PairInspector: View {
    let graph: PeopleGraph
    let first: LibraryPerson
    let second: LibraryPerson
    let source: ImmichTimelineRepository?
    let media: MediaLibraryController
    let select: (LibraryPerson) -> Void
    let changed: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var photos: [TimelineAssetSummary] = []
    @State private var action: String?
    @State private var busy = false
    @State private var failed = false
    @State private var unavailable = false

    private var decision: String? { graph.decisions[PeopleGraph.pair(first.id, second.id)] }

    var body: some View {
        NavigationStack {
            List {
                Section(studio("关联路径", "Connection path")) {
                    let path = graph.path(first, second)
                    if path.isEmpty { Text(studio("没有可见路径", "No visible path")) }
                    else {
                        ForEach(path) { person in
                            Button { select(person) } label: {
                                HStack {
                                    LibraryDirectoryPortrait(entry: .person(person), media: media, size: 42, cachedOnly: true)
                                    Text(person.displayName)
                                }
                            }
                        }
                    }
                }
                Section(studio("共同联系人", "Mutual connections")) {
                    let contacts = graph.common(first.id, second.id)
                    if contacts.isEmpty { Text(studio("暂无共同联系人", "No mutual connections")) }
                    ForEach(contacts) { person in Button(person.displayName) { select(person) } }
                }
                Section(studio("关联照片", "Related photos")) {
                    if let source, !photos.isEmpty {
                        NavigationLink(studio("查看 \(photos.count) 项", "View \(photos.count) items")) {
                            IndexedPersonPhotos(person: second, assets: photos, media: media, source: source)
                        }
                    } else {
                        Text(unavailable ? studio("无法读取索引", "Index unavailable") : studio("本机暂无已同步的关联照片", "No synced photos for this pair"))
                    }
                    Text(studio("包含合照及服务端的时间、相簿线索。相近不代表同框。", "Includes group shots and album or time clues. Proximity does not imply a shared frame."))
                        .font(.caption).foregroundStyle(.secondary)
                }
                if source != nil {
                    Section(studio("关系编辑", "Edit connection")) {
                        if decision != "confirmed" { Button(studio("确认关联", "Confirm connection")) { action = "confirmed" } }
                        if decision != "rejected" { Button(studio("排除关联", "Exclude connection"), role: .destructive) { action = "rejected" } }
                        if decision?.isEmpty == false { Button(studio("恢复自动判断", "Reset decision")) { action = "" } }
                        if failed { Text(studio("保存未确认，请同步后核对", "Save not confirmed. Sync to check.")).foregroundStyle(.red) }
                    }.disabled(busy || failed)
                }
            }
            .navigationTitle(first.displayName + " · " + second.displayName)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("Done") { dismiss() }.disabled(busy).accessibilityIdentifier("pair-done") }
            .confirmationDialog(studio("将关系变更同步到当前账号？", "Save this change to your account?"),
                                isPresented: Binding(get: { action != nil }, set: { if !$0 { action = nil } }), titleVisibility: .visible) {
                if let action { Button(studio("保存", "Save")) { save(action) } }
            }
        }
        .interactiveDismissDisabled(busy)
        .task {
            guard let source else { return }
            do {
                let left = try await source.indexedPersonAssets(first.id)
                let right = Set(try await source.indexedPersonAssets(second.id).map(\.id))
                let facts = graph.links(first.id).first { $0.id == second.id }?.facts ?? []
                let samples = facts.flatMap { [$0.photo, $0.other].compactMap { $0 } }
                var seen = Set<String>()
                let ids = (samples + left.map(\.id).filter(right.contains)).filter { seen.insert($0).inserted }
                photos = try await source.indexedAssets(ids)
            } catch { if !Task.isCancelled { unavailable = true } }
        }
    }

    private func save(_ decision: String) {
        guard !busy, let source, let client = media.management.client else { failed = true; return }
        busy = true
        Task {
            defer { busy = false }
            do {
                try await source.updateGraphPair(first.id, second.id, decision: decision, client: client)
                guard media.management.client === client else { return }
                changed()
            } catch { failed = true }
        }
    }
}
