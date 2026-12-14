import Foundation
import Observation

/// A row observes only its own persisted job. Image completion and other jobs never replace it.
@MainActor @Observable final class PhotoBackupQueueItem: Identifiable {
    let id: UUID
    private(set) var job: PhotoBackupJob
    fileprivate(set) var originalBytes: Int64?
    fileprivate(set) var transfer: PhotoBackupTransferProgress?
    @ObservationIgnored fileprivate var lastProgressAt = Date.distantPast

    init(job: PhotoBackupJob) {
        id = job.id
        self.job = job
    }

    fileprivate func update(_ value: PhotoBackupJob) {
        guard value.id == id, value.source == job.source else { return }
        job = value
    }
}

/// Presentation of the existing journal, not an independent upload queue or permission source.
/// 持久任务先完整恢复；只有打开队列界面时才创建可观察行，照片首屏不为整库分配行对象。
@MainActor @Observable final class PhotoBackupQueuePresentation {
    var items: [PhotoBackupQueueItem] {
        _ = itemsRevision
        if let cachedItems {
            return cachedItems
        }
        let rows = rawJobs.map { job in
            if let row = byID[job.id] {
                return row
            }
            let row = PhotoBackupQueueItem(job: checkpoints[job.id] ?? job)
            byID[job.id] = row
            return row
        }
        cachedItems = rows
        return rows
    }

    /// 匹配到云端的历史只参与管理页统计，不能代替原片上传回执。
    var confirmedUploads: Int {
        _ = revision
        return counts[PhotoBackupJob.Stage.completed.rawValue, default: 0]
    }

    enum Group: Hashable {
        case all, active, waiting, failed
    }

    func count(in group: Group) -> Int {
        _ = revision
        switch group {
        case .all: return activeIDs.count + waitingIDs.count
        case .active: return activeIDs.count
        case .waiting: return waitingIDs.count
        case .failed: return failedIDs.count
        }
    }

    /// 预览只取前几项身份，列表滚动到该项时才创建绑定行和请求缩略图。
    /// 执行中的任务始终靠前，同组遵循持久顺序及用户最新的拖动排序。
    func orderedIDs(in group: Group, limit: Int = .max) -> [UUID] {
        _ = revision
        let capacity = min(limit, count(in: group))
        guard capacity > 0 else { return [] }
        if group == .all {
            let active = orderedIDs(in: .active, limit: capacity)
            return active + orderedIDs(in: .waiting, limit: capacity - active.count)
        }
        let ids = group == .active ? activeIDs : group == .failed ? failedIDs : waitingIDs
        if group == .waiting, !displayOrder.isEmpty {
            return Array(waitingIDsInOrder.prefix(capacity))
        }
        // 稀疏的失败记录或少量执行项按位置查找，避免遍历大量历史。
        if ids.count < 64 {
            return Array(ids.sorted { positions[$0, default: 0] < positions[$1, default: 0] }.prefix(capacity))
        }
        var result: [UUID] = []
        result.reserveCapacity(capacity)
        for job in rawJobs where ids.contains(job.id) {
            result.append(job.id)
            if result.count == capacity {
                break
            }
        }
        return result
    }

    func item(id: UUID, scope: MediaAccountScope) -> PhotoBackupQueueItem? {
        _ = revision
        guard accountScope == scope, let index = positions[id] else { return nil }
        if let item = byID[id] {
            return item
        }
        let item = PhotoBackupQueueItem(job: checkpoints[id] ?? rawJobs[index])
        byID[id] = item
        return item
    }

    var activeCount: Int {
        _ = revision; return activeIDs.count
    }

    func isActive(_ id: UUID) -> Bool {
        _ = revision; return activeIDs.contains(id)
    }

    var activeItems: [PhotoBackupQueueItem] {
        rows(in: activeIDs)
    }

    var waitingItems: [PhotoBackupQueueItem] {
        rows(in: waitingIDs)
    }

    var failedItems: [PhotoBackupQueueItem] {
        rows(in: failedIDs)
    }

    var waitingIDsInOrder: [UUID] {
        _ = revision; return waitingIDs.sorted { displayOrder[$0, default: positions[$0, default: 0]] < displayOrder[$1, default: positions[$1, default: 0]] }
    }

    @ObservationIgnored private var displayOrder: [UUID: Int] = [:]
    @ObservationIgnored private var waitingIDs: Set<UUID> = []
    @ObservationIgnored private var activeIDs: Set<UUID> = []
    @ObservationIgnored private var failedIDs: Set<UUID> = []

    private func rows(in ids: Set<UUID>) -> [PhotoBackupQueueItem] {
        _ = revision
        return ids.sorted { displayOrder[$0, default: positions[$0, default: 0]] < displayOrder[$1, default: positions[$1, default: 0]] }.compactMap { id in
            guard let index = positions[id] else { return nil }
            if let row = byID[id] {
                return row
            }
            let row = PhotoBackupQueueItem(job: checkpoints[id] ?? rawJobs[index]); byID[id] = row
            return row
        }
    }

    /// 仅更新目标行，不触发全队列 revision；忽略旧账号或已结束任务的迟到网络回调。
    func reportTransfer(_ value: PhotoBackupTransferProgress, id: UUID, scope: MediaAccountScope) {
        guard accountScope == scope, activeIDs.contains(id), value.sent >= 0, value.expected > 0,
              let index = positions[id] else { return }
        let row = byID[id] ?? PhotoBackupQueueItem(job: checkpoints[id] ?? rawJobs[index])
        byID[id] = row
        guard value.sent == 0 || value.sent >= value.expected || Date().timeIntervalSince(row.lastProgressAt) >= 0.1 else { return }
        row.lastProgressAt = Date(); row.transfer = value
    }

    func reportSize(_ bytes: Int64, id: UUID, scope: MediaAccountScope) {
        guard accountScope == scope, bytes > 0, let index = positions[id] else { return }
        let row = byID[id] ?? PhotoBackupQueueItem(job: checkpoints[id] ?? rawJobs[index]); byID[id] = row
        row.originalBytes = bytes
    }

    func applyWaitingOrder(_ ids: [UUID], scope: MediaAccountScope) {
        guard accountScope == scope, Set(ids) == waitingIDs else { return }
        let slots = ids.compactMap { positions[$0] }.sorted()
        for (id, slot) in zip(ids, slots) {
            displayOrder[id] = slot
        }
        revision &+= 1
    }

    private(set) var accountScope: MediaAccountScope?
    private(set) var pending = 0
    private(set) var completed = 0
    private(set) var failed = 0
    private(set) var currentJobID: UUID?
    private(set) var currentStage: PhotoBackupJob.Stage?
    private(set) var revision = 0
    private var itemsRevision = 0
    /// 持久化检查点的窄通知；nil 表示整份队列恢复，调用方不能由此授权新上传。
    @ObservationIgnored var didChange: ((PhotoBackupJob?, MediaAccountScope?) -> Void)?
    @ObservationIgnored private var byLocalID: [String: Int] = [:]
    @ObservationIgnored private var positions: [UUID: Int] = [:]
    @ObservationIgnored private var rawJobs: [PhotoBackupJob] = []
    @ObservationIgnored private var checkpoints: [UUID: PhotoBackupJob] = [:]
    @ObservationIgnored private var cachedItems: [PhotoBackupQueueItem]?
    @ObservationIgnored private var namespace: String?
    @ObservationIgnored private var byID: [UUID: PhotoBackupQueueItem] = [:]
    @ObservationIgnored private var counts: [String: Int] = [:]

    /// 仅缓存屏幕所需的历史回执，不把历史项重新加入可执行队列。
    @ObservationIgnored private var visibleHistory: [String: PhotoBackupJob] = [:]

    func rememberHistory(_ jobs: [PhotoBackupJob], scope: MediaAccountScope) {
        guard accountScope == scope, !jobs.isEmpty else { return }
        if visibleHistory.count + jobs.count > 512 {
            visibleHistory.removeAll(keepingCapacity: true)
        }
        for job in jobs.suffix(512) where [.completed, .existing, .cancelled].contains(job.stage) {
            let id = job.source.localID
            if let old = visibleHistory[id], (old.source.modifiedAt ?? .distantPast) > (job.source.modifiedAt ?? .distantPast) {
                continue
            }
            visibleHistory[id] = job
        }
        revision &+= 1
    }

    /// localID 来自当前 PhotoKit 目录；读取当前账号最新版本，不为角标查询创建界面行。
    func job(localID: String) -> PhotoBackupJob? {
        _ = revision
        guard let index = byLocalID[localID] else { return visibleHistory[localID] }
        let original = rawJobs[index]
        return checkpoints[original.id] ?? original
    }

    var total: Int {
        _ = itemsRevision
        return counts.values.reduce(0, +)
    }

    /// 匿名分配计数供性能回归核对；不代表队列条目被丢弃或尚未恢复。
    var materializedItemCount: Int {
        byID.count
    }

    /// 与原始 jobs 绑定的纯值索引；后台构建后由调用方校验账号、取消和队列 revision 再安装。
    nonisolated struct Restoration: Sendable {
        fileprivate let jobs: [PhotoBackupJob]
        fileprivate let positions: [UUID: Int]
        fileprivate let localPositions: [String: Int]
        fileprivate let stages: [String: Int]
        fileprivate let active: PhotoBackupJob?
        fileprivate let waitingIDs: Set<UUID>
        fileprivate let activeIDs: Set<UUID>
        fileprivate let failedIDs: Set<UUID>
    }

    @concurrent static func prepareRestoration(_ jobs: [PhotoBackupJob]) async -> Restoration {
        makeRestoration(jobs)
    }

    private nonisolated static func makeRestoration(_ jobs: [PhotoBackupJob]) -> Restoration {
        var positions: [UUID: Int] = [:]
        var localPositions: [String: Int] = [:]
        var stages: [String: Int] = [:]
        positions.reserveCapacity(jobs.count)
        localPositions.reserveCapacity(jobs.count)
        for (index, job) in jobs.enumerated() {
            positions[job.id] = index
            if let previous = localPositions[job.source.localID],
               (jobs[previous].source.modifiedAt ?? .distantPast) > (job.source.modifiedAt ?? .distantPast)
            {
                // 旧版本仍属于持久队列；图库状态只采用同一设备身份的最新版本。
            } else {
                localPositions[job.source.localID] = index
            }
            stages[job.stage.rawValue, default: 0] += 1
        }
        return Restoration(jobs: jobs, positions: positions, localPositions: localPositions,
                           stages: stages, active: jobs.first { $0.stage.isInFlight },
                           waitingIDs: Set(jobs.filter { $0.stage == .queued || $0.stage == .paused }.map(\.id)),
                           activeIDs: Set(jobs.filter(\.stage.isInFlight).map(\.id)),
                           failedIDs: Set(jobs.filter { $0.stage == .failed }.map(\.id)))
    }

    func restore(_ jobs: [PhotoBackupJob], scope: MediaAccountScope) {
        restore(Self.makeRestoration(jobs), scope: scope)
    }

    func restore(_ prepared: Restoration, scope: MediaAccountScope, history: [String: Int] = [:]) {
        if accountScope != scope || history.isEmpty {
            visibleHistory.removeAll()
        }
        let old = namespace == scope.cacheNamespace ? byID : [:]
        namespace = scope.cacheNamespace
        accountScope = scope
        rawJobs = prepared.jobs
        checkpoints = [:]
        cachedItems = nil
        var next: [UUID: PhotoBackupQueueItem] = [:]
        // 只更新已经打开过的界面行；冷启动没有行，不再在主线程重走整份持久任务。
        for (id, existing) in old {
            guard let index = prepared.positions[id] else { continue }
            let job = prepared.jobs[index]
            guard existing.job.source == job.source else { continue }
            existing.update(job)
            next[id] = existing
        }
        byID = next
        displayOrder = [:]
        positions = prepared.positions
        byLocalID = prepared.localPositions
        waitingIDs = prepared.waitingIDs; activeIDs = prepared.activeIDs; failedIDs = prepared.failedIDs
        counts = prepared.stages.merging(history, uniquingKeysWith: +)
        currentJobID = prepared.active?.id
        currentStage = prepared.active?.stage
        publishCounts()
        itemsRevision &+= 1
        revision &+= 1
        #if DEBUG
            StartupReadinessTrace.backupQueueRestored(jobCount: prepared.jobs.count, materializedRows: byID.count)
        #endif
        didChange?(nil, scope)
    }

    /// 不可变值快照在后台合并；期间发生检查点或换号就拒绝整份混合代际结果。
    func snapshotJobs() async -> [PhotoBackupJob]? {
        let expectedRevision = revision
        let result = await Self.mergeSnapshot(rawJobs, checkpoints: checkpoints)
        guard !Task.isCancelled, revision == expectedRevision, var result else { return nil }
        result.append(contentsOf: visibleHistory.values.filter { byLocalID[$0.source.localID] == nil })
        return result
    }

    @concurrent private static func mergeSnapshot(_ jobs: [PhotoBackupJob], checkpoints: [UUID: PhotoBackupJob]) async -> [PhotoBackupJob]? {
        var result: [PhotoBackupJob] = []
        result.reserveCapacity(jobs.count)
        for job in jobs {
            guard !Task.isCancelled else { return nil }
            result.append(checkpoints[job.id] ?? job)
        }
        return result
    }

    /// Offline reads may retain the same saved account. A different account or sign-out
    /// retires rows synchronously, before a new journal can suspend or fail to load.
    func retainAccount(_ scope: MediaAccountScope?) {
        if let accountScope, accountScope != scope {
            retire()
        }
    }

    func retire() {
        namespace = nil; accountScope = nil; visibleHistory.removeAll()
        byID = [:]; counts = [:]; cachedItems = nil
        rawJobs = []; checkpoints = [:]; positions = [:]; byLocalID = [:]
        displayOrder = [:]; waitingIDs = []; activeIDs = []; failedIDs = []
        pending = 0; completed = 0; failed = 0
        currentJobID = nil; currentStage = nil
        itemsRevision &+= 1
        revision &+= 1
        didChange?(nil, nil)
    }

    /// 仅接收 SQLite 已提交的新增等待项，不重建整库的展示索引。
    func appendNativeWaiting(_ jobs: [PhotoBackupJob], scope: MediaAccountScope) {
        guard accountScope == scope else { return }
        let start = rawJobs.count
        for job in jobs where job.stage == .paused && positions[job.id] == nil && byLocalID[job.source.localID] == nil {
            positions[job.id] = rawJobs.count
            byLocalID[job.source.localID] = rawJobs.count
            rawJobs.append(job)
            waitingIDs.insert(job.id)
            counts[job.stage.rawValue, default: 0] += 1
        }
        guard rawJobs.count != start else { return }
        cachedItems = nil
        publishCounts()
        itemsRevision &+= 1
        revision &+= 1
        didChange?(nil, scope)
    }

    /// Caller invokes this only after the worker/checker has persisted the checkpoint and
    /// verified its account generation. Never manufacture a row from an unexpected callback.
    func update(_ job: PhotoBackupJob, scope: MediaAccountScope) {
        guard namespace == scope.cacheNamespace, let index = positions[job.id],
              rawJobs[index].source == job.source else { return }
        if job.stage == .completed || job.stage == .existing {
            rememberHistory([job], scope: scope)
        }
        let previous = (checkpoints[job.id] ?? rawJobs[index]).stage.rawValue
        if previous != job.stage.rawValue {
            counts[previous, default: 0] -= 1
            counts[job.stage.rawValue, default: 0] += 1
            publishCounts()
        }
        if job.stage == .queued || job.stage == .paused {
            waitingIDs.insert(job.id)
        } else {
            waitingIDs.remove(job.id)
        }
        if job.stage.isInFlight {
            activeIDs.insert(job.id)
        } else {
            activeIDs.remove(job.id)
        }
        if job.stage == .failed {
            failedIDs.insert(job.id)
        } else {
            failedIDs.remove(job.id)
        }
        checkpoints[job.id] = job
        if byID[job.id]?.job.stage != job.stage {
            byID[job.id]?.transfer = nil
        }
        byID[job.id]?.update(job)
        if job.stage.isInFlight {
            currentJobID = job.id
            currentStage = job.stage
        } else if currentJobID == job.id {
            currentJobID = activeIDs.first
            currentStage = currentJobID.flatMap { id in positions[id].map { (checkpoints[id] ?? rawJobs[$0]).stage } }
        }
        revision &+= 1
        didChange?(job, scope)
    }

    private func publishCounts() {
        completed = counts[PhotoBackupJob.Stage.completed.rawValue, default: 0] + counts[PhotoBackupJob.Stage.existing.rawValue, default: 0]
        failed = counts[PhotoBackupJob.Stage.failed.rawValue, default: 0]
        pending = counts.values.reduce(0, +) - completed - failed - counts[PhotoBackupJob.Stage.cancelled.rawValue, default: 0]
    }
}
