import Photos
import SwiftUI

/// Opening this page observes saved jobs and requests small visible Photos previews.
/// The iCloud draft is edited here; starting originals and recovery remain explicit parent actions.
struct PhotoBackupQueueView: View {
    let controller: LibraryManagementController
    let backup: PhotoBackupController
    var retry: ((UUID) -> Void)?
    var cancel: ((UUID) -> Void)?
    @State private var thumbnails = PhotoBackupQueueThumbnailLoader.production()

    init(controller: LibraryManagementController, backup: PhotoBackupController,
         retry: ((UUID) -> Void)? = nil, cancel: ((UUID) -> Void)? = nil)
    {
        self.controller = controller; self.backup = backup; self.retry = retry; self.cancel = cancel
    }

    var body: some View {
        List {
            if let scope = backup.queue.accountScope, scope == controller.savedAccountScope {
                Section {
                    PhotoBackupQueueSummary(backup: backup, controller: controller)
                }
                if !backup.queue.failedItems.isEmpty {
                    Section {
                        NavigationLink {
                            List(backup.queue.failedItems) { item in
                                PhotoBackupQueueRow(item: item, scope: scope, controller: controller, backup: backup,
                                                    thumbnails: thumbnails, retry: retry, cancel: cancel)
                            }
                            .navigationTitle("Failed uploads")
                        } label: {
                            Label("Failed uploads: \(backup.queue.failed)", systemImage: "exclamationmark.icloud")
                                .foregroundStyle(.orange)
                        }
                    }
                }
                if !backup.queue.activeItems.isEmpty {
                    Section("Uploading now") {
                        ForEach(backup.queue.activeItems) { item in
                            PhotoBackupQueueRow(item: item, scope: scope, controller: controller, backup: backup,
                                                thumbnails: thumbnails, retry: retry, cancel: cancel)
                        }
                    }
                }
                Section {
                    ForEach(backup.queue.waitingItems) { item in
                        PhotoBackupQueueRow(item: item, scope: scope, controller: controller, backup: backup,
                                            thumbnails: thumbnails, retry: retry, cancel: cancel)
                    }
                    .onMove { from, destination in
                        var ids = backup.queue.waitingIDsInOrder
                        ids.move(fromOffsets: from, toOffset: destination)
                        Task { await backup.reorderWaiting(ids, using: controller) }
                    }
                    if backup.queue.pending == 0 {
                        Label("No waiting uploads", systemImage: "checkmark.icloud")
                    }
                } header: {
                    Text("Waiting uploads")
                } footer: {
                    Text("Use Edit to drag waiting items into upload order. Files already uploading finish in place. Failed items require a separate retry and duplicate check.")
                }
            } else {
                ProgressView("Loading Backup Queue")
            }
        }
        .navigationTitle("Upload queue")
        .toolbar { EditButton() }
        .task(id: backup.queue.accountScope) { await backup.loadQueueSizes() }
        .accessibilityIdentifier("photo-backup-queue")
    }
}

/// Status changes invalidate this small section instead of rebuilding the queue's row hierarchy.
private struct PhotoBackupQueueSummary: View {
    let backup: PhotoBackupController
    let controller: LibraryManagementController

    var body: some View {
        @Bindable var settings = backup
        VStack(alignment: .leading, spacing: 10) {
            Text(backup.status).font(.headline)
            Text(backup.continuityStatus).font(.footnote).foregroundStyle(.secondary)
            Toggle("iCloud Original Downloads", isOn: $settings.allowCloud)
                .disabled(backup.running || backup.configuringAutomatic)
                .accessibilityIdentifier("backup-queue-allow-icloud-originals")
            Toggle("Upload using Wi-Fi only", isOn: Binding(
                get: { backup.transferSettings.wifiOnly == true },
                set: { value in
                    var settings = backup.transferSettings; settings.wifiOnly = value
                    Task { await backup.setTransferSettings(settings, using: controller) }
                }
            ))
            .disabled(backup.savingTransferSettings)
            .accessibilityIdentifier("backup-wifi-only")
            if backup.waitingForUploadWiFi {
                Label("Waiting for Wi-Fi", systemImage: "wifi.exclamationmark").foregroundStyle(.secondary)
            }
            Text("Cellular uploads are blocked when enabled. Waiting tasks resume on Wi-Fi with automatic sync enabled.")
                .font(.caption).foregroundStyle(.secondary)
            Picker("Concurrent uploads", selection: Binding(
                get: { backup.transferSettings.concurrentUploads },
                set: { value in
                    var settings = backup.transferSettings; settings.concurrentUploads = value
                    Task { await backup.setTransferSettings(settings, using: controller) }
                }
            )) {
                ForEach(1 ... 4, id: \.self) { value in Text("\(value)").tag(value) }
            }
            .disabled(backup.savingTransferSettings)
            Text("Concurrency changes apply to the next upload run.")
                .font(.caption).foregroundStyle(.secondary)
            if backup.usesNativeLibrarySource {
                Toggle("Allow background photo sync", isOn: Binding(
                    get: { backup.transferSettings.nativeBackgroundEnabled },
                    set: { value in
                        var settings = backup.transferSettings; settings.nativeBackgroundEnabled = value
                        Task { await backup.setTransferSettings(settings, using: controller) }
                    }
                ))
                .disabled(backup.savingTransferSettings || !backup.nativeForegroundBackupEnabled)
                Text("iOS decides when background work runs. Automatic sync and Photos access must remain enabled. Opening the app resumes waiting work; force quitting can prevent background sync.")
                    .font(.caption).foregroundStyle(.secondary)
            }
            let rows = backup.queue.activeItems + backup.queue.waitingItems
            let known = rows.compactMap(\.originalBytes)
            LabeledContent("Waiting originals size", value: ByteCountFormatter.string(fromByteCount: known.reduce(0, +), countStyle: .file))
            if known.count < rows.count {
                Text("Size unavailable for \(rows.count - known.count) items; originals are not downloaded to calculate size.")
                    .font(.caption).foregroundStyle(.secondary)
            }
            if backup.running || backup.automaticRunning {
                Button("Pause uploads") { Task { await backup.stopManually(using: controller) } }
            } else if backup.queue.pending > 0 {
                Button("Resume waiting uploads") {
                    if backup.usesNativeLibrarySource {
                        Task { _ = await backup.startNativeForegroundBackup(using: controller) }
                    } else {
                        _ = backup.resumeUnattempted(using: controller)
                    }
                }.disabled(controller.client == nil || backup.configuringAutomatic)
            }
            PhotoBackupQueueProgress(backup: backup)
            HStack(alignment: .top) {
                count("Total", backup.queue.total)
                Spacer(minLength: 8)
                count("Pending", backup.queue.pending)
                Spacer(minLength: 8)
                count("Completed", backup.queue.completed)
                Spacer(minLength: 8)
                count("Needs Review", backup.queue.failed)
            }
        }
        .padding(.vertical, 4)
        .accessibilityIdentifier("photo-backup-queue-summary")
    }

    private func count(_ title: String, _ value: Int) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(value, format: .number).font(.headline).monospacedDigit()
            Text(L10n.string(title)).font(.caption).foregroundStyle(.secondary)
        }
    }
}

/// Counts represent the current metadata phase or completed logical tasks, never uploaded bytes.
struct PhotoBackupQueueProgress: View {
    let backup: PhotoBackupController

    var body: some View {
        if backup.preparingNativeSources {
            LabeledContent("Current Stage") { Text("Scanning Photos Library") }
            if backup.nativeScanTotal > 0 {
                ProgressView(value: Double(min(backup.nativeScanDone, backup.nativeScanTotal)), total: Double(backup.nativeScanTotal))
                Text("\(backup.nativeScanDone.formatted()) / \(backup.nativeScanTotal.formatted())")
                    .font(.caption).monospacedDigit()
                    .accessibilityIdentifier("backup-native-scan-progress")
            } else {
                ProgressView("Scanning Photos Library")
            }
        } else if backup.preflighting {
            LabeledContent("Current Stage") { Text("Checking Server Matches") }
            if backup.phaseTotal > 0 {
                ProgressView(value: Double(min(backup.phaseDone, backup.phaseTotal)), total: Double(backup.phaseTotal))
                Text("\(backup.phaseDone.formatted()) / \(backup.phaseTotal.formatted())")
                    .font(.caption).monospacedDigit()
            } else {
                ProgressView("Checking Server Matches")
            }
        } else if let stage = backup.queue.currentStage {
            LabeledContent("Current Stage") { Text(photoBackupQueueStageTitle(stage)) }
            if backup.running, let fraction = backup.progressFraction {
                ProgressView(value: fraction, total: 1)
            }
        } else if backup.running || backup.configuringAutomatic {
            ProgressView("Preparing Backup")
        }
    }
}

struct PhotoBackupQueueRow: View {
    let item: PhotoBackupQueueItem
    let scope: MediaAccountScope
    let controller: LibraryManagementController
    let backup: PhotoBackupController
    let thumbnails: PhotoBackupQueueThumbnailLoader
    let retry: ((UUID) -> Void)?
    let cancel: ((UUID) -> Void)?

    var compact = false

    var body: some View {
        let job = item.job
        let layout = compact ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10)) : AnyLayout(HStackLayout(alignment: .center, spacing: 12))
        layout {
            PhotoBackupQueueThumbnail(source: job.source, scope: scope, controller: controller, loader: thumbnails)
            VStack(alignment: .leading, spacing: 5) {
                Text(photoBackupQueueKindTitle(job.source.kind)).font(.subheadline.weight(.semibold))
                HStack(spacing: 6) {
                    if job.stage.isInFlight {
                        ProgressView().controlSize(.mini)
                    }
                    Text(job.stage == .completed && (job.primaryWasDuplicate || (job.rawReceipt?.duplicate == true && job.jpegReceipt?.duplicate == true)) ? L10n.string("Matched on Server") : photoBackupQueueStageTitle(job.stage)).font(.footnote)
                        .foregroundStyle(job.stage == .failed ? Color.orange : .secondary)
                }
                if let bytes = item.originalBytes {
                    Text(ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file))
                        .font(.caption).foregroundStyle(.secondary)
                } else {
                    Text("Size unavailable").font(.caption).foregroundStyle(.secondary)
                }
                if job.stage.isInFlight, let value = item.transfer, value.expected > 0 {
                    ProgressView(value: Double(min(value.sent, value.expected)), total: Double(value.expected))
                    Text("\(ByteCountFormatter.string(fromByteCount: value.sent, countStyle: .file)) / \(ByteCountFormatter.string(fromByteCount: value.expected, countStyle: .file))")
                        .font(.caption).monospacedDigit()
                    Text("Current file transfer; server verification follows.").font(.caption2).foregroundStyle(.secondary)
                }
                if let message = job.displayFailureMessage {
                    Text(L10n.string(message)).font(.caption).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if !compact {
                Spacer(minLength: 0)
            }
            if job.stage == .failed, let retry {
                Button("Retry") { retry(job.id) }.buttonStyle(.bordered).disabled(actionsDisabled)
            }
            if job.stage == .completed || job.stage == .existing {
                Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
            }
        }
        .padding(.vertical, 3)
        .accessibilityIdentifier("photo-backup-queue-item-\(item.id)")
        .contextMenu {
            if [.queued, .paused, .failed].contains(job.stage) {
                if let retry {
                    Button("Retry This Item") { retry(job.id) }
                        .disabled(actionsDisabled)
                }
                if let cancel {
                    Button("Cancel Task", role: .destructive) { cancel(job.id) }
                        .disabled(actionsDisabled)
                }
            }
        }
    }

    private var actionsDisabled: Bool {
        backup.running || backup.configuringAutomatic || backup.requiresSelectionScan || controller.busy
    }
}

private func photoBackupQueueKindTitle(_ kind: PhotoBackupSource.Kind) -> String {
    switch kind {
    case .photo: L10n.string("Photo")
    case .video: L10n.string("Video")
    case .livePhoto: L10n.string("Live Photo")
    case .rawJPEG: L10n.string("RAW + JPEG")
    }
}

private func photoBackupQueueStageTitle(_ stage: PhotoBackupJob.Stage) -> String {
    switch stage {
    case .queued: L10n.string("Waiting for Duplicate Check")
    case .exporting: L10n.string("Preparing Original")
    case .uploadingMotion: L10n.string("Uploading Live Photo Video")
    case .uploadingPrimary: L10n.string("Checking or Uploading Original")
    case .verifying: L10n.string("Verifying")
    case .paused: L10n.string("Paused")
    case .failed: L10n.string("Needs Review")
    case .cancelled: L10n.string("Cancelled")
    case .completed: L10n.string("Uploaded")
    case .existing: L10n.string("Matched on Server")
    }
}

/// 两列直接呈现持久任务；左侧包含执行中任务，失败项保留单独重试入口。
struct PhotoBackupQueueColumns: View {
    let controller: LibraryManagementController
    let backup: PhotoBackupController
    let scope: MediaAccountScope
    var retry: ((UUID) -> Void)?
    var cancel: ((UUID) -> Void)?
    @State private var thumbnails = PhotoBackupQueueThumbnailLoader.production()

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            column(title: "Waiting uploads", symbol: "icloud.and.arrow.up",
                   items: backup.queue.activeItems + backup.queue.waitingItems, failed: false)
            column(title: "Failed uploads", symbol: "exclamationmark.icloud",
                   items: backup.queue.failedItems, failed: true)
        }
        .accessibilityIdentifier("gallery-upload-columns")
        .task(id: backup.queue.accountScope) {
            let authorization = PHPhotoLibrary.authorizationStatus(for: .readWrite)
            guard controller.savedAccountScope == scope,
                  authorization == .authorized || authorization == .limited else { return }
            await backup.loadQueueSizes()
        }
    }

    private func column(title: String, symbol: String, items: [PhotoBackupQueueItem], failed: Bool) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            Label(L10n.string(title), systemImage: symbol)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(failed ? Color.orange : .primary)
            if items.isEmpty {
                Text(L10n.string(failed ? "No failed uploads" : "No waiting uploads"))
                    .font(.footnote).foregroundStyle(.secondary)
            }
            LazyVStack(alignment: .leading, spacing: 12) {
                ForEach(items) { item in
                    PhotoBackupQueueRow(item: item, scope: scope, controller: controller, backup: backup,
                                        thumbnails: thumbnails, retry: retry, cancel: cancel, compact: true)
                    Divider()
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .padding(12)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 16))
        .accessibilityIdentifier(failed ? "gallery-failed-uploads" : "gallery-waiting-uploads")
    }
}
