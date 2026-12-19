import SwiftUI

/// 这里只借用管理控制器与备份队列。页面退出不停止自动同步，换号后详情和操作立即失效。
struct GalleryBackupContext {
    let controller: LibraryManagementController
    let backup: PhotoBackupController
    let scope: MediaAccountScope
    let retry: (UUID) -> Void
    var cancel: ((UUID) -> Void)?

    #if DEBUG
        var fixture = false
    #endif

    var isCurrent: Bool {
        guard backup.queue.accountScope == scope else { return false }
        #if DEBUG
            if fixture {
                return true
            }
        #endif
        return controller.savedAccountScope == scope
    }

    var canEdit: Bool {
        guard isCurrent else { return false }
        #if DEBUG
            if fixture {
                return true
            }
        #endif
        return controller.client != nil && !controller.busy && !backup.running && !backup.automaticRunning
            && !backup.configuringAutomatic && !backup.requiresSelectionScan && !backup.foregroundQueuePaused
    }
}

struct PhotoBackupQueuePanel: View {
    let context: GalleryBackupContext
    let thumbnails: PhotoBackupQueueThumbnailLoader
    private let limit = 5

    var body: some View {
        section(.failed)
        section(.all)
    }

    @ViewBuilder private func section(_ group: PhotoBackupQueuePresentation.Group) -> some View {
        let queue = context.backup.queue
        let failed = group == .failed
        let count = queue.count(in: group)
        let ids = queue.orderedIDs(in: group, limit: limit)
        let onlyDeleted = failed && count == ids.count && ids.allSatisfy { queue.item(id: $0, scope: context.scope)?.job.failure == .serverDeleted }
        if count > 0 {
            VStack(alignment: .leading, spacing: 7) {
                HStack {
                    if onlyDeleted {
                        Image(systemName: "icloud.slash")
                        Text("Deleted on server")
                    } else if failed {
                        Image(systemName: "exclamationmark.icloud")
                        Text("Failed uploads")
                    } else {
                        Text("Upload queue")
                    }
                    Spacer(minLength: 4)
                    if failed {
                        Text(count, format: .number).monospacedDigit()
                    } else {
                        Text("Active \(queue.activeCount) · Waiting \(queue.count(in: .waiting))")
                            .font(.caption).monospacedDigit()
                    }
                }
                .font(.subheadline.weight(.medium))
                .foregroundStyle(failed && !onlyDeleted ? Color.red : Color.secondary)
                .padding(.horizontal, 4)
                VStack(spacing: 0) {
                    ForEach(Array(ids.enumerated()), id: \.element) { offset, id in
                        if offset > 0 {
                            Divider().padding(.leading, 66)
                        }
                        GalleryBackupRow(context: context, id: id, ordinal: offset + 1, thumbnails: thumbnails)
                            .padding(.horizontal, 12)
                    }
                    if count > ids.count {
                        Divider()
                        NavigationLink {
                            GalleryBackupList(context: context, failed: failed, thumbnails: thumbnails)
                        } label: {
                            HStack(spacing: 6) {
                                Text("\(count - ids.count) more").foregroundStyle(.secondary)
                                Spacer()
                                Text("View all \(count)").fontWeight(.semibold).foregroundStyle(Color.accentColor)
                                Image(systemName: "chevron.right").font(.caption).foregroundStyle(Color.accentColor)
                            }
                            .font(.subheadline).frame(minHeight: 44).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .padding(.horizontal, 12)
                        .accessibilityIdentifier(failed ? "gallery-all-failures" : "gallery-all-uploads")
                    }
                }
                .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 16))
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier(failed ? "gallery-failed-uploads" : "gallery-waiting-uploads")
        }
    }
}

struct GalleryBackupList: View {
    typealias Group = PhotoBackupQueuePresentation.Group
    let context: GalleryBackupContext
    let failed: Bool
    let thumbnails: PhotoBackupQueueThumbnailLoader
    @State private var filter: Group = .all
    @State private var lastVisible = false

    var body: some View {
        let queue = context.backup.queue
        let ids = context.isCurrent ? queue.orderedIDs(in: failed ? .failed : filter) : []
        ScrollViewReader { proxy in
            VStack(spacing: 0) {
                if !failed, context.isCurrent {
                    Picker("Upload queue", selection: $filter) {
                        Text("All \(queue.count(in: .all))").tag(Group.all)
                        Text("Active \(queue.activeCount)").tag(Group.active)
                        Text("Waiting \(queue.count(in: .waiting))").tag(Group.waiting)
                    }
                    .pickerStyle(.segmented)
                    .padding(.top, 6)
                    .accessibilityIdentifier("gallery-upload-filter")
                }
                if let first = ids.first, let last = ids.last {
                    HStack {
                        Text("\(ids.count) items").font(.footnote).foregroundStyle(.secondary)
                        Spacer()
                        if ids.count > 5 {
                            Button(L10n.string(lastVisible ? "Back to top" : "Go to end")) {
                                proxy.scrollTo(lastVisible ? first : last, anchor: lastVisible ? .top : .bottom)
                            }
                            .font(.subheadline)
                            .accessibilityIdentifier("gallery-queue-jump")
                        }
                    }
                    .frame(minHeight: 44)
                    ScrollView {
                        LazyVStack(spacing: 0) {
                            ForEach(Array(ids.enumerated()), id: \.element) { offset, id in
                                GalleryBackupRow(context: context, id: id, ordinal: offset + 1, thumbnails: thumbnails)
                                    .padding(.horizontal, 12)
                                    .overlay(alignment: .bottom) {
                                        if id != last {
                                            Divider().padding(.leading, 66)
                                        }
                                    }
                                    .id(id)
                                    .onAppear {
                                        if id == last {
                                            lastVisible = true
                                        }
                                    }
                                    .onDisappear {
                                        if id == last {
                                            lastVisible = false
                                        }
                                    }
                            }
                        }
                        .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 16))
                        .padding(.bottom)
                    }
                    .id(filter)
                    .onChange(of: filter) { lastVisible = false }
                } else {
                    ContentUnavailableView(failed ? "No failed uploads" : "No matching tasks", systemImage: "tray")
                }
            }
            .padding(.horizontal, 16)
        }
        .background(Color(uiColor: .systemGroupedBackground))
        .navigationTitle(L10n.string(failed ? "Failed uploads" : "Upload queue"))
        .navigationBarTitleDisplayMode(.inline)
    }
}

private struct DeletedBackupButton: View {
    let context: GalleryBackupContext
    let id: UUID
    @State private var confirming = false

    var body: some View {
        Button("Re-upload") { confirming = true }
            .disabled(!context.canEdit)
            .confirmationDialog("Re-upload this deleted item?", isPresented: $confirming, titleVisibility: .visible) {
                Button("Re-upload once") {
                    guard context.canEdit else { return }
                    context.backup.reuploadDeleted(using: context.controller, jobID: id)
                }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("Only this item is authorized once. If it is still in Trash, restore it on the server first.")
            }
    }
}

private struct GalleryBackupRow: View {
    let context: GalleryBackupContext
    let id: UUID
    let ordinal: Int
    let thumbnails: PhotoBackupQueueThumbnailLoader

    var body: some View {
        if context.isCurrent, let item = context.backup.queue.item(id: id, scope: context.scope) {
            let job = item.job
            HStack(spacing: 6) {
                NavigationLink {
                    GalleryBackupDetail(context: context, id: id, thumbnails: thumbnails)
                } label: {
                    HStack(spacing: 10) {
                        GalleryBackupThumbnail(context: context, source: job.source, thumbnails: thumbnails, side: 42)
                        VStack(alignment: .leading, spacing: 3) {
                            Text("\(photoBackupQueueKindTitle(job.source.kind)) \(ordinal.formatted())")
                                .font(.subheadline.weight(.semibold)).lineLimit(2)
                            if let reason = job.displayFailureMessage, job.stage == .failed {
                                Text(L10n.string(reason)).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                            }
                            if job.stage.isInFlight, let transfer = item.transfer, transfer.expected > 0 {
                                ProgressView(value: Double(min(transfer.sent, transfer.expected)), total: Double(transfer.expected))
                                    .controlSize(.small)
                            }
                        }
                        Spacer(minLength: 0)
                        if job.stage != .failed {
                            if job.stage.isInFlight {
                                ProgressView().controlSize(.mini)
                            }
                            Text(rowStatus(job))
                                .font(.footnote).lineLimit(2)
                                .foregroundStyle(job.stage.isInFlight ? Color.accentColor : .secondary)
                                .layoutPriority(1)
                            Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                        }
                    }
                    .frame(minHeight: 56)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("gallery-backup-item-\(ordinal)")
                if job.failure == .serverDeleted {
                    DeletedBackupButton(context: context, id: id).font(.subheadline.weight(.medium)).adaptiveGlassButton()
                } else if job.stage == .failed {
                    Button("Retry") {
                        if context.canEdit {
                            context.retry(id)
                        }
                    }
                    .font(.subheadline.weight(.medium)).adaptiveGlassButton()
                    .disabled(!context.canEdit)
                }
            }
        }
    }

    private func rowStatus(_ job: PhotoBackupJob) -> String {
        if context.backup.foregroundQueuePaused, !job.stage.isInFlight {
            return L10n.string("Paused")
        }
        if job.stage == .paused, job.failure == .interrupted {
            return L10n.string("Awaiting verification")
        }
        if job.stage == .queued || job.stage == .paused {
            return L10n.string("Waiting uploads")
        }
        return photoBackupQueueStageTitle(job.stage)
    }
}

private struct GalleryBackupThumbnail: View {
    let context: GalleryBackupContext
    let source: PhotoBackupSource
    let thumbnails: PhotoBackupQueueThumbnailLoader
    let side: CGFloat

    var body: some View {
        #if DEBUG
            if context.fixture {
                let colors: [Color] = [.teal, .indigo, .pink, .green, .orange]
                let offset = Int(source.localID.split(separator: "-").last ?? "") ?? 0
                let icon = source.kind == .video ? "video.fill" : offset.isMultiple(of: 2) ? "mountain.2.fill" : "sailboat.fill"
                Image(systemName: icon).font(.title3).foregroundStyle(.white)
                    .frame(width: side, height: side)
                    .background(colors[offset % colors.count].gradient, in: RoundedRectangle(cornerRadius: 9))
            } else {
                preview
            }
        #else
            preview
        #endif
    }

    private var preview: some View {
        PhotoBackupQueueThumbnail(source: source, scope: context.scope, controller: context.controller, loader: thumbnails, side: side)
    }
}

private struct GalleryBackupDetail: View {
    let context: GalleryBackupContext
    let id: UUID
    let thumbnails: PhotoBackupQueueThumbnailLoader
    @State private var confirmCancellation = false

    var body: some View {
        let queue = context.backup.queue
        Form {
            if context.isCurrent, let item = queue.item(id: id, scope: context.scope) {
                let job = item.job
                Section {
                    HStack {
                        GalleryBackupThumbnail(context: context, source: job.source, thumbnails: thumbnails, side: 76)
                        VStack(alignment: .leading, spacing: 5) {
                            Text(photoBackupQueueKindTitle(job.source.kind)).font(.headline)
                            Text(photoBackupQueueStageTitle(job.stage)).font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                    if let position = queue.orderedIDs(in: .all).firstIndex(of: id) {
                        LabeledContent("Queue position") { Text("\(position + 1) / \(queue.count(in: .all))") }
                    }
                    if let modified = job.source.modifiedAt {
                        LabeledContent("Last modified") { Text(modified.formatted(date: .abbreviated, time: .shortened)) }
                    }
                    if let size = item.originalBytes {
                        LabeledContent("Original size", value: ByteCountFormatter.string(fromByteCount: size, countStyle: .file))
                    }
                    if let progress = item.transfer, job.stage.isInFlight, progress.expected > 0 {
                        ProgressView(value: Double(min(progress.sent, progress.expected)), total: Double(progress.expected))
                        Text("Current file transfer; server verification follows.").font(.footnote).foregroundStyle(.secondary)
                    }
                    if let message = job.displayFailureMessage {
                        Text(L10n.string(message)).font(.footnote).foregroundStyle(.secondary)
                    }
                }
                .task(id: id) {
                    #if DEBUG
                        if context.fixture {
                            return
                        }
                    #endif
                    guard context.controller.savedAccountScope == context.scope, item.originalBytes == nil else { return }
                    let owner = context.controller.generation
                    let sizes = await PhotoKitBackupResourceExporter.originalSizes([job])
                    guard !Task.isCancelled, context.isCurrent, owner == context.controller.generation,
                          let size = sizes[id] else { return }
                    queue.reportSize(size, id: id, scope: context.scope)
                }
                if [.failed, .queued, .paused].contains(job.stage) {
                    Section {
                        if job.failure == .serverDeleted {
                            DeletedBackupButton(context: context, id: id)
                        } else if job.stage == .failed || job.stage == .paused {
                            Button("Retry This Item") {
                                if context.canEdit {
                                    context.retry(id)
                                }
                            }
                        }
                        if let cancel = context.cancel {
                            Button("Cancel Task", role: .destructive) { confirmCancellation = true }
                                .confirmationDialog("Cancel Task", isPresented: $confirmCancellation) {
                                    Button("Cancel Task", role: .destructive) {
                                        if context.canEdit {
                                            cancel(id)
                                        }
                                    }
                                    Button("Cancel", role: .cancel) {}
                                }
                        }
                    } footer: {
                        if !context.canEdit {
                            Text("Retry when connected and the current backup is idle.")
                        }
                    }
                    .disabled(!context.canEdit)
                }
            } else {
                ContentUnavailableView("No matching tasks", systemImage: "tray")
            }
        }
        .navigationTitle("Sync status")
        .navigationBarTitleDisplayMode(.inline)
    }
}
