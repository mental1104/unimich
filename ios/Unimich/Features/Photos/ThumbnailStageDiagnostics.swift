#if DEBUG
    import Foundation
    import Nuke

    /// A bounded, opt-in timeline. Asset identities stay in memory; reports use run-local tokens.
    @MainActor final class ThumbnailStageDiagnostics {
        static let shared: ThumbnailStageDiagnostics? = ProcessInfo.processInfo.arguments.contains("-remmich-thumbnail-stage-tracing") ? .init() : nil

        private nonisolated struct Event: Encodable, Sendable {
            let stage: String
            let milliseconds: Double
        }

        private nonisolated struct Entry: Encodable, Sendable {
            let token: Int
            var events: [Event] = []
            var eventsTruncated = false
        }

        private nonisolated struct Report: Encodable, Sendable {
            let run: String?
            let recordedAt: Date
            let elapsedMilliseconds: Double
            let assetLimitReached: Bool
            let entries: [Entry]
            let note = "Opt-in DEBUG stage timestamps; shared/coalesced loads may overlap. Not an FPS benchmark. No asset identities or media content."
        }

        private var beganAt: Double?
        private var entries: [String: Entry] = [:]
        private var saveTask: Task<Void, Never>?
        private let outputURL: URL
        private let enabled: Bool
        private nonisolated static let requested = ProcessInfo.processInfo.arguments.contains("-remmich-thumbnail-stage-tracing")
        private static let writer = DispatchQueue(label: "Remmich.ThumbnailStages", qos: .utility)

        var isArmed: Bool {
            beganAt != nil
        }

        var capturedAssetCount: Int {
            entries.count
        }

        static func context(_ stage: String) {
            shared?.record(assetID: "__context", stage: stage)
        }

        init(enabled: Bool = true, outputURL: URL = URL.applicationSupportDirectory.appendingPathComponent("thumbnail-stages-debug.json")) {
            self.enabled = enabled
            self.outputURL = outputURL
        }

        func arm() {
            guard enabled, beganAt == nil else { return }
            beganAt = ProcessInfo.processInfo.systemUptime
            record(assetID: "__context", stage: "capture.armed")
        }

        /// 在工作执行器捕获时间，避免把主线程接收延迟误算成 SQLite 执行时间。
        nonisolated static func worker(assetID: String, stage: String) {
            guard requested else { return }
            let uptime = ProcessInfo.processInfo.systemUptime
            Task { @MainActor in shared?.record(assetID: assetID, stage: stage, uptime: uptime) }
        }

        func record(assetID: String, stage: String, uptime: Double = ProcessInfo.processInfo.systemUptime) {
            guard enabled, let beganAt else { return }
            let elapsed = uptime - beganAt
            guard elapsed >= 0, elapsed < 120 else { return }
            if entries[assetID] == nil {
                guard entries.count < 256 else { return }
                entries[assetID] = Entry(token: entries.count + 1)
            }
            if entries[assetID]!.events.count == 96 {
                entries[assetID]!.events.remove(at: 24)
                entries[assetID]!.eventsTruncated = true
            }
            entries[assetID]!.events.append(Event(stage: stage, milliseconds: elapsed * 1000))
            guard saveTask == nil else { return }
            saveTask = Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(500))
                guard let self else { return }
                saveTask = nil
                await flush()
            }
        }

        func flush() async {
            guard enabled, let beganAt else { return }
            let arguments = ProcessInfo.processInfo.arguments
            let runIndex = arguments.firstIndex(of: "-remmich-live-run")
            let run = runIndex.flatMap { arguments.indices.contains($0 + 1) ? arguments[$0 + 1] : nil }
            let ordered = entries.values.sorted { $0.token < $1.token }.map { entry in
                var value = entry
                value.events.sort { $0.milliseconds < $1.milliseconds }
                return value
            }
            let report = Report(run: run, recordedAt: Date(), elapsedMilliseconds: (ProcessInfo.processInfo.systemUptime - beganAt) * 1000,
                                assetLimitReached: entries.count == 256, entries: ordered)
            await Self.write(report, to: outputURL)
        }

        private static func write(_ report: Report, to url: URL) async {
            await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
                writer.async { @Sendable in
                    defer { continuation.resume() }
                    let encoder = JSONEncoder()
                    encoder.dateEncodingStrategy = .iso8601
                    guard let data = try? encoder.encode(report) else { return }
                    try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
                    try? data.write(to: url, options: .atomic)
                }
            }
        }
    }

    /// 仅观测 Nuke 原生事件；不替换解码器、缓存键、认证或加载实现。
    final nonisolated class ThumbnailPipelineStageObserver: ImagePipeline.Delegate {
        static let assetKey: ImageRequest.UserInfoKey = "remmich-thumbnail-trace"

        @ImagePipelineActor
        func willLoadData(for request: ImageRequest, urlRequest: URLRequest, pipeline _: ImagePipeline) async throws -> URLRequest {
            record("transport.begin", request: request)
            return urlRequest
        }

        func imageDecoder(for context: ImageDecodingContext, pipeline: ImagePipeline) -> (any ImageDecoding)? {
            if context.isCompleted {
                // 数据已齐、解码器尚未进入队列；到完成事件的区间包含解码排队及后处理。
                record(context.cacheType == .disk ? "decode.ready.disk" : "decode.ready", request: context.request)
            }
            return pipeline.configuration.makeImageDecoder(context)
        }

        func imageTask(_ task: ImageTask, didReceiveEvent event: ImageTask.Event, pipeline _: ImagePipeline) {
            switch event {
            case let .progress(progress) where progress.total > 0 && progress.completed == progress.total:
                record("transport.bytesComplete", request: task.request)
            case .finished(.success): record("pipeline.complete", request: task.request)
            case .finished(.failure): record("pipeline.failed", request: task.request)
            default: break
            }
        }

        private func record(_ stage: String, request: ImageRequest) {
            guard let id = request.userInfo[Self.assetKey] as? String else { return }
            ThumbnailStageDiagnostics.worker(assetID: id.lowercased(), stage: stage)
        }
    }
#endif
