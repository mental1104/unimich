import SwiftUI

/// 每次从已验证的当前地址读取规则结果。只将已载入的一页页结果交给查看器，不写普通相簿索引。
struct SmartAlbumView: View {
    let rule: SmartAlbumRule
    let scope: MediaAccountScope
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading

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
    @State private var loadedGeneration: UUID?
    @Namespace private var viewerNamespace

    var body: some View {
        ScrollView {
            if media.scope == scope {
                LazyVGrid(columns: [.init(.adaptive(minimum: 100, maximum: 180), spacing: 2)], spacing: 2) {
                    ForEach(items) { asset in
                        Button { open(asset) } label: {
                            Rectangle().fill(.clear).aspectRatio(1, contentMode: .fit)
                                .overlay { LibraryAssetCover(assetID: asset.id, revision: asset.thumbnailRevision, media: media) }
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
                        Label("Smart album unavailable", systemImage: "exclamationmark.icloud")
                    } description: {
                        Text("The complete rule could not be applied. No conditions were removed.")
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
        .task(id: media.management.generation) {
            guard loadedGeneration != media.management.generation else { return }
            selection = nil
            await read(restart: true)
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
            loadedGeneration = nil; items = []; next = nil
        }
        failed = false
        loading = true
        defer {
            if requestID == id {
                loading = false
            }
        }
        guard let client = manager.client, manager.backupScope == scope, media.scope == scope else {
            failed = true
            return
        }
        do {
            let page = try await client.smartAlbumPage(rule, cursor: next)
            guard !Task.isCancelled, generation == manager.generation, requestID == id,
                  manager.backupScope == scope, media.scope == scope else { return }
            var ids = Set(items.map(\.id))
            items.append(contentsOf: page.assets.filter { ids.insert($0.id).inserted })
            next = page.cursor
            loadedGeneration = generation
        } catch {
            guard !Task.isCancelled, generation == manager.generation, requestID == id, media.scope == scope else { return }
            failed = true
        }
    }

    private func open(_ asset: TimelineAssetSummary) {
        guard media.scope == scope, media.management.backupScope == scope else { return }
        let timeline = PhotosTimelineStore(reader: NativeSearchSnapshot(assets: items))
        timeline.bootstrap(.init(generation: 0, summaries: [.init(id: NativeSearchSnapshot.bucket, assetCount: items.count)],
                                 assetsByBucket: [NativeSearchSnapshot.bucket: items], groupedCatalogs: .init(), isComplete: true))
        selection = Selection(route: .init(selectedAsset: asset, initialAssets: items,
                                           origin: .timeline(bucketID: NativeSearchSnapshot.bucket, contentName: rule.name)), timeline: timeline)
    }
}
