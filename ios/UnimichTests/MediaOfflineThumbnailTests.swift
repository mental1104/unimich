import AVFoundation
import Foundation
import Nuke
import SwiftUI
import Testing
import UIKit
@testable import Unimich

@Suite("Offline thumbnail cache", .serialized)
@MainActor
struct MediaOfflineThumbnailTests {
    @Test func connectedPrefetchUsesOnlyLocalDataAndRejectsOriginals() async throws {
        let session = makeSession()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: session.apiURL)
        defer { media.clearAll() }
        let pipeline = try #require(media.pipeline)
        let tile = thumbnail()
        func descriptor(_ type: MediaDerivative) -> MediaRequestDescriptor {
            .init(assetID: tile.assetID, updatedAt: tile.updatedAt, derivative: type, targetPixels: tile.targetPixels)
        }
        let preview = descriptor(.preview)
        media.updatePrefetch([tile])
        media.updateViewerPrefetch([preview, preview])
        for item in [tile, preview] {
            let request = try #require(media.imageRequest(for: item, priority: .low, isSpeculative: true))
            #expect(request.options.contains(.returnCacheDataDontLoad))
            #expect(request.url == nil)
            try await expectCacheMiss(request, pipeline: pipeline)
            let visible = try #require(media.imageRequest(for: item))
            pipeline.cache.storeCachedData(jpeg(), for: visible)
            _ = try await pipeline.imageTask(with: request).response
        }
        for type in [MediaDerivative.original, .fullSize, .videoPlayback] {
            #expect(media.imageRequest(for: descriptor(type), isSpeculative: true) == nil)
        }
        media.cancelPrefetching()
        media.cancelViewerPrefetching()
        #expect(loader.loadCount == 0)
    }

    @Test func directoryPortraitMissesStayOfflineWithActiveRoute() async throws {
        let session = makeSession()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: session.apiURL)
        defer { media.clearAll() }
        let pipeline = try #require(media.pipeline)
        let person = LibraryPerson(id: "person", name: "Person", updatedAt: .now)
        let partner = LibraryPartner(id: "partner", name: "Partner", hasProfileImage: true, profileChangedAt: .now)
        let face = try #require(media.personThumbnailRequest(person, pixels: 128))
        let avatar = try #require(media.partnerProfileRequest(partner, pixels: 128))
        for request in [face, avatar] {
            #expect(request.options.contains(.returnCacheDataDontLoad))
            try await expectCacheMiss(request, pipeline: pipeline)
        }
        #expect(loader.loadCount == 0)
    }

    @Test func onlineAlbumGridNeverDownloadsOnCacheMissAndReadsLocalFiles() async throws {
        let session = makeSession()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: session.apiURL)
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { media.clearAll(); try? FileManager.default.removeItem(at: folder) }
        let pipeline = try #require(media.pipeline)
        let descriptor = thumbnail()
        let miss = try #require(media.offlineThumbnailRequest(for: descriptor))
        #expect(miss.options.contains(.returnCacheDataDontLoad))
        #expect(miss.url == nil)
        let result = try? await pipeline.imageTask(with: miss).response
        #expect(result == nil)
        #expect(loader.loadCount == 0)
        let normal = try #require(media.imageRequest(for: descriptor))
        pipeline.cache.storeCachedData(jpeg(), for: normal)
        _ = try await pipeline.imageTask(with: miss).response
        pipeline.cache.removeAll()
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let file = folder.appending(path: LibraryThumbnailCache.displayThumbnailFilename(assetID: descriptor.assetID, updatedAt: descriptor.updatedAt))
        try jpeg().write(to: file)
        media.registerWarmedThumbnails([.init(assetID: descriptor.assetID, sourceRevision: descriptor.updatedAt.ISO8601Format(), fileURL: file)])
        let local = try #require(media.offlineThumbnailRequest(for: descriptor))
        #expect(local.options.contains(.disableDiskCache))
        _ = try await pipeline.imageTask(with: local).response
        #expect(loader.loadCount == 0)
    }

    @Test func devicePhotoCacheSurvivesRestartButRejectsEditedAndRevokedSources() async throws {
        let session = makeSession()
        let scope = MediaAccountScope(session: session)
        let identity = LocalPhotoIdentity(localIdentifier: "fixture-local", modificationDate: .now, mediaKind: .image)
        let pixels = MediaPixelSize(width: 222, height: 222)
        let reader = try DeviceThumbnailFixtureReader(image: #require(UIImage(data: jpeg())))
        let media = MediaLibraryController(localPhotoReader: reader)
        media.configure(session: session, activeEndpoint: nil)
        defer { media.clearAll() }
        let first = try #require(media.pipeline)
        _ = try await DevicePhotoThumbnailCache.image(identity: identity, scope: scope, pixels: pixels,
                                                      reader: reader, pipeline: first, validate: {})
        #expect(reader.reads == 1 && reader.requestedPixels == .init(width: 256, height: 256))
        let disk = try #require(first.configuration.dataCache as? MediaDiskCache)
        disk.flush()
        media.clearAll(preservingDiskCache: true)
        media.configure(session: session, activeEndpoint: nil)
        let cold = try #require(media.pipeline)
        _ = try await DevicePhotoThumbnailCache.image(identity: identity, scope: scope, pixels: pixels,
                                                      reader: reader, pipeline: cold, validate: {})
        #expect(reader.reads == 1)
        reader.version = "edited"
        _ = try await DevicePhotoThumbnailCache.image(identity: identity, scope: scope, pixels: pixels,
                                                      reader: reader, pipeline: cold, validate: {})
        #expect(reader.reads == 2)
        do {
            _ = try await DevicePhotoThumbnailCache.image(identity: identity, scope: scope, pixels: pixels,
                                                          reader: reader, pipeline: cold, validate: { throw CancellationError() })
            Issue.record("Revoked photo access served cached pixels")
        } catch is CancellationError {}
        #expect(reader.reads == 2)
    }

    @Test func oldServerCacheMigratesAcrossZoomSizesWithoutFetching() throws {
        let session = makeSession()
        let scope = MediaAccountScope(session: session)
        let legacy = try DataCache(name: "Remmich.ServerThumbnails.\(scope.cacheNamespace)")
        let key = "server-edited-v1|remmich-v1|server|user|asset|thumbnail|date|128x128|123.125"
        let larger = key.replacingOccurrences(of: "128x128", with: "512x512")
        legacy.storeData(jpeg(), for: key)
        legacy.flush()
        let cache = try MediaDiskCache(scope: scope)
        defer { cache.removeAll(); cache.flush() }
        #expect(cache.containsData(for: larger))
        #expect(cache.cachedData(for: larger) == jpeg())
        cache.flush()
        #expect(try cache.independentAfterFlush().cachedData(for: larger) == jpeg())
        cache.removeData(for: larger)
        #expect(cache.cachedData(for: key) == nil)
        #expect(cache.cachedData(for: larger) == nil)
    }

    @Test func downloadedThumbnailSurvivesColdOfflineResizeAndRuntimeDetach() async throws {
        let session = makeSession()
        let descriptor = thumbnail()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: session.apiURL)
        let pipeline = try #require(media.pipeline)
        await media.fetchReadyThumbnail(id: descriptor.assetID, updatedAt: descriptor.updatedAt)
        #expect(loader.loadCount == 1)
        let cache = try #require(pipeline.configuration.dataCache as? MediaDiskCache)
        cache.flush()
        #expect(!cache.serverThumbnails.isSweepEnabled)
        #expect(cache.serverThumbnails.path.path.contains("Application Support"))
        media.clearAll(preservingDiskCache: true)
        media.configure(session: session, activeEndpoint: nil)
        defer { media.clearAll() }
        let cold = try #require(media.pipeline)
        #expect(cold !== pipeline)
        for width in [128, 256, 512, 1024] {
            let resized = MediaRequestDescriptor(assetID: descriptor.assetID, updatedAt: descriptor.updatedAt,
                                                 derivative: .thumbnail, targetPixels: .init(width: width, height: width))
            let offline = try #require(media.imageRequest(for: resized))
            let response = try await cold.imageTask(with: offline).response
            #expect(response.cacheType == .disk)
            #expect(response.image.size.width > 0)
        }
        #expect(loader.loadCount == 1)
        let edited = MediaRequestDescriptor(assetID: descriptor.assetID, updatedAt: descriptor.updatedAt.addingTimeInterval(0.001),
                                            derivative: .thumbnail, targetPixels: descriptor.targetPixels)
        try await expectCacheMiss(#require(media.imageRequest(for: edited)), pipeline: cold)
        #expect(loader.loadCount == 1)
    }

    @Test func thumbnailRetentionMigrationPreservesPauseAndDoesNotEnablePlaces() throws {
        let suite = "thumbnail-retention-" + UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let scope = MediaAccountScope(session: makeSession())
        AccountCachePreferences(enabled: false, paused: true).save(to: defaults, scope: scope)
        let adopted = AccountCachePreferences.adoptingThumbnailRetention(from: defaults, scope: scope)
        #expect(adopted.enabled && adopted.paused)
        #expect(!adopted.effectivePlacesEnabled)
        var disabled = adopted
        disabled.enabled = false
        disabled.save(to: defaults, scope: scope)
        #expect(!AccountCachePreferences.adoptingThumbnailRetention(from: defaults, scope: scope).enabled)
    }

    @Test func coldPipelineReadsDiskBeforeAnyRouteIsValidated() async throws {
        let session = makeSession()
        let descriptor = thumbnail()
        let seeded = try seedDisk(session: session, descriptor: descriptor)
        let loader = OfflineThumbnailLoader(data: jpeg())
        let offline = serverCacheClient(loader: loader)
        offline.configure(session: session, activeEndpoint: nil)
        defer { offline.clearAll(); seeded.clearAll() }

        let request = try #require(offline.imageRequest(for: descriptor))
        #expect(request.options.contains(.returnCacheDataDontLoad))
        let pipeline = try #require(offline.pipeline)
        let response = try await pipeline.imageTask(with: request).response
        #expect(response.cacheType == .disk)
        #expect(response.image.size.width > 0)
        #expect(offline.activeAPIURL == nil)
        #expect(loader.loadCount == 0)
        let export = await offline.exportCachedData(assetID: descriptor.assetID, revision: descriptor.updatedAt, tier: .thumbnail)
        #expect(export == jpeg())
        #expect(loader.loadCount == 0)
    }

    @Test func staleManagedThumbnailFallsBackToTheExistingEncodedCache() async throws {
        let session = makeSession()
        let descriptor = thumbnail()
        let seeded = try seedDisk(session: session, descriptor: descriptor)
        let loader = OfflineThumbnailLoader(data: jpeg())
        let offline = serverCacheClient(loader: loader)
        offline.configure(session: session, activeEndpoint: nil)
        defer { offline.clearAll(); seeded.clearAll() }
        let missing = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        offline.registerWarmedThumbnails([.init(assetID: descriptor.assetID,
                                                sourceRevision: descriptor.updatedAt.ISO8601Format(), fileURL: missing)])
        // The timeline's request discovers the same complete encoded cache key
        // without depending on an export manifest written by a previous launch.
        _ = try #require(offline.imageRequest(for: descriptor))
        let export = await offline.exportCachedData(assetID: descriptor.assetID, revision: descriptor.updatedAt, tier: .thumbnail)
        #expect(export == jpeg())
        #expect(loader.loadCount == 0)
    }

    @Test func registeringManagedThumbnailsRefreshesExportAvailabilityWithoutAConnection() async throws {
        let session = makeSession()
        let descriptor = thumbnail()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: nil)
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let file = directory.appending(path: LibraryThumbnailCache.displayThumbnailFilename(assetID: descriptor.assetID, updatedAt: descriptor.updatedAt))
        let data = jpeg()
        try data.write(to: file)
        defer { media.clearAll(); try? FileManager.default.removeItem(at: directory) }
        let revision = media.thumbnailInventoryRevision
        media.registerWarmedThumbnails([.init(assetID: descriptor.assetID,
                                              sourceRevision: descriptor.updatedAt.ISO8601Format(), fileURL: file)])
        #expect(media.thumbnailInventoryRevision > revision)
        #expect(await media.exportCachedData(assetID: descriptor.assetID, revision: descriptor.updatedAt, tier: .thumbnail) == data)
        #expect(loader.loadCount == 0)
    }

    @Test func thumbnailExportPrefersResponseBytesOverAnEncodedVariant() async throws {
        let session = makeSession()
        let descriptor = thumbnail()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: nil)
        defer { media.clearAll() }
        let request = try #require(media.imageRequest(for: descriptor))
        let pipeline = try #require(media.pipeline)
        let original = jpeg()
        var source = request
        source.thumbnail = nil
        pipeline.cache.storeCachedData(original, for: source)
        pipeline.cache.storeCachedData(original + Data([0]), for: request)
        #expect(await media.exportCachedData(assetID: descriptor.assetID, revision: descriptor.updatedAt, tier: .thumbnail) == original)
        #expect(loader.loadCount == 0)
    }

    @Test func exportMenuChecksOnlyTheSelectedAssetsInventoryWithoutDecodingOrNetworking() async throws {
        let session = makeSession()
        let descriptor = thumbnail()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: nil)
        defer { media.clearAll() }
        let request = try #require(media.imageRequest(for: descriptor))
        let pipeline = try #require(media.pipeline)
        // Menu eligibility is deliberately provisional. This isn't decoded or
        // validated until the chosen save prepares the real resource.
        pipeline.cache.storeCachedData(Data("unvalidated cached bytes".utf8), for: request)
        let asset = summary(id: descriptor.assetID, revision: descriptor.updatedAt)
        #expect(await media.exportCachedTiers(for: asset) == [.thumbnail])
        #expect(await media.exportCachedTiers(for: summary(id: "another-asset", revision: descriptor.updatedAt)).isEmpty)
        #expect(loader.loadCount == 0)
    }

    @Test(arguments: [true, false])
    func visibleGridRecoversOnlyWhenLocalThumbnailArrives(reused: Bool) async throws {
        let session = makeSession(), descriptor = thumbnail()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: nil)
        let pipeline = try #require(media.pipeline)
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 320, height: 320))
        let root = UIViewController()
        window.rootViewController = root; window.isHidden = false
        let view = NativeGridThumbnailView(); view.frame = window.bounds
        root.view.addSubview(view)
        defer { view.cancel(); window.isHidden = true; media.clearAll() }
        var delivered = 0, misses = 0
        view.configure(.init(assetID: descriptor.assetID, request: media.imageRequest(for: descriptor),
                             pipeline: pipeline, contentMode: .fill, cornerRadius: 0, imageScale: 1, placeholder: nil,
                             didLoad: { _, _ in delivered += 1 },
                             didFail: { misses += 1; media.recordThumbnailUICompletion(.failure($0), descriptor: descriptor) },
                             engine: media.thumbnailEngine, recovery: (media, descriptor)))
        for _ in 0 ..< 150 where misses == 0 {
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(misses == 1)
        #expect(loader.loadCount == 0)
        if reused {
            view.cancelGridThumbnailTask(clearImage: true)
        }
        media.updateRoute(session.apiURL)
        try await Task.sleep(for: .milliseconds(80))
        #expect(delivered == 0 && loader.loadCount == 0)
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let file = folder.appending(path: LibraryThumbnailCache.displayThumbnailFilename(assetID: descriptor.assetID, updatedAt: descriptor.updatedAt))
        try jpeg().write(to: file)
        media.registerWarmedThumbnails([.init(assetID: descriptor.assetID, sourceRevision: descriptor.updatedAt.ISO8601Format(), fileURL: file)])
        for _ in 0 ..< 150 where !reused && delivered == 0 {
            try await Task.sleep(for: .milliseconds(10))
        }
        await Task.yield()
        #expect(delivered == (reused ? 0 : 1))
        #expect(loader.loadCount == 0)
        #expect(!view.diagnosticShowsRetry)
    }

    @Test func cacheMissStaysLocalUntilThumbnailSync() async throws {
        let session = makeSession()
        let descriptor = thumbnail()
        let loader = OfflineThumbnailLoader(data: jpeg())
        let media = serverCacheClient(loader: loader)
        media.configure(session: session, activeEndpoint: nil)
        defer { media.clearAll() }
        let offline = try #require(media.imageRequest(for: descriptor))
        let pipeline = try #require(media.pipeline)
        try await expectCacheMiss(offline, pipeline: pipeline)
        #expect(loader.loadCount == 0)

        media.updateRoute(session.apiURL)
        let online = try #require(media.imageRequest(for: descriptor))
        #expect(online.imageID == offline.imageID)
        #expect(online.url == offline.url)
        #expect(online.options.contains(.returnCacheDataDontLoad))
        try await expectCacheMiss(online, pipeline: pipeline)
        #expect(loader.loadCount == 0)
        await media.fetchReadyThumbnail(id: descriptor.assetID, updatedAt: descriptor.updatedAt)
        let response = try await pipeline.imageTask(with: online).response
        #expect(response.image.size.width > 0)
        #expect(loader.loadCount == 1)
    }

    @Test func cachedThumbnailDoesNotLeakIntoAnotherAccount() async throws {
        let first = makeSession()
        let second = makeSession()
        let descriptor = thumbnail()
        let seeded = try seedDisk(session: first, descriptor: descriptor)
        let loader = OfflineThumbnailLoader(data: jpeg())
        let other = serverCacheClient(loader: loader)
        other.configure(session: second, activeEndpoint: nil)
        defer { other.clearAll(); seeded.clearAll() }
        let request = try #require(other.imageRequest(for: descriptor))
        let original = try #require(seeded.imageRequest(for: descriptor))
        #expect(request.imageID != original.imageID)
        let pipeline = try #require(other.pipeline)
        try await expectCacheMiss(request, pipeline: pipeline)
        #expect(loader.loadCount == 0)
    }

    /// 本组隔离服务器缓存：合成资产不冒充已核查的 Photos 来源；严格来源门禁由读租约集成组验证。
    private func serverCacheClient(loader: (any DataLoading)? = nil) -> MediaLibraryController {
        MediaLibraryController(imageDataLoader: loader, localMediaMatches: LocalMediaMatchController(observeChanges: false))
    }

    private func seedDisk(session: AccountSession, descriptor: MediaRequestDescriptor) throws -> MediaLibraryController {
        let media = serverCacheClient()
        media.configure(session: session, activeEndpoint: nil)
        let pipeline = try #require(media.pipeline)
        let request = try #require(media.imageRequest(for: descriptor))
        pipeline.cache.storeCachedData(jpeg(), for: request)
        let cache = try #require(pipeline.configuration.dataCache as? MediaDiskCache)
        cache.flush()
        return media
    }

    private func expectCacheMiss(_ request: ImageRequest, pipeline: ImagePipeline) async throws {
        do {
            _ = try await pipeline.imageTask(with: request).response
            Issue.record("An uncached offline thumbnail unexpectedly loaded")
        } catch {
            guard case .dataMissingInCache = error else { throw error }
        }
    }

    private func makeSession() -> AccountSession {
        AccountSession(apiURL: URL(string: "http://127.0.0.1:1/api")!, accessToken: "offline-cache-test",
                       userID: UUID().uuidString, userEmail: "offline@example.invalid", name: "Offline test",
                       isAdmin: false, serverVersion: AccountSession.fixture.serverVersion)
    }

    private func thumbnail() -> MediaRequestDescriptor {
        .init(assetID: "cached-thumbnail", updatedAt: Date(timeIntervalSince1970: 1_700_000_000),
              derivative: .thumbnail, targetPixels: .init(width: 222, height: 222))
    }

    private func summary(id: String, revision: Date) -> TimelineAssetSummary {
        .init(id: id, ownerID: "offline-test", capturedAt: .now, uploadedAt: .now, localOffsetHours: 8, mediaKind: .image,
              durationMilliseconds: nil, aspectRatio: 1, isFavorite: false, visibility: .timeline, livePhotoVideoID: nil,
              stack: nil, projectionType: nil, thumbhash: nil, thumbnailRevision: revision)
    }

    private func jpeg() -> Data {
        UIGraphicsImageRenderer(size: CGSize(width: 12, height: 18)).image { context in
            UIColor.systemBlue.setFill()
            context.fill(CGRect(x: 0, y: 0, width: 12, height: 18))
        }.jpegData(compressionQuality: 0.8)!
    }
}

@MainActor private final class DeviceThumbnailFixtureReader: LocalPhotoMediaReading {
    let result: UIImage
    var reads = 0
    var version = "initial"
    var requestedPixels: MediaPixelSize?

    init(image: UIImage) {
        result = image
    }

    func prepareThumbnailSourceVersion(for _: LocalPhotoIdentity, validateContext: @MainActor () throws -> Void) async throws -> String? {
        try validateContext(); return version
    }

    func cachedThumbnailSourceVersion(for _: LocalPhotoIdentity, validateContext: @MainActor () throws -> Void) throws -> String? {
        try validateContext(); return version
    }

    func image(for _: LocalPhotoIdentity, targetPixels: MediaPixelSize, validateContext: @MainActor () throws -> Void) async throws -> UIImage? {
        try validateContext(); reads += 1; requestedPixels = targetPixels; return result
    }

    func playerItem(for _: LocalPhotoIdentity, validateContext: @MainActor () throws -> Void) async throws -> AVPlayerItem? {
        try validateContext(); return nil
    }
}

private final class OfflineThumbnailLoader: DataLoading, @unchecked Sendable {
    private let lock = NSLock()
    private let data: Data
    private var count = 0

    var loadCount: Int {
        lock.withLock { count }
    }

    init(data: Data) {
        self.data = data
    }

    func loadData(with request: URLRequest, didReceiveData: @escaping @Sendable (Data, URLResponse) -> Void,
                  completion: @escaping @Sendable (Error?) -> Void) -> any Cancellable
    {
        lock.withLock { count += 1 }
        didReceiveData(data, URLResponse(url: request.url!, mimeType: "image/jpeg", expectedContentLength: data.count, textEncodingName: nil))
        completion(nil)
        return OfflineThumbnailCancellation()
    }
}

private struct OfflineThumbnailCancellation: Cancellable {
    func cancel() {}
}
