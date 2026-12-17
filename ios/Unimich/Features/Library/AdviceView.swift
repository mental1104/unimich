import SwiftUI

private extension AdviceVersion {
    var isCrop: Bool { kind == "upload" && filename == "crop-\(id).jpg" && note.hasPrefix("Unimich crop ") }

    var displayName: String {
        if isCrop { return studio("裁切版本", "Crop") }
        return kind == "codex" ? studio("建议预览", "Suggested edit") : filename
    }
}

struct AdviceView: View {
    let media: MediaLibraryController
    let asset: String?
    @State private var overview: AdviceOverview?
    @State private var failed = false
    @State private var reload = 0

    var body: some View {
        Group {
            if failed {
                Button(L10n.string("Retry")) { reload += 1 }
            } else if let overview {
                if !overview.enabled {
                    ContentUnavailableView(studio("服务器未启用编辑建议", "Edit advice is disabled"), systemImage: "wand.and.stars")
                } else if let asset {
                    AdviceProject(media: media, asset: asset, enabled: overview.analysisEnabled).id(asset)
                } else if overview.projects.isEmpty {
                    ContentUnavailableView(studio("暂无编辑项目", "No projects"), systemImage: "wand.and.stars",
                                           description: Text(studio("在逐张复盘或摄影专题中选择一张照片，再打开编辑建议。", "Open a photo in Review or Photography to request advice.")))
                } else {
                    List(overview.projects, id: \.assetId) { row in
                        NavigationLink {
                            AdviceView(media: media, asset: row.assetId)
                        } label: {
                            HStack {
                                LibraryAssetCover(assetID: row.assetId, revision: .distantPast, media: media)
                                    .frame(width: 76, height: 64).clipShape(.rect(cornerRadius: 8))
                                Text(row.assetName).lineLimit(2)
                            }
                        }.accessibilityIdentifier("advice-project")
                    }
                    .refreshable { await load() }
                }
            } else {
                ProgressView()
            }
        }
        .navigationTitle(studio("编辑建议", "Edit advice"))
        .navigationBarTitleDisplayMode(.inline)
        .task(id: reload) { await load() }
    }

    private func load() async {
        failed = false
        do {
            guard let client = media.management.client else { throw LibraryWriteError.unavailable }
            let result = try await client.adviceOverview()
            try Task.checkCancellation()
            if client === media.management.client { overview = result }
        } catch {
            if !Task.isCancelled { failed = true }
        }
    }
}

private struct AdviceProject: View {
    let media: MediaLibraryController
    let asset: String
    let enabled: Bool
    @State private var history: AdviceHistory?
    @State private var direction = ""
    @State private var selected: String?
    @State private var busy = false
    @State private var confirm = false
    @State private var retryID: String?
    @State private var failure = false
    @State private var refresh = 0
    @State private var pollExpired = false
    @State private var uncertain = false

    private var current: AdviceVersion? { history?.versions.first { $0.id == selected } }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let history {
                    Text(history.assetName).font(.headline).lineLimit(2)
                    if enabled {
                        TextField(studio("希望怎样调整这张照片？", "What would you like to change?"), text: $direction, axis: .vertical)
                            .textFieldStyle(.roundedBorder).lineLimit(2 ... 5)
                        Button(studio("生成编辑建议", "Generate advice")) {
                            retryID = nil
                            confirm = true
                        }
                        .buttonStyle(.borderedProminent)
                        .disabled(direction.count > 1000 || history.versions.contains(where: \.pending) || uncertain || failure)
                        .accessibilityIdentifier("advice-generate")
                    } else {
                        Text(studio("服务器已关闭分析，可查看历史版本。", "Analysis is off. Previous versions are available."))
                    }
                    if !history.versions.isEmpty {
                        Text(studio("版本历史", "Version history")).font(.headline)
                        ScrollView(.horizontal) {
                            HStack {
                                ForEach(history.versions.reversed()) { version in
                                    Button {
                                        selected = version.id
                                    } label: {
                                        VStack(alignment: .leading) {
                                            Text(version.displayName).lineLimit(1).frame(maxWidth: 230, alignment: .leading)
                                            Text(version.createdAt.prefix(16).replacingOccurrences(of: "T", with: " ")).font(.caption)
                                        }
                                    }.buttonStyle(.bordered).tint(selected == version.id ? Color.accentColor : Color.secondary)
                                }
                            }
                        }
                    }
                    if let current {
                        if !current.isCrop, !current.note.isEmpty { Text(current.note) }
                        if current.kind == "upload" || current.state == "ready" {
                            AdviceResult(media: media, version: current).id(current.id)
                        }
                        if current.pending {
                            ProgressView(current.progress?.summary ?? studio("处理中", "Processing"))
                        } else if current.state != "ready", enabled || current.state == "failed" {
                            Text(current.state == "failed" ? studio("此版本未能完成分析", "Analysis failed") : studio("等待分析", "Waiting for analysis"))
                            if enabled {
                                Button(studio("重新分析此版本", "Retry analysis")) {
                                    retryID = current.id
                                    confirm = true
                                }.disabled(uncertain || failure)
                            }
                        }
                    } else {
                        ImmichThumbnail(descriptor: .init(assetID: asset, updatedAt: .distantPast, derivative: .preview, targetPixels: nil),
                                        media: media, contentMode: .fit).frame(height: 310)
                    }
                } else if !failure {
                    ProgressView()
                }
                if failure || uncertain || pollExpired {
                    Text(uncertain ? studio("请求结果未确认，请先刷新版本记录。", "Request not confirmed. Refresh history first.") :
                        studio("请刷新查看最新状态", "Refresh for the latest status"))
                    Button(studio("刷新版本", "Refresh versions")) { refresh += 1 }
                }
            }.padding().disabled(busy)
        }
        .toolbar { Button("Refresh", systemImage: "arrow.clockwise") { refresh += 1 }.disabled(busy) }
        .navigationBarBackButtonHidden(busy)
        .task(id: refresh) { await load() }
        .confirmationDialog(studio("提交照片至服务器配置的分析服务？", "Send this photo to the configured analysis service?"), isPresented: $confirm, titleVisibility: .visible) {
            Button(studio("确认提交", "Submit")) {
                guard !busy, let client = media.management.client else { return }
                busy = true
                Task { await submit(client) }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(studio("将处理照片和输入的要求，可能产生费用。原片保持不变。", "Processes the photo and your instructions. Charges may apply. The original stays unchanged."))
        }
    }

    private func submit(_ client: LibraryMutationClient) async {
        defer { busy = false }
        guard let scope = media.scope, scope == media.management.backupScope, client === media.management.client else {
            failure = true
            return
        }
        do {
            let result = try await client.generateAdvice(asset: asset, direction: direction, retry: retryID)
            guard client === media.management.client else { return }
            selected = result.id
            direction = ""
            history = nil
            refresh += 1
        } catch {
            uncertain = true
        }
    }

    private func load() async {
        failure = false
        pollExpired = false
        do {
            guard let client = media.management.client else { throw LibraryWriteError.unavailable }
            for _ in 0 ..< 40 {
                let value = try await client.adviceHistory(asset: asset)
                try Task.checkCancellation()
                guard client === media.management.client else { return }
                history = value
                uncertain = false
                if current == nil { selected = value.versions.last?.id }
                guard value.versions.contains(where: \.pending) else { return }
                try await Task.sleep(for: .seconds(3))
            }
            pollExpired = true
        } catch {
            if !Task.isCancelled { failure = true }
        }
    }
}

private struct AdviceResult: View {
    let media: MediaLibraryController
    let version: AdviceVersion
    @State private var report: AdviceReport?
    @State private var preview: UIImage?
    @State private var view = 1
    @State private var editor = 0
    @State private var failed = false
    @State private var imageFailed = false
    @State private var reload = 0

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Picker(studio("对比", "Compare"), selection: $view) {
                Text(studio("原片", "Original")).tag(0)
                Text(studio("预览", "Preview")).tag(1)
                if report?.plan?.render?.regions != nil { Text(studio("标注", "Annotated")).tag(2) }
                if version.parentId != nil { Text(studio("上版", "Parent")).tag(3) }
            }.pickerStyle(.segmented)
            Group {
                if view == 0 {
                    ImmichThumbnail(descriptor: .init(assetID: version.assetId, updatedAt: .distantPast, derivative: .preview, targetPixels: nil),
                                    media: media, contentMode: .fit)
                } else if let preview {
                    Image(uiImage: preview).resizable().scaledToFit()
                } else if imageFailed {
                    Text(studio("暂无此预览", "Preview unavailable"))
                } else {
                    ProgressView()
                }
            }
            .frame(maxWidth: .infinity).frame(height: 320)
            .task(id: "\(view)-\(reload)") { await loadImage() }
            if let report {
                histogram(report.original, title: studio("原片", "Original"))
                if let edited = report.edited { histogram(edited, title: studio("调整后", "Edited")) }
                if let plan = report.plan {
                    Text(plan.verdict + " · " + plan.score.formatted()).font(.headline)
                    Text(plan.diagnosis)
                    Text(plan.style)
                    Text(plan.mask)
                    Text(plan.curve)
                    Text(plan.recoverable)
                    Text(plan.limits)
                    Picker(studio("软件", "Editor"), selection: $editor) {
                        Text("Lightroom").tag(0)
                        Text("Snapseed").tag(1)
                        Text("Photomator").tag(2)
                    }.pickerStyle(.segmented)
                    let steps = [plan.lightroom, plan.snapseed, plan.photomator][editor]
                    ForEach(Array(steps.enumerated()), id: \.offset) { index, step in
                        VStack(alignment: .leading, spacing: 5) {
                            Text("\(index + 1). \(step.tool)").font(.headline)
                            Text(step.change)
                            Text(step.check).foregroundStyle(.secondary)
                        }
                    }
                } else if let review = report.review {
                    Text(review.verdict).font(.headline)
                    Text(review.improvements.joined(separator: "\n"))
                    Text(review.regressions.joined(separator: "\n"))
                    Text(review.nextStep)
                }
            }
            if failed || imageFailed { Button(L10n.string("Retry")) { reload += 1 } }
        }
        .task(id: "\(version.state)-\(reload)") {
            guard version.state == "ready" else { return }
            do {
                guard let client = media.management.client else { throw LibraryWriteError.unavailable }
                let detail = try await client.adviceDetail(asset: version.assetId, version: version.id)
                try Task.checkCancellation()
                guard client === media.management.client else { return }
                report = detail.report
                failed = false
            } catch {
                if !Task.isCancelled { failed = true }
            }
        }
    }

    private func histogram(_ value: AdviceReport.Histogram, title: String) -> some View {
        let values = [value.darkPercent, value.middlePercent, value.brightPercent]
        return Text(title + studio(" · 暗 / 中 / 亮   ", " · Dark / Mid / Bright   ") +
                    values.map { $0.formatted(.number.precision(.fractionLength(1))) + "%" }.joined(separator: " / ")).font(.caption)
    }

    private func loadImage() async {
        preview = nil
        imageFailed = false
        guard view != 0 else { return }
        do {
            guard let client = media.management.client else { throw LibraryWriteError.unavailable }
            let id = view == 3 ? (version.parentId ?? version.id) : version.id
            let bytes = try await client.advicePreview(asset: version.assetId, version: id, annotated: view == 2)
            try Task.checkCancellation()
            guard client === media.management.client, let image = UIImage(data: bytes) else { throw LibraryWriteError.malformedResponse }
            preview = image
        } catch {
            if !Task.isCancelled { imageFailed = true }
        }
    }
}
