import os

/// Synchronization.Mutex 需要 iOS 18。共享状态只在同步临界区内访问。
final nonisolated class LockedState<Value>: Sendable {
    private let storage: OSAllocatedUnfairLock<Value>

    init(_ value: sending Value) {
        storage = OSAllocatedUnfairLock(uncheckedState: value)
    }

    @discardableResult
    func withLock<Result>(_ action: (inout Value) throws -> Result) rethrows -> Result {
        try storage.withLockUnchecked(action)
    }
}
