#if DEBUG
    import Darwin
    import Foundation
    import MachO

    /// Opt-in fallback when Instruments cannot attach. Normal launches allocate no sampler.
    /// Captures program addresses only, never photo identifiers, content or credentials.
    final nonisolated class GridMainThreadStallSampler: @unchecked Sendable {
        private struct Image: Encodable, Sendable {
            let name: String
            let loadAddress: UInt64
        }

        private struct Sample: Encodable, Sendable {
            let window: Int
            let uptimeNanoseconds: UInt64
            let heartbeatGapMilliseconds: Double
            let suspensionMilliseconds: Double
            let kernelStatus: Int32
            let addresses: [UInt64]
        }

        private struct Report: Encodable, Sendable {
            let recordedAt: Date
            let images: [Image]
            let samples: [Sample]
            let systemSymbols: [String: String]
            let windowCount: Int
            let windowActive: Bool
            let heartbeatThresholdMilliseconds = 50
            let maximumSamples = 24
            let note = "Opt-in DEBUG main-thread snapshots, not an Instruments trace or a performance benchmark."
        }

        private struct State {
            var active = false
            var window = 0
            var heartbeat: UInt64 = 0
            var lastCapture: UInt64 = 0
            var samples: [Sample] = []
        }

        private struct StackFrame {
            var previous: UInt64 = 0
            var returnAddress: UInt64 = 0
        }

        private let lock = NSLock()
        private var state = State()
        private let mainThread: thread_t
        private let images: [Image]
        private let outputURL: URL
        private let deadline: UInt64
        private let nanosecondsPerTick: Double
        private let suspensionBudgetTicks: UInt64
        private let queue = DispatchQueue(label: "Remmich.GridStallCapture", qos: .userInteractive)
        private let writer = DispatchQueue(label: "Remmich.GridStallWriter", qos: .utility)
        private var timer: DispatchSourceTimer?

        @MainActor init?(
            outputURL: URL = URL.applicationSupportDirectory.appendingPathComponent("grid-main-thread-stalls-debug.json"),
            enabled: Bool = ProcessInfo.processInfo.arguments.contains("-remmich-main-thread-sampling")
        ) {
            guard enabled, Thread.isMainThread else { return nil }
            #if !arch(arm64)
                return nil
            #else
                self.outputURL = outputURL
                mainThread = mach_thread_self()
                var timebase = mach_timebase_info_data_t()
                mach_timebase_info(&timebase)
                nanosecondsPerTick = Double(max(1, timebase.numer)) / Double(max(1, timebase.denom))
                suspensionBudgetTicks = max(1, UInt64(1_000_000 / nanosecondsPerTick))
                deadline = DispatchTime.now().uptimeNanoseconds + 120_000_000_000
                images = Self.loadedImages()
                let timer = DispatchSource.makeTimerSource(queue: queue)
                self.timer = timer
                timer.schedule(deadline: .now() + .milliseconds(25), repeating: .milliseconds(25))
                timer.setEventHandler { @Sendable [weak self] in self?.inspect() }
                timer.activate()
            #endif
        }

        deinit {
            timer?.cancel()
            mach_port_deallocate(mach_task_self_, mainThread)
        }

        @MainActor func beginWindow() {
            lock.withLock {
                state.window += 1
                state.active = true
                state.heartbeat = DispatchTime.now().uptimeNanoseconds
            }
        }

        @MainActor func heartbeat() {
            lock.withLock { state.heartbeat = DispatchTime.now().uptimeNanoseconds }
        }

        @MainActor func endWindow() {
            lock.withLock { state.active = false }
            save()
        }

        private func inspect() {
            let now = DispatchTime.now().uptimeNanoseconds
            guard now < deadline else { timer?.cancel(); save(); return }
            let candidate: (Int, UInt64)? = lock.withLock {
                guard state.active, state.samples.count < 24, now > state.heartbeat,
                      now - state.heartbeat >= 50_000_000,
                      now >= state.lastCapture, now - state.lastCapture >= 100_000_000 else { return nil }
                state.lastCapture = now
                return (state.window, now - state.heartbeat)
            }
            guard let (window, gap) = candidate else { return }
            let captured = capture()
            let sample = Sample(window: window, uptimeNanoseconds: now,
                                heartbeatGapMilliseconds: Double(gap) / 1_000_000,
                                suspensionMilliseconds: captured.milliseconds,
                                kernelStatus: captured.status, addresses: captured.addresses)
            lock.withLock { state.samples.append(sample) }
            save()
        }

        private func capture() -> (addresses: [UInt64], milliseconds: Double, status: Int32) {
            #if arch(arm64)
                // Allocate all storage before suspension. Between suspend/resume use only
                // scalar loads/stores and Mach calls: no ARC, locks, logging or allocation.
                let addresses = UnsafeMutablePointer<UInt64>.allocate(capacity: 32)
                let frame = UnsafeMutablePointer<StackFrame>.allocate(capacity: 1)
                frame.initialize(to: StackFrame())
                defer { addresses.deallocate(); frame.deinitialize(count: 1); frame.deallocate() }
                var registers = arm_thread_state64_t()
                let task = mach_task_self_
                let mask: UInt64 = 0x0000_FFFF_FFFF_FFFF
                var count = 0
                var elapsed: UInt64 = 0
                var status = kern_return_t(KERN_FAILURE)
                let budget = suspensionBudgetTicks
                let thread = mainThread
                withUnsafeMutablePointer(to: &registers) { pointer in
                    pointer.withMemoryRebound(to: natural_t.self,
                                              capacity: MemoryLayout<arm_thread_state64_t>.size / MemoryLayout<natural_t>.size)
                    { words in
                        status = thread_suspend(thread)
                        guard status == KERN_SUCCESS else { return }
                        let started = mach_absolute_time()
                        var size = mach_msg_type_number_t(MemoryLayout<arm_thread_state64_t>.size / MemoryLayout<natural_t>.size)
                        status = thread_get_state(thread, thread_state_flavor_t(ARM_THREAD_STATE64), words, &size)
                        if status == KERN_SUCCESS {
                            addresses[count] = pointer.pointee.__pc & mask; count += 1
                            addresses[count] = pointer.pointee.__lr & mask; count += 1
                            let stack = pointer.pointee.__sp & mask
                            var current = pointer.pointee.__fp & mask
                            while count < 32, current >= stack, current - stack < 8 * 1024 * 1024,
                                  current % 16 == 0, mach_absolute_time() - started < budget
                            {
                                var read: vm_size_t = 0
                                let result = vm_read_overwrite(task, vm_address_t(current),
                                                               vm_size_t(MemoryLayout<StackFrame>.size),
                                                               vm_address_t(UInt(bitPattern: frame)), &read)
                                if result != KERN_SUCCESS || read != MemoryLayout<StackFrame>.size {
                                    break
                                }
                                let next = frame.pointee.previous & mask
                                let address = frame.pointee.returnAddress & mask
                                if address != 0 {
                                    addresses[count] = address; count += 1
                                }
                                if next <= current {
                                    break
                                }
                                current = next
                            }
                        }
                        // Every successful suspend reaches resume, including failed reads.
                        thread_resume(thread)
                        elapsed = mach_absolute_time() - started
                    }
                }
                return (Array(UnsafeBufferPointer(start: addresses, count: count)),
                        Double(elapsed) * nanosecondsPerTick / 1_000_000, status)
            #else
                return ([], 0, KERN_NOT_SUPPORTED)
            #endif
        }

        /// 仅在恢复主线程后由串行写入队列解析系统符号，不保留绝对路径。
        private var systemSymbols: [String: String] = [:]

        private func save() {
            writer.async { [weak self] in
                guard let self else { return }
                let snapshot = lock.withLock { state }
                for sample in snapshot.samples {
                    for address in sample.addresses where systemSymbols[String(address)] == nil {
                        var info = Dl_info()
                        guard let pc = UnsafeRawPointer(bitPattern: UInt(address)), dladdr(pc, &info) != 0,
                              let file = info.dli_fname else { continue }
                        let path = String(cString: file)
                        guard path.hasPrefix("/System/") || path.hasPrefix("/usr/lib/") else { continue }
                        let symbol = info.dli_sname.map { String(cString: $0) } ?? "?"
                        systemSymbols[String(address)] = (path as NSString).lastPathComponent + " " + symbol
                    }
                }
                let report = Report(recordedAt: Date(), images: images, samples: snapshot.samples, systemSymbols: systemSymbols,
                                    windowCount: snapshot.window, windowActive: snapshot.active)
                let encoder = JSONEncoder()
                encoder.dateEncodingStrategy = .iso8601
                guard let data = try? encoder.encode(report) else { return }
                try? FileManager.default.createDirectory(at: outputURL.deletingLastPathComponent(), withIntermediateDirectories: true)
                try? data.write(to: outputURL, options: .atomic)
            }
        }

        private static func loadedImages() -> [Image] {
            let executable = ProcessInfo.processInfo.processName
            return (0 ..< _dyld_image_count()).compactMap { index in
                guard let path = _dyld_get_image_name(index), let header = _dyld_get_image_header(index) else { return nil }
                let name = (String(cString: path) as NSString).lastPathComponent
                guard name == executable || name == "Unimich" || name == "Unimich.debug.dylib" else { return nil }
                return Image(name: name, loadAddress: UInt64(UInt(bitPattern: header)))
            }
        }
    }
#endif
