import SwiftUI

func studio(_ chinese: String, _ english: String) -> String {
    L10n.language.resolvedCode() == "zh-Hans" ? chinese : english
}

private func goal(_ picking: Bool) -> String {
    picking ? studio("同组选片", "Compare") : studio("逐张复盘", "Review")
}

private var fixture: Bool {
    #if DEBUG
        let args = ProcessInfo.processInfo.arguments
        return args.contains("-ui-testing-profile") && args.contains("-ui-testing-studio")
    #else
        return false
    #endif
}

struct StudioView: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    @Environment(\.dismiss) private var dismiss
    @State private var albums: [AlbumSummary]?
    @State private var history = [String: [StudioSummary]]()
    @State private var search = ""
    @State private var failed = false
    @State private var reload = 0
    @State private var testNamespace = UUID().uuidString

    private var archive: StudioArchive? {
        if fixture { return StudioArchive(namespace: testNamespace) }
        guard let scope = media.scope, scope == media.management.backupScope else { return nil }
        return StudioArchive(namespace: scope.cacheNamespace)
    }

    private var visible: [AlbumSummary] {
        let term = search.trimmingCharacters(in: .whitespacesAndNewlines)
        let matches = (albums ?? []).filter { term.isEmpty || $0.title.localizedCaseInsensitiveContains(term) }
        let active = Set(history.compactMap { id, works in works.contains { !$0.closed && $0.count > 0 } ? id : nil })
        return matches.filter { active.contains($0.id) } + matches.filter { !active.contains($0.id) }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                NavigationLink {
                    PhotographyTopics(source: source, media: media)
                } label: {
                    Label(studio("摄影专题", "Photography"), systemImage: "viewfinder")
                }.accessibilityIdentifier("studio-topics")
                NavigationLink {
                    AdviceView(media: media, asset: nil)
                } label: {
                    Label(studio("编辑建议", "Edit advice"), systemImage: "wand.and.stars")
                }.accessibilityIdentifier("studio-advice")
            }.buttonStyle(.bordered).padding(.bottom, 8)
            if failed {
                Button(L10n.string("Retry")) { reload += 1 }
            } else if albums != nil, let archive {
                ScrollView {
                    Text(studio("选择相册和目标。进度与笔记只保存在此设备。", "Choose an album and goal. Progress and notes stay on this device."))
                        .font(.subheadline).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading)
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 265), spacing: 18)], spacing: 22) {
                        ForEach(visible) { album in
                            card(album, archive: archive)
                        }
                    }
                    if visible.isEmpty { ContentUnavailableView("Albums", systemImage: "rectangle.stack") }
                }
                .contentMargins(.horizontal, 16)
                .searchable(text: $search, prompt: Text("Albums"))
                .refreshable { await load() }
            } else {
                ProgressView()
            }
        }
        .navigationTitle("Studio")
        .toolbar {
            ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
        }
        .task(id: reload) { await load() }
    }

    private func card(_ album: AlbumSummary, archive: StudioArchive) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            NavigationLink {
                workspace(album, picking: false, archive: archive)
            } label: {
                Color.secondary.opacity(0.14).aspectRatio(1.7, contentMode: .fit)
                    .overlay {
                        if let id = album.thumbnailAssetID {
                            LibraryAssetCover(assetID: id, revision: album.updatedAt, media: media)
                        } else {
                            Image(systemName: "photo.on.rectangle").font(.largeTitle)
                        }
                    }
                    .overlay(LinearGradient(colors: [.clear, .black.opacity(0.72)], startPoint: .center, endPoint: .bottom))
                    .overlay(alignment: .bottomLeading) {
                        Text(album.title).font(.title3.bold()).foregroundStyle(.white).lineLimit(2).padding(14)
                    }
                    .clipShape(.rect(cornerRadius: 16)).contentShape(.rect)
            }.buttonStyle(.plain).accessibilityIdentifier("studio-album")
            HStack {
                ForEach([false, true], id: \.self) { picking in
                    let work = history[album.id]?[picking ? 1 : 0] ?? StudioSummary()
                    NavigationLink {
                        workspace(album, picking: picking, archive: archive)
                    } label: {
                        VStack(spacing: 4) {
                            Text(goal(picking)).font(.headline)
                            Text(work.closed ? studio("已完成", "Completed") : work.count == 0 ? studio("未开始", "Not started") : "\(work.done) / \(work.count)")
                                .font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                        }.frame(maxWidth: .infinity).padding(.vertical, 8)
                            .background(.quaternary, in: .rect(cornerRadius: 12))
                    }.accessibilityIdentifier(picking ? "studio-pick" : "studio-review")
                }
            }
        }
    }

    private func workspace(_ album: AlbumSummary, picking: Bool, archive: StudioArchive) -> some View {
        StudioWorkspace(source: source, media: media, album: album, archive: archive, picking: picking) { pick, work in
            var pair = history[album.id] ?? [StudioSummary(), StudioSummary()]
            pair[pick ? 1 : 0] = StudioSummary(work)
            history[album.id] = pair
        }
    }

    private func load() async {
        failed = false
        do {
            guard let archive else { throw LibraryWriteError.unavailable }
            let rows: [AlbumSummary]
            if fixture {
                rows = [.init(id: "10000000-0000-0000-0000-000000000001", name: "光影练习", description: "", thumbnailAssetID: "story-1",
                              assetCount: 6, updatedAt: .now, createdAt: .now, startDate: nil, endDate: nil, isShared: false, ownerName: nil, ownerID: nil)]
            } else {
                rows = try await source.foregroundAlbums()
            }
            let records = try await archive.summaries(rows.map(\.id))
            try Task.checkCancellation()
            guard self.archive?.namespace == archive.namespace else { return }
            history = records
            albums = rows
        } catch {
            if !Task.isCancelled { failed = true }
        }
    }
}

private struct StudioWorkspace: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let album: AlbumSummary
    let archive: StudioArchive
    @State var picking: Bool
    let changed: (Bool, StudioWork) -> Void

    var body: some View {
        VStack {
            Picker("Studio", selection: $picking) {
                Text(goal(false)).tag(false)
                Text(goal(true)).tag(true)
            }.pickerStyle(.segmented).padding(.horizontal)
            StudioBoard(source: source, media: media, album: album, archive: archive, picking: picking, changed: changed)
                .id(picking)
        }
        .navigationTitle(album.title).navigationBarTitleDisplayMode(.inline)
    }
}

private struct StudioBoard: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let album: AlbumSummary
    let archive: StudioArchive
    let picking: Bool
    let changed: (Bool, StudioWork) -> Void
    @State private var work = StudioWork()
    @State private var items: [StudioItem]?
    @State private var active: StudioItem?
    @State private var failed = false
    @State private var saveFailed = false
    @State private var reload = 0

    var body: some View {
        Group {
            if failed {
                Button(L10n.string("Retry")) { reload += 1 }
            } else if let items {
                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        if !items.isEmpty || work.closed { controls(items) }
                        if items.isEmpty {
                            ContentUnavailableView(picking ? studio("没有完整的相似组", "No complete groups") : studio("暂无照片", "No photos"), systemImage: "photo")
                        }
                        LazyVGrid(columns: [GridItem(.adaptive(minimum: 144), spacing: 12)], spacing: 16) {
                            ForEach(Array(items.enumerated()), id: \.element.id) { index, item in
                                tile(item, index: index)
                            }
                        }
                    }.padding()
                }
                .refreshable { await load() }
                .fullScreenCover(item: $active) { item in
                    StudioSession(item: item, source: source, media: media, saved: work.result(for: item),
                                  closed: work.closed, failed: saveFailed, close: { active = nil }) { value in
                        var updated = work
                        updated.record(value, for: item, in: items)
                        if save(updated) { active = updated.progress(items).next }
                    }.id(item.id)
                }
            } else {
                ProgressView()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task(id: reload) { if items == nil || failed { await load() } }
    }

    @ViewBuilder private func controls(_ items: [StudioItem]) -> some View {
        let info = work.progress(items)
        let status = work.closed ? studio("已完成", "Completed") : info.ready ? studio("待收尾", "Ready") : studio("已处理", "Reviewed")
        HStack {
            Text("\(status) · \(info.done) / \(items.count)").font(.headline.monospacedDigit())
            Spacer()
            Button(work.closed ? studio("重新打开", "Reopen") : info.ready ? studio("完成工作", "Finish") : studio("继续", "Continue")) {
                if work.closed || info.ready {
                    var updated = work
                    updated.toggleClosed(items)
                    _ = save(updated)
                } else {
                    active = info.next
                }
            }.buttonStyle(.borderedProminent).accessibilityIdentifier("studio-next")
        }
        ProgressView(value: Double(info.done), total: Double(max(1, items.count)))
        if info.changed {
            Text(studio("相册内容已变化，可重新打开检查。", "Album contents changed. Reopen to review.")).foregroundStyle(.orange)
        }
        if work.closed {
            if !work.note.isEmpty { Text(work.note) }
        } else {
            TextField(studio("记下这次的发现", "Notes"), text: Binding(get: { work.note }, set: { value in
                var updated = work
                updated.note = String(value.prefix(300))
                _ = save(updated)
            }), axis: .vertical).textFieldStyle(.roundedBorder).lineLimit(1 ... 4)
        }
        if saveFailed { Text(studio("未能在本机保存", "Could not save locally")).foregroundStyle(.red) }
    }

    private func tile(_ item: StudioItem, index: Int) -> some View {
        let value = work.result(for: item)
        let cover = value.flatMap { item.ids.contains($0) ? $0 : nil } ?? item.ids[0]
        let label = value == nil ? studio("待处理", "Pending") : value == "skip" ? studio("已跳过", "Skipped") : picking ? studio("已选", "Selected") : studio("已看", "Seen")
        return Button { active = item } label: {
            VStack {
                Color.secondary.opacity(0.12).aspectRatio(4 / 3, contentMode: .fit)
                    .overlay {
                        LibraryAssetCover(assetID: cover,
                                          revision: album.updatedAt, media: media)
                    }.clipShape(.rect(cornerRadius: 12)).contentShape(.rect)
                HStack {
                    Text(picking ? "\(index + 1) · \(item.ids.count)×" : "\(index + 1)")
                    Spacer()
                    Text(label).foregroundStyle(value == nil ? Color.secondary : Color.accentColor)
                }.font(.subheadline)
            }
        }.buttonStyle(.plain).accessibilityIdentifier("studio-item")
    }

    private func load() async {
        failed = false
        do {
            let rows: [StudioItem]
            if fixture {
                let ids = (1 ... 6).map { "story-\($0)" }
                rows = picking ? [.init(ids: ids)] : ids.map { .init(ids: [$0]) }
            } else {
                rows = try await source.studioItems(albumID: album.id, picking: picking)
            }
            try Task.checkCancellation()
            let saved = try archive.read(album.id, picking: picking)
            var current = saved
            current.results = Dictionary(uniqueKeysWithValues: rows.compactMap { item in
                saved.result(for: item).map { (item.id, $0) }
            })
            work = current
            items = rows
        } catch {
            if !Task.isCancelled { failed = true }
        }
    }

    private func save(_ value: StudioWork) -> Bool {
        guard fixture || archive.namespace == media.scope?.cacheNamespace && media.scope == media.management.backupScope else { return false }
        do {
            try archive.write(value, album: album.id, picking: picking)
            work = value
            changed(picking, value)
            saveFailed = false
            return true
        } catch {
            saveFailed = true
            return false
        }
    }
}

private struct StudioSession: View {
    let item: StudioItem
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let saved: String?
    let closed: Bool
    let failed: Bool
    let close: () -> Void
    let record: (String) -> Void
    @State private var order = [String]()
    @State private var offset = 0
    @State private var selected: String?
    @State private var zoom = false
    @State private var inspect = false
    @State private var advice = false
    @State private var detail: AssetDetail?
    @State private var frame: StudioFrame?
    @State private var readFailed = false
    @State private var retry = 0

    private var picking: Bool { item.ids.count > 1 }
    private var showing: [String] { Array(order.dropFirst(offset).prefix(4)) }
    private var settings: String {
        [detail?.cameraModel, detail?.focalLength.map { "\($0.formatted()) mm" }, detail?.aperture.map { "ƒ/\($0.formatted())" },
         detail?.exposureTime, detail?.iso.map { "ISO \($0)" }].compactMap { $0 }.joined(separator: "   ")
    }

    var body: some View {
        VStack(spacing: 12) {
            HStack {
                Button("Back", systemImage: "chevron.backward", action: close).labelStyle(.iconOnly)
                    .accessibilityIdentifier("studio-back")
                Spacer()
                Text(goal(picking)).font(.headline)
                Spacer()
                Button(zoom ? "1×" : "2×") { zoom.toggle() }
                if picking && selected != nil && !closed {
                    Button(studio("重选", "Reset")) { restart() }
                }
            }
            if order.count > 4 {
                HStack(spacing: 24) {
                    Button("Back", systemImage: "chevron.left") { offset -= 4 }.disabled(offset == 0)
                    Text("\(offset + 1)–\(offset + showing.count) / \(order.count)").monospacedDigit()
                    Button("Next", systemImage: "chevron.right") { offset += 4 }.disabled(offset + 4 >= order.count)
                        .accessibilityIdentifier("studio-page")
                }.labelStyle(.iconOnly)
            }
            GeometryReader { proxy in
                let columns = showing.count > 2 || proxy.size.width > proxy.size.height && showing.count == 2 ? 2 : 1
                let rows = max(1, (showing.count + columns - 1) / columns)
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 6), count: columns), spacing: 6) {
                    ForEach(showing, id: \.self) { id in
                        Button {
                            if picking && !closed { selected = id }
                        } label: {
                            Color.black
                                .frame(height: max(1, (proxy.size.height + 6) / CGFloat(rows) - 6))
                                .overlay { preview(id).scaleEffect(zoom ? 2 : 1) }
                                .clipShape(.rect(cornerRadius: 10)).contentShape(.rect)
                                .overlay {
                                    if picking && selected == id { RoundedRectangle(cornerRadius: 10).strokeBorder(.cyan, lineWidth: 3) }
                                }
                                .overlay(alignment: .topLeading) {
                                    if picking {
                                        Image(systemName: selected == id ? "checkmark.circle.fill" : "circle")
                                            .font(.title2).foregroundStyle(.white).padding(8).background(.black.opacity(0.45), in: Circle()).padding(8)
                                    }
                                }
                        }.buttonStyle(.plain)
                            .allowsHitTesting(picking && !closed)
                            .accessibilityIdentifier("studio-candidate")
                    }
                }
            }
            if let selected {
                if !settings.isEmpty { Text(settings).font(.caption.monospacedDigit()) }
                if readFailed { Button(L10n.string("Retry")) { retry += 1 } }
                HStack(spacing: 24) {
                    Button {
                        advice = true
                    } label: {
                        Label(studio("编辑建议", "Edit advice"), systemImage: "wand.and.stars")
                    }.accessibilityIdentifier("photo-advice")
                        .sheet(isPresented: $advice) {
                            NavigationStack {
                                AdviceView(media: media, asset: selected)
                                    .toolbar { Button("Done") { advice = false } }
                            }
                        }
                    Button {
                        inspect = true
                    } label: {
                        Label(studio("构图分析", "Composition"), systemImage: "grid")
                    }.accessibilityIdentifier("studio-inspect")
                        .fullScreenCover(isPresented: $inspect) {
                            StudioComposition(frame: frame, detail: detail, image: preview(selected))
                        }
                }
            }
            if failed { Text(studio("未保存，请重试", "Could not save. Retry.")).foregroundStyle(.orange) }
            if !closed {
                HStack {
                    Button(studio("跳过", "Skip")) { record("skip") }.accessibilityIdentifier("studio-skip")
                    Spacer()
                    Button(picking ? studio("保留选择", "Keep choice") : studio("已复盘", "Mark seen")) {
                        if let selected { record(selected) }
                    }.buttonStyle(.borderedProminent).disabled(selected == nil).accessibilityIdentifier("studio-save")
                }
            }
        }
        .padding().background(Color.black.ignoresSafeArea()).environment(\.colorScheme, .dark)
        .onAppear { if order.isEmpty { restart() } }
        .task(id: "\(selected ?? "")-\(retry)") {
            detail = nil
            frame = nil
            readFailed = false
            guard let id = selected, !fixture, let client = media.management.client else { return }
            async let metadata = try? source.assetDetail(id: id)
            async let evidence = try? client.studioFrame(id: id)
            let (info, entry) = await (metadata, evidence)
            guard !Task.isCancelled, client === media.management.client, selected == id else { return }
            if info?.id == id { detail = info }
            frame = info?.isEdited == true ? nil : entry
            readFailed = detail == nil
        }
    }

    private func preview(_ id: String) -> some View {
        ImmichThumbnail(descriptor: .init(assetID: id, updatedAt: .init(timeIntervalSince1970: 0),
                                          derivative: .preview, targetPixels: nil), media: media, contentMode: .fit)
            .id(id)
    }

    private func restart() {
        order = item.ids.shuffled()
        selected = picking ? nil : order.first
        offset = 0
        zoom = false
        if closed, let saved, let index = order.firstIndex(of: saved) {
            selected = saved
            offset = index / 4 * 4
        }
    }
}

private struct StudioComposition<ImageContent: View>: View {
    let frame: StudioFrame?
    let detail: AssetDetail?
    let image: ImageContent
    @State private var rule = 0
    @State private var showPoints = true
    @Environment(\.dismiss) private var dismiss

    private var points: [StudioFrame.Point] {
        guard let frame else { return [] }
        var points = [StudioFrame.Point]()
        if let analysis = frame.analysis, analysis.matches(width: detail?.width ?? 0, height: detail?.height ?? 0) {
            points = analysis.points.filter(\.valid)
        }
        if let manual = frame.manual, manual.valid { points.append(manual) }
        return points
    }

    var body: some View {
        NavigationStack {
            VStack {
                Picker(studio("参考线", "Guide"), selection: $rule) {
                    Text(studio("三分", "Thirds")).tag(0)
                    Text(studio("居中", "Center")).tag(1)
                    Text(studio("黄金分割", "Golden")).tag(2)
                }.pickerStyle(.segmented)
                let width = detail?.width ?? 0
                let height = detail?.height ?? 0
                if width > 0 && height > 0 {
                    Color.black.aspectRatio(CGFloat(width) / CGFloat(height), contentMode: .fit)
                        .overlay { image }
                        .overlay {
                            Canvas { context, size in
                                let ratios: [CGFloat] = rule == 0 ? [1 / 3, 2 / 3] : rule == 1 ? [0.5] : [0.382, 0.618]
                                var grid = Path()
                                for ratio in ratios {
                                    grid.move(to: CGPoint(x: ratio * size.width, y: 0))
                                    grid.addLine(to: CGPoint(x: ratio * size.width, y: size.height))
                                    grid.move(to: CGPoint(x: 0, y: ratio * size.height))
                                    grid.addLine(to: CGPoint(x: size.width, y: ratio * size.height))
                                }
                                context.stroke(grid, with: .color(.white.opacity(0.7)), lineWidth: 1)
                                if showPoints {
                                    for point in points {
                                        let rect = CGRect(x: point.x * size.width - 5, y: point.y * size.height - 5, width: 10, height: 10)
                                        context.stroke(Path(ellipseIn: rect), with: .color(point.kind == nil ? .orange : .cyan), lineWidth: 2)
                                    }
                                }
                            }
                        }
                } else {
                    image
                }
                if points.isEmpty {
                    Text(studio("暂无匹配的构图标记", "No matching analysis markers")).foregroundStyle(.secondary)
                } else {
                    Toggle(studio("检测点 · 青色　手动标记 · 橙色", "Detected · cyan   Manual · orange"), isOn: $showPoints)
                }
            }
            .padding()
            .navigationTitle(studio("构图分析", "Composition")).navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("Done") { dismiss() }.accessibilityIdentifier("studio-inspect-close") }
        }
    }
}
