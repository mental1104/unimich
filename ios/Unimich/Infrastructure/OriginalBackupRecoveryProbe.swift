#if DEBUG
    import CryptoKit
    import Foundation
    import Photos
    import UIKit

    /// 仅明确启动的真机核查使用；保留有限失败源的原片用于NAS缺失文件恢复，不修改Photos或直接写队列。
    @MainActor enum OriginalBackupRecoveryProbe {
        private static var claimed = Set<UUID>()

        static func runIfRequested(backup: PhotoBackupController, manager: LibraryManagementController) async {
            let args = ProcessInfo.processInfo.arguments
            guard let flag = args.firstIndex(of: "-unimich-recover-originals-run"), flag + 1 < args.count,
                  let run = UUID(uuidString: args[flag + 1]), claimed.insert(run).inserted else { return }
            let root = URL.documentsDirectory.appending(path: "OriginalRecovery-\(run.uuidString)", directoryHint: .isDirectory)
            guard !FileManager.default.fileExists(atPath: root.path) else { return }
            var report: [String: Any] = ["run": run.uuidString, "phase": "loading", "items": []]
            var items: [[String: Any]] = []
            func save(_ phase: String) throws {
                report["phase"] = phase; report["items"] = items; report["recordedAt"] = Date().timeIntervalSince1970
                try JSONSerialization.data(withJSONObject: report, options: [.sortedKeys]).write(to: root.appending(path: "report.json"), options: .atomic)
            }
            let oldIdle = UIApplication.shared.isIdleTimerDisabled
            UIApplication.shared.isIdleTimerDisabled = true
            defer { UIApplication.shared.isIdleTimerDisabled = oldIdle }
            do {
                try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
                var excluded = URLResourceValues(); excluded.isExcludedFromBackup = true
                var directory = root; try directory.setResourceValues(excluded)
                try save("loading")
                let deadline = Date().addingTimeInterval(900)
                // 冷启动会先恢复账户和自动备份；等待正常连接与协调器空闲，避免把未加载的空队列当作核查结果。
                while manager.client == nil || backup.running || backup.configuringAutomatic {
                    try Task.checkCancellation()
                    guard Date() < deadline else { throw LibraryWriteError.unavailable }
                    try save("waitingForReadyAccountAndBackup")
                    try await Task.sleep(for: .seconds(1))
                }
                await backup.load(using: manager)
                report["loadedJobs"] = backup.jobs.count
                report["fullPhotosPermission"] = PHPhotoLibrary.authorizationStatus(for: .readWrite) == .authorized
                guard let scope = manager.savedAccountScope, manager.client != nil,
                      PHPhotoLibrary.authorizationStatus(for: .readWrite) == .authorized else { throw LibraryWriteError.unavailable }
                let owner = manager.generation
                func validate() throws {
                    try Task.checkCancellation()
                    guard manager.generation == owner, manager.savedAccountScope == scope,
                          PHPhotoLibrary.authorizationStatus(for: .readWrite) == .authorized else { throw CancellationError() }
                }
                while backup.running {
                    try validate(); guard Date() < deadline else { throw LibraryWriteError.unavailable }
                    try await Task.sleep(for: .seconds(1))
                }
                let failures = backup.jobs.filter { $0.stage == .failed }
                guard !failures.isEmpty, failures.count <= 16 else { throw LibraryWriteError.unavailable }
                let selected = Dictionary(grouping: failures, by: \.source.localID).values.compactMap {
                    $0.max { ($0.source.modifiedAt ?? .distantPast) < ($1.source.modifiedAt ?? .distantPast) }
                }.sorted { $0.id.uuidString < $1.id.uuidString }
                for job in selected {
                    try validate()
                    var item: [String: Any] = ["jobID": job.id.uuidString, "localID": job.source.localID,
                                               "historicalFailure": job.failure?.rawValue ?? "unknown"]
                    guard let asset = PHAsset.fetchAssets(withLocalIdentifiers: [job.source.localID], options: LocalPhotoExplicitAssetQuery.options()).firstObject else {
                        let cancelFlag = args.firstIndex(of: "-unimich-cancel-missing-source-job")
                        if let cancelFlag, cancelFlag + 1 < args.count, UUID(uuidString: args[cancelFlag + 1]) == job.id {
                            // 仅用户明确放弃的这个缺失源走正常取消接口；保留任务，不删除Photos或服务器原片。
                            backup.cancelJob(job.id, using: manager)
                            while backup.running {
                                try validate(); try await Task.sleep(for: .milliseconds(200))
                            }
                            item["result"] = "cancelledMissingByExplicitRequest"
                        } else {
                            if let task = backup.resume(using: manager, jobID: job.id) {
                                await task.value
                            }
                            item["result"] = "sourceMissing"
                        }
                        items.append(item); try save("checking"); continue
                    }
                    let source = PhotoKitBackupResourceExporter.source(for: asset)
                    do {
                        let resources = try await PhotoKitBackupResourceExporter().export(source, allowCloud: backup.allowCloud)
                        defer { try? FileManager.default.removeItem(at: resources.directory) }
                        try validate()
                        let copies: [(String, PhotoBackupResources.File?)] = [("primary", resources.primary), ("motion", resources.motion), ("jpeg", resources.jpeg)]
                        var files: [[String: Any]] = []
                        for (role, resource) in copies {
                            guard let resource else { continue }
                            let name = job.id.uuidString + "-" + role
                            let target = root.appending(path: name)
                            try FileManager.default.copyItem(at: resource.file, to: target)
                            let handle = try FileHandle(forReadingFrom: target)
                            defer { try? handle.close() }
                            var hash = Insecure.SHA1(), bytes = 0
                            while let chunk = try handle.read(upToCount: 1024 * 1024), !chunk.isEmpty {
                                try validate(); hash.update(data: chunk); bytes += chunk.count
                                await Task.yield()
                            }
                            files.append(["role": role, "file": name, "sha1": Data(hash.finalize()).base64EncodedString(), "bytes": bytes])
                        }
                        item["files"] = files; item["currentSource"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode(source))
                        item["result"] = "originalsPreserved"; items.append(item); try save("verifying")
                        while backup.running {
                            try validate(); guard Date() < deadline else { throw LibraryWriteError.unavailable }
                            try await Task.sleep(for: .seconds(1))
                        }
                        guard let task = backup.resume(using: manager, jobID: job.id) else { throw LibraryWriteError.unavailable }
                        await task.value
                        try validate()
                        item["currentJobs"] = backup.jobs.filter { $0.source == source }.map {
                            ["stage": $0.stage.rawValue, "failure": $0.failure?.rawValue ?? "none"]
                        }
                        item["result"] = "productionRetryFinished"
                        items[items.count - 1] = item; try save("checking")
                    } catch {
                        item["result"] = error is CancellationError ? "cancelled" : "unverified"
                        if items.last?["jobID"] as? String == job.id.uuidString {
                            items[items.count - 1] = item
                        } else {
                            items.append(item)
                        }
                        try save("checking")
                        if error is CancellationError {
                            throw error
                        }
                    }
                }
                try save("finished")
            } catch {
                report["errorType"] = String(describing: type(of: error))
                try? save(error is CancellationError ? "cancelled" : "unverified")
            }
        }
    }
#endif
