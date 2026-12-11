import Foundation

/// 展示身份快照的远端契约与默认实现，不依赖 UIKit，也不触发媒体上传。
/// The bulk matcher has no media, checksum, upload, or backup operations in its remote contract.
nonisolated protocol LocalPhotoDisplayReconciliationRemote: Sendable {
    func streamPhotoDisplayIdentities(onBatch: @Sendable ([LocalPhotoDisplayIdentityEvent]) async throws -> Void) async throws -> LocalPhotoDisplayStreamReceipt
    func streamPhotoDisplayIdentities(onBatch: @Sendable ([LocalPhotoDisplayIdentityEvent]) async throws -> Void,
                                      onProgress: @Sendable (Int, Int) async throws -> Void) async throws -> LocalPhotoDisplayStreamReceipt
    func readPhotoDisplaySnapshot(store: any LocalPhotoDisplayReconciliationStoring, scope: MediaAccountScope,
                                  permit: LocalMediaSavePermit,
                                  onProgress: @escaping @Sendable (Int, Int) async throws -> Void) async throws -> LocalPhotoDisplayMetadataSnapshot
    func localMediaAssets(_ ids: [UUID]) async throws -> [LocalMediaRemoteAsset]
}

extension LocalPhotoDisplayReconciliationRemote {
    /// 旧适配器保持完整流契约，不提交ACK；只有生产客户端统一字典实现启用增量。
    func readPhotoDisplaySnapshot(store: any LocalPhotoDisplayReconciliationStoring, scope: MediaAccountScope,
                                  permit: LocalMediaSavePermit,
                                  onProgress: @escaping @Sendable (Int, Int) async throws -> Void) async throws -> LocalPhotoDisplayMetadataSnapshot
    {
        try await readFullPhotoDisplaySnapshot(store: store, scope: scope, permit: permit, onProgress: onProgress)
    }

    func readFullPhotoDisplaySnapshot(store: any LocalPhotoDisplayReconciliationStoring, scope: MediaAccountScope,
                                      permit: LocalMediaSavePermit,
                                      onProgress: @escaping @Sendable (Int, Int) async throws -> Void) async throws -> LocalPhotoDisplayMetadataSnapshot
    {
        let id = try await store.beginMetadataReplay(scope: scope, permit: permit)
        let receipt = try await streamPhotoDisplayIdentities(onBatch: { events in
            guard try await store.stageMetadata(events, snapshotID: id, scope: scope, permit: permit) else { throw CancellationError() }
        }, onProgress: { raw, recognized in
            guard try await store.recordMetadataProgress(rawRowCount: raw, recognizedEventCount: recognized,
                                                         snapshotID: id, scope: scope, permit: permit) else { throw CancellationError() }
            try await onProgress(raw, recognized)
        })
        return try await store.completeMetadataSnapshot(snapshotID: id, receipt: receipt, scope: scope, permit: permit)
    }

    func streamPhotoDisplayIdentities(onBatch: @Sendable ([LocalPhotoDisplayIdentityEvent]) async throws -> Void,
                                      onProgress: @Sendable (Int, Int) async throws -> Void) async throws -> LocalPhotoDisplayStreamReceipt
    {
        let receipt = try await streamPhotoDisplayIdentities(onBatch: onBatch)
        try await onProgress(receipt.rawRowCount, receipt.recognizedEventCount)
        return receipt
    }
}

extension LibraryMutationClient: LocalPhotoDisplayReconciliationRemote {}
