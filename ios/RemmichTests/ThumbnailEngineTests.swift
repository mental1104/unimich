import Nuke
import Testing
import UIKit
@testable import Remmich

@Suite("Photo thumbnail demand ownership", .serialized)
@MainActor struct ThumbnailEngineTests {
    @Test func visibleDemandPausesSpeculationAndSharedImageSurvives() async throws {
        let engine = ThumbnailEngine(concurrency: 2), gate = EngineImageGate(), pipeline = pipeline()
        let preloader = IncrementalThumbnailPreloader<String>()
        defer { preloader.cancelAll(); engine.cancelAll(); pipeline.invalidate() }
        engine.visibleDemandChanged = { preloader.setSuspended($0 > 0) }
        preloader.update(["shared"], operation: { id in
            do {
                _ = try await engine.response(for: request(id, gate: gate), pipeline: pipeline, priority: .low, speculative: true)
                return true
            } catch { return false }
        })
        try await wait { await gate.started == ["shared"] }
        let visible = Task { try await engine.response(for: request("shared", gate: gate), pipeline: pipeline, priority: .high) }
        try await wait { preloader.isSuspended && engine.demandCount == 1 }
        preloader.update(["next"], operation: { id in
            do {
                _ = try await engine.response(for: request(id, gate: gate), pipeline: pipeline, priority: .low, speculative: true)
                return true
            } catch { return false }
        })
        #expect(await gate.started == ["shared"])
        await gate.finish("shared"); _ = try await visible.value
        try await wait { await gate.started == ["shared", "next"] }
        #expect(!preloader.isSuspended)
        await gate.finish("next")
        try await wait { preloader.statistics.completed == 1 && engine.demandCount == 0 }
        #expect(preloader.statistics.cancelled == 1)
    }

    @Test func visibleRoleWinsOverHigherSpeculativePriority() async throws {
        let engine = ThumbnailEngine(concurrency: 1), gate = EngineImageGate(), pipeline = pipeline()
        defer { engine.cancelAll(); pipeline.invalidate() }
        let active = Task { try await engine.response(for: request("active", gate: gate), pipeline: pipeline, priority: .normal) }
        try await wait { await gate.started == ["active"] }
        let speculative = Task { try await engine.response(for: request("speculative", gate: gate), pipeline: pipeline, priority: .veryHigh, speculative: true) }
        let visible = Task { try await engine.response(for: request("visible", gate: gate), pipeline: pipeline, priority: .normal) }
        try await wait { engine.queuedCount == 2 }
        await gate.finish("active"); _ = try await active.value
        try await wait { await gate.started == ["active", "visible"] }
        await gate.finish("visible"); _ = try await visible.value
        try await wait { await gate.started == ["active", "visible", "speculative"] }
        await gate.finish("speculative"); _ = try await speculative.value
    }

    @Test func oneConsumerCancellationDoesNotCancelSharedVisibleDemand() async throws {
        let engine = ThumbnailEngine(concurrency: 1), gate = EngineImageGate(), pipeline = pipeline()
        defer { pipeline.invalidate() }
        let request = request("shared", gate: gate)
        let first = Task { try await engine.response(for: request, pipeline: pipeline, priority: .low) }
        let second = Task { try await engine.response(for: request, pipeline: pipeline, priority: .high) }
        try await wait { engine.demandCount == 2 && engine.runningCount == 1 }
        first.cancel()
        await #expect(throws: CancellationError.self) { try await first.value }
        #expect(engine.demandCount == 1 && engine.runningCount == 1)
        try await wait { await gate.started == ["shared"] }
        await gate.finish("shared")
        let response = try await second.value
        #expect(response.image.size.width > 0)
        #expect(engine.demandCount == 0 && engine.runningCount == 0)
        #expect(await gate.started == ["shared"])
    }

    @Test func visibleJoinRaisesQueuedPrefetchAboveOtherQueuedWork() async throws {
        let engine = ThumbnailEngine(concurrency: 1), gate = EngineImageGate(), pipeline = pipeline()
        defer { pipeline.invalidate() }
        let blocker = Task { try await engine.response(for: request("blocker", gate: gate), pipeline: pipeline, priority: .normal) }
        try await wait { await gate.started == ["blocker"] }
        let low = Task { try await engine.response(for: request("promoted", gate: gate), pipeline: pipeline, priority: .low) }
        let normal = Task { try await engine.response(for: request("normal", gate: gate), pipeline: pipeline, priority: .normal) }
        try await wait { engine.queuedCount == 2 }
        let visible = Task { try await engine.response(for: request("promoted", gate: gate), pipeline: pipeline, priority: .high) }
        try await wait { engine.demandCount == 4 }
        await gate.finish("blocker"); _ = try await blocker.value
        try await wait { await gate.started == ["blocker", "promoted"] }
        #expect(engine.runningCount == 1 && engine.queuedCount == 1)
        await gate.finish("promoted"); _ = try await low.value; _ = try await visible.value
        try await wait { await gate.started == ["blocker", "promoted", "normal"] }
        await gate.finish("normal"); _ = try await normal.value
        #expect(engine.demandCount == 0)
    }

    @Test func boundedQueueRejectsExcessAndCancelledQueuedWorkNeverStarts() async throws {
        let engine = ThumbnailEngine(concurrency: 1, capacity: 2), gate = EngineImageGate(), pipeline = pipeline()
        defer { pipeline.invalidate() }
        let active = Task { try await engine.response(for: request("active", gate: gate), pipeline: pipeline, priority: .normal) }
        try await wait { await gate.started == ["active"] }
        let queued = Task { try await engine.response(for: request("queued", gate: gate), pipeline: pipeline, priority: .low) }
        try await wait { engine.queuedCount == 1 }
        await #expect(throws: ThumbnailEngine.Failure.self) {
            try await engine.response(for: request("excess", gate: gate), pipeline: pipeline, priority: .low)
        }
        queued.cancel(); active.cancel()
        await #expect(throws: CancellationError.self) { try await queued.value }
        await #expect(throws: CancellationError.self) { try await active.value }
        await gate.finish("active")
        #expect(engine.demandCount == 0 && engine.runningCount == 0 && engine.queuedCount == 0)
        #expect(await gate.started == ["active"])
    }

    @Test func identicalAssetKeysInDifferentPipelinesDoNotShareAuthority() async throws {
        let engine = ThumbnailEngine(concurrency: 2), firstGate = EngineImageGate(), secondGate = EngineImageGate()
        let firstPipeline = pipeline(), secondPipeline = pipeline()
        defer { firstPipeline.invalidate(); secondPipeline.invalidate() }
        let first = Task { try await engine.response(for: request("same-key", gate: firstGate), pipeline: firstPipeline, priority: .high) }
        let second = Task { try await engine.response(for: request("same-key", gate: secondGate), pipeline: secondPipeline, priority: .high) }
        try await wait { engine.runningCount == 2 }
        try await wait {
            let firstCount = await firstGate.started.count
            let secondCount = await secondGate.started.count
            return firstCount == 1 && secondCount == 1
        }
        await firstGate.finish("same-key"); await secondGate.finish("same-key")
        _ = try await first.value; _ = try await second.value
        #expect(engine.demandCount == 0)
    }

    @Test func retiringAllDemandCannotLetLateWorkRetireItsReplacement() async throws {
        let engine = ThumbnailEngine(concurrency: 1), oldGate = EngineImageGate(), newGate = EngineImageGate(), pipeline = pipeline()
        defer { pipeline.invalidate() }
        let old = Task { try await engine.response(for: request("reused-key", gate: oldGate), pipeline: pipeline, priority: .high) }
        try await wait { await oldGate.started.count == 1 }
        engine.cancelAll()
        await #expect(throws: CancellationError.self) { try await old.value }
        let replacement = Task { try await engine.response(for: request("reused-key", gate: newGate), pipeline: pipeline, priority: .high) }
        try await wait { await newGate.started.count == 1 }
        await oldGate.finish("reused-key")
        try await Task.sleep(for: .milliseconds(30))
        #expect(engine.demandCount == 1 && engine.runningCount == 1)
        await newGate.finish("reused-key")
        _ = try await replacement.value
        #expect(engine.demandCount == 0 && engine.runningCount == 0)
    }

    @Test func decodedMemoryHitCreatesNoLoadingDemand() async throws {
        let engine = ThumbnailEngine(), gate = EngineImageGate()
        var configuration = ImagePipeline.Configuration()
        configuration.imageCache = ImageCache(costLimit: 1024 * 1024)
        let pipeline = ImagePipeline(configuration: configuration)
        defer { pipeline.invalidate() }
        let request = request("memory", gate: gate)
        let image = try #require(UIImage(systemName: "photo"))
        pipeline.cache.storeCachedImage(ImageContainer(image: image), for: request, caches: [.memory])
        let result = try await engine.response(for: request, pipeline: pipeline, priority: .high)
        #expect(result.image === image)
        #expect(engine.demandCount == 0 && engine.runningCount == 0)
        #expect(await gate.started.isEmpty)
    }

    private func pipeline() -> ImagePipeline {
        var configuration = ImagePipeline.Configuration()
        configuration.imageCache = nil; configuration.dataCache = nil
        // Prove engine coalescing, independently of Nuke's own coalescing.
        configuration.isTaskCoalescingEnabled = false
        return ImagePipeline(configuration: configuration)
    }

    private func request(_ id: String, gate: EngineImageGate) -> ImageRequest {
        ImageRequest(id: id, image: { await gate.load(id) })
    }

    private func wait(_ condition: () async -> Bool) async throws {
        let end = ContinuousClock.now.advanced(by: .seconds(8))
        while await !condition() {
            guard ContinuousClock.now < end else { Issue.record("Thumbnail demand did not settle"); throw CancellationError() }
            try await Task.sleep(for: .milliseconds(10))
        }
    }
}

private actor EngineImageGate {
    private(set) var started: [String] = []
    private var waiters: [String: CheckedContinuation<ImageContainer, Never>] = [:]
    private var completed: Set<String> = []
    func load(_ id: String) async -> ImageContainer {
        started.append(id)
        if completed.contains(id) {
            return image()
        }
        return await withCheckedContinuation { waiters[id] = $0 }
    }

    func finish(_ id: String) {
        completed.insert(id)
        waiters.removeValue(forKey: id)?.resume(returning: image())
    }

    private func image() -> ImageContainer {
        ImageContainer(image: UIImage(systemName: "photo")!)
    }
}
