import Foundation
import Nuke

/// Owns grid demand independently of cells. Nuke remains the source-validated
/// transport/decode/cache adapter; a consumer cancels only its own subscription.
@MainActor final class ThumbnailEngine {
    private struct Key: Hashable {
        let pipeline: ObjectIdentifier
        let image: ImageCacheKey
        let options: ImageRequest.Options
    }

    private struct Consumer {
        let priority: ImageRequest.Priority
        let speculative: Bool
        let continuation: CheckedContinuation<ImageResponse, any Error>
    }

    private final class Entry {
        let owner = UUID()
        let sequence: UInt64
        let request: ImageRequest
        let pipeline: ImagePipeline
        let diagnosticAssetID: String?
        var consumers: [UUID: Consumer] = [:]
        var imageTask: ImageTask?
        var task: Task<Void, Never>?
        var priority: ImageRequest.Priority {
            consumers.values.map(\.priority).max() ?? .veryLow
        }

        var hasVisibleConsumer: Bool {
            consumers.values.contains { !$0.speculative }
        }

        init(request: ImageRequest, pipeline: ImagePipeline, sequence: UInt64, diagnosticAssetID: String?) {
            self.request = request; self.pipeline = pipeline; self.sequence = sequence; self.diagnosticAssetID = diagnosticAssetID
        }
    }

    enum Failure: Error { case capacity }
    private let concurrency: Int
    private let capacity: Int
    private var sequence: UInt64 = 0
    private var entries: [Key: Entry] = [:]
    private var consumers: [UUID: Key] = [:]
    private var running = 0
    var visibleDemandChanged: ((Int) -> Void)?
    private var publishedVisibleDemand = 0
    private(set) var visibleDemand = 0

    private func publishVisibleDemand() {
        let count = visibleDemand
        guard count != publishedVisibleDemand else { return }
        publishedVisibleDemand = count
        visibleDemandChanged?(count)
    }

    init(concurrency: Int = 6, capacity: Int = 512) {
        self.concurrency = max(1, concurrency); self.capacity = max(1, capacity)
    }

    func cachedResponse(for request: ImageRequest, pipeline: ImagePipeline) -> ImageResponse? {
        guard !request.options.contains(.disableMemoryCacheReads),
              let image = pipeline.cache.cachedImage(for: request, caches: [.memory]), !image.isPreview else { return nil }
        return ImageResponse(container: image, request: request, cacheType: .memory)
    }

    func response(for request: ImageRequest, pipeline: ImagePipeline, priority: ImageRequest.Priority, speculative: Bool = false, diagnosticAssetID: String? = nil) async throws -> ImageResponse {
        try Task.checkCancellation()
        if let cached = cachedResponse(for: request, pipeline: pipeline) {
            return cached
        }
        let token = UUID()
        return try await withTaskCancellationHandler {
            try Task.checkCancellation()
            return try await withCheckedThrowingContinuation { continuation in
                let key = Key(pipeline: ObjectIdentifier(pipeline), image: pipeline.cache.makeImageCacheKey(for: request), options: request.options)
                let entry: Entry
                if let existing = entries[key] {
                    entry = existing
                } else {
                    guard entries.count < capacity else { continuation.resume(throwing: Failure.capacity); return }
                    sequence &+= 1
                    entry = Entry(request: request, pipeline: pipeline, sequence: sequence, diagnosticAssetID: diagnosticAssetID)
                    entries[key] = entry
                }
                consumers[token] = key
                entry.consumers[token] = Consumer(priority: priority, speculative: speculative, continuation: continuation)
                if !speculative {
                    visibleDemand += 1
                }
                entry.imageTask?.priority = entry.priority
                #if DEBUG
                    if let diagnosticAssetID {
                        ThumbnailStageDiagnostics.shared?.record(assetID: diagnosticAssetID, stage: "engine.enqueued")
                    }
                #endif
                publishVisibleDemand()
                drain()
            }
        } onCancel: {
            Task { @MainActor [weak self] in self?.cancel(token) }
        }
    }

    func cancelAll() {
        let retired = Array(entries.values)
        entries.removeAll(); consumers.removeAll(); running = 0; visibleDemand = 0
        publishVisibleDemand()
        for entry in retired {
            entry.imageTask?.cancel(); entry.task?.cancel()
            for consumer in entry.consumers.values {
                consumer.continuation.resume(throwing: CancellationError())
            }
        }
    }

    private func cancel(_ token: UUID) {
        guard let key = consumers.removeValue(forKey: token), let entry = entries[key],
              let consumer = entry.consumers.removeValue(forKey: token) else { return }
        consumer.continuation.resume(throwing: CancellationError())
        if !consumer.speculative {
            visibleDemand -= 1
        }
        publishVisibleDemand()
        if entry.consumers.isEmpty {
            entries.removeValue(forKey: key)
            if entry.task != nil {
                running -= 1
            }
            entry.imageTask?.cancel(); entry.task?.cancel()
            drain()
        } else {
            entry.imageTask?.priority = entry.priority
        }
    }

    private func drain() {
        while running < concurrency {
            guard let (key, entry) = entries.filter({ $0.value.task == nil }).max(by: { lhs, rhs in
                if lhs.value.hasVisibleConsumer != rhs.value.hasVisibleConsumer {
                    return !lhs.value.hasVisibleConsumer
                }
                return lhs.value.priority == rhs.value.priority ? lhs.value.sequence > rhs.value.sequence : lhs.value.priority < rhs.value.priority
            }) else { return }
            running += 1
            #if DEBUG
                if let id = entry.diagnosticAssetID {
                    ThumbnailStageDiagnostics.shared?.record(assetID: id, stage: "engine.started")
                }
            #endif
            var request = entry.request; request.priority = entry.priority
            let imageTask = entry.pipeline.imageTask(with: request)
            entry.imageTask = imageTask
            let owner = entry.owner
            entry.task = Task { [weak self] in
                let result: Result<ImageResponse, any Error>
                do { result = try await .success(imageTask.response) }
                catch { result = .failure(error) }
                self?.finish(key, owner: owner, result: result)
            }
        }
    }

    private func finish(_ key: Key, owner: UUID, result: Result<ImageResponse, any Error>) {
        guard let entry = entries[key], entry.owner == owner else { return }
        entries.removeValue(forKey: key); running -= 1
        visibleDemand -= entry.consumers.values.filter { !$0.speculative }.count
        publishVisibleDemand()
        for (token, consumer) in entry.consumers {
            consumers.removeValue(forKey: token)
            consumer.continuation.resume(with: result)
        }
        drain()
    }

    #if DEBUG
        var demandCount: Int {
            consumers.count
        }

        var runningCount: Int {
            running
        }

        var queuedCount: Int {
            entries.values.filter { $0.task == nil }.count
        }
    #endif
}
