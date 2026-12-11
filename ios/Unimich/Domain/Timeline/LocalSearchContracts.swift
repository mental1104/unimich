import Foundation

/// 本地搜索的错误语义；流解码器与 SQLite 索引共享，不依赖索引实现。
nonisolated enum LocalSearchFailure: LocalizedError {
    case unavailable, invalidSnapshot, database, changedSnapshot
    var errorDescription: String? {
        switch self {
        case .unavailable: "The local search index is not ready. Refresh it before searching."
        case .invalidSnapshot: "The search index did not pass verification. Retry the sync."
        case .database: "The local search index could not be read or saved."
        case .changedSnapshot: "The search index changed. Search again to refresh these results."
        }
    }
}

/// 同步流中的单项搜索关系，删除标记保留原同步语义。
nonisolated struct LocalSearchRelation: Sendable {
    let kind: String
    let key: String
    let assetID: String
    let text: String
    let deleted: Bool
}
