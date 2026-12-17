import Nuke
import NukeUI
import SwiftUI

struct PeopleGraphView: View {
    let start: LibraryPerson?
    let source: ImmichTimelineRepository?
    let media: MediaLibraryController
    @Environment(\.dismiss) private var dismiss
    @State private var graph: PeopleGraph?
    @State private var focus: LibraryPerson?
    @State private var history: [LibraryPerson] = []
    @State private var assets: [TimelineAssetSummary] = []
    @State private var synced = false
    @State private var failed = false
    @State private var building = false
    @State private var revision = 0
    @State private var search = ""
    @State private var choosing = false
    @State private var overview = false
    @State private var comparison: LibraryPerson?
    @State private var managing = false
    @State private var confirmSelf = false
    @State private var saving = false
    @State private var saveFailed = false

    private var center: LibraryPerson? { focus ?? (graph == nil ? start : nil) }
    private var links: [PeopleGraph.Link] { graph?.links(center?.id ?? "") ?? [] }
    private var isMe: Bool { center != nil && center?.id == graph?.me }

    var body: some View {
        NavigationStack {
            ScrollView {
                LazyVStack(spacing: 16) {
                    if let graph, !graph.people.isEmpty {
                        Picker("", selection: $overview) {
                            Text(studio("个人", "Person")).tag(false)
                            Text(studio("全局", "Network")).tag(true)
                        }.pickerStyle(.segmented).accessibilityIdentifier("graph-mode")
                        if overview {
                            NetworkAtlas(graph: graph, media: media, focus: center, select: select, compare: { comparison = $0 })
                        }
                    }
                    if !overview, let person = center {
                        header(person)
                        if !links.isEmpty {
                            diagram(person, shown: Array(links.prefix(6)))
                            rows
                        }
                    }
                    if !overview { status }
                }
                .frame(maxWidth: 640)
                .padding()
                .frame(maxWidth: .infinity)
            }
            // 两种视图使用相同人物 ID，切换时让惰性列表丢弃旧行与点击动作。
            .id("\(center?.id ?? "")|\(overview)")
            .background(Color(uiColor: .systemGroupedBackground))
            .navigationTitle(studio("人物关系图谱", "People graph"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    if !history.isEmpty {
                        Button { focus = history.popLast() } label: { Image(systemName: "chevron.backward") }
                            .accessibilityLabel(studio("上一位", "Previous person"))
                    } else {
                        Button("Done") { dismiss() }
                    }
                }
                ToolbarItem(placement: .primaryAction) {
                    Button { choosing = true } label: { Image(systemName: "person.crop.circle.badge.magnifyingglass") }
                        .accessibilityLabel(studio("切换人物", "Choose person"))
                        .disabled(graph == nil)
                }
            }
            .sheet(item: $comparison) { person in
                if let graph, let center {
                    PairInspector(graph: graph, first: center, second: person, source: source, media: media,
                                  select: { select($0); comparison = nil },
                                  changed: { comparison = nil; revision += 1 })
                }
            }
            .sheet(isPresented: $choosing) { picker }
            .sheet(isPresented: $managing, onDismiss: { revision += 1 }) {
                if let source {
                    let owner = media.management.generation
                    PeopleManagementView(source: source, media: media, owner: owner, onFresh: { _ in },
                                         onAttemptFinished: { media.management.publishChanges(ifGeneration: owner) },
                                         initialPersonID: center?.id)
                }
            }
            .confirmationDialog(isMe ? studio("解除本人绑定？", "Unbind yourself?") : studio("设为本人并建立图谱？", "Set as me and build graph?"),
                                isPresented: $confirmSelf, titleVisibility: .visible) {
                Button(isMe ? studio("解除绑定", "Unbind") : studio("设为我", "Set as me")) { updateBinding() }
            }
            .alert(studio("保存失败，请刷新后重试", "Save failed. Refresh and try again."), isPresented: $saveFailed) {
                Button("OK") { revision += 1 }
            }
        }
        .task(id: revision) { await load() }
        .task(id: center) { await loadProfile() }
        .onChange(of: media.management.generation) { dismiss() }
    }

    private func header(_ person: LibraryPerson) -> some View {
        VStack(spacing: 12) {
            HStack(spacing: 14) {
                portrait(person, 66)
                VStack(alignment: .leading, spacing: 4) {
                    Text(person.displayName)
                        .font(.title2.bold()).lineLimit(2).accessibilityIdentifier("graph-focus")
                    if let date = person.birthday, date <= Date.now {
                        let age = Calendar.current.dateComponents([.year], from: date, to: .now).year ?? 0
                        Text(date.formatted(date: .abbreviated, time: .omitted) + " · " + studio("\(age) 岁", "Age \(age)"))
                            .font(.subheadline).foregroundStyle(.secondary)
                    }
                }
                Spacer()
                if source != nil {
                    Menu {
                        Button(studio("管理人物", "Manage person")) { managing = true }
                        Button(isMe ? studio("解除本人绑定", "Unbind me") : studio("设为我", "Set as me")) { confirmSelf = true }
                            .disabled(graph == nil || saving)
                    } label: { Image(systemName: "ellipsis.circle").font(.title2).frame(width: 44, height: 44) }
                }
            }
            if let source {
                NavigationLink {
                    IndexedPersonPhotos(person: person, assets: assets, media: media, source: source)
                } label: {
                    Label(studio("已同步照片 · \(assets.count)", "Synced photos · \(assets.count)"), systemImage: "photo.on.rectangle")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent).disabled(assets.isEmpty)
            }
        }
        .padding().background(.background, in: .rect(cornerRadius: 22))
    }

    private func portrait(_ person: LibraryPerson, _ size: CGFloat) -> some View {
        LibraryDirectoryPortrait(entry: .person(person), media: media, size: size, cachedOnly: true)
            .background(Color(uiColor: .secondarySystemGroupedBackground), in: Circle())
    }

    private func diagram(_ person: LibraryPerson, shown: [PeopleGraph.Link]) -> some View {
        GeometryReader { proxy in
            let origin = CGPoint(x: proxy.size.width / (shown.count == 1 ? 3 : 2), y: proxy.size.height / 2)
            ZStack {
                ForEach(Array(shown.enumerated()), id: \.element.id) { index, link in
                    let angle = Double(index) * 2 * .pi / Double(shown.count) - .pi / 2
                    let point = shown.count == 1 ? CGPoint(x: origin.x * 2, y: origin.y)
                        : CGPoint(x: origin.x + cos(angle) * (origin.x - 49), y: origin.y + sin(angle) * (origin.y - 45))
                    Path { path in
                        path.move(to: origin)
                        path.addLine(to: point)
                    }
                    .stroke(link.confirmed ? Color.accentColor : Color.secondary.opacity(0.45),
                            style: StrokeStyle(lineWidth: 2, dash: link.confirmed ? [] : [4, 5]))
                    .allowsHitTesting(false)
                    Button { select(link.person) } label: {
                        VStack(spacing: 3) {
                            portrait(link.person, 46)
                            Text(link.person.displayName).font(.caption.bold()).lineLimit(1)
                                .padding(.horizontal, 6).background(.background, in: Capsule())
                        }.frame(width: 90)
                    }
                    .buttonStyle(.plain).position(point)
                    .accessibilityIdentifier("graph-neighbor")
                }
                portrait(person, 64).overlay(Circle().stroke(Color.accentColor, lineWidth: 3))
                    .position(origin)
            }
        }
        .frame(height: shown.count == 1 ? 130 : 310)
        .background(RadialGradient(colors: [Color.accentColor.opacity(0.16), Color(uiColor: .secondarySystemGroupedBackground)],
                                   center: .center, startRadius: 15, endRadius: 170), in: .rect(cornerRadius: 24))
    }

    private var rows: some View {
        Section {
            ForEach(links) { link in
                Button { comparison = link.person } label: {
                    HStack(spacing: 12) {
                        portrait(link.person, 42)
                        VStack(alignment: .leading, spacing: 4) {
                            Text(link.person.displayName).font(.headline)
                            if !link.facts.isEmpty {
                                Text(link.facts.map { fact in
                                    let kind = switch fact.kind {
                                    case "together": studio("同框", "Together")
                                    case "near": studio("同相簿先后拍摄", "Same album sequence")
                                    default: studio("时间相邻", "Close in time")
                                    }
                                    return "\(kind) × \(fact.count)"
                                }.joined(separator: "  ·  ")).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                        Spacer()
                        if link.confirmed {
                            Image(systemName: "checkmark.seal.fill").foregroundStyle(Color.accentColor)
                                .accessibilityLabel(studio("已确认", "Confirmed"))
                        }
                        Image(systemName: "chevron.right").foregroundStyle(.secondary)
                    }
                    .padding(12).background(.background, in: .rect(cornerRadius: 16))
                }.buttonStyle(.plain).accessibilityIdentifier("graph-pair")
            }
        } header: {
            HStack {
                Text(studio("关联人物", "Connections") + " · \(links.count)").font(.headline)
                Spacer()
                Text(studio("实线已确认 · 虚线为线索", "Solid: confirmed · Dashed: clues")).font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder private var status: some View {
        if synced && graph == nil && !failed {
            Text(studio("图谱尚未同步，完成图库同步后可查看。", "Graph not synced yet. Complete a library sync to view it."))
        } else if failed || building {
            Text(failed ? studio("图谱暂时不可用", "Graph unavailable") : studio("服务器正在生成图谱", "Building graph on server"))
            if failed { Button("Reload") { revision += 1 } }
            else { Text(studio("下次图库同步后更新", "Updates at the next library sync")).font(.caption) }
        } else if let graph {
            if graph.people.isEmpty {
                Text(studio("暂无可见人物", "No visible people"))
            } else if graph.me == nil {
                Text(studio("绑定本人后，服务器将生成关系图谱。", "Choose yourself to build the graph on the server."))
                                if center != nil {
                    Button(studio("设为我", "Set as me")) { confirmSelf = true }
                } else {
                    Button(studio("选择本人", "Choose yourself")) { choosing = true }
                }
            } else if links.isEmpty {
                Text(studio("暂无关联人物", "No connections yet")).foregroundStyle(.secondary)
            }
        } else { ProgressView() }
    }

    private var picker: some View {
        NavigationStack {
            List((graph?.people ?? []).filter { search.isEmpty || $0.displayName.localizedStandardContains(search) }) { person in
                Button {
                    choosing = false
                    search = ""
                    select(person)
                } label: {
                    HStack { portrait(person, 42); Text(person.displayName) }
                }
            }
            .searchable(text: $search)
            .navigationTitle(studio("选择人物", "Choose person"))
            .toolbar { Button("Cancel") { choosing = false } }
        }
    }

    private func select(_ person: LibraryPerson) {
        overview = false
        guard person.id != center?.id else { return }
        if let center { history.append(center) }
        focus = person
    }

    private func updateBinding() {
        guard !saving, let client = media.management.client, let center else { return }
        let id = isMe ? nil : center.id
        saving = true
        Task {
            defer { saving = false }
            do {
                try await client.setGraphSelf(id)
                guard media.management.client === client else { return }
                try await source?.recordGraphBinding(id)
                revision += 1
            } catch { saveFailed = true }
        }
    }

    private func loadProfile() async {
        assets = []
        guard let id = center?.id, let source else { return }
        let result = try? await source.indexedPersonAssets(id)
        guard !Task.isCancelled, center?.id == id else { return }
        assets = result ?? []
    }

    private func load() async {
        failed = false
        building = false
        graph = nil
        #if DEBUG
            if source == nil, ProcessInfo.processInfo.arguments.contains("-ui-testing-search") {
                graph = .fixture
                focus = start
                return
            }
        #endif
        guard let source else { failed = true; return }
        do {
            let snapshot = try await source.indexedGraph()
            try Task.checkCancellation()
            synced = true
            guard let (result, pending) = snapshot else { return }
            let current = result.people.first { $0.id == center?.id }
            history.removeAll()
            // 详情指定的人物不在这次快照时，不能把“我”的关系当作此人的关系。
            if center != nil, current == nil {
                focus = nil
                if revision > 0 { dismiss() }
                return
            }
            focus = current ?? result.people.first { $0.id == result.me }
            graph = result
            building = pending
        } catch {
            if !Task.isCancelled { failed = true }
        }
    }
}

#if DEBUG
    private extension PeopleGraph {
        static var fixture: Self {
            let people = ["Alex", "Robin", "Sam", "Kai", "June", "Lou", "Mia"].enumerated().map {
                LibraryPerson(id: "10000000-0000-4000-8000-00000000000\($0.offset + 1)", name: $0.element, updatedAt: .distantPast)
            }
            var facts = people.dropFirst().enumerated().map {
                GraphEvidence(from: people[0].id, to: $0.element.id, kind: ["together", "near", "time"][$0.offset % 3], count: 12 - $0.offset)
            }
            facts.append(GraphEvidence(from: people[1].id, to: people[4].id, kind: "together", count: 3))
            facts.append(GraphEvidence(from: people[3].id, to: people[5].id, kind: "near", count: 2))
            return Self(people: people, facts: facts, preferences: ["self": people[0].id, people[0].id + ":" + people[1].id: "confirmed"])
        }
    }
#endif

struct IndexedPersonPhotos: View {
    let person: LibraryPerson
    let assets: [TimelineAssetSummary]
    let media: MediaLibraryController
    let source: ImmichTimelineRepository
    @State private var selection: RandomPhotoSelection?
    @Namespace private var namespace

    var body: some View {
        ScrollView {
            LazyVGrid(columns: [.init(.adaptive(minimum: 104, maximum: 180), spacing: 2)], spacing: 2) {
                ForEach(assets) { asset in
                    Button { selection = RandomPhotoSelection(assetID: asset.id, assets: assets) } label: {
                        LocalCover(asset: asset, media: media)
                    }
                    .accessibilityLabel("Open photo")
                }
            }
        }
        .navigationTitle(person.displayName)
        .fullScreenCover(item: $selection) { selected in
            AssetViewerView(route: selected.route, store: selected.timeline, media: media, assetDetails: source,
                            opensFromSource: false, namespace: namespace, close: { selection = nil }, visibilityChanged: { _ in })
        }
    }

}

struct LocalCover: View {
    let asset: TimelineAssetSummary
    let media: MediaLibraryController
    @Environment(\.displayScale) private var scale

    var body: some View {
        Color.secondary.opacity(0.1).aspectRatio(1, contentMode: .fit).overlay {
            LazyImage(request: thumbnail(asset)) { state in
                if let image = state.image { image.resizable().scaledToFill() }
                else { Image(systemName: asset.mediaKind == .video ? "video" : "photo") }
            }
            .pipeline(media.pipeline ?? .shared)
        }.clipped().contentShape(.rect)
    }

    private func thumbnail(_ asset: TimelineAssetSummary) -> ImageRequest? {
        let descriptor = LibraryCollectionCardMetrics.coverDescriptor(.init(id: asset.id, revision: asset.thumbnailRevision), scale: scale)
        var request = media.imageRequest(for: descriptor)
        request?.options.insert(.returnCacheDataDontLoad)
        return request
    }
}
