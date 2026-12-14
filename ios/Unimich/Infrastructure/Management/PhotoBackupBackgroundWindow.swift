import Observation
import UIKit

/// 只允许已经交给普通 URLSession 的原片请求在系统给予的短时间内收尾。
/// 后台 URLSession 会自动跟随重定向，不符合此处原片 POST 的地址约束。
@MainActor @Observable final class PhotoBackupBackgroundWindow: PhotoBackupUploadAdmission {
    /// 新请求由下一轮重新核对，不把系统调度边界当成服务器失败。
    nonisolated struct Deferred: Error {}
    typealias Expiry = @MainActor @Sendable () -> Void
    typealias RequestTime = @MainActor (@escaping Expiry) -> UIBackgroundTaskIdentifier

    private let requestTime: RequestTime
    private let endTime: @MainActor (UIBackgroundTaskIdentifier) -> Void
    private var assertion = UIBackgroundTaskIdentifier.invalid
    @ObservationIgnored private var owner: UUID?
    @ObservationIgnored private var revoked = false
    @ObservationIgnored private var sendingCount = 0

    var isDraining: Bool {
        assertion != .invalid
    }

    init(requestTime: @escaping RequestTime = { expire in
        UIApplication.shared.beginBackgroundTask(withName: "Finish original upload", expirationHandler: expire)
    }, endTime: @escaping @MainActor (UIBackgroundTaskIdentifier) -> Void = { UIApplication.shared.endBackgroundTask($0) }) {
        self.requestTime = requestTime
        self.endTime = endTime
    }

    isolated deinit {
        if isDraining {
            endTime(assertion)
        }
    }

    /// 扫描、预检、拼装 multipart 均不申请时间。重复的场景通知不延长有效期。
    func begin(allowed: Bool, expire: @escaping Expiry) -> Bool {
        guard allowed, !revoked else { return false }
        if isDraining {
            return true
        }
        guard sendingCount > 0 else { return false }
        let grant = UUID()
        owner = grant
        let identifier = requestTime { [weak self] in
            guard let self, owner == grant else { return }
            invalidate()
            expire()
        }
        guard identifier != .invalid, owner == grant else {
            if identifier != .invalid {
                endTime(identifier)
            }
            owner = nil
            return false
        }
        assertion = identifier
        return true
    }

    /// 用户停止、切换账号或系统时限到达时，先关闭上传入口，再取消关联任务。
    func invalidate() {
        revoked = true
        release()
    }

    /// 同一任务回到前台，或旧任务已完整退役后，恢复正常领取。
    func finish() {
        release()
        revoked = false
    }

    private func release() {
        owner = nil
        let previous = assertion
        assertion = .invalid
        if previous != .invalid {
            endTime(previous)
        }
    }

    func checkAdmission() throws {
        try Task.checkCancellation()
        if revoked {
            throw CancellationError()
        }
        if isDraining {
            throw Deferred()
        }
    }

    func sending<Value: Sendable>(_ operation: @Sendable () async throws -> Value) async throws -> Value {
        try checkAdmission()
        sendingCount += 1
        defer { sendingCount -= 1 }
        let value = try await operation()
        try Task.checkCancellation()
        guard !revoked else { throw CancellationError() }
        return value
    }
}
