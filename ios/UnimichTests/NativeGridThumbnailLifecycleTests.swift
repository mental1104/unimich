import Nuke
import SwiftUI
import Testing
import UIKit
@testable import Unimich

@Suite("Reusable grid thumbnails retire hidden work")
@MainActor struct NativeGridThumbnailLifecycleTests {
    private var sampleHash: String {
        Data([32, 8, 72, 7, 0] + Array(repeating: UInt8(0x8F), count: 19)).base64EncodedString()
    }

    @Test func previewRejectsTruncatedAndInvalidHashes() throws {
        let preview = try #require(TimelineThumbhashPreview.image(sampleHash))
        #expect(preview.width == 3 && preview.height == 3)
        #expect(TimelineThumbhashPreview.image(String(sampleHash.dropLast(4))) == nil)
        #expect(TimelineThumbhashPreview.image("invalid") == nil)
        #expect(TimelineThumbhashPreview.image(nil) == nil)
    }

    @Test func reuseClearsPreviewBeforeNextRequest() {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 100, height: 100))
        window.isHidden = false
        defer { window.isHidden = true }
        let view = NativeGridThumbnailView()
        window.addSubview(view)
        let pipeline = ImagePipeline()
        defer { view.cancel(); pipeline.invalidate() }
        var config = NativeGridThumbnail(assetID: "first", request: ImageRequest(id: "first", image: { throw CancellationError() }),
                                         pipeline: pipeline, contentMode: .fill, cornerRadius: 0, imageScale: 1, placeholder: nil,
                                         didLoad: { _, _ in Issue.record("Preview counted as image") }, didFail: { _ in })
        config.thumbhash = sampleHash
        view.configure(config)
        #expect(view.diagnosticHasPreview && !view.diagnosticHasImage)
        view.cancelGridThumbnailTask(clearImage: true)
        #expect(!view.diagnosticHasPreview)
    }

    /// 缩放遮住原生格子时，UIKit 不保证恢复 alpha 后再布局；当前请求必须由交接恢复。
    @Test(arguments: [false, true])
    func presentationHandoffResumesCurrentThumbnail(completesWhileHidden: Bool) async throws {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 320, height: 320))
        let root = UIViewController(); window.rootViewController = root; window.isHidden = false
        defer { window.isHidden = true; window.rootViewController = nil }
        let cell = TimelineSemanticCollectionCell(frame: CGRect(x: 0, y: 0, width: 100, height: 100))
        root.view.addSubview(cell)
        let photo = cell.setNativePhotoContent(compact: true)
        let gate = GridLifecycleImageGate(), pipeline = ImagePipeline()
        defer { photo.thumbnail.cancel(); pipeline.invalidate() }
        let image = try ImageContainer(image: #require(UIImage(systemName: "photo")))
        var delivered = 0
        if !completesWhileHidden {
            cell.setPresentationVisible(false)
        }
        photo.thumbnail.configure(.init(assetID: "handoff", request: ImageRequest(id: UUID().uuidString, image: { try await gate.load() }),
                                        pipeline: pipeline, contentMode: .fill, cornerRadius: 0, imageScale: 1, placeholder: nil,
                                        didLoad: { _, _ in delivered += 1 }, didFail: { _ in Issue.record("Unexpected handoff failure") }, engine: ThumbnailEngine(), thumbhash: sampleHash))
        cell.resumePhotoTasks(); photo.thumbnail.layoutIfNeeded()
        if completesWhileHidden {
            try await waitForGridLifecycle { await gate.started == 1 }
            #expect(photo.thumbnail.diagnosticHasPreview)
            cell.setPresentationVisible(false)
            await gate.finish(image)
            try await waitForGridLifecycle { photo.thumbnail.diagnosticLoadState == "notVisible" }
        } else {
            #expect(await gate.started == 0)
            await gate.finish(image)
        }
        #expect(delivered == 0)
        // 只执行已有布局失效，不主动 setNeedsLayout 或再次配置；测试窗口没有显示刷新驱动。
        cell.setPresentationVisible(true)
        photo.thumbnail.layoutIfNeeded()
        try await waitForGridLifecycle { photo.thumbnail.diagnosticHasImage && delivered == 1 }
        #expect(!photo.thumbnail.diagnosticShowsRetry)
        #expect(photo.thumbnail.layer.contents == nil)
    }

    @Test func fullDemandQueueRecoversWithoutTouchingRetry() async throws {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 320, height: 320))
        let root = UIViewController(); window.rootViewController = root; window.isHidden = false
        defer { window.isHidden = true; window.rootViewController = nil }
        let view = NativeGridThumbnailView(); view.frame = CGRect(x: 0, y: 0, width: 100, height: 100)
        root.view.addSubview(view)
        let engine = ThumbnailEngine(concurrency: 1, capacity: 1), blocker = GridLifecycleImageGate(), ready = GridLifecycleImageGate()
        let pipeline = ImagePipeline()
        defer { view.cancel(); engine.cancelAll(); pipeline.invalidate() }
        let image = try ImageContainer(image: #require(UIImage(systemName: "photo")))
        await ready.finish(image)
        let active = Task { try await engine.response(for: ImageRequest(id: UUID().uuidString, image: { try await blocker.load() }), pipeline: pipeline, priority: .high) }
        try await waitForGridLifecycle { await blocker.started == 1 }
        var delivered = 0, failures = 0
        view.configure(.init(assetID: "waiting", request: ImageRequest(id: UUID().uuidString, image: { try await ready.load() }),
                             pipeline: pipeline, contentMode: .fill, cornerRadius: 0, imageScale: 1, placeholder: nil,
                             didLoad: { _, _ in delivered += 1 }, didFail: { _ in failures += 1 }, engine: engine))
        try await Task.sleep(for: .milliseconds(100))
        #expect(failures == 0)
        #expect(!view.diagnosticShowsRetry)
        await blocker.finish(image); _ = try await active.value
        try await waitForGridLifecycle { delivered == 1 }
        #expect(failures == 0)
        #expect(engine.demandCount == 0)
    }

    @Test func unconfirmedPhotoSourceRecoversAfterOriginalRetryBudget() async throws {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 320, height: 320))
        let root = UIViewController(); window.rootViewController = root; window.isHidden = false
        defer { window.isHidden = true; window.rootViewController = nil }
        let view = NativeGridThumbnailView(); view.frame = CGRect(x: 0, y: 0, width: 100, height: 100)
        root.view.addSubview(view)
        let gate = GridLifecyclePendingSource(), pipeline = ImagePipeline()
        defer { view.cancel(); pipeline.invalidate() }
        var delivered = 0, failures = 0
        view.configure(.init(assetID: "preparing", request: ImageRequest(id: UUID().uuidString, image: { try await gate.load() }),
                             pipeline: pipeline, contentMode: .fill, cornerRadius: 0, imageScale: 1, placeholder: nil,
                             didLoad: { _, _ in delivered += 1 }, didFail: { _ in failures += 1 }, engine: ThumbnailEngine()))
        try await waitForGridLifecycle { await gate.started >= 4 }
        #expect(failures == 0)
        #expect(!view.diagnosticShowsRetry)
        try await gate.finish(ImageContainer(image: #require(UIImage(systemName: "photo"))))
        try await waitForGridLifecycle { delivered == 1 }
        #expect(failures == 0)
    }

    @Test(arguments: [false, true])
    func completedImageCannotPublishHiddenBookkeepingOrReloadOnReturn(usesEngine: Bool) async throws {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 320, height: 320))
        let root = UIViewController(); window.rootViewController = root; window.isHidden = false
        defer { window.isHidden = true; window.rootViewController = nil }
        let view = NativeGridThumbnailView(); view.frame = CGRect(x: 0, y: 0, width: 100, height: 100)
        root.view.addSubview(view)
        let gate = GridLifecycleImageGate(), pipeline = ImagePipeline()
        defer { view.cancel(); pipeline.invalidate() }
        let image = try #require(UIImage(systemName: "photo"))
        await gate.finish(ImageContainer(image: image))
        var deliveries = 0
        let value = NativeGridThumbnail(assetID: "completed", request: ImageRequest(id: UUID().uuidString, image: { try await gate.load() }),
                                        pipeline: pipeline, contentMode: .fit, cornerRadius: 0, imageScale: 1, placeholder: nil,
                                        didLoad: { _, _ in deliveries += 1 }, didFail: { _ in }, engine: usesEngine ? ThumbnailEngine() : nil)
        view.configure(value)
        try await waitForGridLifecycle { deliveries == 1 }
        view.cancelGridThumbnailTask(clearImage: false)
        root.view.isHidden = true
        view.configure(value); view.layoutIfNeeded()
        try await Task.sleep(for: .milliseconds(100))
        #expect(deliveries == 1)
        root.view.isHidden = false
        view.resumeGridThumbnailTask(); view.configure(value); view.layoutIfNeeded()
        try await waitForGridLifecycle { deliveries == 2 }
        #expect(await gate.started == 1)
    }

    /// willDisplay 只恢复视图而不再次配置；当前回调不能因缓存已完成而丢失，也不能重载资源。
    @Test(arguments: [false, true])
    func completedImageConfiguredWhileSuspendedReplaysCurrentCallbackOnResume(usesEngine: Bool) async throws {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 320, height: 320))
        let root = UIViewController(); window.rootViewController = root; window.isHidden = false
        defer { window.isHidden = true; window.rootViewController = nil }
        let view = NativeGridThumbnailView(); view.frame = CGRect(x: 0, y: 0, width: 100, height: 100)
        root.view.addSubview(view)
        let gate = GridLifecycleImageGate(), pipeline = ImagePipeline()
        let engine = usesEngine ? ThumbnailEngine() : nil
        defer { view.cancel(); pipeline.invalidate() }
        let image = try #require(UIImage(systemName: "photo"))
        await gate.finish(ImageContainer(image: image))
        let request = ImageRequest(id: UUID().uuidString, image: { try await gate.load() })
        var original = 0, current = 0
        func value(_ callback: @escaping () -> Void) -> NativeGridThumbnail {
            .init(assetID: "same-asset", request: request, pipeline: pipeline, contentMode: .fit,
                  cornerRadius: 0, imageScale: 1, placeholder: nil, didLoad: { _, _ in callback() },
                  didFail: { _ in }, engine: engine)
        }
        view.configure(value { original += 1 })
        try await waitForGridLifecycle { original == 1 }
        view.cancelGridThumbnailTask(clearImage: false)
        view.configure(value { current += 1 })
        view.layoutIfNeeded()
        try await Task.sleep(for: .milliseconds(50))
        #expect(current == 0)
        view.resumeGridThumbnailTask(); view.layoutIfNeeded()
        try await waitForGridLifecycle { current == 1 }
        #expect(original == 1 && current == 1)
        #expect(await gate.started == 1)
    }

    @Test(arguments: [false, true], [false, true])
    func suspendedConfigurationCannotRestartAndLateImageCannotReplaceNewAsset(_ hideParent: Bool, usesEngine: Bool) async throws {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 320, height: 320))
        let root = UIViewController(); window.rootViewController = root; window.isHidden = false
        defer { window.isHidden = true; window.rootViewController = nil }
        let view = NativeGridThumbnailView(); view.frame = CGRect(x: 0, y: 0, width: 100, height: 100)
        root.view.addSubview(view)
        let first = GridLifecycleImageGate(), second = GridLifecycleImageGate()
        let engine = usesEngine ? ThumbnailEngine() : nil
        let pipeline = ImagePipeline()
        defer { view.cancel(); pipeline.invalidate() }
        let image = try #require(UIImage(systemName: "photo"))
        let requestNamespace = UUID().uuidString
        var delivered: [String] = []
        func configuration(_ id: String, _ gate: GridLifecycleImageGate) -> NativeGridThumbnail {
            .init(assetID: id, request: ImageRequest(id: requestNamespace + id, image: { try await gate.load() }),
                  pipeline: pipeline, contentMode: .fit, cornerRadius: 0, imageScale: 1, placeholder: nil,
                  didLoad: { _, _ in delivered.append(id) }, didFail: { _ in }, engine: engine)
        }
        view.configure(configuration("first", first))
        try await waitForGridLifecycle { await first.started == 1 }
        view.cancelGridThumbnailTask(clearImage: false)
        root.view.isHidden = hideParent
        view.configure(configuration("second", second))
        view.layoutIfNeeded()
        await first.finish(ImageContainer(image: image))
        try await Task.sleep(for: .milliseconds(100))
        #expect(await second.started == 0)
        #expect(delivered.isEmpty)
        root.view.isHidden = false
        view.resumeGridThumbnailTask(); view.layoutIfNeeded()
        try await waitForGridLifecycle { await second.started == 1 }
        await second.finish(ImageContainer(image: image))
        try await waitForGridLifecycle { delivered == ["second"] }
        let firstCount = await first.started, secondCount = await second.started
        #expect(firstCount == 1 && secondCount == 1)
    }
}

private actor GridLifecyclePendingSource {
    private(set) var started = 0
    private var result: ImageContainer?

    func load() throws -> ImageContainer {
        started += 1
        guard let result else { throw LocalPhotoDisplayEvidencePending.photoSourceNotConfirmed }
        return result
    }

    func finish(_ image: ImageContainer) {
        result = image
    }
}

private actor GridLifecycleImageGate {
    private(set) var started = 0
    private var result: ImageContainer?
    private var waiters: [CheckedContinuation<ImageContainer, any Error>] = []

    func load() async throws -> ImageContainer {
        started += 1
        if let result {
            return result
        }
        return try await withCheckedThrowingContinuation { waiters.append($0) }
    }

    func finish(_ image: ImageContainer) {
        result = image
        for waiter in waiters {
            waiter.resume(returning: image)
        }
        waiters.removeAll()
    }
}

@MainActor private func waitForGridLifecycle(_ condition: () async -> Bool) async throws {
    let deadline = ContinuousClock.now.advanced(by: .seconds(5))
    while await !condition() {
        guard ContinuousClock.now < deadline else {
            Issue.record("Grid lifecycle condition did not complete before deadline")
            throw CancellationError()
        }
        try await Task.sleep(for: .milliseconds(10))
    }
}
