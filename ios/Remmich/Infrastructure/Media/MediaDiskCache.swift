import Foundation
import Nuke

/// Keep server thumbnails available when Photos thumbnails or viewer originals
/// churn the ordinary cache. Each account and derivative still has its own exact
/// revision key. This stores disposable preview bytes, never Photos instances.
final nonisolated class MediaDiskCache: DataCaching, Sendable {
    let general: DataCache
    let serverThumbnails: DataCache
    private let legacyServerThumbnails: DataCache?

    convenience init(scope: MediaAccountScope) throws {
        let general = try DataCache(name: "Remmich.Media.\(scope.cacheNamespace)")
        general.sizeLimit = 1024 * 1024 * 1024
        let legacy = try DataCache(name: "Remmich.ServerThumbnails.\(scope.cacheNamespace)")
        legacy.isSweepEnabled = false
        var directory = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask,
                                                    appropriateFor: nil, create: true)
            .appending(path: "RemmichServerThumbnails/\(scope.cacheNamespace)", directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try directory.setResourceValues(values)
        let server = try DataCache(path: directory)
        // 远端缩略图是离线浏览资料，不与原图争夺 LRU，也不让系统按临时缓存清理。
        // 用户清理账户缓存时仍显式删除；这里不保存原片或备份回执。
        server.isSweepEnabled = false
        self.init(general: general, serverThumbnails: server, legacyServerThumbnails: legacy)
    }

    init(general: DataCache, serverThumbnails: DataCache, legacyServerThumbnails: DataCache? = nil) {
        self.general = general
        self.serverThumbnails = serverThumbnails
        self.legacyServerThumbnails = legacyServerThumbnails
    }

    static func isServerThumbnail(_ key: String) -> Bool {
        key.hasPrefix("server-edited-v1|remmich-v1|") && key.contains("|thumbnail|")
    }

    /// 仅合并服务器响应原始字节的尺寸键；已解码/处理的缓存仍保留完整规格。
    /// 账号、资产、编辑模式和精确版本均不变，本机 Photos 缓存不进入此路径。
    static func sourceKey(_ key: String) -> String {
        guard isServerThumbnail(key) else { return key }
        var parts = key.components(separatedBy: "|")
        guard parts.count == 9, parts[5] == "thumbnail", Double(parts[8]) != nil else { return key }
        parts[7] = "source"
        return parts.joined(separator: "|")
    }

    private static func legacyKeys(_ key: String) -> [String] {
        guard sourceKey(key) != key else { return [key] }
        var parts = key.components(separatedBy: "|")
        return [key] + ["source", "128x128", "256x256", "512x512", "1024x1024"].map { size in
            parts[7] = size
            return parts.joined(separator: "|")
        }.filter { $0 != key }
    }

    func cachedData(for key: String) -> Data? {
        guard Self.isServerThumbnail(key) else { return general.cachedData(for: key) }
        let source = Self.sourceKey(key)
        if let data = serverThumbnails.cachedData(for: source) {
            return data
        }
        // Preserve old installations. Copy only the requested exact revision;
        // do not scan files, weaken source policy, clear old data, or fetch media.
        for candidate in Self.legacyKeys(key) {
            if let legacy = serverThumbnails.cachedData(for: candidate)
                ?? legacyServerThumbnails?.cachedData(for: candidate) ?? general.cachedData(for: candidate)
            {
                serverThumbnails.storeData(legacy, for: source)
                return legacy
            }
        }
        return nil
    }

    func containsData(for key: String) -> Bool {
        guard Self.isServerThumbnail(key) else { return general.containsData(for: key) }
        return serverThumbnails.containsData(for: Self.sourceKey(key)) || Self.legacyKeys(key).contains { candidate in
            serverThumbnails.containsData(for: candidate) || legacyServerThumbnails?.containsData(for: candidate) == true
                || general.containsData(for: candidate)
        }
    }

    func storeData(_ data: Data, for key: String) {
        if Self.isServerThumbnail(key) {
            serverThumbnails.storeData(data, for: Self.sourceKey(key))
        } else {
            general.storeData(data, for: key)
        }
    }

    func removeData(for key: String) {
        if Self.isServerThumbnail(key) {
            serverThumbnails.removeData(for: Self.sourceKey(key))
            for candidate in Self.legacyKeys(key) {
                general.removeData(for: candidate)
                serverThumbnails.removeData(for: candidate)
                legacyServerThumbnails?.removeData(for: candidate)
            }
        } else {
            general.removeData(for: key)
        }
    }

    func removeAll() {
        general.removeAll()
        serverThumbnails.removeAll()
        legacyServerThumbnails?.removeAll()
    }

    func flush() {
        general.flush()
        serverThumbnails.flush()
        legacyServerThumbnails?.flush()
    }

    /// Debug cold reads must not see either writer's staging buffer.
    func independentAfterFlush() throws -> MediaDiskCache {
        flush()
        let general = try DataCache(path: general.path)
        general.sizeLimit = self.general.sizeLimit
        let thumbnails = try DataCache(path: serverThumbnails.path)
        thumbnails.sizeLimit = serverThumbnails.sizeLimit
        thumbnails.isSweepEnabled = serverThumbnails.isSweepEnabled
        let legacy = try legacyServerThumbnails.map { try DataCache(path: $0.path) }
        legacy?.isSweepEnabled = false
        return MediaDiskCache(general: general, serverThumbnails: thumbnails, legacyServerThumbnails: legacy)
    }
}
