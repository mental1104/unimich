import Foundation

/// 合并来源查询，但每个可见消费者独立退出；取消不能继续占用外层图片加载槽位。
@MainActor final class LocalPhotoDisplayLookupTask {
    typealias Value = LocalMediaAssociation?
    private var producer: Task<Void, Never>?
    private var result: Result<Value, any Error>?
    private var waiters: [UUID: CheckedContinuation<Value, any Error>] = [:]
    var onFinish: (() -> Void)?

    init(operation: @escaping @MainActor () async throws -> Value) {
        producer = Task { [weak self] in
            let result: Result<Value, any Error>
            do {
                try Task.checkCancellation()
                result = try await .success(operation())
            } catch {
                result = .failure(error)
            }
            self?.finish(result)
        }
    }

    var value: Value {
        get async throws {
            if Task.isCancelled {
                if waiters.isEmpty {
                    cancel()
                }
                throw CancellationError()
            }
            if let result {
                return try result.get()
            }
            let token = UUID()
            return try await withTaskCancellationHandler {
                try await withCheckedThrowingContinuation { continuation in
                    if Task.isCancelled {
                        continuation.resume(throwing: CancellationError())
                        if waiters.isEmpty {
                            cancel()
                        }
                    } else if let result {
                        continuation.resume(with: result)
                    } else {
                        waiters[token] = continuation
                    }
                }
            } onCancel: {
                Task { @MainActor [weak self] in self?.cancelWaiter(token) }
            }
        }
    }

    func cancel() {
        producer?.cancel()
        finish(.failure(CancellationError()))
    }

    private func cancelWaiter(_ token: UUID) {
        waiters.removeValue(forKey: token)?.resume(throwing: CancellationError())
        if waiters.isEmpty, result == nil {
            cancel()
        }
    }

    private func finish(_ result: Result<Value, any Error>) {
        guard self.result == nil else { return }
        self.result = result
        let current = waiters
        waiters.removeAll()
        producer = nil
        for waiter in current.values {
            waiter.resume(with: result)
        }
        onFinish?()
        onFinish = nil
    }
}
