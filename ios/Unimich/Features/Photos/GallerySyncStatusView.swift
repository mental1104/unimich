import Photos
import SwiftUI

#if DEBUG
    /// 合成照片的界面验收入口，复用产品角标和状态判定；不接触真实账号、照片或服务器。
    struct GalleryStatusUITestHost: View {
        private let offline = ProcessInfo.processInfo.arguments.contains("-gallery-status-offline")
        private let edited = ProcessInfo.processInfo.arguments.contains("-gallery-status-edited")
        private let date = Date(timeIntervalSince1970: 1_800_000_000)
        private let labels = ["两端已确认", "仅本机待同步", "仅云端", "正在上传", "上传失败", "首次待核对"]

        var body: some View {
            NavigationStack {
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        Text("合成照片 · 实际缩略图组件").font(.subheadline).foregroundStyle(.secondary)
                        Label(offline ? "当前离线，保留上次确认状态" : edited ? "仅第一张的云端版本发生变化" : "已确认结果跨启动保留",
                              systemImage: offline ? "wifi.slash" : "checkmark.shield")
                            .font(.subheadline).padding(12)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(.quaternary, in: RoundedRectangle(cornerRadius: 12))
                        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 10), count: 3), spacing: 18) {
                            ForEach(0 ..< labels.count, id: \.self) { index in
                                VStack(spacing: 7) {
                                    let asset = asset(index)
                                    ZStack {
                                        LinearGradient(colors: [.blue.opacity(0.65), .mint.opacity(0.7)], startPoint: .topLeading, endPoint: .bottomTrailing)
                                        Image(systemName: "mountain.2.fill").font(.system(size: 32)).foregroundStyle(.white.opacity(0.8))
                                        TimelineAssetOverlay(asset: asset, syncState: state(index))
                                    }
                                    .aspectRatio(1, contentMode: .fit).clipped()
                                    Text(caption(index)).font(.caption).lineLimit(2)
                                }
                            }
                        }
                        Text("右下角普通勾已移除；多选勾与下载进度仍保留。").font(.footnote).foregroundStyle(.secondary)
                        Text("第一张：\(L10n.string(state(0).title))").font(.footnote)
                    }.padding(16)
                }
                .navigationTitle("缩略图状态验收")
            }
        }

        private func caption(_ index: Int) -> String {
            if index == 0, edited {
                return "版本变化待核对"
            }
            if offline, index == 1 || index == 3 {
                return "等待恢复连接"
            }
            return labels[index]
        }

        private func asset(_ index: Int) -> TimelineAssetSummary {
            .init(id: "fixture-\(index)", ownerID: "synthetic", capturedAt: date, uploadedAt: date,
                  localOffsetHours: 0, mediaKind: .image, durationMilliseconds: nil, aspectRatio: 1,
                  isFavorite: false, visibility: .timeline, livePhotoVideoID: nil, projectionType: nil,
                  thumbhash: nil, thumbnailRevision: date)
        }

        private func state(_ index: Int) -> GallerySyncState {
            let remoteID = "10000000-0000-0000-0000-000000000001"
            let identity = DeviceGalleryIdentity(localID: "synthetic", modifiedAt: date,
                                                 remoteID: index == 0 ? remoteID : nil,
                                                 remoteDisplayRevision: index == 0 ? date : nil)
            var job: PhotoBackupJob?
            if index == 1 {
                job = PhotoBackupJob(source: .init(localID: identity.localID, modifiedAt: date, kind: .photo))
            }
            if index == 3 || index == 4 {
                var value = PhotoBackupJob(source: .init(localID: identity.localID, modifiedAt: date, kind: .photo))
                try? value.begin()
                if index == 4 {
                    value.fail(.network)
                }
                job = value
            }
            return .presentation(identity: index == 2 || index == 5 ? nil : identity, job: job,
                                 remoteID: index == 0 ? remoteID : nil,
                                 remoteRevision: edited && index == 0 ? date.addingTimeInterval(1) : date,
                                 remoteOnlyConfirmed: index == 2, enabled: true,
                                 connected: !offline, active: true, isExecuting: !offline)
        }
    }
#endif

/// 图库详情中的实时同步状态；重试复用原任务，开启同步仍经过原生备份的已保存设置。
struct GallerySyncStatusView: View {
    let media: MediaLibraryController
    let asset: TimelineAssetSummary

    var body: some View {
        let state = media.gallerySyncState(for: asset)
        VStack(alignment: .leading, spacing: 8) {
            Text("Sync status").font(.headline)
            Label(L10n.string(state.title), systemImage: state.symbol)
                .accessibilityIdentifier("gallery-sync-state")
            if case let .failed(reason) = state, let reason {
                Text(L10n.string(reason.message)).font(.caption).foregroundStyle(.secondary)
            }
            if case .uploading = state {
                ProgressView().accessibilityLabel("Syncing")
            }
            if let identity = asset.deviceIdentity ?? media.deviceGallery.identity(assetID: asset.id),
               let job = media.photoBackups.queue.job(localID: identity.localID),
               job.source.modifiedAt == identity.modifiedAt,
               job.stage == .failed || job.stage == .paused || job.stage == .cancelled
            {
                Button("Retry sync") { _ = media.photoBackups.resume(using: media.management, jobID: job.id) }
                    .disabled(media.management.client == nil || media.photoBackups.running || media.photoBackups.automaticRunning || media.photoBackups.foregroundQueuePaused)
            }
            if asset.deviceIdentity != nil, !media.photoBackups.nativeForegroundBackupEnabled {
                Text("Enable automatic sync in Library sync to upload new photos.")
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(16)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 16))
    }
}

/// 完成只来自确认回执；空队列、待核对或被暂停的照片都不能宣告全部上传完成。
nonisolated enum GalleryUploadCompletion {
    static func isComplete(counts: [String: Int], hasConfirmedUploads: Bool,
                           hasOutstandingJobs: Bool, isChecking: Bool, isAvailable: Bool) -> Bool
    {
        isAvailable && hasConfirmedUploads && !hasOutstandingJobs && !isChecking
            && ["pending", "uploading", "paused", "failed", "checking", "linked"].allSatisfy { counts[$0, default: 0] == 0 }
    }
}

struct GalleryUploadCompletionView: View {
    let isComplete: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var appeared = false

    var body: some View {
        if isComplete {
            VStack(spacing: 10) {
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 52))
                    .foregroundStyle(.green)
                    .symbolEffect(.bounce, options: .nonRepeating, value: reduceMotion ? false : appeared)
                    .scaleEffect(appeared || reduceMotion ? 1 : 0.7)
                    .opacity(appeared || reduceMotion ? 1 : 0)
                Text("All uploads complete").font(.headline)
            }
            .frame(maxWidth: .infinity).padding(.vertical, 20)
            .accessibilityIdentifier("gallery-uploads-complete")
            .onAppear {
                if reduceMotion {
                    appeared = true
                } else {
                    withAnimation(.spring(duration: 0.45)) { appeared = true }
                }
            }
            .onDisappear { appeared = false }
        }
    }
}

extension View {
    /// 窄屏自动使用底部面板，大屏使用同一内容的右侧检查栏，导航层由面板自己管理。
    func gallerySyncPresentation(isPresented: Binding<Bool>, @ViewBuilder panel: @escaping () -> some View) -> some View {
        modifier(GallerySyncPresenter(isPresented: isPresented, panel: panel))
    }
}

private struct GallerySyncPresenter<Panel: View>: ViewModifier {
    @Binding var isPresented: Bool
    @ViewBuilder let panel: () -> Panel
    @Environment(\.horizontalSizeClass) private var sizeClass

    func body(content: Content) -> some View {
        if sizeClass == .regular, UIDevice.current.userInterfaceIdiom == .pad {
            content.inspector(isPresented: $isPresented) {
                panel().inspectorColumnWidth(min: 340, ideal: 398, max: 480)
            }
        } else {
            // 紧凑视图下 inspector 会将返回按钮合并到已遮挡的外层导航栏。
            content.sheet(isPresented: $isPresented, content: panel)
        }
    }
}

/// 照片页和账户入口共用同一份任务，不因当前照片筛选改变备份范围。
struct GallerySyncSummaryView: View {
    let media: MediaLibraryController
    let show: () -> Void

    var body: some View {
        let backup = media.photoBackups
        GallerySyncToolbarButton(busy: backup.running || backup.preflighting || backup.preparingNativeSources,
                                 failed: backup.queue.accountScope == media.scope && backup.queue.failed > 0)
        {
            show()
        }
    }
}

struct GallerySyncToolbarButton: View {
    var busy = false
    var failed = false
    let action: () -> Void
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Button(action: action) {
            Image(systemName: "arrow.triangle.2.circlepath")
                .font(.body.weight(.semibold))
                .foregroundStyle(busy ? Color.accentColor : Color.primary)
                .symbolEffect(.pulse, isActive: busy && !reduceMotion)
                .frame(minWidth: 44, minHeight: 44)
                .overlay(alignment: .topTrailing) {
                    if failed {
                        Image(systemName: "exclamationmark.circle.fill")
                            .font(.caption.bold()).symbolRenderingMode(.palette).foregroundStyle(.white, .red)
                    }
                }
        }
        .buttonStyle(.plain)
        .adaptiveGlassEffect(.regular.interactive(), in: .circle)
        .accessibilityLabel("Library sync")
        .accessibilityValue(L10n.string(failed ? "Failed uploads" : busy ? "Syncing" : ""))
        .accessibilityIdentifier("gallery-library-sync")
    }
}

struct GallerySyncPanel: View {
    @Environment(LibraryIndexController.self) private var index: LibraryIndexController?
    let media: MediaLibraryController
    @Environment(\.openURL) private var openURL
    @Environment(\.dismiss) private var dismiss
    @State private var changingSync = false

    private var backup: PhotoBackupController {
        media.photoBackups
    }

    var body: some View {
        NavigationStack {
            if let scope = media.scope, scope == backup.queue.accountScope,
               scope == media.management.savedAccountScope
            {
                let context = GalleryBackupContext(controller: media.management, backup: backup, scope: scope,
                                                   retry: { id in
                                                       guard media.scope == scope, media.management.savedAccountScope == scope else { return }
                                                       _ = backup.resume(using: media.management, jobID: id)
                                                   },
                                                   cancel: { id in
                                                       guard media.scope == scope, media.management.savedAccountScope == scope else { return }
                                                       backup.cancelJob(id, using: media.management)
                                                   })
                let library = media.deviceGallery.library
                GalleryUploadDashboard(
                    context: context, mode: mode,
                    automatic: Binding(get: { backup.nativeForegroundBackupEnabled },
                                       set: { value in Task { await setSyncEnabled(value, owner: scope) } }),
                    limited: library.limited,
                    changingSync: changingSync,
                    awake: backup.keepingScreenAwake,
                    togglePause: {
                        Task {
                            guard media.scope == scope, media.management.savedAccountScope == scope else { return }
                            await backup.setForegroundQueuePaused(!backup.foregroundQueuePaused, using: media.management)
                        }
                    },
                    grant: {
                        if library.state == .permission {
                            Task { await library.requestAccess() }
                        } else if let url = URL(string: UIApplication.openSettingsURLString) {
                            openURL(url)
                        }
                    }
                )
                .id(scope)
            } else {
                VStack {
                    if let index { OfflineLibrarySyncCard(index: index).padding() }
                    ProgressView("Loading Backup Queue")
                }
                    .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            }
        }
        .task(id: media.scope) {
            if media.scope != nil, backup.queue.accountScope != media.scope {
                await backup.load(using: media.management)
            }
        }
        .presentationDragIndicator(.visible)
    }

    private var mode: GalleryUploadMode {
        let library = media.deviceGallery.library
        let queue = backup.queue
        if library.state == .permission || library.state == .denied || library.state == .limitedUnavailable {
            return .permission
        }
        if changingSync || backup.configuringAutomatic {
            return .saving
        }
        if backup.hasSystemUpload {
            return .finishing
        }
        if backup.foregroundQueuePaused {
            return .paused
        }
        if backup.waitingForUploadWiFi, backup.nativeForegroundBackupEnabled || queue.pending > 0 {
            return .wifi
        }
        if media.management.client == nil {
            return .offline
        }
        if backup.preparingNativeSources || backup.preflighting {
            return .checking
        }
        if backup.running || backup.automaticRunning {
            return queue.activeCount > 0 ? .running : .checking
        }
        if backup.syncIssue != nil || backup.review > 0 || backup.requiresSelectionScan {
            return .review
        }
        if queue.failed > 0 {
            return .failed
        }
        if !backup.nativeForegroundBackupEnabled {
            return .off
        }
        let counts = media.gallerySyncCounts
        let checking = backup.deferredNativeCount > 0 || library.state != .ready || !library.hasCompleteInventory
        if GalleryUploadCompletion.isComplete(counts: counts, hasConfirmedUploads: queue.confirmedUploads > 0,
                                              hasOutstandingJobs: queue.pending > 0 || queue.failed > 0,
                                              isChecking: checking, isAvailable: media.activeAPIURL != nil && !library.limited)
        {
            return .complete
        }
        if queue.pending > 0 {
            return .waiting
        }
        if checking || counts["checking", default: 0] > 0 || counts["linked", default: 0] > 0 {
            return .unconfirmed
        }
        return .idle
    }

    private func setSyncEnabled(_ enabled: Bool, owner: MediaAccountScope) async {
        guard !changingSync, media.scope == owner, media.management.savedAccountScope == owner,
              backup.queue.accountScope == owner else { return }
        changingSync = true
        defer { changingSync = false }
        await backup.setNativeForegroundBackupEnabled(enabled, using: media.management)
    }
}

enum GalleryUploadMode {
    case permission, saving, paused, wifi, offline, checking, review, running, failed
    case off, complete, waiting, unconfirmed, idle, finishing

    var title: String {
        switch self {
        case .permission: "Allow Photos access"
        case .saving: "Saving sync settings"
        case .paused: "Sync paused"
        case .wifi: "Waiting for Wi-Fi"
        case .offline: "Server unavailable"
        case .checking: "Checking existing backups"
        case .review: "Needs Review"
        case .running: "Backing up"
        case .failed: "Waiting for retry"
        case .off: "Automatic sync is off"
        case .complete: "All uploads complete"
        case .waiting: "Waiting uploads"
        case .unconfirmed: "Awaiting verification"
        case .idle: "No uploads in progress"
        case .finishing: "Finishing in background"
        }
    }

    var symbol: String {
        switch self {
        case .wifi: "wifi"
        case .offline: "wifi.slash"
        case .failed, .review: "exclamationmark.icloud"
        case .permission: "photo.badge.exclamationmark"
        case .paused: "pause.circle"
        case .off: "power"
        case .checking, .unconfirmed, .waiting, .saving: "clock"
        case .complete: "checkmark.circle.fill"
        default: "arrow.triangle.2.circlepath"
        }
    }

    var hint: String {
        switch self {
        case .permission: "Photo access and automatic uploads are separate choices."
        case .paused: "This queue is paused. Automatic sync preferences are unchanged."
        case .wifi: "Waiting for Wi-Fi. Upload tasks and receipts are retained."
        case .offline: "Server unavailable. Saved automatic sync waits for a connection."
        case .checking: "Only queued items count toward remaining uploads."
        case .failed: "Review failed items and retry individually."
        case .off: "Automatic sync is paused. Enable it to back up device photos."
        case .finishing: "iOS may interrupt this transfer. Unconfirmed items are checked again."
        case .unconfirmed: "Some originals still need verification."
        case .review: "Check your backup settings and unresolved items."
        default: ""
        }
    }
}

struct GalleryUploadDashboard: View {
    let context: GalleryBackupContext
    let mode: GalleryUploadMode
    @Binding var automatic: Bool
    var limited = false
    var changingSync = false
    var awake = false
    var togglePause: (() -> Void)?
    var grant: (() -> Void)?
    @Environment(\.dismiss) private var dismiss
    @Environment(LibraryIndexController.self) private var index: LibraryIndexController?
    @State private var thumbnails = PhotoBackupQueueThumbnailLoader.production()

    private var backup: PhotoBackupController {
        context.backup
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 15) {
                if let index { OfflineLibrarySyncCard(index: index) }
                summary
                PhotoBackupQueuePanel(context: context, thumbnails: thumbnails)
                preferences
                Text("Photo filters do not affect backups.")
                    .font(.footnote).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
        }
        .background(Color(uiColor: .systemGroupedBackground))
        .navigationTitle("Library sync")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
    }

    private var summary: some View {
        VStack(alignment: .leading, spacing: 9) {
            if mode == .complete {
                GalleryUploadCompletionView(isComplete: true)
            } else {
                HStack {
                    Image(systemName: mode.symbol)
                        .foregroundStyle(mode == .failed || mode == .review ? Color.orange : Color.accentColor)
                        .font(.title3)
                    Text(L10n.string(mode.title)).font(.headline)
                    Spacer(minLength: 4)
                    if mode == .permission, let grant {
                        Button("Connect device photos", action: grant).adaptiveGlassButton()
                    } else if let togglePause, mode == .paused || (automatic && (mode == .running || mode == .checking || mode == .waiting)) {
                        Button(mode == .paused ? "Resume" : "Pause", action: togglePause)
                            .font(.subheadline).adaptiveGlassButton()
                            .disabled(changingSync || backup.configuringAutomatic)
                    }
                }
                if mode == .saving || mode == .checking {
                    if let fraction = backup.progressFraction, backup.preparingNativeSources || backup.preflighting {
                        ProgressView(value: fraction)
                    } else {
                        ProgressView().controlSize(.small)
                    }
                }
                if !mode.hint.isEmpty {
                    note(mode.hint)
                }
                if awake {
                    note("Screen stays awake during foreground backup. You can close this panel.")
                }
                if limited, mode != .permission {
                    note("Only authorized photos can be checked.")
                }
                if let issue = backup.syncIssue {
                    Text(issue).font(.footnote).foregroundStyle(.orange)
                }
            }
            Divider()
            Toggle("Automatically sync device photos", isOn: $automatic)
                .font(.subheadline)
                .disabled(changingSync || backup.configuringAutomatic || (backup.running && !automatic)
                    || (mode == .permission && !automatic))
        }
        .padding(14)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 16))
    }

    private func note(_ key: String) -> some View {
        Text(L10n.string(key)).font(.footnote).foregroundStyle(.secondary)
    }

    private var preferences: some View {
        VStack(spacing: 0) {
            NavigationLink {
                GalleryBackupSettings(context: context, awake: awake, automatic: automatic)
            } label: {
                HStack {
                    Label("Photo backup settings", systemImage: "slider.horizontal.3")
                    Spacer()
                    Text(L10n.string(automatic && backup.transferSettings.nativeBackgroundEnabled ? "Background allowed" : "Background off"))
                        .font(.caption).foregroundStyle(.secondary)
                    Image(systemName: "chevron.right").foregroundStyle(.tertiary).font(.caption)
                }
                .frame(minHeight: 46).contentShape(Rectangle())
            }
            .accessibilityIdentifier("gallery-backup-settings")
            if let index {
                Divider()
                NavigationLink {
                    GalleryIndexSummary(index: index)
                } label: {
                    HStack {
                        Label("Library index and cache", systemImage: "square.grid.2x2")
                        Spacer()
                        Image(systemName: "chevron.right").foregroundStyle(.tertiary).font(.caption)
                    }
                    .frame(minHeight: 46).contentShape(Rectangle())
                }
            }
        }
        .buttonStyle(.plain)
        .font(.subheadline)
        .padding(.horizontal, 14)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 16))
    }
}

private struct GalleryBackupSettings: View {
    let context: GalleryBackupContext
    let awake: Bool
    let automatic: Bool
    @State private var failedSave = false
    @State private var saving = false

    var body: some View {
        let backup = context.backup
        Form {
            if context.isCurrent {
                Section {
                    LabeledContent("Backup Source") { Text("Entire Photos Library") }
                    Toggle("Upload using Wi-Fi only", isOn: Binding(
                        get: { backup.transferSettings.wifiOnly == true },
                        set: { value in save { $0.wifiOnly = value } }
                    ))
                    Picker("Concurrent uploads", selection: Binding(
                        get: { backup.transferSettings.concurrentUploads },
                        set: { value in save { $0.concurrentUploads = value } }
                    )) {
                        ForEach(1 ... 4, id: \.self) { value in Text("\(value)").tag(value) }
                    }
                } footer: {
                    Text("Concurrency changes apply to the next upload run.")
                }
                Section {
                    LabeledContent("Keep screen awake during backup") {
                        Text(L10n.string(awake ? "Active now" : "When needed"))
                    }
                    Toggle("Allow background photo sync", isOn: Binding(
                        get: { backup.transferSettings.nativeBackgroundEnabled },
                        set: { value in save { $0.nativeBackgroundEnabled = value } }
                    ))
                    .disabled(!automatic)
                } header: {
                    Text("Display and background")
                } footer: {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("Closing the panel keeps foreground backup running. Auto-lock returns when all active tasks finish.")
                        Text("iOS decides when background work runs. Automatic sync and Photos access must remain enabled. Opening the app resumes waiting work; force quitting can prevent background sync.")
                        Text("Interrupted uploads are verified before retrying and may need to restart.")
                    }
                }
                if failedSave {
                    Text("Upload settings could not be saved. The previous settings are retained.").foregroundStyle(.orange)
                }
            }
        }
        .disabled(backup.savingTransferSettings || saving || context.controller.savedAccountScope != context.scope)
        .navigationTitle("Photo backup settings")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func save(_ change: (inout PhotoBackupTransferSettings) -> Void) {
        guard !saving, context.isCurrent, context.controller.savedAccountScope == context.scope else { return }
        var settings = context.backup.transferSettings
        change(&settings)
        let generation = context.controller.generation
        saving = true
        Task {
            defer { saving = false }
            guard context.isCurrent, context.controller.generation == generation else { return }
            await context.backup.setTransferSettings(settings, using: context.controller)
            guard context.isCurrent, context.controller.generation == generation else { return }
            failedSave = context.backup.transferSettings != settings
        }
    }
}

private struct OfflineLibrarySyncCard: View {
    let index: LibraryIndexController
    private var chinese: Bool { L10n.language.resolvedCode() == "zh-Hans" }

    var body: some View {
        let albums = index.albumIndex
        let collections = index.collections
        let busy = albums.isRunning || collections.isRunning || index.status == .indexing
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Label(chinese ? "Unimich 离线图库" : "Unimich offline library", systemImage: "internaldrive").font(.headline)
                Spacer()
                if busy { ProgressView().controlSize(.small) }
                Button(chinese ? "立即同步" : "Sync now") { index.syncBrowsingData() }
                    .buttonStyle(.borderedProminent).disabled(busy || !index.canSyncBrowsingData)
                    .accessibilityIdentifier("sync-browsing-data")
            }
            Group {
                LabeledContent(chinese ? "照片与视频" : "Photos and videos") { Text(index.indexedAssetCount, format: .number) }
                LabeledContent(chinese ? "相簿" : "Albums") { Text("\(albums.indexedAlbumCount) / \(albums.albumCount)") }
                if albums.pendingRules > 0 {
                    LabeledContent(chinese ? "待同步智能相簿" : "Pending smart albums") { Text(albums.pendingRules, format: .number) }
                }
                LabeledContent(chinese ? "人物、地图与探索" : "People, map and explore") {
                    Text("\(collections.indexedCardCount) / \(collections.cardCount ?? 0)")
                }
                LabeledContent(chinese ? "本地搜索" : "Local search") { Text((collections.localSearch?.status?.count ?? 0) + albums.sharedCount, format: .number) }
            }.font(.subheadline).monospacedDigit()
            if !index.canSyncBrowsingData {
                Text(chinese ? "当前离线，可浏览已同步的内容。" : "Offline. Synced content is available.").foregroundStyle(.secondary)
            } else if [index.status, albums.status, collections.status].contains(where: { if case .failed = $0 { true } else { false } }) {
                Text(chinese ? "部分索引未更新，已保留上次同步的内容。" : "Some indexes could not refresh. Previous data is available.").foregroundStyle(.orange)
            }
            Text(chinese ? "同步浏览信息，不上传照片。未缓存的照片和视频需要联网打开。" : "Syncs browsing data without uploading photos. Uncached media requires a connection.")
                .font(.footnote).foregroundStyle(.secondary)
        }
        .task(id: collections.localSearch.map(ObjectIdentifier.init)) {
            await collections.localSearch?.prepare(readOnly: true)
        }
        .padding().background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 18))
    }
}

private struct GalleryIndexSummary: View {
    let index: LibraryIndexController

    var body: some View {
        Form {
            Section("Index") {
                LabeledContent("Sync status", value: L10n.string(indexStatus))
                LabeledContent("Photos") { Text(index.indexedPhotoCount, format: .number) }
                LabeledContent("Videos") { Text(index.indexedVideoCount, format: .number) }
            }
            Section {
                LabeledContent("Sync status", value: L10n.string(cacheStatus))
                LabeledContent("Thumbnails") { Text(index.thumbnailWarmingThumbnailCount, format: .number) }
                LabeledContent("Metadata") { Text(index.thumbnailWarmingMetadataCount, format: .number) }
                LabeledContent("Places") { Text("\(index.placeProgress.resolved) / \(index.placeProgress.eligible)") }
            } header: {
                Text("Cache & Storage")
            } footer: {
                Text("These counts describe browsing data, not original uploads.")
            }
        }
        .navigationTitle("Library index and cache")
        .navigationBarTitleDisplayMode(.inline)
    }

    private var indexStatus: String {
        switch index.status {
        case .idle: "Waiting"
        case .indexing: "Indexing…"
        case .paused: "Paused"
        case .upToDate: "Up to date"
        case .failed: "Needs Review"
        }
    }

    private var cacheStatus: String {
        switch index.thumbnailWarmingStatus {
        case .off: "Off"
        case .waiting: "Waiting"
        case .warming: "Caching…"
        case .paused: "Paused"
        case .upToDate: "Up to date"
        case .failed: "Needs Review"
        }
    }
}

#if DEBUG
    /// 只替换数据源和写入回调，列表、状态卡、详情、设置使用产品视图。
    struct GalleryUploadUITestHost: View {
        static var isEnabled: Bool {
            ProcessInfo.processInfo.arguments.contains("-ui-testing-gallery-uploads")
        }

        @State private var backup = PhotoBackupController(authorizationStatus: { .denied }, observeAutomaticPhotos: false, scanSource: .nativeLibrary)
        @State private var controller = LibraryManagementController()
        @State private var presented = false
        @State private var paused = false
        @State private var automatic = true
        @State private var index = LibraryIndexController(source: PreviewTimelineReader())
        private let arguments = ProcessInfo.processInfo.arguments
        private let scope = MediaAccountScope(session: .init(apiURL: URL(string: "https://sync.invalid/api")!,
                                                             accessToken: "synthetic", userID: "sync-ui", userEmail: "synthetic@example.invalid", name: "Synthetic",
                                                             isAdmin: false, serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil)))

        private var complete: Bool {
            arguments.contains("-gallery-uploads-complete")
        }

        private var longQueue: Bool {
            arguments.contains("-gallery-uploads-long")
        }

        private var mode: GalleryUploadMode {
            if !automatic {
                return .off
            }
            if paused {
                return .paused
            }
            if complete {
                return .complete
            }
            if longQueue {
                return .running
            }
            if arguments.contains("-gallery-uploads-review") { return .review }
            return backup.queue.failed > 0 ? .failed : .waiting
        }

        var body: some View {
            NavigationStack {
                ScrollView {
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible()), count: 3)) {
                        ForEach(0 ..< 18) { _ in
                            ZStack {
                                LinearGradient(colors: [.mint.opacity(0.5), .blue.opacity(0.6)], startPoint: .topLeading, endPoint: .bottomTrailing)
                                Image(systemName: "mountain.2.fill").font(.largeTitle).foregroundStyle(.white)
                            }.aspectRatio(1, contentMode: .fit).clipShape(RoundedRectangle(cornerRadius: 8))
                        }
                    }.padding(12)
                }
                .navigationTitle("Photos")
                .toolbar {
                    ToolbarItem(placement: .topBarTrailing) {
                        HStack(spacing: 12) {
                            GallerySyncToolbarButton(busy: mode == .running, failed: backup.queue.failed > 0) { presented = true }
                            Button("Select") {}.adaptiveGlassButton().buttonBorderShape(.capsule)
                                .accessibilityIdentifier("timeline-select-toggle")
                        }
                    }
                    .adaptiveSharedBackgroundHidden()
                }
                .task {
                    guard backup.queue.accountScope == nil else { return }
                    var jobs = (0 ..< (longQueue ? 72 : 2)).map { number in
                        PhotoBackupJob(source: .init(localID: "synthetic-\(number)", modifiedAt: nil, kind: number % 3 == 1 ? .video : .photo))
                    }
                    if complete {
                        jobs = [jobs[0]]
                        try? jobs[0].begin()
                        try? jobs[0].exported()
                        try? jobs[0].recordPrimary(UUID(), duplicate: false)
                        try? jobs[0].confirmVerifiedReceipt()
                    } else if longQueue {
                        try? jobs[0].begin()
                        try? jobs[0].exported()
                    } else if arguments.contains("-gallery-uploads-review") {
                        jobs = [jobs[0]]
                        jobs[0].fail(.historyNeedsReview)
                    } else {
                        jobs[1].fail(.network)
                    }
                    backup.queue.restore(jobs, scope: scope)
                    presented = arguments.contains("-gallery-uploads-open")
                }
            }
            .gallerySyncPresentation(isPresented: $presented) {
                let context = GalleryBackupContext(controller: controller, backup: backup, scope: scope, retry: retry, fixture: true)
                NavigationStack {
                    if arguments.contains("-gallery-uploads-full") {
                        GalleryBackupList(context: context, failed: false, thumbnails: .init())
                    } else if arguments.contains("-gallery-uploads-settings") {
                        GalleryBackupSettings(context: context, awake: mode == .running, automatic: automatic)
                    } else {
                        GalleryUploadDashboard(context: context, mode: mode, automatic: $automatic, awake: mode == .running,
                                               togglePause: { paused.toggle() })
                    }
                }
                .environment(index)
                .presentationDragIndicator(.visible)
            }
        }

        private func retry(_ id: UUID) {
            var jobs = backup.queue.items.map(\.job)
            if let index = jobs.firstIndex(where: { $0.id == id }) {
                jobs[index] = PhotoBackupJob(source: jobs[index].source)
            }
            backup.queue.restore(jobs, scope: scope)
        }
    }
#endif
