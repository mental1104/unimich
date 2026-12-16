#if DEBUG
    import Foundation
    import Nuke
    import UIKit

    /// Opt-in self-inspection of this App's own normal views and media session only.
    /// No UI-event injection, system automation, fixture account or HTTP control endpoint.
    @MainActor final class LiveDeviceAcceptanceProbe {
        /// 静置诊断显式持有共享亮屏租约，并持续记录前台状态，避免把锁屏后的安静误判为稳定。
        static func observeIdleRefreshIfRequested(session: AppSessionController) async {
            guard ProcessInfo.processInfo.arguments.contains("-remmich-idle-refresh-observation") else { return }
            ThumbnailStageDiagnostics.shared?.arm()
            let activationDeadline = ContinuousClock.now.advanced(by: .seconds(10))
            while UIApplication.shared.applicationState != .active {
                guard ContinuousClock.now < activationDeadline else { return }
                do { try await Task.sleep(for: .milliseconds(100)) } catch { return }
            }
            let lease = PhotoLibraryIdleTimerLease(timer: ApplicationPhotoReconciliationIdleTimer.shared)
            lease.acquire()
            ApplicationPhotoReconciliationIdleTimer.shared.isIdleTimerDisabled = true
            defer { lease.release() }
            let deadline = ContinuousClock.now.advanced(by: .seconds(120))
            var samples: [[String: Any]] = []
            var tick = 0
            let args = ProcessInfo.processInfo.arguments
            let runIndex = args.firstIndex(of: "-remmich-live-run")
            let run = runIndex.flatMap { args.indices.contains($0 + 1) ? args[$0 + 1] : nil } ?? "manual"
            while ContinuousClock.now < deadline {
                ThumbnailStageDiagnostics.context(UIApplication.shared.applicationState == .active
                    ? "idle.foreground.active" : "idle.foreground.inactive")
                if tick.isMultiple(of: 5) {
                    let queue = await backupQueueObservation(session.media.photoBackups.jobs)
                    var sample: [String: Any] = ["recordedAt": Date().timeIntervalSince1970,
                                                 "active": UIApplication.shared.applicationState == .active,
                                                 "idleTimerDisabled": UIApplication.shared.isIdleTimerDisabled,
                                                 "photosGenerations": session.photos.diagnosticBootstrapGenerations,
                                                 "indexed": session.libraryIndex.indexedAssetCount,
                                                 "expected": session.libraryIndex.expectedAssetCount,
                                                 "backupRunning": session.media.photoBackups.running,
                                                 "backupAutomaticRunning": session.media.photoBackups.automaticRunning,
                                                 "backupNativeEnabled": session.media.photoBackups.nativeForegroundBackupEnabled,
                                                 "backupConfiguringAutomatic": session.media.photoBackups.configuringAutomatic,
                                                 "backupConnected": session.media.management.client != nil,
                                                 "gallerySyncCounts": session.media.gallerySyncCounts,
                                                 "galleryHasActiveUpload": session.media.galleryActiveUploadID != nil,
                                                 "backupPreparing": session.media.photoBackups.preparingNativeSources,
                                                 "backupProcessed": session.media.photoBackups.processed,
                                                 "backupTotal": session.media.photoBackups.total,
                                                 "backupPhaseDone": session.media.photoBackups.phaseDone,
                                                 "backupPhaseTotal": session.media.photoBackups.phaseTotal,
                                                 "queue": queue]
                    switch session.libraryIndex.status {
                    case .idle: sample["indexState"] = "idle"
                    case .indexing: sample["indexState"] = "indexing"
                    case .paused: sample["indexState"] = "paused"
                    case .upToDate: sample["indexState"] = "upToDate"
                    case let .failed(message):
                        sample["indexState"] = "failed"
                        sample["indexError"] = String(message.prefix(2048))
                            .replacingOccurrences(of: "https?://\\S+|(?i:Bearer|access.token|api.key)[^\\n]*", with: "<redacted>", options: .regularExpression)
                    }
                    samples.append(sample)
                    if let data = try? JSONSerialization.data(withJSONObject: ["run": run, "samples": samples], options: [.sortedKeys]) {
                        await writeSyncObservation(data, to: URL.documentsDirectory.appendingPathComponent("remmich-sync-status-observation.json"))
                    }
                }
                tick += 1
                do { try await Task.sleep(for: .seconds(1)) } catch { return }
            }
        }

        @concurrent private static func backupQueueObservation(_ jobs: [PhotoBackupJob]) async -> [String: Int] {
            var result: [String: Int] = [:]
            for job in jobs {
                result["stage." + job.stage.rawValue, default: 0] += 1
                if let failure = job.failure {
                    result["failure." + failure.rawValue, default: 0] += 1
                }
            }
            return result
        }

        @concurrent private static func writeSyncObservation(_ data: Data, to url: URL) async {
            try? data.write(to: url, options: .atomic)
        }

        enum Scenario: String { case cache, home, day, video, details, cohort, metadata, arrivals }
        static let current: LiveDeviceAcceptanceProbe? = {
            let args = ProcessInfo.processInfo.arguments
            guard let flag = args.firstIndex(of: "-remmich-live-acceptance"), args.indices.contains(flag + 1),
                  let scenario = Scenario(rawValue: args[flag + 1]),
                  let runFlag = args.firstIndex(of: "-remmich-live-run"), args.indices.contains(runFlag + 1),
                  let run = UUID(uuidString: args[runFlag + 1]),
                  !args.contains("-ui-testing-signed-in"), !args.contains("-ui-testing-signed-out") else { return nil }
            return .init(scenario: scenario, run: run)
        }()

        let scenario: Scenario
        var wantsVideoGrid: Bool {
            scenario == .details && ProcessInfo.processInfo.arguments.contains("-remmich-grid-videos")
        }

        private let run: UUID
        private let startedAt = Date()
        private var finished = false
        private var completing = false
        private var driven = false
        private var shellDriven = false
        private let idleLease = PhotoLibraryIdleTimerLease(timer: ApplicationPhotoReconciliationIdleTimer.shared)
        private var cacheRestores: [String: Int] = [:]
        private var measurements: [String: CGRect] = [:]
        private var visibleDateLabelFrame: CGRect?
        private var delivered: Set<String> = []
        private var memoryMounts = 0
        private var readyForVideoDisplay = false
        private var maximumVideoPosition = 0.0
        private var observations: [String: Any] = [:]
        private var timeout: Task<Void, Never>?
        private let reportURL = URL.documentsDirectory.appendingPathComponent("remmich-live-acceptance.json")

        private init(scenario: Scenario, run: UUID) {
            self.scenario = scenario; self.run = run
            idleLease.acquire()
            write(state: "starting")
            timeout = Task { [weak self] in
                let arguments = ProcessInfo.processInfo.arguments
                let duration = if arguments.contains("-remmich-grid-endurance") {
                    750
                } else if arguments.contains("-remmich-arrivals-steady") {
                    180
                } else {
                    120
                }
                try? await Task.sleep(for: .seconds(duration))
                guard !Task.isCancelled, let self, !finished else { return }
                observations["failure"] = "viewOrMediaDidNotComplete"
                finish(passed: false)
            }
        }

        struct DetailActions {
            let id: UUID
            let toggle: () -> Void
            let drag: (CGSize) -> Bool
            let cancel: () -> Void
            let dragEnded: (CGSize, CGSize) -> Void
            let interactionSettled: () -> Bool
            let infoSwipe: (CGFloat, CGFloat) -> Bool
            let infoVisible: () -> Bool
            let infoContentReady: () -> Bool
            let close: () -> Void
        }

        private var detailActions: DetailActions?
        private var detailOpeningDone = false
        private var detailImageReady = false
        private var detailPreviewOpen = false
        private var detailEvents: [[String: Any]] = []
        private var detailTask: Task<Void, Never>?
        private var heartbeatTask: Task<Void, Never>?
        private var heartbeatGaps: [Double] = []

        func detailMounted(_ actions: DetailActions) {
            guard scenario == .details, !finished else { return }
            detailOpeningDone = false
            detailImageReady = false
            detailActions = actions
            detailEvent("viewerMounted")
        }

        func detailInteractiveReady(id: UUID) {
            guard scenario == .details, !finished, detailActions?.id == id else { return }
            detailOpeningDone = true
            detailEvent("openingInputReady")
        }

        func recordVideoOpening(count: Int) {
            guard wantsVideoGrid, observations["videoOpeningCount"] == nil else { return }
            observations["videoOpeningCount"] = count
        }

        func detailOpeningFinished(id: UUID) {
            guard scenario == .details, !finished, detailActions?.id == id else { return }
            detailOpeningDone = true
            detailEvent("openingAnimationFinished")
        }

        func detailImageDelivered(id: UUID) {
            guard scenario == .details, !finished, detailActions?.id == id, !detailImageReady else { return }
            detailImageReady = true
            detailEvent("selectedImageDelivered")
        }

        func detailDisappeared(id: UUID) {
            guard scenario == .details, !finished else { return }
            if detailActions?.id == id {
                detailActions = nil
                detailEvent("viewerRemoved")
            } else {
                detailEvent("retiredViewerRemoved")
            }
        }

        func detailPreviewReady() {
            guard scenario == .details, !finished else { return }
            detailPreviewOpen = true
            detailEvent("previewReady")
        }

        func detailPreviewClosed() {
            guard scenario == .details, !finished else { return }
            detailPreviewOpen = false
            detailEvent("previewRemoved")
        }

        private func detailEvent(_ event: String, duration: Double? = nil) {
            guard detailEvents.count < 100 else { return }
            var value: [String: Any] = ["event": event, "milliseconds": Date().timeIntervalSince(startedAt) * 1000]
            if let duration {
                value["handlerMilliseconds"] = duration
            }
            detailEvents.append(value)
        }

        func recordFocusQuery(count: Int) {
            guard scenario == .details, !finished else { return }
            observations["timelineFocusQueries"] = (observations["timelineFocusQueries"] as? Int ?? 0) + 1
            observations["maxTimelineFocusItems"] = max(observations["maxTimelineFocusItems"] as? Int ?? 0, count)
        }

        private func detailWait(_ predicate: () -> Bool) async throws {
            let deadline = Date().addingTimeInterval(10)
            while !predicate() {
                guard !finished, !Task.isCancelled, Date() < deadline else { throw CancellationError() }
                try await Task.sleep(for: .milliseconds(20))
            }
        }

        func startDetails(open: @escaping () -> Bool, preview: @escaping () -> Bool, closePreview: @escaping () -> Void,
                          changeScale: ((Bool) -> Bool)? = nil, prepareGrid: (() -> Bool)? = nil)
        {
            guard scenario == .details, detailTask == nil, claimNavigation(.details) else { return }
            observations["physicalGesturesExercised"] = false
            observations["detailMethod"] = "normalAppSelectionPreviewAndPanHandlers"
            let timing = ProcessInfo.processInfo.arguments.contains("-remmich-detail-pan-timing")
            let panSampler = timing ? GridMainThreadStallSampler() : nil
            heartbeatTask = Task { [weak self] in
                var previous = Date()
                while !Task.isCancelled, let self, !finished {
                    try? await Task.sleep(for: .milliseconds(10))
                    panSampler?.heartbeat()
                    let now = Date()
                    if heartbeatGaps.count < 10000 {
                        let gap = now.timeIntervalSince(previous) * 1000
                        heartbeatGaps.append(gap)
                        if gap > 80, !timing {
                            detailEvent("heartbeatGap", duration: gap)
                        }
                    }
                    previous = now
                }
            }
            detailTask = Task { [weak self] in
                guard let self else { return }
                do {
                    let settleStartup = ProcessInfo.processInfo.arguments.contains("-remmich-grid-browse-steady")
                    try await Task.sleep(for: .seconds(settleStartup ? 30 : 2))
                    if ProcessInfo.processInfo.arguments.contains("-remmich-density-grid") {
                        try await inspectPhotoDensities(changeScale: changeScale, prepareGrid: prepareGrid)
                        heartbeatTask?.cancel()
                        completeAfterLayout(passed: true)
                        return
                    }
                    if ProcessInfo.processInfo.arguments.contains("-remmich-grid-browse") {
                        try await inspectGridBrowsing(prepareGrid: prepareGrid)
                        heartbeatTask?.cancel()
                        finish(passed: true)
                        return
                    }
                    if ProcessInfo.processInfo.arguments.contains("-remmich-detail-pinch") {
                        try await inspectPinch(open: open, changeScale: changeScale, prepareGrid: prepareGrid)
                        heartbeatTask?.cancel()
                        finish(passed: true)
                        return
                    }
                    if timing {
                        var samples: [[String: Any]] = []
                        for delay in [150, 800, 200, 900, 150, 800] {
                            try await detailWait { open() }
                            try await detailWait { detailActions != nil }
                            guard let actions = detailActions else { throw CancellationError() }
                            try await Task.sleep(for: .milliseconds(delay))
                            panSampler?.beginWindow()
                            let start = heartbeatGaps.count
                            var native = 0
                            for step in 1 ... 16 {
                                if actions.drag(CGSize(width: 0, height: step * 12)) {
                                    native += 1
                                }
                                try await Task.sleep(for: .milliseconds(16))
                            }
                            let end = heartbeatGaps.count
                            actions.dragEnded(CGSize(width: 0, height: 192), CGSize(width: 0, height: 250))
                            try await detailWait { detailActions == nil }
                            panSampler?.endWindow()
                            samples.append(["delayMs": delay, "nativeSteps": native, "thermal": ProcessInfo.processInfo.thermalState.rawValue,
                                            "dragGapsMs": Array(heartbeatGaps[start ..< end]), "returnGapsMs": Array(heartbeatGaps[end...])])
                            observations["panSamples"] = samples
                            try await Task.sleep(for: .milliseconds(400))
                        }
                        observations["detailEvents"] = detailEvents
                        heartbeatTask?.cancel()
                        finish(passed: true)
                        return
                    }
                    let fastReopen = ProcessInfo.processInfo.arguments.contains("-remmich-detail-fast-reopen")
                    let favoriteChecks = try await ViewerFavoriteSelfcheck.run()
                    observations["favoriteChecks"] = favoriteChecks
                    guard favoriteChecks.values.allSatisfy(\.self) else { throw CancellationError() }
                    let cycles = fastReopen ? 6 : 2
                    observations["fastReopenEnabled"] = fastReopen
                    observations["touchDeliveryTested"] = false
                    for iteration in 0 ..< cycles {
                        let previousViewer = detailActions?.id
                        detailOpeningDone = false; detailImageReady = false
                        try await detailWait {
                            let before = Date()
                            guard open() else { return false }
                            detailEvent("openAction-\(iteration)", duration: Date().timeIntervalSince(before) * 1000)
                            return true
                        }
                        try await detailWait { detailActions != nil && detailActions?.id != previousViewer && detailOpeningDone && detailImageReady }
                        guard let actions = detailActions else { throw CancellationError() }
                        if iteration == 0, !fastReopen {
                            await captureDetailStage("browse")
                            _ = actions.drag(CGSize(width: 0, height: -24))
                            actions.cancel()
                            try await detailWait { actions.interactionSettled() && !actions.infoVisible() }
                            observations["interruptedInfoRevealRestoresPhoto"] = true
                            guard actions.infoSwipe(-22, -120) else { throw CancellationError() }
                            try await detailWait { actions.infoVisible() && actions.infoContentReady() }
                            observations["infoContentLoaded"] = true
                            try await Task.sleep(for: .milliseconds(500))
                            await captureDetailStage("info")
                            observations["swipeUpShowsInfo"] = true
                            _ = actions.drag(CGSize(width: 0, height: 24))
                            actions.cancel()
                            try await detailWait { actions.interactionSettled() && actions.infoVisible() }
                            observations["interruptedInfoCollapseKeepsInfo"] = true
                            guard !actions.infoSwipe(24, 120) else { throw CancellationError() }
                            try await detailWait { !actions.infoVisible() }
                            observations["swipeDownHidesInfo"] = true
                            try await Task.sleep(for: .milliseconds(450))
                        }
                        for _ in 0 ..< (fastReopen ? 0 : 2) {
                            let before = Date(); actions.toggle()
                            detailEvent("toggleChrome", duration: Date().timeIntervalSince(before) * 1000)
                            try await Task.sleep(for: .milliseconds(250))
                        }
                        if iteration == 0, !fastReopen {
                            var nativeSteps = 0
                            for step in 1 ... 12 {
                                let before = Date()
                                if actions.drag(CGSize(width: Double(step), height: Double(step) * 7)) {
                                    nativeSteps += 1
                                }
                                detailEvent("cancelPanStep", duration: Date().timeIntervalSince(before) * 1000)
                                try await Task.sleep(for: .milliseconds(16))
                            }
                            observations["nativeDismissalSteps"] = nativeSteps
                            actions.cancel()
                            try await detailWait { actions.interactionSettled() && !actions.infoVisible() }
                            observations["interruptedDownwardDragRestoresPhoto"] = true
                            // 手指退回起点再松开：真实onEnded取消分支，不直接调用cancel。
                            _ = actions.drag(CGSize(width: 0, height: 48))
                            _ = actions.drag(CGSize(width: 0, height: 8))
                            actions.dragEnded(CGSize(width: 0, height: 8), CGSize(width: 0, height: 8))
                            try await detailWait { actions.interactionSettled() && !actions.infoVisible() }
                            observations["reversedDownwardDragCancelsOnRelease"] = true
                            for step in 1 ... 12 {
                                _ = actions.drag(CGSize(width: Double(step), height: Double(step) * 14))
                                try await Task.sleep(for: .milliseconds(16))
                            }
                        }
                        let before = Date()
                        if iteration == 0, !fastReopen {
                            actions.dragEnded(CGSize(width: 12, height: 168), CGSize(width: 12, height: 220))
                        } else {
                            actions.close()
                        }
                        detailEvent(!fastReopen && iteration == 0 ? "completePanReturn" : "backAction", duration: Date().timeIntervalSince(before) * 1000)
                        if fastReopen, iteration < cycles - 1 {
                            detailEvent("requestReopenWhileOldViewerRetires")
                        } else {
                            try await detailWait { detailActions == nil }
                            if !fastReopen {
                                try await Task.sleep(for: .milliseconds(400))
                            }
                        }
                    }
                    detailPreviewOpen = false
                    try await detailWait {
                        let before = Date()
                        guard preview() else { return false }
                        detailEvent("previewAction", duration: Date().timeIntervalSince(before) * 1000)
                        return true
                    }
                    try await detailWait { detailPreviewOpen }
                    closePreview()
                    try await detailWait { !detailPreviewOpen }
                    observations["detailEvents"] = detailEvents
                    observations["maximumMainActorHeartbeatGapMilliseconds"] = heartbeatGaps.max() ?? 0
                    let sorted = heartbeatGaps.sorted()
                    observations["p95MainActorHeartbeatGapMilliseconds"] = sorted.isEmpty ? 0 : sorted[min(sorted.count - 1, Int(Double(sorted.count) * 0.95))]
                    observations["completedOpenReturnCycles"] = cycles
                    heartbeatTask?.cancel()
                    finish(passed: true)
                } catch {
                    observations["detailEvents"] = detailEvents
                    if observations["failure"] == nil {
                        observations["failure"] = "detailActionOrViewDidNotComplete"
                    }
                    heartbeatTask?.cancel()
                    finish(passed: false)
                }
            }
        }

        /// 复用正常密度切换处理器，逐档核对真实UIKit条目；不注入系统触摸。
        private func inspectPhotoDensities(changeScale: ((Bool) -> Bool)?, prepareGrid: (() -> Bool)?) async throws {
            guard let changeScale, let prepareGrid else { throw CancellationError() }
            func controller(_ view: UIView) -> TimelineSemanticCollectionController? {
                if let collection = view as? UICollectionView, collection.window != nil,
                   let owner = collection.delegate as? TimelineSemanticCollectionController, owner.liveDensityColumns != nil, owner.prepareLivePinch()
                {
                    return owner
                }
                for child in view.subviews {
                    if let owner = controller(child) {
                        return owner
                    }
                }
                return nil
            }
            var previousOwner: TimelineSemanticCollectionController?
            var replacements = 0
            // 开场窗口切换到完整目录时 SwiftUI 可替换控制器；始终观察当前挂载的对象。
            func readyController() async throws -> TimelineSemanticCollectionController {
                var result: TimelineSemanticCollectionController?
                try await detailWait {
                    guard prepareGrid(), let window = window(), let candidate = controller(window), candidate.liveDensityColumns != nil else { return false }
                    result = candidate; return true
                }
                guard let result else { throw CancellationError() }
                if let previousOwner, previousOwner !== result {
                    replacements += 1
                }
                previousOwner = result
                observations["densityControllerReplacements"] = replacements
                return result
            }
            var owner = try await readyController()
            while owner.liveDensityColumns != 1 {
                try await detailWait { changeScale(false) }
                owner = try await readyController()
            }
            var reports: [[String: Any]] = []
            let densities = owner.liveDensityInspection()["availableBaseColumns"] as? [Int] ?? []
            guard !densities.isEmpty else { throw CancellationError() }
            for columns in densities {
                owner = try await readyController()
                if owner.liveDensityColumns != columns {
                    try await detailWait { changeScale(true) }
                    owner = try await readyController()
                }
                try await Task.sleep(for: .milliseconds(1200))
                owner = try await readyController()
                var report = owner.liveDensityInspection()
                report["dateLabelRendered"] = visibleDateLabelFrame.map { window()?.bounds.intersects($0) == true } ?? false
                if let frame = visibleDateLabelFrame {
                    report["dateLabelY"] = frame.minY
                }
                guard report["baseColumns"] as? Int == columns,
                      report["catalogCount"] as? Int == report["photoItemCount"] as? Int,
                      report["headerCount"] as? Int == 0,
                      report["usesNativeDataSource"] as? Bool == true,
                      report["hasVisibleDateRange"] as? Bool == true else { throw CancellationError() }
                reports.append(report)
                observations["densityReports"] = reports
                write(state: "measuringPhotoDensities")
                if columns == densities.last, ProcessInfo.processInfo.arguments.contains("-remmich-density-long-settle") {
                    var settling = [report]
                    for _ in 0 ..< 10 {
                        try await Task.sleep(for: .seconds(2))
                        owner = try await readyController()
                        var sample = owner.liveDensityInspection()
                        sample["secondsAfterLastScale"] = Double(settling.count * 2) + 1.2
                        settling.append(sample)
                        observations["densitySettlingReports"] = settling
                        write(state: "settlingPhotoDensity")
                        if sample["decodedCells"] as? Int == sample["visibleCells"] as? Int {
                            break
                        }
                    }
                    // 流程完成不等于图片已显示；长等待验收不能把无任务的空格判为通过。
                    let final = owner.liveDensityInspection()
                    guard let visible = final["visibleCells"] as? Int, visible > 0,
                          final["decodedCells"] as? Int == visible,
                          final["retryCells"] as? Int == 0
                    else {
                        observations["failure"] = "photoDensityImagesIncomplete"
                        throw CancellationError()
                    }
                }
                if columns == densities.last, let window = window() {
                    let format = UIGraphicsImageRendererFormat(); format.scale = 1
                    let screenshot = UIGraphicsImageRenderer(bounds: window.bounds, format: format).image { _ in
                        window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
                    }
                    try screenshot.pngData()?.write(to: URL.cachesDirectory.appendingPathComponent("remmich-density-max.png"), options: .atomic)
                }
            }
            owner = try await readyController()
            while owner.liveDensityColumns != TimelineSemanticScale.defaultPhotoDensity.photoColumns {
                try await detailWait { changeScale(false) }
                owner = try await readyController()
            }
            observations["restoredBaseColumns"] = owner.liveDensityColumns
            observations["detailMethod"] = "normalPhotoDensityHandlersAndNativeUIKitCounts"
            observations["touchDeliveryTested"] = false
        }

        /// 只读真实集合的 UIKit 程序滚动；计数来自当前可见像素，不注入系统触摸或改变图库。
        private func inspectGridBrowsing(prepareGrid: (() -> Bool)?) async throws {
            guard let prepareGrid else { throw CancellationError() }
            observations["detailMethod"] = "UIKitProgrammaticGridScrolling"
            observations["touchDeliveryTested"] = false
            func grid(_ view: UIView) -> UICollectionView? {
                if let collection = view as? UICollectionView, collection.window != nil,
                   collection.visibleCells.contains(where: { $0 is TimelineSemanticCollectionCell })
                {
                    return collection
                }
                for child in view.subviews {
                    if let result = grid(child) {
                        return result
                    }
                }
                return nil
            }
            let paged = ProcessInfo.processInfo.arguments.contains("-remmich-grid-browse-paged")
            var collection: UICollectionView?
            try await detailWait {
                guard prepareGrid(), let window = window(), let candidate = grid(window),
                      candidate.contentSize.height > candidate.bounds.height * (paged ? 1 : 3) else { return false }
                collection = candidate
                return true
            }
            guard let collection else { throw CancellationError() }
            let arguments = ProcessInfo.processInfo.arguments
            let minimumIndex = arguments.firstIndex(of: "-remmich-grid-browse-minimum-catalog")
            let minimum = minimumIndex.flatMap { arguments.indices.contains($0 + 1) ? Int(arguments[$0 + 1]) : nil } ?? 0
            let catalogOwner = collection.delegate as? TimelineSemanticCollectionController
            func catalogCount() -> Int {
                catalogOwner?.liveDensityInspection()["catalogCount"] as? Int ?? 0
            }
            if minimum > 0 {
                let deadline = ContinuousClock.now.advanced(by: .seconds(70))
                while catalogCount() < minimum {
                    observations["minimumCatalogCount"] = minimum
                    observations["waitingCatalogCount"] = catalogCount()
                    write(state: "waitingForFullCatalog")
                    guard !finished, !Task.isCancelled, ContinuousClock.now < deadline else { throw CancellationError() }
                    try await Task.sleep(for: .seconds(1))
                }
            }
            let density = catalogOwner?.liveDensityInspection() ?? [:]
            let initialCount = catalogCount()
            observations["catalogCountAtProbeStart"] = initialCount
            observations["gridDensityAtProbeStart"] = density
            let original = collection.contentOffset
            let cadence = TimelineScrollPerformanceDiagnostics()
            var rows: [[String: Any]] = [], reports: [[String: Any]] = []
            func sample(_ phase: String, leg: Int) {
                let viewport = collection.bounds.inset(by: collection.adjustedContentInset)
                var total = 0, ready = 0, retry = 0, previews = 0
                var loadStates: [String: Int] = [:], sources: [String: Int] = [:]
                var engineCounts: (running: Int, queued: Int, demand: Int)?
                for case let cell as TimelineSemanticCollectionCell in collection.visibleCells {
                    guard cell.frame.intersects(viewport), cell.usesNativePhotoContent,
                          !cell.isHidden, !cell.contentView.isHidden, cell.alpha > 0,
                          let thumbnail = cell.nativePhotoView?.thumbnail else { continue }
                    total += 1
                    loadStates[thumbnail.diagnosticLoadState, default: 0] += 1
                    sources[thumbnail.diagnosticSource, default: 0] += 1
                    engineCounts = thumbnail.diagnosticEngineCounts ?? engineCounts
                    if thumbnail.diagnosticHasImage {
                        ready += 1
                    } else if thumbnail.diagnosticHasPreview {
                        previews += 1
                    }
                    if thumbnail.diagnosticShowsRetry {
                        retry += 1
                    }
                }
                rows.append(["leg": leg, "phase": phase, "milliseconds": Date().timeIntervalSince(startedAt) * 1000,
                             "visible": total, "decoded": ready, "preview": previews, "retry": retry, "loadStates": loadStates, "sources": sources,
                             "engineRunning": engineCounts?.running ?? 0, "engineQueued": engineCounts?.queued ?? 0,
                             "engineDemand": engineCounts?.demand ?? 0])
            }
            defer {
                cadence.stop()
                let maximum = max(-collection.adjustedContentInset.top, collection.contentSize.height - collection.bounds.height + collection.adjustedContentInset.bottom)
                collection.setContentOffset(CGPoint(x: original.x, y: min(maximum, max(-collection.adjustedContentInset.top, original.y))), animated: false)
            }
            sample("opening", leg: -1)
            // 长测只保留最近一段的逐格诊断，按分钟汇总，避免测试报告本身制造持续内存和写入增长。
            let endurance = arguments.contains("-remmich-grid-endurance")
            let started = ContinuousClock.now
            let videoHistory = wantsVideoGrid && arguments.contains("-remmich-grid-video-history")
            let standard = videoHistory ? Array(repeating: -8.0, count: 24) : [-3.0, 3.0, -8.0, 8.0]
            var minutes = [[String: Int]]()
            if endurance {
                heartbeatTask?.cancel()
            }
            for leg in 0 ..< 600 {
                let elapsed = started.duration(to: .now).components.seconds
                if endurance ? elapsed >= 600 : leg >= standard.count {
                    break
                }
                guard !finished, collection.window != nil else {
                    observations["failure"] = "gridDetached"
                    throw CancellationError()
                }
                let screens = endurance ? (leg % 16 < 8 ? -3.0 : 3.0) : standard[leg]
                let start = Date()
                cadence.start(scrollView: collection, eligible: { collection.window != nil }, interaction: { true },
                              reportName: "browse-scroll-performance-debug.json")
                let maximum = max(-collection.adjustedContentInset.top, collection.contentSize.height - collection.bounds.height + collection.adjustedContentInset.bottom)
                let y = min(maximum, max(-collection.adjustedContentInset.top, collection.contentOffset.y + collection.bounds.height * screens))
                let distance = abs(y - collection.contentOffset.y) / max(1, collection.bounds.height)
                collection.setContentOffset(CGPoint(x: collection.contentOffset.x, y: y), animated: true)
                let ticks = ProcessInfo.processInfo.arguments.contains("-remmich-grid-browse-long-settle") ? 125 : 25
                for tick in 0 ..< ticks {
                    try Task.checkCancellation()
                    try await Task.sleep(for: .milliseconds(40))
                    sample(tick < 9 ? "moving" : "settling", leg: leg)
                }
                let counts = cadence.frameCounts
                cadence.stop(writeReport: !endurance)
                try await Task.sleep(for: .milliseconds(80))
                if endurance {
                    let index = Int(elapsed / 60)
                    while minutes.count <= index {
                        minutes.append([:])
                    }
                    let direction = screens < 0 ? "forward" : "return"
                    minutes[index]["legs", default: 0] += 1
                    minutes[index]["catalog"] = catalogCount()
                    minutes[index]["frames", default: 0] += counts.samples
                    minutes[index]["slow", default: 0] += counts.slow
                    if counts.samples == 0 {
                        minutes[index]["unsampledLegs", default: 0] += 1
                    }
                    if distance >= 0.5 {
                        minutes[index]["scrolls", default: 0] += 1
                        for row in rows where row["leg"] as? Int == leg {
                            let phase = row["phase"] as? String == "moving" ? direction : "settling"
                            let visible = row["visible"] as? Int ?? 0
                            let decoded = row["decoded"] as? Int ?? 0
                            let previews = row["preview"] as? Int ?? 0
                            minutes[index][phase + "Samples", default: 0] += 1
                            minutes[index][phase + "Visible", default: 0] += visible
                            minutes[index][phase + "Preview", default: 0] += previews
                            minutes[index][phase + "Missing", default: 0] += visible - decoded - previews
                            if visible == 0 {
                                minutes[index]["empty", default: 0] += 1
                            }
                        }
                    }
                    observations["gridMinutes"] = minutes
                    observations["programmaticScrollLegs"] = leg + 1
                    observations["catalogCountAtProbeEnd"] = catalogCount()
                    rows.removeAll(keepingCapacity: true)
                    if leg % 10 == 0 {
                        write(state: "measuringGridBrowsing")
                    }
                    continue
                }
                let bytes = try Data(contentsOf: URL.applicationSupportDirectory.appendingPathComponent("browse-scroll-performance-debug.json"))
                guard let report = try JSONSerialization.jsonObject(with: bytes) as? [String: Any],
                      let stamp = report["sampleRecordedAt"] as? String,
                      let date = ISO8601DateFormatter().date(from: stamp), date.timeIntervalSince1970 >= floor(start.timeIntervalSince1970),
                      (report["sampleCount"] as? Int ?? 0) > 0 else { throw CancellationError() }
                reports.append(report)
                if ProcessInfo.processInfo.arguments.contains("-remmich-main-thread-sampling"),
                   let stack = try? Data(contentsOf: URL.applicationSupportDirectory.appendingPathComponent("browse-scroll-main-thread-stalls-debug.json"))
                {
                    try? stack.write(to: URL.documentsDirectory.appendingPathComponent("browse-grid-stall-\(leg).json"), options: .atomic)
                }
                observations["gridBrowseSamples"] = rows
                observations["gridBrowseReports"] = reports
                write(state: "measuringGridBrowsing")
            }
            observations["catalogCountAtProbeEnd"] = catalogCount()
            if endurance {
                observations["gridSeconds"] = started.duration(to: .now).components.seconds
                guard minutes.count == 10, minutes.allSatisfy({ ($0["scrolls"] ?? 0) > 0 && ($0["frames"] ?? 0) > 0 }),
                      catalogCount() > initialCount
                else {
                    observations["failure"] = "gridEnduranceCoverageIncomplete"
                    throw CancellationError()
                }
                return
            }
            if videoHistory {
                guard let opening = observations["videoOpeningCount"] as? Int, (1 ... 240).contains(opening),
                      catalogCount() >= initialCount + 18 * 240, catalogCount() <= initialCount + standard.count * 240
                else { throw CancellationError() }
            } else if paged {
                // 视频切页动画结束时可能已预取一页，单独校验初次发布和滑动增量。
                let opening = wantsVideoGrid ? (observations["videoOpeningCount"] as? Int ?? 0) : initialCount
                guard opening > 0, opening <= 240, initialCount == opening || initialCount == opening + 240,
                      catalogCount() > initialCount, catalogCount() <= opening + 480 else { throw CancellationError() }
            }
            observations["programmaticScrollLegs"] = reports.count
        }

        /// 走现有真实图库/查看器，但只调用App处理器和UIKit缩放动画；不宣称验证了系统触摸交付。
        private func inspectPinch(open: () -> Bool, changeScale: ((Bool) -> Bool)?, prepareGrid: (() -> Bool)?) async throws {
            guard let changeScale, let prepareGrid else { throw CancellationError() }
            observations["detailMethod"] = "appScaleHandlersAndUIKitZoomAnimation"
            observations["touchDeliveryTested"] = false
            write(state: "waitingForPinchGrid")
            try await detailWait { prepareGrid() }
            var gridReports: [[String: Any]] = [], viewerReports: [[String: Any]] = []
            func report(_ name: String, since: Date) throws -> [String: Any] {
                let bytes = try Data(contentsOf: URL.applicationSupportDirectory.appendingPathComponent(name))
                guard let report = try JSONSerialization.jsonObject(with: bytes) as? [String: Any],
                      let stamp = report["sampleRecordedAt"] as? String,
                      let date = ISO8601DateFormatter().date(from: stamp),
                      date.timeIntervalSince1970 >= floor(since.timeIntervalSince1970),
                      (report["sampleCount"] as? Int ?? 0) > 0 else { throw CancellationError() }
                return report
            }
            for _ in 0 ..< 3 {
                for coarser in [true, false] {
                    let start = Date()
                    try await detailWait { changeScale(coarser) }
                    try await Task.sleep(for: .seconds(1))
                    try gridReports.append(report("pinch-grid-performance-debug.json", since: start))
                    if ProcessInfo.processInfo.arguments.contains("-remmich-main-thread-sampling"),
                       let stack = try? Data(contentsOf: URL.applicationSupportDirectory.appendingPathComponent("pinch-grid-main-thread-stalls-debug.json"))
                    {
                        try? stack.write(to: URL.documentsDirectory.appendingPathComponent("pinch-grid-stall-\(gridReports.count).json"), options: .atomic)
                    }
                    observations["pinchGridReports"] = gridReports
                    write(state: "measuringGridPinch")
                }
            }
            try await detailWait { open() }
            try await detailWait { detailOpeningDone && detailImageReady && detailActions != nil }
            func zoomView(_ root: UIView) -> UIScrollView? {
                if let scroll = root as? UIScrollView, scroll.accessibilityIdentifier?.hasPrefix("asset-viewer-zoom-") == true,
                   let window = scroll.window, !scroll.isHidden
                {
                    let visible = scroll.convert(scroll.bounds, to: window).intersection(window.bounds)
                    if visible.width > scroll.bounds.width * 0.5, visible.height > scroll.bounds.height * 0.5 {
                        return scroll
                    }
                }
                return root.subviews.lazy.compactMap { zoomView($0) }.first
            }
            guard let window = window(), let scroll = zoomView(window), let actions = detailActions,
                  let canvas = scroll.delegate?.viewForZooming?(in: scroll) else { throw CancellationError() }
            try await Task.sleep(for: .seconds(1))
            for _ in 0 ..< 3 {
                for scale in [CGFloat(2.5), CGFloat(1)] {
                    let start = Date()
                    scroll.delegate?.scrollViewWillBeginZooming?(scroll, with: canvas)
                    scroll.setZoomScale(scale, animated: true)
                    try await Task.sleep(for: .seconds(1))
                    scroll.delegate?.scrollViewDidEndZooming?(scroll, with: canvas, atScale: scale)
                    try viewerReports.append(report("pinch-viewer-performance-debug.json", since: start))
                    if ProcessInfo.processInfo.arguments.contains("-remmich-main-thread-sampling"),
                       let stack = try? Data(contentsOf: URL.applicationSupportDirectory.appendingPathComponent("pinch-viewer-main-thread-stalls-debug.json"))
                    {
                        try? stack.write(to: URL.documentsDirectory.appendingPathComponent("pinch-viewer-stall-\(viewerReports.count).json"), options: .atomic)
                    }
                    observations["pinchViewerReports"] = viewerReports
                    write(state: "measuringViewerPinch")
                }
                guard abs(scroll.zoomScale - 1) < 0.01 else { throw CancellationError() }
            }
            observations["completedPinchCycles"] = 3
            observations["viewerReturnedToFit"] = true
            observations["maximumMainActorHeartbeatGapMilliseconds"] = heartbeatGaps.max() ?? 0
            actions.close()
            try await detailWait { detailActions == nil }
        }

        func claimShellNavigation() -> Bool {
            guard !shellDriven, !finished else { return false }
            shellDriven = true
            return true
        }

        func claimNavigation(_ expected: Scenario) -> Bool {
            guard scenario == expected, !driven, !finished else { return false }
            driven = true; observations["navigationRequested"] = true
            write(state: "openingView")
            return true
        }

        func cacheRestored(namespace: String, count: Int) {
            guard scenario == .cache, cacheRestores[namespace] == nil else { return }
            cacheRestores[namespace] = count
        }

        func indexPresented(namespace: String, count: Int, expected: Int) {
            guard scenario == .cache, !finished, !completing else { return }
            observations["firstPresentedIndexedCount"] = count
            observations["firstPresentedExpectedCount"] = expected
            observations["cachedCountBeforeView"] = cacheRestores[namespace] ?? -1
            observations["cacheRestoredBeforeView"] = cacheRestores[namespace] != nil
            completeAfterLayout(passed: count > 0 && cacheRestores[namespace].map { $0 > 0 } == true)
        }

        /// 只有显式UUID运行和同名Documents输入才可触发；输入仅包含最多64个媒体ID，不含地址/凭据。
        private struct CohortInput: Decodable { let run: UUID; let assetIDs: [UUID] }

        /// 用真实首选来源预热后独立读盘；cache-only模式不请求任何图像，只复核身份并解码已有磁盘内容。
        func startCohort(media: MediaLibraryController) {
            guard scenario == .cohort, claimNavigation(.cohort), let scope = media.scope else { return }
            Task { [weak self] in
                guard let self else { return }
                do {
                    let url = URL.documentsDirectory.appendingPathComponent("remmich-cohort-" + run.uuidString + ".json")
                    let bytes = try Data(contentsOf: url)
                    guard bytes.count <= 8192 else { throw CancellationError() }
                    let input = try JSONDecoder().decode(CohortInput.self, from: bytes)
                    guard input.run == run, !input.assetIDs.isEmpty, input.assetIDs.count <= 64,
                          Set(input.assetIDs).count == input.assetIDs.count else { throw CancellationError() }
                    let wanted = Set(input.assetIDs.map { $0.uuidString.lowercased() })
                    let snapshot = try await SQLiteLibraryIndexStore().snapshot(scope: scope)
                    let records = snapshot?.assets.filter { wanted.contains($0.id.lowercased()) } ?? []
                    let downloadedSource = ProcessInfo.processInfo.arguments.contains("-remmich-cohort-downloaded-source")
                        || ProcessInfo.processInfo.arguments.contains("-remmich-cohort-verify-download")
                    let descriptors: [MediaRequestDescriptor]
                    if downloadedSource {
                        for _ in 0 ..< 50 where !media.exports.ready {
                            try await Task.sleep(for: .milliseconds(100))
                        }
                        let bindings = input.assetIDs.compactMap { media.exports.binding(for: $0) }
                        guard bindings.count == wanted.count else { throw LocalPhotoDisplayEvidencePending.photoSourceNotConfirmed }
                        descriptors = bindings.map { .init(assetID: $0.origin.assetID.uuidString.lowercased(), updatedAt: $0.origin.remoteRevision,
                                                           derivative: .thumbnail, targetPixels: .init(width: 256, height: 256)) }
                        observations["photos"] = bindings.count { !$0.origin.video }
                        observations["videos"] = bindings.count { $0.origin.video }
                        observations["locatedFromPersistentDownloadBinding"] = true
                    } else {
                        guard records.count == wanted.count else { throw CancellationError() }
                        descriptors = records.map { .init(assetID: $0.id, updatedAt: $0.updatedAt, derivative: .thumbnail, targetPixels: .init(width: 256, height: 256)) }
                        observations["photos"] = records.count { $0.kind == .image }
                        observations["videos"] = records.count { $0.kind == .video }
                    }
                    observations["expected"] = wanted.count
                    let cacheOnly = ProcessInfo.processInfo.arguments.contains("-remmich-cohort-cache-only")
                    observations["imageNetworkAllowed"] = !cacheOnly
                    observations["endpointReadyAtStart"] = media.activeAPIURL != nil
                    observations["managementClientReadyAtStart"] = media.management.client != nil
                    observations["identityLookupsBefore"] = media.localMediaMatches.displayLookupDiagnostics
                    // A warm cache miss may need fresh source declarations. It must not
                    // race startup route activation and mislabel an unready route as a cache failure.
                    if !cacheOnly {
                        for _ in 0 ..< 100 where media.activeAPIURL == nil || media.management.client == nil {
                            try Task.checkCancellation()
                            guard media.scope == scope else { throw CancellationError() }
                            try await Task.sleep(for: .milliseconds(200))
                        }
                        guard media.scope == scope else { throw CancellationError() }
                        let ready = media.activeAPIURL != nil && media.management.client != nil
                        observations["warmRouteReady"] = ready
                        observations["warmRouteWaitTimedOut"] = !ready
                        guard ready else {
                            observations["failure"] = "warmRouteNotReady"
                            observations["endpointReadyAfterWait"] = media.activeAPIURL != nil
                            observations["managementClientReadyAfterWait"] = media.management.client != nil
                            observations["identityLookupsAfter"] = media.localMediaMatches.displayLookupDiagnostics
                            completeAfterLayout(passed: false)
                            return
                        }
                    } else {
                        observations["cacheOnlyDoesNotWaitForNetwork"] = true
                    }
                    observations["endpointReadyAfterWait"] = media.activeAPIURL != nil
                    observations["managementClientReadyAfterWait"] = media.management.client != nil
                    let originalBefore = media.probeGridOriginalReadCount
                    for _ in 0 ..< 50 where !media.localMediaMatches.sourcePolicyReady {
                        try await Task.sleep(for: .milliseconds(200))
                    }
                    var warm = 0, cold = 0, photos = 0, server = 0
                    var thumbnailFailures: [[String: String]] = []
                    for (index, descriptor) in descriptors.enumerated() {
                        try Task.checkCancellation()
                        guard !finished, media.scope == scope, let pipeline = media.pipeline else { throw CancellationError() }
                        let generation = media.management.generation
                        let readyBefore = media.localMediaMatches.sourcePolicyReady
                        @MainActor func recordFailure(_ phase: String, _ fields: [String: String]) {
                            var evidence = fields
                            evidence["assetID"] = descriptor.assetID
                            evidence["revision"] = descriptor.updatedAt.ISO8601Format()
                            evidence["phase"] = phase
                            evidence["sourcePolicyReadyBefore"] = String(readyBefore)
                            evidence["sourcePolicyReadyAfter"] = String(media.localMediaMatches.sourcePolicyReady)
                            evidence["generationChanged"] = String(media.management.generation != generation)
                            evidence["immichFallbackPermitted"] = String(media.localMediaMatches.permitsImmichFallback(assetID: descriptor.assetID, revision: descriptor.updatedAt))
                            thumbnailFailures.append(evidence)
                        }
                        if !cacheOnly {
                            if let request = media.imageRequest(for: descriptor) {
                                do {
                                    let response = try await pipeline.imageTask(with: request).response
                                    if response.image.size.width > 0 {
                                        warm += 1
                                    } else {
                                        recordFailure("warm", ["category": "emptyDecodedImage"])
                                    }
                                } catch { recordFailure("warm", ThumbnailProbeFailure.fields(error)) }
                            } else {
                                recordFailure("warm", ["category": "requestUnavailable"])
                            }
                        }
                        let diskResult = await media.probeCohortThumbnailDiskResult(descriptor)
                        if let failure = diskResult.failure {
                            recordFailure("cold", failure)
                        }
                        observations["thumbnailFailures"] = thumbnailFailures
                        if let route = diskResult.route {
                            cold += 1
                            if route == "PhotoKitDisk" {
                                photos += 1
                            } else {
                                server += 1
                            }
                        }
                        observations["processed"] = index + 1
                        observations["warmSuccess"] = warm
                        observations["coldDiskDecoded"] = cold
                        observations["photoKitDisk"] = photos
                        observations["immichDisk"] = server
                        if index % 4 == 0 {
                            write(state: "checkingCohortThumbnails")
                        }
                    }
                    observations["gridOriginalReaderCalls"] = media.probeGridOriginalReadCount - originalBefore
                    observations["identityLookupsAfter"] = media.localMediaMatches.displayLookupDiagnostics
                    var downloadPassed = true
                    if ProcessInfo.processInfo.arguments.contains("-remmich-cohort-verify-download") {
                        observations["backupVerificationUsesTemporaryQueue"] = true
                        observations["backupVerificationUploadPortRejectsAllWrites"] = true
                        observations["cloudIDWithheldForBackupRaceCheck"] = true
                        let checks = try await DownloadedCopyDeviceCheck.run(media: media, assetIDs: input.assetIDs)
                        observations["downloadChecks"] = checks
                        downloadPassed = !checks.isEmpty && checks.values.allSatisfy(\.self)
                    }
                    observations["coldReadUsesIndependentCache"] = true
                    observations["coldReadCanLoadMissingImages"] = false
                    var offlinePassed = true
                    if ProcessInfo.processInfo.arguments.contains("-remmich-cohort-offline-client") {
                        let values = try await media.probeOfflineServerThumbnails(descriptors)
                        observations["offlineClient"] = values
                        offlinePassed = values["decoded"] == descriptors.count && values["serverOnlyFactsRestored"] == descriptors.count
                            && values["imageLoaderCalls"] == 0 && values["originalReaderCalls"] == 0
                            && values["activeEndpointAbsent"] == 1 && values["managementClientAbsent"] == 1
                    }
                    completeAfterLayout(passed: offlinePassed && downloadPassed && cold == descriptors.count && media.probeGridOriginalReadCount == originalBefore)
                } catch {
                    observations["failure"] = "cohortIdentityOrCacheCheckFailed"
                    observations["failureDomain"] = (error as NSError).domain
                    observations["failureCode"] = (error as NSError).code
                    finish(passed: false)
                }
            }
        }

        /// 临时SQLite与隔离URLProtocol验证生产增量状态机；不触及真实会话检查点或照片。
        func startMetadataSelfcheck() {
            guard scenario == .metadata, claimNavigation(.metadata) else { return }
            Task { [weak self] in
                guard let self else { return }
                do {
                    var checks = try await MetadataIncrementalSelfcheck.run()
                    for (key, value) in try await DownloadOriginSelfcheck.run() {
                        checks["downloadOrigin." + key] = value
                    }
                    for (key, value) in try await StartupReadinessSelfcheck.run() {
                        checks["startup." + key] = value
                    }
                    for (key, value) in try await MediaDiskCacheSelfcheck.run() {
                        checks["mediaDiskCache." + key] = value
                    }
                    for (key, value) in TimelineAssetSelection.selfcheck() {
                        checks["selection." + key] = value
                    }
                    observations["isolatedMetadataChecks"] = checks
                    observations["realServerAckWritten"] = false
                    completeAfterLayout(passed: checks.values.allSatisfy(\.self))
                } catch {
                    if let failure = error as? MetadataIncrementalSelfcheck.Failure {
                        observations["isolatedMetadataChecks"] = failure.checks
                        observations["selfcheckErrorDomain"] = failure.domain
                        observations["selfcheckErrorCode"] = failure.code
                    }
                    observations["failure"] = "isolatedMetadataInvariantFailed"
                    observations["realServerAckWritten"] = false
                    finish(passed: false)
                }
            }
        }

        private var revealArrival: ((String) -> Bool)?
        private var decodedArrivals: ((Set<String>) -> Set<String>)?
        func arrivalViewport(reveal: @escaping (String) -> Bool, decoded: @escaping (Set<String>) -> Set<String>) {
            guard scenario == .arrivals, !finished else { return }
            revealArrival = reveal; decodedArrivals = decoded
        }

        /// 比较真实最新月成员、页面模型和真实网格cell图像；不以磁盘索引代替页面验收。
        func startArrivals(session: AppSessionController) {
            guard scenario == .arrivals, claimNavigation(.arrivals) else { return }
            Task { [weak self] in
                guard let self else { return }
                do {
                    let checks = try await TimelineArrivalSelfcheck.run()
                    observations["arrivalChecks"] = checks
                    guard checks.values.allSatisfy(\.self) else {
                        observations["failure"] = "isolatedArrivalPublicationFailed"; finish(passed: false); return
                    }
                    if ProcessInfo.processInfo.arguments.contains("-remmich-arrivals-steady") {
                        let deadline = ContinuousClock.now.advanced(by: .seconds(65))
                        while await session.photos.semanticAssetsSnapshotAsync().count < 200_000 {
                            guard ContinuousClock.now < deadline else { throw CancellationError() }
                            write(state: "waitingForFullArrivalCatalog")
                            try await Task.sleep(for: .seconds(1))
                        }
                    }
                    let scope = session.media.scope
                    observations["arrivalReadStage"] = "readerContext"
                    var readyReader: (any TimelineReading)?
                    let routeDeadline = ContinuousClock.now.advanced(by: .seconds(10))
                    // 开场允许先浏览缓存；探针只等当前账号路由就绪，不重试 HTTP 或放宽响应验证。
                    while readyReader == nil {
                        guard !finished, !Task.isCancelled, session.media.scope == scope else { throw CancellationError() }
                        do {
                            readyReader = try await session.timeline.managementTimelineReader()
                        } catch TimelineReadError.routeUnavailable {
                            guard ContinuousClock.now < routeDeadline else { throw TimelineReadError.routeUnavailable }
                            observations["waitedForCurrentEndpoint"] = true
                            write(state: "waitingForCurrentEndpoint")
                            try await Task.sleep(for: .milliseconds(200))
                        }
                    }
                    guard let reader = readyReader else { throw TimelineReadError.routeUnavailable }
                    observations["arrivalReadStage"] = "bucketSummaries"
                    let summaries = try await reader.bucketSummaries(query: .init()).sorted { $0.id.rawValue > $1.id.rawValue }
                    guard let newest = summaries.first else { throw CancellationError() }
                    observations["arrivalReadStage"] = "newestBucketAssets"
                    let remote = try await reader.assets(in: newest.id, query: .init())
                    observations["arrivalReadStage"] = "cohortInput"
                    let expected = Set(remote.sorted { $0.timelineLocalDate > $1.timelineLocalDate }.prefix(32).map(\.id))
                    if let scope, let cached = try await SQLiteLibraryIndexStore().openingTimelineWindow(scope: scope, limit: 240) {
                        guard session.media.scope == scope else { throw CancellationError() }
                        let acceptedIDs = Set(cached.assets.map(\.id))
                        observations["acceptedOpeningGeneration"] = cached.generation
                        observations["recentSampleInAcceptedOpening"] = expected.intersection(acceptedIDs).count
                    }
                    let inputURL = URL.documentsDirectory.appendingPathComponent("remmich-cohort-" + run.uuidString + ".json")
                    let inputBytes = try Data(contentsOf: inputURL)
                    guard inputBytes.count <= 32768 else { throw CancellationError() }
                    let input = try JSONDecoder().decode(CohortInput.self, from: inputBytes)
                    guard input.run == run, !input.assetIDs.isEmpty, input.assetIDs.count <= 512,
                          Set(input.assetIDs).count == input.assetIDs.count else { throw CancellationError() }
                    let cohort = Set(input.assetIDs.map { $0.uuidString.lowercased() })
                    observations["exactCohortExpected"] = cohort.count
                    observations["serverLatestMonthExpected"] = newest.assetCount
                    observations["serverLatestMonthReturned"] = remote.count
                    observations["recentServerSample"] = expected.count
                    observations["arrivalReadStage"] = "pageAndDecodedImages"
                    let originalBefore = session.media.probeGridOriginalReadCount
                    var decodedIDs = Set<String>(), deferredIDs = Set<String>()
                    var target: String?, targetStarted = Date.distantPast
                    var viewportMoves = 0
                    let orderedIDs = input.assetIDs.map { $0.uuidString.lowercased() }
                    for attempt in 0 ..< 110 {
                        try Task.checkCancellation()
                        guard !finished, session.media.scope == scope else { return }
                        if attempt.isMultiple(of: 22) {
                            await session.libraryIndex.discoverServerUpdates(visibleSummaries: session.photos.bucketSummaries)
                        }
                        let visible = Set(session.photos.semanticAssetsSnapshot().map(\.id))
                        let missing = remote.filter { expected.contains($0.id) && !visible.contains($0.id) }
                        let motions = Set(remote.compactMap(\.livePhotoVideoID))
                        observations["missingRecentSampleKinds"] = Dictionary(grouping: missing, by: { $0.mediaKind == .video ? "video" : "nonVideo" }).mapValues(\.count)
                        observations["missingRecentSampleVisibility"] = Dictionary(grouping: missing, by: { asset -> String in
                            switch asset.visibility {
                            case .timeline: "timeline"
                            case .archive: "archive"
                            case .hidden: "hidden"
                            case .locked: "locked"
                            case .unknown: "unknown"
                            }
                        }).mapValues(\.count)
                        observations["missingRecentSampleOtherOwners"] = missing.count { $0.ownerID.lowercased() != scope?.userID.lowercased() }
                        observations["missingRecentSampleMotionMembers"] = missing.count { motions.contains($0.id) }
                        observations["arrivalIndexedCount"] = session.libraryIndex.indexedAssetCount
                        observations["arrivalExpectedCount"] = session.libraryIndex.expectedAssetCount
                        observations["photosGenerations"] = session.photos.diagnosticBootstrapGenerations
                        observations["recentSampleInCurrentPhotosPage"] = expected.intersection(visible).count
                        observations["currentPhotosPageCount"] = visible.count
                        observations["exactCohortInCurrentPhotosPage"] = cohort.intersection(Set(visible.map { $0.lowercased() })).count
                        if !expected.isEmpty, expected.isSubset(of: visible), cohort.isSubset(of: Set(visible.map { $0.lowercased() })) {
                            let visibleDecoded = decodedArrivals?(cohort) ?? []
                            decodedIDs.formUnion(visibleDecoded)
                            if let current = target, !decodedIDs.contains(current), Date().timeIntervalSince(targetStarted) >= 6 {
                                deferredIDs.insert(current); target = nil
                            }
                            if target == nil || target.map(decodedIDs.contains) == true {
                                target = orderedIDs.first { !decodedIDs.contains($0) && !deferredIDs.contains($0) }
                                if target == nil {
                                    deferredIDs.removeAll(); target = orderedIDs.first { !decodedIDs.contains($0) }
                                }
                                if let target, revealArrival?(target) == true {
                                    viewportMoves += 1; targetStarted = Date()
                                }
                            }
                            observations["reportedCohortGridRevealed"] = viewportMoves > 0
                            observations["reportedCohortVisibleDecodedCells"] = visibleDecoded.count
                            observations["reportedCohortUniqueDecodedCells"] = decodedIDs.count
                            observations["reportedCohortViewportMoves"] = viewportMoves
                            observations["gridOriginalReaderCalls"] = session.media.probeGridOriginalReadCount - originalBefore
                            if decodedIDs == cohort {
                                observations["acceptedGenerationOnly"] = false
                                observations["wholeLibraryArrivalTested"] = false
                                completeAfterLayout(passed: session.media.probeGridOriginalReadCount == originalBefore); return
                            }
                        }
                        write(state: "waitingForCurrentPagePublication")
                        try await Task.sleep(for: .milliseconds(700))
                    }
                    observations["failure"] = "cohortPageOrGridImagesIncomplete"
                    let unresolved = orderedIDs.filter { !decodedIDs.contains($0) }
                    let privateURL = URL.documentsDirectory.appendingPathComponent("remmich-arrival-unresolved-" + run.uuidString + ".json")
                    try JSONEncoder().encode(unresolved).write(to: privateURL, options: .atomic)
                    finish(passed: false)
                } catch {
                    observations["failure"] = "arrivalReadOrPublicationFailed"
                    if let error = error as? TimelineReadError {
                        observations["timelineReadFailure"] = switch error {
                        case .routeUnavailable: "routeUnavailable"
                        case .staleGeneration: "staleGeneration"
                        case .invalidResponse: "invalidResponse"
                        }
                    }
                    observations["errorDomain"] = (error as NSError).domain
                    observations["errorCode"] = (error as NSError).code
                    finish(passed: false)
                }
            }
        }

        var wantsVideoBatch: Bool {
            ProcessInfo.processInfo.arguments.contains("-remmich-video-batch")
        }

        private var videoBatch: VideoCohortAcceptance?

        /// 只在显式视频批次启动时复用普通详情处理器，不改变任何播放读源或账号配置。
        func startVideoBatch(media: MediaLibraryController, open: @escaping (TimelineAssetSummary) -> Void, close: @escaping () -> Void) {
            guard wantsVideoBatch, claimNavigation(.video) else { return }
            timeout?.cancel()
            let batch = VideoCohortAcceptance(run: run)
            videoBatch = batch
            batch.start(media: media, open: open, close: close) { [weak self] passed in self?.finish(passed: passed) }
        }

        var wantsServerOnlyVideo: Bool {
            ProcessInfo.processInfo.arguments.contains("-remmich-server-only-video")
        }

        /// 只从本账户已接受的短视频中选择已证实无Photos身份的项目；不覆盖已有PhotoKit关联。
        func serverOnlyVideoCandidate(media: MediaLibraryController) async -> TimelineAssetSummary? {
            guard scenario == .video, wantsServerOnlyVideo, let scope = media.scope else { return nil }
            for _ in 0 ..< 50 where !media.localMediaMatches.sourcePolicyReady {
                try? await Task.sleep(for: .milliseconds(200))
            }
            guard let snapshot = try? await SQLiteLibraryIndexStore().snapshot(scope: scope) else { return nil }
            let durationBounds = ProcessInfo.processInfo.arguments.contains("-remmich-video-long") ? 120_000 ... 600_000 : 1000 ... 20000
            let candidates = snapshot.assets.filter { $0.kind == .video && durationBounds.contains($0.durationMilliseconds ?? 0)
                && !media.localMediaMatches.hasLocalPhotoIdentity(assetID: $0.id, revision: $0.updatedAt)
            }
            .sorted { ($0.durationMilliseconds ?? 0) < ($1.durationMilliseconds ?? 0) }
            for asset in candidates.prefix(64) {
                guard !finished, media.scope == scope, !Task.isCancelled else { return nil }
                _ = try? await media.localMediaMatches.resolveDisplayAssociation(assetID: asset.id, revision: asset.updatedAt, using: media.management)
                if media.localMediaMatches.permitsImmichFallback(assetID: asset.id, revision: asset.updatedAt) {
                    observations["serverOnlyVideoRequested"] = true
                    // Explicit Debug acceptance only: exercise the ordinary original recovery
                    // transport after the same live account/Photos source gate has passed.
                    if ProcessInfo.processInfo.arguments.contains("-remmich-video-original") {
                        media.deferHLSVideoTransport(assetID: asset.id, revision: asset.updatedAt)
                        observations["originalTransportRequested"] = true
                    }
                    return asset.timelineAssetSummary
                }
            }
            return nil
        }

        private var checkingServerCache = false
        func serverThumbnailDelivered(_ descriptor: MediaRequestDescriptor, media: MediaLibraryController) {
            guard scenario == .home, !finished, !checkingServerCache,
                  ProcessInfo.processInfo.arguments.contains("-remmich-live-offline-thumbnail"),
                  media.localMediaMatches.permitsImmichFallback(assetID: descriptor.assetID, revision: descriptor.updatedAt) else { return }
            checkingServerCache = true
            Task { [weak self] in
                guard let self else { return }
                let cached = await media.probeServerOnlyThumbnailCache(descriptor)
                observations["coldServerThumbnailDiskCache"] = cached
                observations["serverThumbnailNetworkAllowedDuringProbe"] = false
                completeAfterLayout(passed: cached)
            }
        }

        func memoryLaneMounted() {
            guard scenario == .home, !finished else { return }
            memoryMounts += 1
        }

        func homeImageDelivered(id: String) {
            guard scenario == .home, !finished else { return }
            delivered.insert(id)
            observations["deliveredHomeImages"] = delivered.count
            guard delivered.count >= 3, !ProcessInfo.processInfo.arguments.contains("-remmich-live-offline-thumbnail") else { return }
            completeAfterLayout(passed: true)
        }

        func scopedTile(id: String, frame: CGRect) {
            guard scenario == .day, !finished, frame.width > 20, frame.height > 20,
                  let window = window(), frame.intersects(window.bounds), measurements.count < 20 || measurements[id] != nil else { return }
            measurements[id] = frame
            evaluateDay()
        }

        func visibleDateLabel(frame: CGRect) {
            guard !finished, frame.width > 0, frame.height > 0 else { return }
            visibleDateLabelFrame = frame
        }

        func scopedImageDelivered(id: String) {
            guard scenario == .day, !finished else { return }
            delivered.insert(id)
            evaluateDay()
        }

        private func evaluateDay() {
            let visible = measurements.filter { delivered.contains($0.key) }
            observations["scopedVisibleDecodedImages"] = visible.count
            guard visible.count >= 4 else { write(state: "waitingForScopedImages"); return }
            let error = visible.values.map { abs($0.width - $0.height) }.max() ?? .infinity
            observations["maximumSquareErrorPoints"] = error
            observations["sampledSizes"] = visible.values.map { [Double($0.width), Double($0.height)] }
            completeAfterLayout(passed: error <= 2)
        }

        func videoDisplayReady(_ ready: Bool) {
            guard scenario == .video, !finished else { return }
            readyForVideoDisplay = readyForVideoDisplay || ready
            evaluateVideo()
        }

        func videoSourceSelected(_ origin: MediaReadOrigin) {
            guard scenario == .video, !finished else { return }
            observations["videoSource"] = origin == .devicePhotos ? "PhotoKit" : "ImmichOrCache"
            VideoCohortAcceptance.current?.source(origin == .devicePhotos ? "PhotoKit" : "ImmichOrCache")
        }

        func videoTransportSelected(_ transport: String) {
            guard scenario == .video, !finished else { return }
            observations["videoTransport"] = transport
            VideoCohortAcceptance.current?.transport(transport)
        }

        func videoSourceGate(_ values: [String: Bool]) {
            guard scenario == .video, !finished else { return }
            observations["sourceGate"] = values
            write(state: "waitingForVideoSource")
        }

        func videoStreamErrors(_ events: [[String: Any]]) {
            guard scenario == .video, !finished else { return }
            observations["streamErrorCategories"] = events
            write(state: "observingVideoFailure")
        }

        func videoError(_ error: any Error, stage: String) {
            guard scenario == .video, !finished else { return }
            var chain: [[String: Any]] = []
            var current: NSError? = error as NSError
            while let value = current, chain.count < 5 {
                chain.append(["domain": value.domain, "code": value.code])
                current = value.userInfo[NSUnderlyingErrorKey] as? NSError
            }
            // Codes only: no filenames, media identifiers, URLs or NSError userInfo.
            observations[stage + "ErrorCodes"] = chain
            write(state: "observingVideoFailure")
        }

        func video(position: Double, duration: Double, failed: Bool) {
            guard scenario == .video, !finished else { return }
            maximumVideoPosition = max(maximumVideoPosition, position.isFinite ? position : 0)
            observations["videoDurationSeconds"] = duration.isFinite ? duration : 0
            observations["videoFailed"] = failed
            if wantsVideoBatch {
                return
            }
            if failed {
                completeAfterLayout(passed: false)
            } else {
                evaluateVideo()
            }
        }

        private func evaluateVideo() {
            guard !wantsVideoBatch else { return }
            observations["firstFrameReadyForDisplay"] = readyForVideoDisplay
            observations["maximumPlaybackPositionSeconds"] = maximumVideoPosition
            observations["manualOriginalAction"] = false
            let fullPlayback = ProcessInfo.processInfo.arguments.contains("-remmich-video-complete")
            let duration = observations["videoDurationSeconds"] as? Double ?? 0
            let required = fullPlayback ? max(1, duration - 0.25) : 1
            observations["fullPlaybackRequested"] = fullPlayback
            if readyForVideoDisplay, duration > 0, maximumVideoPosition >= required {
                completeAfterLayout(passed: true)
            } else {
                write(state: "waitingForVideoFrameAndProgress")
            }
        }

        private func completeAfterLayout(passed: Bool) {
            guard !finished, !completing else { return }
            completing = true
            Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(700))
                guard let self, !finished else { return }
                observations["homeMemoryLaneMounts"] = memoryMounts
                let framesValid = scenario != .day || measurements.values.allSatisfy { abs($0.width - $0.height) <= 2 }
                let videoValid = scenario != .video || observations["videoFailed"] as? Bool != true
                finish(passed: passed && framesValid && videoValid && (scenario != .home || memoryMounts == 0))
            }
        }

        private func window() -> UIWindow? {
            UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
                .filter { $0.activationState == .foregroundActive }
                .flatMap(\.windows).first { $0.isKeyWindow && !$0.isHidden }
        }

        private func captureDetailStage(_ stage: String) async {
            guard let window = window(), ["browse", "info"].contains(stage) else { return }
            let start = Date()
            let format = UIGraphicsImageRendererFormat(); format.scale = 1
            let image = UIGraphicsImageRenderer(bounds: window.bounds, format: format).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            detailEvent(stage + "SnapshotRender", duration: Date().timeIntervalSince(start) * 1000)
            let name = "remmich-viewer-" + stage + ".png"
            if await Self.saveSnapshot(image, name: name) {
                observations[stage + "Snapshot"] = "Library/Caches/" + name
            }
        }

        @concurrent private static func saveSnapshot(_ image: UIImage, name: String) async -> Bool {
            guard let data = image.pngData() else { return false }
            do {
                try data.write(to: URL.cachesDirectory.appendingPathComponent(name), options: .atomic)
                return true
            } catch {
                return false
            }
        }

        private func finish(passed: Bool) {
            guard !finished else { return }
            finished = true; timeout?.cancel(); heartbeatTask?.cancel()
            defer { idleLease.release() }
            var captured = false
            if let window = window() {
                let renderer = UIGraphicsImageRenderer(bounds: window.bounds)
                let image = renderer.image { _ in window.drawHierarchy(in: window.bounds, afterScreenUpdates: true) }
                let name = "remmich-live-acceptance-\(scenario.rawValue).png"
                do {
                    if let data = image.pngData() {
                        let cache = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
                        try data.write(to: cache.appendingPathComponent(name), options: .atomic)
                        observations["appWindowImageRelativePath"] = "Library/Caches/" + name
                        observations["appWindowImage"] = name
                        captured = true
                    }
                } catch { observations["snapshotWriteFailed"] = true }
            }
            observations["appWindowCaptured"] = captured
            observations["passed"] = passed && captured
            write(state: passed && captured ? "passed" : "failed")
        }

        private func write(state: String) {
            var payload = observations
            payload["version"] = 1; payload["scenario"] = scenario.rawValue
            payload["run"] = run.uuidString; payload["state"] = state
            payload["startedAt"] = startedAt.timeIntervalSince1970
            payload["recordedAt"] = Date().timeIntervalSince1970
            payload["method"] = "appOwnedNavigationAndRuntimeObservation"
            payload["systemUIAutomationUsed"] = false
            guard let data = try? JSONSerialization.data(withJSONObject: payload, options: [.sortedKeys]) else { return }
            try? data.write(to: reportURL, options: .atomic)
        }
    }
#endif
