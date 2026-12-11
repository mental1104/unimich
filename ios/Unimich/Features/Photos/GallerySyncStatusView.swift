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
                    .disabled(media.management.client == nil || media.photoBackups.running || media.photoBackups.automaticRunning)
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

/// 主图库的同步入口。读权限与上传开关分离，未授权时只在用户点击后请求 PhotoKit。
struct GallerySyncSummaryView: View {
    @Environment(\.openURL) private var openURL
    let media: MediaLibraryController
    @State private var showsSync = false
    @State private var changingSync = false

    var body: some View {
        GallerySyncToolbarButton { showsSync = true }
            .sheet(isPresented: $showsSync) {
                NavigationStack {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 18) {
                            if media.deviceGallery.library.state == .permission {
                                Button("Connect device photos") { Task { await media.deviceGallery.library.requestAccess() } }
                            } else if media.deviceGallery.library.state == .denied {
                                Button("Allow Photos access") {
                                    if let url = URL(string: UIApplication.openSettingsURLString) {
                                        openURL(url)
                                    }
                                }
                            }
                            Toggle("Automatically sync device photos", isOn: Binding(
                                get: { media.photoBackups.nativeForegroundBackupEnabled },
                                set: { enabled in Task { await setSyncEnabled(enabled) } }
                            ))
                            .disabled(changingSync || media.photoBackups.configuringAutomatic
                                || (media.photoBackups.running && !media.photoBackups.nativeForegroundBackupEnabled))
                            if changingSync {
                                ProgressView("Saving sync settings")
                            } else if media.photoBackups.preparingNativeSources {
                                ProgressView(L10n.string(media.photoBackups.nativePreparationTitle))
                            } else if media.photoBackups.preflighting {
                                ProgressView("Checking existing backups")
                            }
                            if !media.photoBackups.nativeForegroundBackupEnabled {
                                Text("Automatic sync is paused. Enable it to back up device photos.")
                                    .font(.footnote).foregroundStyle(.secondary)
                            } else if media.photoBackups.waitingForUploadWiFi {
                                Text("Waiting for Wi-Fi. Upload tasks and receipts are retained.")
                                    .font(.footnote).foregroundStyle(.secondary)
                            } else if media.management.client == nil {
                                Text("Server unavailable. Saved automatic sync waits for a connection.")
                                    .font(.footnote).foregroundStyle(.secondary)
                            }
                            Text("Keep Unimich in the foreground while backing up device photos.")
                                .font(.footnote).foregroundStyle(.secondary)
                            if let issue = media.photoBackups.syncIssue {
                                Text(issue).font(.footnote).foregroundStyle(.orange)
                            }
                            GalleryUploadCompletionView(isComplete: uploadsComplete)
                            if let scope = media.photoBackups.queue.accountScope, scope == media.scope {
                                PhotoBackupQueueColumns(controller: media.management, backup: media.photoBackups, scope: scope,
                                                        retry: { id in _ = media.photoBackups.resume(using: media.management, jobID: id) },
                                                        cancel: { id in media.photoBackups.cancelJob(id, using: media.management) })
                            } else {
                                ProgressView("Loading Backup Queue")
                            }
                        }
                        .padding()
                    }
                    .navigationTitle("Library sync")
                    .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { showsSync = false } } }
                    .task(id: media.scope) {
                        if media.photoBackups.queue.accountScope != media.scope {
                            await media.photoBackups.load(using: media.management)
                        }
                    }
                }
            }
    }

    private var uploadsComplete: Bool {
        let backup = media.photoBackups
        return GalleryUploadCompletion.isComplete(
            counts: media.gallerySyncCounts,
            hasConfirmedUploads: backup.queue.completed > 0,
            hasOutstandingJobs: backup.queue.pending > 0 || backup.queue.failed > 0 || backup.queue.activeCount > 0,
            isChecking: changingSync || backup.preparingNativeSources || backup.preflighting
                || backup.configuringAutomatic || backup.running || backup.automaticRunning
                || backup.requiresSelectionScan || backup.deferredNativeCount > 0 || backup.review > 0,
            isAvailable: backup.queue.accountScope == media.scope && media.activeAPIURL != nil
                && backup.syncIssue == nil && media.deviceGallery.library.state == .ready
        )
    }

    /// enabled 来自用户开关；首次开启先准备当前授权目录，再由原控制器保存同意并调度上传。
    private func setSyncEnabled(_ enabled: Bool) async {
        guard !changingSync else { return }
        changingSync = true
        defer { changingSync = false }
        let owner = media.scope, epoch = media.management.generation
        if media.photoBackups.queue.accountScope != owner {
            await media.photoBackups.load(using: media.management)
        }
        guard media.scope == owner, media.management.generation == epoch else { return }
        await media.photoBackups.setNativeForegroundBackupEnabled(enabled, using: media.management)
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

#if DEBUG
    /// 无账号和网络写入的合成验收宿主，复用产品队列列、任务行和完成动效。
    struct GalleryUploadUITestHost: View {
        @State private var backup = PhotoBackupController()
        @State private var controller = LibraryManagementController()
        @State private var presented = false
        private let complete = ProcessInfo.processInfo.arguments.contains("-gallery-uploads-complete")
        private let scope = MediaAccountScope(session: .init(apiURL: URL(string: "https://sync.invalid/api")!,
                                                             accessToken: "synthetic", userID: "sync-ui", userEmail: "synthetic@example.invalid", name: "Synthetic",
                                                             isAdmin: false, serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil)))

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
                            GallerySyncToolbarButton { presented = true }
                            Button("Select") {}.buttonStyle(.glass).buttonBorderShape(.capsule)
                                .accessibilityIdentifier("timeline-select-toggle")
                        }
                    }
                    .sharedBackgroundVisibility(.hidden)
                }
                .sheet(isPresented: $presented) {
                    NavigationStack {
                        ScrollView {
                            VStack(alignment: .leading, spacing: 18) {
                                Toggle("Automatically sync device photos", isOn: .constant(true))
                                GalleryUploadCompletionView(isComplete: complete)
                                PhotoBackupQueueColumns(controller: controller, backup: backup, scope: scope,
                                                        retry: { id in
                                                            var jobs = backup.queue.items.map(\.job)
                                                            if let index = jobs.firstIndex(where: { $0.id == id }) {
                                                                jobs[index] = PhotoBackupJob(source: jobs[index].source)
                                                            }
                                                            backup.queue.restore(jobs, scope: scope)
                                                        })
                            }.padding()
                        }
                        .navigationTitle("Library sync")
                        .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { presented = false } } }
                    }
                }
                .task {
                    var pending = PhotoBackupJob(source: .init(localID: "synthetic-waiting", modifiedAt: nil, kind: .photo))
                    var failed = PhotoBackupJob(source: .init(localID: "synthetic-failed", modifiedAt: nil, kind: .video))
                    if complete {
                        try? pending.confirmExistingMatch()
                        backup.queue.restore([pending], scope: scope)
                    } else {
                        failed.fail(.network)
                        backup.queue.restore([pending, failed], scope: scope)
                    }
                }
            }
        }
    }
#endif

struct GallerySyncToolbarButton: View {
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: "arrow.triangle.2.circlepath")
                .font(.body.weight(.semibold))
                .frame(minWidth: 44, minHeight: 44)
        }
        .buttonStyle(.glass).buttonBorderShape(.circle)
        .accessibilityLabel("Library sync")
        .accessibilityIdentifier("gallery-library-sync")
    }
}
