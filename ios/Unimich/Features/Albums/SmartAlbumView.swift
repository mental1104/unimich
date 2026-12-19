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

    @State private var items: [TimelineAssetSummary] = []
    @State private var next: String?
    @State private var loading = false
    @State private var failed = false
    @State private var selection: Selection?
    @State private var requestID: UUID?
    @State private var usesSnapshot = false
    @Namespace private var viewerNamespace

    var body: some View {
        ScrollView {
            if media.scope == scope {
                LazyVGrid(columns: [.init(.adaptive(minimum: 100, maximum: 180), spacing: 2)], spacing: 2) {
                    ForEach(items) { asset in
                        Button { open(asset) } label: {
                            Rectangle().fill(.clear).aspectRatio(1, contentMode: .fit)
                                .overlay {
                                    let descriptor = LibraryCollectionCardMetrics.coverDescriptor(.init(asset), scale: displayScale)
                                    ImmichThumbnail(descriptor: descriptor, media: media, cacheOnly: true,
                                                    placeholderImage: TimelineThumbhashPreview.image(asset.thumbhash).map { UIImage(cgImage: $0) })
                                        .allowsHitTesting(false)
                                        .accessibilityHidden(true)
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
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.visible, for: .navigationBar)
        .task(id: index?.albumIndex.publication) {
            selection = nil
            await read(restart: true)
        }
        .onChange(of: media.localSearch.status?.generation) {
            guard selection == nil else { return }
            Task { await read(restart: true) }
        }
        .onDisappear { requestID = nil; loading = false }
        .refreshable { await read(restart: true) }
        .fullScreenCover(item: $selection) { selected in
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
            usesSnapshot = false; items = []; next = nil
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
            let page: (assets: [TimelineAssetSummary], cursor: String?)
            let snapshot: Bool
            if usesSnapshot {
                guard let next, let offset = Int(next) else { throw LocalSearchFailure.changedSnapshot }
                page = try await local.smartPage(rule, offset: offset, scope: scope)
                snapshot = true
            } else {
                do {
                    page = try await media.localSearch.smartPage(rule, cursor: next, account: scope)
                    snapshot = false
                } catch {
                    guard restart, !(error is CancellationError) else { throw error }
                    page = try await local.smartPage(rule, offset: 0, scope: scope)
                    snapshot = true
                }
            }
            guard !Task.isCancelled, generation == manager.generation, requestID == id,
                  media.scope == scope else { return }
            var ids = Set(items.map(\.id))
            items.append(contentsOf: page.assets.filter { ids.insert($0.id).inserted })
            next = page.cursor
            usesSnapshot = snapshot
        } catch {
            guard !Task.isCancelled, generation == manager.generation, requestID == id, media.scope == scope else { return }
            failed = true
        }
    }

    private func open(_ asset: TimelineAssetSummary) {
        guard media.scope == scope else { return }
        let timeline = PhotosTimelineStore(reader: NativeSearchSnapshot(assets: items))
        timeline.bootstrap(.init(generation: 0, summaries: [.init(id: NativeSearchSnapshot.bucket, assetCount: items.count)],
                                 assetsByBucket: [NativeSearchSnapshot.bucket: items], groupedCatalogs: .init(), isComplete: true))
        selection = Selection(route: .init(selectedAsset: asset, initialAssets: items,
                                           origin: .timeline(bucketID: NativeSearchSnapshot.bucket, contentName: rule.name)), timeline: timeline)
    }
}
