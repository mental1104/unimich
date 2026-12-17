import SwiftUI

enum StudyTopic: String, CaseIterable {
    case portrait, snow, subjects, light, scenes

    var title: String {
        switch self {
        case .portrait: studio("人像构图", "Portrait")
        case .snow: studio("雪山", "Snow peaks")
        case .subjects: studio("主体", "Subjects")
        case .light: studio("光影", "Light")
        case .scenes: studio("场景", "Scenes")
        }
    }

    var frames: Bool { self == .portrait || self == .snow }
    var filters: [String] {
        switch self {
        case .portrait, .snow: ["featured", "all", "review"]
        case .light: ["bright", "dark", "layered", "balanced"]
        case .subjects: ["all", "single", "group", "overall", "uncertain"]
        case .scenes: ["scenes"]
        }
    }
}

private func studyLabel(_ key: String) -> String {
    let names = ["featured": "精选", "all": "全部", "review": "待复核", "bright": "明亮", "dark": "暗调",
                 "layered": "层次", "balanced": "均衡", "single": "单主体", "group": "多主体", "overall": "整体",
                 "uncertain": "不确定", "yes": "符合", "no": "不符合", "unsure": "不确定", "example": "范例",
                 "reset": "重置判断"]
    return studio(names[key] ?? key, key.capitalized)
}

private struct StudyPhoto: Identifiable {
    let id: String
    let version: String
    let caption: String?
}

struct PhotographyTopics: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    @State private var topic = StudyTopic.portrait
    @State private var filter = "featured"

    var body: some View {
        VStack(alignment: .leading) {
            ScrollView(.horizontal) {
                HStack {
                    ForEach(StudyTopic.allCases, id: \.self) { value in
                        Button(value.title) {
                            topic = value
                            filter = value.filters[0]
                        }
                        .buttonStyle(.bordered)
                        .tint(topic == value ? .accentColor : .secondary)
                        .accessibilityIdentifier("study-" + value.rawValue)
                    }
                }.padding(.horizontal)
            }.scrollIndicators(.hidden)
            if topic.filters.count > 1 {
                Picker(topic.title, selection: $filter) {
                    ForEach(topic.filters, id: \.self) { key in Text(studyLabel(key)).tag(key) }
                }.pickerStyle(.segmented).padding(.horizontal)
            }
            StudyGallery(source: source, media: media, topic: topic, filter: filter)
                .id(topic.rawValue + filter)
        }
        .navigationTitle(studio("摄影专题", "Photography")).navigationBarTitleDisplayMode(.inline)
    }
}

private struct StudyGallery: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let topic: StudyTopic
    let filter: String
    @State private var photos = [StudyPhoto]()
    @State private var next: Int? = 0
    @State private var failed = false
    @State private var loading = false
    @State private var needsRefresh = false

    var body: some View {
        ScrollView {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 145), spacing: 10)], spacing: 12) {
                ForEach(photos) { photo in
                    NavigationLink {
                        StudyDetail(source: source, media: media, topic: topic, photo: photo) { needsRefresh = true }
                    } label: {
                        Color.secondary.opacity(0.12).aspectRatio(1, contentMode: .fit)
                            .overlay { LibraryAssetCover(assetID: photo.id, revision: Date(timeIntervalSince1970: 0), media: media) }
                            .overlay(alignment: .bottomLeading) {
                                if let caption = photo.caption {
                                    Text(caption).font(.caption.bold()).foregroundStyle(.white)
                                        .padding(7).background(.black.opacity(0.6), in: Capsule()).padding(8)
                                }
                            }
                            .clipShape(.rect(cornerRadius: 14)).contentShape(.rect)
                    }.buttonStyle(.plain).accessibilityIdentifier("study-photo")
                }
            }.padding(.horizontal)
            if failed {
                Button(L10n.string("Retry")) { Task { await load(next ?? 0) } }.disabled(loading)
            } else if let next {
                Button { Task { await load(next) } } label: {
                    if loading || next == 0 { ProgressView() } else { Text(studio("加载更多", "Load more")) }
                }
                .disabled(loading || next == 0)
                .task { if next == 0 { await load(0) } }
            } else if photos.isEmpty {
                ContentUnavailableView(studio("暂无样片", "No examples"), systemImage: "photo")
            }
        }
        .refreshable { await load(0) }
        .task {
            if needsRefresh {
                needsRefresh = false
                await load(0)
            }
        }
    }

    private func load(_ offset: Int) async {
        guard !loading else { return }
        loading = true
        defer { loading = false }
        do {
            guard let client = media.management.client else { throw LibraryWriteError.unavailable }
            let page: [StudyPhoto]
            let cursor: Int?
            if topic.frames {
                let result = try await client.studyFrames(topic: topic.rawValue, mode: filter, offset: offset)
                page = result.items.map {
                    let label = topic == .portrait ? $0.portraitLabel : $0.snowLabel
                    return StudyPhoto(id: $0.id, version: $0.version, caption: label.map(studyLabel))
                }
                cursor = result.nextOffset
            } else {
                let result = try await client.studySubjects(filter: filter, offset: offset)
                page = result.items.map {
                    StudyPhoto(id: $0.id, version: $0.version, caption: studyLabel($0.choice?.role ?? $0.review.role) + " · " + studyLabel($0.review.light))
                }
                cursor = result.nextOffset
            }
            try Task.checkCancellation()
            guard media.management.client === client else { return }
            var seen = offset == 0 ? Set<String>() : Set(photos.map(\.id))
            let fresh = page.filter { UUID(uuidString: $0.id) != nil && !$0.version.isEmpty && seen.insert($0.id).inserted }
            if offset == 0 { photos = fresh } else { photos.append(contentsOf: fresh) }
            next = cursor
            failed = false
        } catch {
            if !Task.isCancelled { failed = true }
        }
    }
}

private struct StudyDetail: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let topic: StudyTopic
    let photo: StudyPhoto
    let changed: () -> Void
    @State private var frame: StudioFrame?
    @State private var subject: StudySubject?
    @State private var detail: AssetDetail?
    @State private var guides = true
    @State private var correcting = false
    @State private var role = "single"
    @State private var points = [StudyPoint]()
    @State private var pending: StudyCorrection?
    @State private var confirm = false
    @State private var saving = false
    @State private var message: String?
    @State private var failure = false
    @State private var refresh = 0

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let detail {
                    let w = detail.width ?? 0
                    let h = detail.height ?? 0
                    let valid = w > 0 && h > 0 && !detail.isEdited
                    Color.black.aspectRatio(valid ? CGFloat(w) / CGFloat(h) : 1, contentMode: .fit)
                        .overlay {
                            ImmichThumbnail(descriptor: .init(assetID: photo.id, updatedAt: Date(timeIntervalSince1970: 0),
                                                              derivative: .preview, targetPixels: nil), media: media, contentMode: .fit)
                        }
                        .overlay {
                            if valid {
                                GeometryReader { proxy in
                                    Canvas { context, size in draw(&context, size: size) }
                                        .contentShape(.rect)
                                        .onTapGesture { position in
                                            guard correcting, !saving else { return }
                                            let p = StudyPoint(x: position.x / proxy.size.width, y: position.y / proxy.size.height)
                                            guard p.valid else { return }
                                            if topic.frames || role == "single" {
                                                points = [p]
                                            } else if role == "group" && points.count < 8 {
                                                points.append(p)
                                            }
                                        }
                                        .allowsHitTesting(correcting)
                                }
                            }
                        }
                        .clipShape(.rect(cornerRadius: 12))
                    if valid {
                        Toggle(studio("构图参考与检测点", "Guides and markers"), isOn: $guides)
                        if topic == .portrait, frame?.portraitGuide != nil {
                            Text(studio("青色为身体方向，黄色为构图参考，橙色为手动标记。", "Cyan shows body direction, yellow the reference and orange your correction."))
                                .font(.footnote).foregroundStyle(.secondary)
                        } else if let review = subject?.review {
                            Text(studyLabel(subject?.choice?.role ?? review.role) + " · " + studyLabel(review.light))
                            if review.bands.count == 3 {
                                Text(studio("亮度（上 / 中 / 下）   ", "Brightness (top / middle / bottom)   ") +
                                     review.bands.map { $0.formatted(.number.precision(.fractionLength(1))) + "%" }.joined(separator: " · "))
                                    .font(.caption)
                            }
                        }
                    }
                    if let message { Text(message).font(.subheadline).foregroundStyle(.secondary) }
                    if failure {
                        Button(studio("重新读取", "Reload")) { refresh += 1 }
                    } else if saving {
                        ProgressView()
                    } else if correcting {
                        editor
                    } else {
                        if topic.frames {
                            let label = topic == .portrait ? frame?.portraitLabel : frame?.snowLabel
                            Menu {
                                ForEach(["yes", "no", "unsure", "example", "reset"], id: \.self) { key in
                                    Button(studyLabel(key)) { propose(.label(key)) }
                                }
                            } label: {
                                Label(label.map(studyLabel) ?? studio("判断专题归属", "Classify"), systemImage: "tag")
                            }.accessibilityIdentifier("study-label")
                        }
                        if valid {
                            Button {
                                role = subject?.choice?.role ?? "single"
                                points = []
                                correcting = true
                            } label: {
                                Label(studio("人工修正", "Correct subject"), systemImage: "scope")
                            }.accessibilityIdentifier("study-correct")
                        }
                        if subject?.choice != nil || frame?.manual != nil {
                            Button(studio("清除人工修正", "Clear correction")) {
                                propose(topic.frames ? .manual(nil) : .subject(nil))
                            }
                        }
                        NavigationLink {
                            AdviceView(media: media, asset: photo.id)
                        } label: {
                            Label(studio("编辑建议", "Edit advice"), systemImage: "wand.and.stars")
                        }.accessibilityIdentifier("study-advice")
                    }
                } else if failure {
                    Text(message ?? "")
                    Button(L10n.string("Retry")) { refresh += 1 }
                } else {
                    ProgressView()
                }
            }.padding()
        }
        .navigationTitle(topic.title).navigationBarTitleDisplayMode(.inline)
        .task(id: refresh) { await read() }
        .confirmationDialog(studio("将修正保存到服务器？", "Save correction to server?"), isPresented: $confirm, titleVisibility: .visible) {
            Button(studio("确认保存", "Save")) {
                guard let pending, !saving, let client = media.management.client else { return }
                saving = true
                Task { await save(pending, client: client) }
            }
            Button("Cancel", role: .cancel) {}
        }
        .navigationBarBackButtonHidden(saving)
    }

    @ViewBuilder private var editor: some View {
        if !topic.frames {
            Picker(studio("主体", "Subject"), selection: $role) {
                ForEach(["single", "group", "overall", "uncertain"], id: \.self) { key in Text(studyLabel(key)).tag(key) }
            }.pickerStyle(.segmented).onChange(of: role) { _, _ in points = [] }
        }
        if topic.frames || role == "single" || role == "group" {
            Text(role == "group" ? studio("点选 2 至 8 个主体", "Tap 2 to 8 subjects") : studio("轻点照片标记主体", "Tap the subject in the photo"))
            if !points.isEmpty { Button(studio("撤销上一点", "Undo point")) { points.removeLast() } }
        }
        let choice = StudySubject.Choice(role: role, points: points)
        HStack {
            Button("Cancel") { correcting = false; points = [] }.accessibilityIdentifier("study-cancel")
            Spacer()
            Button(studio("保存修正", "Save correction")) {
                propose(topic.frames ? .manual(points.first) : .subject(choice))
            }
            .disabled(topic.frames ? points.count != 1 : !choice.valid)
            .buttonStyle(.borderedProminent)
        }
    }

    private func propose(_ correction: StudyCorrection) {
        pending = correction
        confirm = true
    }

    private func read() async {
        failure = false
        message = nil
        detail = nil
        correcting = false
        points = []
        do {
            guard let client = media.management.client else { throw LibraryWriteError.unavailable }
            let info = try await source.assetDetail(id: photo.id)
            guard info.id == photo.id, client === media.management.client else { throw LibraryWriteError.changedAccount }
            if topic.frames {
                let value = try await client.studioFrame(id: photo.id)
                guard value.version == photo.version else { throw LibraryWriteError.http(409) }
                frame = value
            } else {
                subject = try await client.studySubject(id: photo.id, version: photo.version)
            }
            try Task.checkCancellation()
            guard client === media.management.client else { return }
            detail = info
        } catch {
            if !Task.isCancelled { fail(error) }
        }
    }

    private func save(_ change: StudyCorrection, client: LibraryMutationClient) async {
        defer { saving = false }
        do {
            guard client === media.management.client, let scope = media.scope, scope == media.management.backupScope else {
                throw LibraryWriteError.changedAccount
            }
            if let frame {
                let response = try await client.correctFrame(frame, topic: topic.rawValue, correction: change)
                guard client === media.management.client else { return }
                // 写接口不返回人像参考线，保留同一版本的只读分析。
                var updated = response
                updated.portraitGuide = response.portraitGuide ?? frame.portraitGuide
                self.frame = updated
            } else {
                let response = try await client.studySubject(id: photo.id, version: photo.version, correction: change)
                guard client === media.management.client else { return }
                subject = response
            }
            correcting = false
            points = []
            changed()
            message = studio("已保存", "Saved")
        } catch {
            changed()
            fail(error)
        }
    }

    private func fail(_ error: Error) {
        failure = true
        if case LibraryWriteError.http(409) = error {
            changed()
            message = studio("照片版本已变化，请返回专题刷新。", "Photo changed. Return to the gallery and refresh.")
        } else {
            message = studio("无法确认当前状态，请重新读取。", "Could not verify the current state. Reload to check.")
        }
    }

    private func draw(_ context: inout GraphicsContext, size: CGSize) {
        func position(_ p: StudyPoint) -> CGPoint { .init(x: p.x * size.width, y: p.y * size.height) }
        func dot(_ p: StudyPoint, _ color: Color) {
            guard p.valid else { return }
            let c = position(p)
            let circle = Path(ellipseIn: CGRect(x: c.x - 6, y: c.y - 6, width: 12, height: 12))
            context.stroke(circle, with: .color(.black.opacity(0.6)), lineWidth: 4)
            context.stroke(circle, with: .color(color), lineWidth: 2)
        }
        func line(_ from: StudyPoint, _ to: StudyPoint, _ color: Color) {
            guard from.valid && to.valid else { return }
            var path = Path()
            path.move(to: position(from))
            path.addLine(to: position(to))
            context.stroke(path, with: .color(color), lineWidth: 2)
        }
        if guides {
            if topic == .portrait, let guide = frame?.portraitGuide {
                line(guide.body.from, guide.body.to, .cyan)
                if let axis = guide.axis { line(axis.from, axis.to, .yellow) }
                line(guide.target, guide.reference, .yellow)
                dot(guide.target, .cyan)
                dot(guide.reference, .yellow)
            } else if let analysis = frame?.analysis, analysis.matches(width: detail?.width ?? 0, height: detail?.height ?? 0) {
                for p in analysis.points where p.valid { dot(.init(x: p.x, y: p.y), .cyan) }
            }
            let markers = topic == .light ? subject?.review.spots : subject?.review.objects
            for p in markers ?? [] { dot(p, .cyan) }
        }
        if correcting {
            for p in points { dot(p, .orange) }
        } else {
            if let p = frame?.manual { dot(.init(x: p.x, y: p.y), .orange) }
            for p in subject?.choice?.points ?? [] { dot(p, .orange) }
        }
    }
}
