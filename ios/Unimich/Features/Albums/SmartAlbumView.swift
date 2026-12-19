import SwiftUI

/// 优先在本机执行规则，依赖外部结果的规则只读同步器完整发布的快照。
struct SmartAlbumView: View {
    @Environment(\.displayScale) private var displayScale
    let rule: SmartAlbumRule
    let scope: MediaAccountScope
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading

    let local: SQLiteLibraryIndexStore?
    @Environment(LibraryIndexController.self) private var index: LibraryIndexController?

    private struct Selection: Identifiable {
        let id = UUID()
        let route: AssetViewerRoute
        let timeline: PhotosTimelineStore
    }

    @State private var filter = AlbumMediaFilter()
    @State private var revisions: [String: Date] = [:]
    @State private var items: [TimelineAssetSummary] = []
    @State private var next: String?
    @State private var loading = false
    @State private var failed = false
    @State private var selection: Selection?
    @State private var requestID: UUID?
    @State private var usesSnapshot = false
    @Namespace private var viewerNamespace

    nonisolated static let columnCount = 5

    // 按方格的实际像素请求，避免为小图解码横版相簿大封面。
    nonisolated static func descriptor(_ asset: TimelineAssetSummary, width: CGFloat, scale: CGFloat, revision: Date? = nil) -> MediaRequestDescriptor {
        let side = min(512, max(1, Int((width * scale).rounded(.up))))
        return .init(assetID: asset.id, updatedAt: revision ?? asset.thumbnailRevision, derivative: .thumbnail,
                     targetPixels: .init(width: side, height: side))
    }

    var body: some View {
        ScrollView {
            if media.scope == scope {
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(minimum: 1), spacing: 2), count: Self.columnCount), spacing: 2) {
                    ForEach(items) { asset in
                        Button { open(asset) } label: {
                            Rectangle().fill(.clear).aspectRatio(1, contentMode: .fit)
                                .overlay {
                                    GeometryReader { cell in
                                        let descriptor = Self.descriptor(asset, width: cell.size.width, scale: displayScale, revision: revisions[asset.id])
                                        ImmichThumbnail(descriptor: descriptor, media: media, cacheOnly: true,
                                                        placeholderImage: TimelineThumbhashPreview.image(asset.thumbhash).map { UIImage(cgImage: $0) },
                                                        animatesImageLoading: false)
                                            .allowsHitTesting(false)
                                            .accessibilityHidden(true)
                                    }
                                }
                                .clipped()
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(L10n.string(asset.mediaKind == .video ? "Open video" : "Open photo"))
                    }
                }
                if loading {
                    ProgressView("Searching").padding()
                } else if failed {
                    ContentUnavailableView {
                        Label(studio("本机索引尚未就绪", "Local index not ready"), systemImage: "rectangle.stack")
                    } description: {
                        Text(studio("缺少完整的本地数据，请在图库同步中更新照片详情和相簿。", "Sync photo details and albums in Library sync."))
                    } actions: {
                        Button("Retry") { Task { await read(restart: true) } }
                    }
                } else if next != nil {
                    Button("Load more") { Task { await read(restart: false) } }.padding()
                } else if items.isEmpty {
                    ContentUnavailableView("No results", systemImage: "rectangle.stack")
                }
            }
        }
        .navigationTitle(rule.name)
        .onAppear { index?.albumIndex.noteViewed(rule, account: scope) }
        .toolbar { ToolbarItem(placement: .topBarTrailing) { AlbumFilterMenu(filter: $filter) } }
        .onChange(of: filter) { Task { await read(restart: true) } }
        .onChange(of: media.management.albumEdits.revision) {
            if selection == nil, filter.active { Task { await read(restart: true) } }
        }
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.visible, for: .navigationBar)
        .task(id: index?.albumIndex.publication) {
            guard selection == nil else { return }
            await read(restart: true)
        }
        .onChange(of: media.localSearch.status?.generation) {
            guard selection == nil else { return }
            Task { await read(restart: true) }
        }
        .onDisappear { requestID = nil; loading = false }
        .refreshable { await read(restart: true) }
        .fullScreenCover(item: $selection, onDismiss: {
            if filter.active { Task { await read(restart: true) } }
        }) { selected in
            AssetViewerView(route: selected.route, store: selected.timeline, media: media, assetDetails: assetDetails,
                            opensFromSource: false, namespace: viewerNamespace, close: { selection = nil },
                            visibilityChanged: { _ in })
        }
    }

    private func read(restart: Bool) async {
        guard restart || !loading else { return }
        let manager = media.management
        let generation = manager.generation
        let id = UUID()
        requestID = id
        if restart {
            usesSnapshot = false; next = nil
        }
        failed = false
        loading = true
        defer {
            if requestID == id {
                loading = false
            }
        }
        guard let local, media.scope == scope else {
            failed = true
            return
        }
        do {
            var page: (assets: [TimelineAssetSummary], cursor: String?)
            let snapshot: Bool
            if usesSnapshot {
                guard let next, let offset = Int(next) else { throw LocalSearchFailure.changedSnapshot }
                page = try await local.smartPage(rule, offset: offset, scope: scope)
                snapshot = true
            } else {
                do {
                    page = try await media.localSearch.smartPage(rule, cursor: next, account: scope, selection: filter)
                    snapshot = false
                } catch {
                    guard restart, !(error is CancellationError) else { throw error }
                    page = try await local.smartPage(rule, offset: 0, scope: scope)
                    snapshot = true
                }
            }
            guard !Task.isCancelled, generation == manager.generation, requestID == id,
                  media.scope == scope else { return }
            var matches = snapshot ? await filter.apply(page.assets, media: media) : page.assets
            while snapshot, filter.active, matches.count < 50, let cursor = page.cursor {
                try Task.checkCancellation()
                guard requestID == id, manager.generation == generation else { return }
                guard let offset = Int(cursor) else { throw LocalSearchFailure.changedSnapshot }
                page = try await local.smartPage(rule, offset: offset, scope: scope)
                matches += await filter.apply(page.assets, media: media)
            }
            // 冷启动时内存只登记了照片时间线首屏，分页读出对应的本机缩略图再挂载网格。
            let window = try? await local.albumCoverWindow(scope: scope, assetIDs: matches.map(\.id))
            let records: [LibraryIndexDerivativeRecord]?
            if let window {
                records = window.thumbnails
            } else {
                records = try? await local.albumCoverThumbnails(scope: scope, assetIDs: matches.map(\.id))
            }
            guard !Task.isCancelled, generation == manager.generation, requestID == id, media.scope == scope else { return }
            let versions = Dictionary((window?.assets ?? []).map { ($0.id, $0.updatedAt) }, uniquingKeysWith: { first, _ in first })
            let descriptors = matches.map { Self.descriptor($0, width: 128, scale: 1, revision: versions[$0.id]) }
            try? await media.localMediaMatches.warmDisplaySources(descriptors, using: manager)
            guard !Task.isCancelled, generation == manager.generation, requestID == id, media.scope == scope else { return }
            index?.albumIndex.notePage(matches.map(\.id), account: scope)
            if let records, !records.isEmpty {
                media.registerWarmedThumbnails(LibraryThumbnailCache.projectIndexedThumbnails(records: records, scope: scope), replacing: false)
            }
            if restart { items.removeAll(keepingCapacity: true); revisions.removeAll(keepingCapacity: true) }
            for record in window?.assets ?? [] { revisions[record.id] = record.updatedAt }
            var ids = Set(items.map(\.id))
            items.append(contentsOf: matches.filter { ids.insert($0.id).inserted })
            next = page.cursor
            usesSnapshot = snapshot
        } catch {
            guard !Task.isCancelled, generation == manager.generation, requestID == id, media.scope == scope else { return }
            if restart { items = [] }
            failed = true
        }
    }

    private func open(_ asset: TimelineAssetSummary) {
        guard media.scope == scope else { return }
        let timeline = PhotosTimelineStore(reader: NativeSearchSnapshot(assets: items))
        timeline.bootstrap(.init(generation: 0, summaries: [.init(id: NativeSearchSnapshot.bucket, assetCount: items.count)],
                                 assetsByBucket: [NativeSearchSnapshot.bucket: items], groupedCatalogs: .init(), isComplete: true))
        selection = Selection(route: .init(selectedAsset: asset, initialAssets: items,
                                           origin: .timeline(bucketID: NativeSearchSnapshot.bucket, contentName: rule.name), ordering: .sourceOrder), timeline: timeline)
    }
}
