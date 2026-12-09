package postgres

import (
	"bytes"
	"context"
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerIphoneReferencesStore 借用角色pool，巡检只读与851发布事务分开；不拥有数据库或消费者生命周期。
type WorkerIphoneReferencesStore struct{ *IdentityStore }

// NewWorkerIphoneReferencesStore 只绑定pool，不读取图库或启动巡检。
func NewWorkerIphoneReferencesStore(pool *pgxpool.Pool) *WorkerIphoneReferencesStore {
	return &WorkerIphoneReferencesStore{NewIdentityStore(pool)}
}

// workerReferenceAfter 将空游标映射为SQL NULL；非空UUID交由数据库验证。
func workerReferenceAfter(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// WorkerIphoneReferenceMatchPage 在ctx下读取limit条候选，不将候选本身当作恢复授权。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceMatchPage(ctx context.Context, library, historical, root, after string, limit int) ([]ports.WorkerMetadataReferenceCandidate, error) {
	rows, err := s.queries.WorkerIphoneReferenceMatchPage(ctx, sqlcgen.WorkerIphoneReferenceMatchPageParams{LibraryID: library, HistoricalPrefix: historical, RootPrefix: root, AfterID: workerReferenceAfter(after), PageLimit: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]ports.WorkerMetadataReferenceCandidate, 0, len(rows))
	for _, row := range rows {
		out = append(out, ports.WorkerMetadataReferenceCandidate{ID: row.ID, UpdateID: row.UpdateId, HasEmbedding: row.HasEmbedding})
	}
	return out, nil
}

// WorkerIphoneReferenceLibraryOwner 每轮重新读取在线库归属；缺行与数据库错误向调用方传播。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceLibraryOwner(ctx context.Context, id string) (string, error) {
	return s.queries.WorkerIphoneReferenceLibraryOwner(ctx, id)
}

// WorkerIphoneReferenceSourcePage 按owner/library及历史前缀读取refresh或index候选，不在SQL内读文件。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceSourcePage(ctx context.Context, owner, library, historical, after string, limit int, indexing bool) ([]ports.WorkerIphoneReferenceSourceCandidate, error) {
	rows, err := s.queries.WorkerIphoneReferenceSourcePage(ctx, sqlcgen.WorkerIphoneReferenceSourcePageParams{OwnerID: owner, LibraryID: library, HistoricalPrefix: historical, AfterID: workerReferenceAfter(after), PageLimit: int32(limit), Indexing: indexing})
	if err != nil {
		return nil, err
	}
	out := make([]ports.WorkerIphoneReferenceSourceCandidate, 0, len(rows))
	for _, row := range rows {
		out = append(out, ports.WorkerIphoneReferenceSourceCandidate{ID: row.ID, UpdateID: row.UpdateId, OriginalPath: row.OriginalPath, ContentChecksum: row.ContentChecksum, CachedChecksum: row.CachedChecksum, CachedSignature: row.CachedSignature})
	}
	return out, nil
}

// WorkerIphoneReferenceSessionAck 缺AssetV2确认返回nil，不能以空确认放宽清理范围。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceSessionAck(ctx context.Context, id string) (*string, error) {
	value, err := s.queries.WorkerIphoneReferenceSessionAck(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// WorkerIphoneReferenceCleanupPage 使用两份同步确认和精确微秒下界读取有界候选。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceCleanupPage(ctx context.Context, library, session, ack, historical, root, after string, limit int) ([]ports.WorkerMetadataReferenceCandidate, error) {
	rows, err := s.queries.WorkerIphoneReferenceCleanupPage(ctx, sqlcgen.WorkerIphoneReferenceCleanupPageParams{LibraryID: library, SessionID: session, AckUpdateID: ack, HistoricalPrefix: historical, RootPrefix: root, AfterID: workerReferenceAfter(after), PageLimit: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]ports.WorkerMetadataReferenceCandidate, 0, len(rows))
	for _, row := range rows {
		out = append(out, ports.WorkerMetadataReferenceCandidate{ID: row.ID, UpdateID: row.UpdateId})
	}
	return out, nil
}

// WorkerIphoneReferenceAsset 保留当前资产版本及NULL/空bytea区别；scoped为true才加入原在线源约束。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceAsset(ctx context.Context, id, library string, scoped bool) (*ports.WorkerIphoneReferenceAsset, error) {
	row, err := s.queries.WorkerIphoneReferenceAsset(ctx, sqlcgen.WorkerIphoneReferenceAssetParams{ID: id, LibraryID: library, Scoped: scoped})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ports.WorkerIphoneReferenceAsset{ID: row.ID, OwnerID: row.OwnerId, LibraryID: row.LibraryId, UpdateID: row.UpdateId, Type: row.Type, OriginalPath: row.OriginalPath, ContentChecksum: row.ContentChecksum, BackupChecksum: row.BackupChecksum, BackupSourceID: row.BackupSourceId, IsExternal: row.IsExternal, IsOffline: row.IsOffline, Deleted: row.Deleted, ImportPaths: row.ImportPaths}, nil
}

// WorkerIphoneReferenceHasDependents 只判断是否需要完整安全刷新，不构成引用发布证明。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceHasDependents(ctx context.Context, id string) (bool, error) {
	return s.queries.WorkerIphoneReferenceHasDependents(ctx, id)
}

// WorkerIphoneReferenceHasUpload 只读取服务器可信上传账本是否存在。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceHasUpload(ctx context.Context, id string) (bool, error) {
	return s.queries.WorkerIphoneReferenceHasUpload(ctx, id)
}

// WorkerIphoneReferenceFingerprint 返回既有严格索引，缺行返回nil，不计算视觉近似指纹。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceFingerprint(ctx context.Context, id string) (*ports.WorkerIphoneReferenceFingerprint, error) {
	row, err := s.queries.WorkerIphoneReferenceFingerprint(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ports.WorkerIphoneReferenceFingerprint{AssetID: row.AssetId, FileChecksum: row.FileChecksum, ImageFingerprint: row.ImageFingerprint, Signature: row.Signature, Format: row.Format}, nil
}

// PublishWorkerIphoneReferenceFingerprint 在原资产行锁内核对精确路径、updateId、摘要与在线状态后发布索引。
func (s *WorkerIphoneReferencesStore) PublishWorkerIphoneReferenceFingerprint(ctx context.Context, p ports.WorkerIphoneReferenceIndexPublication) error {
	if len(p.FileChecksum) != 20 || !regexp.MustCompile(`^[a-f\d]{64}(?::[a-f\d]{64}){1,2}$`).MatchString(p.ImageFingerprint) || p.Signature == "" || (p.Format != "JPEG" && p.Format != "PNG" && p.Format != "HEIC") {
		return errors.New("Invalid image fingerprint evidence")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer workerReferenceRollback(tx)
	q := s.queries.WithTx(tx)
	row, err := q.WorkerIphoneReferenceIndexAssetLock(ctx, p.AssetID)
	if err != nil {
		return err
	}
	if row.OriginalPath != p.OriginalPath || row.UpdateId != p.UpdateID || row.BackupChecksum != nil || row.IsOffline || row.Deleted || row.ContentChecksum == nil || !bytes.Equal(row.ContentChecksum, p.FileChecksum) {
		return errors.New("Image fingerprint asset changed")
	}
	if err = q.WorkerIphoneReferenceRecordFingerprint(ctx, sqlcgen.WorkerIphoneReferenceRecordFingerprintParams{ID: p.AssetID, Checksum: p.FileChecksum, Image: p.ImageFingerprint, Signature: p.Signature, Format: p.Format}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpdateWorkerIphoneReferenceContent 在851及行锁内复核原乐观版本及文件签名，只更新独立源的contentChecksum。
// signature必须是只读文件状态回调，ctx取消会回滚，不修改原片或可信上传账本。
func (s *WorkerIphoneReferencesStore) UpdateWorkerIphoneReferenceContent(ctx context.Context, asset ports.WorkerIphoneReferenceAsset, checksum []byte, signature func() (string, error), expected string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer workerReferenceRollback(tx)
	q := s.queries.WithTx(tx)
	if err = q.WorkerIphoneReferenceIndexLock(ctx); err != nil {
		return err
	}
	row, err := q.WorkerIphoneReferenceIndexAssetLock(ctx, asset.ID)
	if err != nil {
		return err
	}
	if row.OriginalPath != asset.OriginalPath || row.UpdateId != asset.UpdateID {
		return errors.New("Image index source changed")
	}
	current, err := signature()
	if err != nil {
		return err
	}
	if current != expected {
		return errors.New("Image index source changed")
	}
	if err = q.WorkerIphoneReferenceUpdateContent(ctx, sqlcgen.WorkerIphoneReferenceUpdateContentParams{ID: asset.ID, Checksum: checksum}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// WorkerIphoneReferenceRecoveredMetadata 返回恢复版本类型和元数据完成状态；删除或缺行返回空类型。
func (s *WorkerIphoneReferencesStore) WorkerIphoneReferenceRecoveredMetadata(ctx context.Context, id string) (string, bool, error) {
	row, err := s.queries.WorkerIphoneReferenceRecoveredMetadata(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return row.Type, row.Extracted, err
}

// HasWorkerIphoneRedundantSnapshot 严格判断自有冗余pin，不给其它资产或失败任务升级清理能力。
func (s *WorkerIphoneReferencesStore) HasWorkerIphoneRedundantSnapshot(ctx context.Context, id, library string) (bool, error) {
	return s.queries.WorkerIphoneReferenceRedundantSnapshot(ctx, sqlcgen.WorkerIphoneReferenceRedundantSnapshotParams{ID: id, LibraryID: library})
}

var _ ports.WorkerIphoneReferencesStore = (*WorkerIphoneReferencesStore)(nil)
