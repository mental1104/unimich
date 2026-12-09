#if DEBUG
    import Foundation

    /// Bounded startup timing only; no media, account IDs, routes or credentials.
    @MainActor enum StartupReadinessTrace {
        private static var startedAt: Date?
        private static var events: [[String: Any]] = []
        private static var launchStartedAt: Date?
        private static var sampler: GridMainThreadStallSampler?
        private static var heartbeat: Task<Void, Never>?

        /// 在构建账号协调器之前开始；仅显式诊断启动采样，不记录媒体或账号身份。
        static func prepareLaunch() {
            guard launchStartedAt == nil else { return }
            launchStartedAt = Date()
            guard ProcessInfo.processInfo.arguments.contains("-remmich-startup-sampling") else { return }
            ThumbnailStageDiagnostics.shared?.arm()
            sampler = GridMainThreadStallSampler(outputURL: URL.documentsDirectory.appendingPathComponent("startup-main-thread-stalls.json"), enabled: true)
            sampler?.beginWindow()
            heartbeat = Task {
                for _ in 0 ..< 6000 {
                    do { try await Task.sleep(for: .milliseconds(10)) } catch { return }
                    sampler?.heartbeat()
                }
                sampler?.endWindow()
            }
        }

        static func begin(at date: Date) {
            startedAt = date
            events = []
            record("sessionStart")
        }

        static func record(_ stage: String) {
            record(stage, counts: [:])
        }

        static func backupQueueRestored(jobCount: Int, materializedRows: Int) {
            record("backupQueuePublished", counts: ["jobCount": jobCount, "materializedRows": materializedRows])
        }

        private static func record(_ stage: String, counts: [String: Int]) {
            guard let startedAt, events.count < 16 else { return }
            let now = Date()
            var event: [String: Any] = ["stage": stage, "elapsedMs": Int(now.timeIntervalSince(startedAt) * 1000),
                                        "launchElapsedMs": Int(now.timeIntervalSince(launchStartedAt ?? startedAt) * 1000)]
            for (key, value) in counts {
                event[key] = value
            }
            events.append(event)
            let payload: [String: Any] = ["recordedAt": now.timeIntervalSince1970, "events": events,
                                          "launchStartedAt": (launchStartedAt ?? startedAt).timeIntervalSince1970]
            if let data = try? JSONSerialization.data(withJSONObject: payload, options: [.sortedKeys]) {
                try? data.write(to: URL.documentsDirectory.appendingPathComponent("remmich-startup-readiness.json"), options: .atomic)
            }
        }
    }
#endif
