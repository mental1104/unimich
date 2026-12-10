import Foundation

/// 单次上传的实际已发送字节及预期字节，由 URLSession 进度回调提供，不表示备份已经完成。
nonisolated struct PhotoBackupTransferProgress: Sendable {
    let sent: Int64
    let expected: Int64
}
