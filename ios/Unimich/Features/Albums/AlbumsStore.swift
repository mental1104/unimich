import Foundation
import Observation

@MainActor
@Observable
final class AlbumsStore {
    private(set) var albums: [AlbumSummary] = []
    private(set) var forkDirectory: ForkAlbumDirectory?
    private(set) var forkErrorMessage: String?
    private(set) var isLoading = false
    private(set) var hasLoaded = false
    private(set) var errorMessage: String?
    private(set) var coverRevisions: [String: Date] = [:]

    var isWaitingForInitialContent: Bool {
        (!hasLoaded || (isLoading && forkDirectory == nil)) && errorMessage == nil
    }

    private let reader: any AlbumReading
    private let persistence: (any AlbumCatalogStoring)?
    private let scope: MediaAccountScope?
    private var generation = 0
    @ObservationIgnored private var cachedRead: Task<Void, Never>?
    private(set) var partitions: [ForkAlbumDirectory.Category]?
    private(set) var partitionLoadFailed = false

    init(reader: any AlbumReading, persistence: (any AlbumCatalogStoring)? = nil, scope: MediaAccountScope? = nil) {
        self.reader = reader
        self.persistence = persistence
        self.scope = scope
    }

    private func prepareOpening() async {
        guard !hasLoaded, let persistence, let scope else { return }
        if let cachedRead {
            await cachedRead.value
            return
        }
        let read = Task { [weak self] in
            guard let self else { return }
            defer { cachedRead = nil }
            guard let cached = try? await persistence.cachedAlbumOverview(scope: scope), !Task.isCancelled, !hasLoaded else { return }
            coverRevisions = cached.coverRevisions
            albums = cached.albums
            hasLoaded = true
        }
        cachedRead = read
        await read.value
    }

    // 分区和列表只消费本账号上次发布的目录，升级前的列表也能从默认分区打开。
    private func readLocal() async -> Bool {
        guard let store = persistence as? SQLiteLibraryIndexStore, let scope else { return false }
        generation &+= 1
        let request = generation
        let cached = try? await store.cachedAlbumOverview(scope: scope)
        let directory = try? await store.collectionPayload(ForkAlbumDirectory.self, key: "album-directory", scope: scope)
        guard request == generation, !Task.isCancelled else { return true }
        albums = cached?.albums ?? []
        coverRevisions = cached?.coverRevisions ?? [:]
        forkDirectory = directory
        partitions = directory?.categories ?? []
        partitionLoadFailed = false
        hasLoaded = true
        isLoading = false
        errorMessage = nil
        forkErrorMessage = nil
        return true
    }

    func loadPartitions() async {
        if await readLocal() { return }
        generation &+= 1
        let request = generation
        cachedRead?.cancel()
        albums = []
        coverRevisions = [:]
        forkDirectory = nil
        forkErrorMessage = nil
        errorMessage = nil
        hasLoaded = false
        isLoading = false
        partitionLoadFailed = false
        do {
            let directory = try await reader.forkAlbumDirectory(partitionsOnly: true)
            guard request == generation, !Task.isCancelled else { return }
            partitions = directory?.categories ?? []
        } catch {
            guard request == generation, !Task.isCancelled else { return }
            partitionLoadFailed = true
        }
    }

    /// fresh为true表示写入后明确重载；必须调用前台能力，缺失/失败时保留旧展示并显示错误，不伪造刷新。
    func load(fresh: Bool = false) async {
        if await readLocal() { return }
        generation &+= 1
        let request = generation
        isLoading = true
        errorMessage = nil
        defer {
            if request == generation {
                isLoading = false
            }
        }
        async let cached: Void = prepareOpening()
        do {
            guard !Task.isCancelled, request == generation else { return }
            async let directory = reader.forkAlbumDirectory(partitionsOnly: false)
            let values: [AlbumSummary]
            if fresh {
                guard let foreground = reader as? any ManagementAlbumReading else { throw TimelineReadError.routeUnavailable }
                values = try await foreground.foregroundAlbums()
            } else {
                values = try await reader.albums()
            }
            let forkResult: ForkAlbumDirectory?
            let forkError: String?
            do {
                forkResult = try await directory
                forkError = nil
            } catch {
                forkResult = nil
                forkError = "Server album extensions could not be loaded."
            }
            guard !Task.isCancelled, request == generation else { return }
            var seen: Set<String> = []
            let next = values.filter { seen.insert($0.id).inserted }
            if !coverRevisions.isEmpty {
                let previous = Dictionary(uniqueKeysWithValues: albums.map { ($0.id, $0) })
                for album in next where previous[album.id]?.thumbnailAssetID != album.thumbnailAssetID
                    || previous[album.id]?.catalogRevision != album.catalogRevision
                {
                    coverRevisions[album.id] = nil
                }
            }
            forkErrorMessage = forkError
            forkDirectory = forkResult
            albums = next
            hasLoaded = true
            if let persistence, let scope {
                try? await persistence.saveAlbumList(albums, scope: scope)
            }
        } catch {
            await cached
            guard !Task.isCancelled, request == generation, !(error is CancellationError) else { return }
            errorMessage = error.localizedDescription
        }
    }
}
