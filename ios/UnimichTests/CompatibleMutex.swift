@testable import Unimich

/// 与应用共用 iOS 17 的锁实现，测试中的状态也要能在最低版本上创建。
typealias Mutex<Value> = LockedState<Value>
