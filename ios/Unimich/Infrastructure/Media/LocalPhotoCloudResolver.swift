import Foundation
import Photos

/// 只对当前可见候选做有限反向映射；歧义/不可见对象不猜测，不读取任何原片。
nonisolated enum LocalPhotoCloudResolver {
    @concurrent static func localIDs(for cloudIDs: Set<String>) async throws -> [String: String] {
        try Task.checkCancellation()
        guard cloudIDs.count <= 64 else { throw LocalMediaMetadataError.invalidBatch }
        let identifiers = cloudIDs.compactMap { value -> PHCloudIdentifier? in
            guard !value.isEmpty else { return nil }
            if #available(iOS 18.2, *) {
                return PHCloudIdentifier(archivalStringValue: value)
            }
            return PHCloudIdentifier(stringValue: value)
        }
        let mappings: [PHCloudIdentifier: Result<String, any Error>] = if #available(iOS 27, *) {
            PHPhotoLibrary.shared().localIdentifierMappings(forSynced: identifiers)
        } else {
            PHPhotoLibrary.shared().localIdentifierMappings(for: identifiers)
        }
        try Task.checkCancellation()
        var result: [String: String] = [:]
        for identifier in identifiers {
            if case let .success(localID)? = mappings[identifier], !localID.isEmpty {
                let key: String = if #available(iOS 18.2, *) {
                    identifier.archivalStringValue
                } else {
                    identifier.stringValue
                }
                if cloudIDs.contains(key) {
                    result[key] = localID
                }
            }
        }
        return result
    }
}

extension PHAsset {
    /// iOS 17 未提供单独的调整时间。使用 Photos 的版本日期辅助识别编辑，
    /// 所有原片选择仍须同时验证 hasAdjustments、资源角色与版本。
    nonisolated var backupAdjustmentTime: Date? {
        if #available(iOS 18.0, *) {
            return adjustmentTimestamp
        }
        return hasAdjustments ? modificationDate : nil
    }
}
