import Photos
import SwiftUI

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
                Text("\(counts["pending", default: 0] + counts["paused", default: 0]) waiting · \(counts["uploading", default: 0]) syncing · \(counts["failed", default: 0]) failed")
                    .lineLimit(1)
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
                    if changingSync || media.photoBackups.preparingNativeSources {
                        ProgressView("Preparing device sync")
                        if media.photoBackups.nativeScanTotal > 0 {
                            Text("\(media.photoBackups.nativeScanDone) / \(media.photoBackups.nativeScanTotal)")
                                .font(.caption).monospacedDigit()
                        }
                    }
                    if media.management.client == nil {
                        Text("Server unavailable. Saved automatic sync waits for a connection.")
                            .font(.footnote).foregroundStyle(.secondary)
                    }
                    Text("The switch is saved first. Initial Photos preparation continues asynchronously while Remmich is in the foreground.")
                        .font(.footnote).foregroundStyle(.secondary)
                    LabeledContent("Waiting to sync", value: "\(counts["pending", default: 0] + counts["paused", default: 0])")
                    LabeledContent("Sync failed", value: "\(counts["failed", default: 0])")
                    LabeledContent("Syncing", value: "\(counts["uploading", default: 0])")
                    LabeledContent("Synced", value: "\(counts["synced", default: 0])")
                    LabeledContent("In Immich; backup not confirmed", value: "\(counts["linked", default: 0])")
                    if media.galleryActiveUploadID != nil, let stage = media.photoBackups.queue.currentStage {
                        Label(L10n.string(GallerySyncState.uploading(stage).title), systemImage: "arrow.triangle.2.circlepath")
                        ProgressView()
                    }
                    Text(media.photoBackups.status).font(.footnote).foregroundStyle(.secondary)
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
