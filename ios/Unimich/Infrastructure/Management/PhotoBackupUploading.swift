import Foundation

/// 传输层只负责在发出原片前确认资格，不依赖 UIKit 或界面可见性。
@MainActor protocol PhotoBackupUploadAdmission: Sendable {
    func checkAdmission() throws
    func sending<Value: Sendable>(_ operation: @Sendable () async throws -> Value) async throws -> Value
}

/// 上传端口和默认进度适配；不包含后台 worker 或 PhotoKit 资源导出实现。
/// 官方上传/回读的窄边界；真实实现继续使用LibraryMutationClient判重、磁盘multipart和鉴权规则。
nonisolated protocol PhotoBackupUploading: Sendable {
    /// 参数沿用官方上传语义，hidden仅用于Live Photo动态资源，livePhotoVideoID只引用已确认的动态资源。
    func upload(file: URL, filename: String, created: Date, modified: Date, favorite: Bool,
                hidden: Bool, livePhotoVideoID: String?) async throws -> LibraryMutationClient.UploadResult
    /// id为已确认主体；回读必须核对身份、拥有者、回收站及必要Live Photo配对。
    func asset(_ id: String) async throws -> ManagedAsset
    /// 主体已按原片摘要fresh确认后，持久保存该iCloud来源；失败不能发布完整成功。
    func recordBackupOrigin(assetID: UUID, origin: PhotoBackupOrigin) async throws
}

extension LibraryMutationClient: PhotoBackupUploading {}

/// 独立能力保留现有合成上传端口；生产端必须报告 URLSession 的实际发送字节。
nonisolated protocol PhotoBackupProgressUploading: PhotoBackupUploading {
    func upload(file: URL, filename: String, created: Date, modified: Date, favorite: Bool,
                hidden: Bool, livePhotoVideoID: String?, progress: @escaping @Sendable (PhotoBackupTransferProgress) -> Void) async throws -> LibraryMutationClient.UploadResult
}

extension PhotoBackupUploading {
    func reportingUpload(file: URL, filename: String, created: Date, modified: Date, favorite: Bool,
                         hidden: Bool, livePhotoVideoID: String?, progress: @escaping @Sendable (PhotoBackupTransferProgress) -> Void) async throws -> LibraryMutationClient.UploadResult
    {
        if let reporting = self as? any PhotoBackupProgressUploading {
            return try await reporting.upload(file: file, filename: filename, created: created, modified: modified, favorite: favorite,
                                              hidden: hidden, livePhotoVideoID: livePhotoVideoID, progress: progress)
        }
        return try await upload(file: file, filename: filename, created: created, modified: modified, favorite: favorite, hidden: hidden, livePhotoVideoID: livePhotoVideoID)
    }
}

extension PhotoBackupUploading {
    /// 旧合成上传端口未实现来源写入时明确失败；没有云身份的任务不调用，不能把未保存伪称为成功。
    func recordBackupOrigin(assetID _: UUID, origin _: PhotoBackupOrigin) async throws {
        throw LibraryWriteError.malformedResponse
    }
}
