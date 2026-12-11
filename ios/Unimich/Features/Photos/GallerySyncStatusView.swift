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
        let counts = media.gallerySyncCounts
        HStack(spacing: 10) {
            if media.deviceGallery.library.state == .permission {
                Button("Connect device photos") { Task { await media.deviceGallery.library.requestAccess() } }
            } else if media.deviceGallery.library.state == .denied {
                Button("Allow Photos access") {
                    if let url = URL(string: UIApplication.openSettingsURLString) {
                        openURL(url)
                    }
                }
            } else {
                Image(systemName: media.photoBackups.nativeForegroundBackupEnabled ? "icloud" : "pause.circle")
                if media.activeAPIURL == nil {
                    Text("Not connected — showing last confirmed photo status").lineLimit(2)
                } else {
                    Text("\(counts["pending", default: 0]) waiting · \(counts["uploading", default: 0]) syncing · \(counts["paused", default: 0]) paused · \(counts["failed", default: 0]) failed")
                        .lineLimit(2)
                }
            }
            Spacer(minLength: 8)
            Button {
                showsSync = true
            } label: {
                Label("Library sync", systemImage: "arrow.triangle.2.circlepath")
            }
            .accessibilityIdentifier("gallery-library-sync")
        }
        .font(.caption)
        .padding(.horizontal, 16).padding(.vertical, 8)
        .background(.regularMaterial)
        .sheet(isPresented: $showsSync) {
            NavigationStack {
                VStack(alignment: .leading, spacing: 18) {
                    let counts = media.gallerySyncCounts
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
                    LabeledContent("Waiting to sync", value: "\(counts["pending", default: 0])")
                    LabeledContent("Sync paused", value: "\(counts["paused", default: 0])")
                    LabeledContent("Sync failed", value: "\(counts["failed", default: 0])")
                    LabeledContent("Syncing", value: "\(counts["uploading", default: 0])")
                    LabeledContent("Synced", value: "\(counts["synced", default: 0])")
                    LabeledContent("In Immich; backup not confirmed", value: "\(counts["linked", default: 0])")
                    if media.galleryActiveUploadID != nil, let stage = media.photoBackups.queue.currentStage {
                        Label(L10n.string(GallerySyncState.uploading(stage).title), systemImage: "arrow.triangle.2.circlepath")
                        ProgressView()
                    }
                    NavigationLink("Upload queue") {
                        PhotoBackupQueueView(controller: media.management, backup: media.photoBackups,
                                             retry: { id in _ = media.photoBackups.resume(using: media.management, jobID: id) },
                                             cancel: { id in media.photoBackups.cancelJob(id, using: media.management) })
                    }
                    Spacer()
                }
                .padding()
                .navigationTitle("Library sync")
                .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { showsSync = false } } }
            }
        }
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
