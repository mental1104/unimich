package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"path/filepath"
	"time"
)

// workerIphoneReferenceServiceQueries 绑定当前实例或事务的真实查询，不能在事务方法内回落到全局pool。
type workerIphoneReferenceServiceQueries struct{ q *sqlcgen.Queries }

// WorkerIphoneReferenceServiceStore 借用pool；只读评估与851事务分别使用明确连接，不拥有数据库生命周期。
type WorkerIphoneReferenceServiceStore struct {
	*workerIphoneReferenceServiceQueries
	pool *pgxpool.Pool
}

// workerIphoneReferenceServiceTx 仅由851事务回调创建，事务外不能构造带发布/删除能力的对象。
type workerIphoneReferenceServiceTx struct {
	*workerIphoneReferenceServiceQueries
}

// NewWorkerIphoneReferenceServiceStore 借用现有pool，不读取图库或改变事务/迁移状态。
func NewWorkerIphoneReferenceServiceStore(pool *pgxpool.Pool) *WorkerIphoneReferenceServiceStore {
	return &WorkerIphoneReferenceServiceStore{&workerIphoneReferenceServiceQueries{sqlcgen.New(pool)}, pool}
}

// workerReferenceOptional 将原executeTakeFirst的缺行保留为nil，所有其它PG/JSON错误继续传播。
func workerReferenceOptional[T any](raw []byte, err error) (*T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var value T
	if err = json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return &value, nil
}

// ReferenceAsset 读取当前连接的精确资产状态，不隐式过滤另一用户或已删除行来掩盖安全错误。
func (s *workerIphoneReferenceServiceQueries) ReferenceAsset(ctx context.Context, id string) (*ports.WorkerIphoneReferenceServiceAsset, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceServiceAsset](s.q.WorkerIphoneReferenceServiceAsset(ctx, id))
}

// ReferenceUpload 仅读可信服务器上传来源，不将公开metadata当作物理文件所有权证明。
func (s *workerIphoneReferenceServiceQueries) ReferenceUpload(ctx context.Context, id string) (*ports.WorkerIphoneReferenceUpload, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceUpload](s.q.WorkerIphoneReferenceServiceUpload(ctx, id))
}

// ReferenceHasSidecar 在当前快照检查两个资产的原Sidecar约束，不读取或更改派生文件。
func (s *workerIphoneReferenceServiceQueries) ReferenceHasSidecar(ctx context.Context, ids []string) (bool, error) {
	return s.q.WorkerIphoneReferenceServiceSidecar(ctx, ids)
}

// ReferenceSnapshot 按完整source/checksum键读取pin记录，bytea NULL/空值保持区别。
func (s *workerIphoneReferenceServiceQueries) ReferenceSnapshot(ctx context.Context, id string, checksum []byte) (*ports.WorkerIphoneReferenceSnapshotRecord, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceSnapshotRecord](s.q.WorkerIphoneReferenceServiceSnapshot(ctx, sqlcgen.WorkerIphoneReferenceServiceSnapshotParams{SourceID: id, Checksum: checksum}))
}

// ReferenceLibrary 保留已删除库状态供scope拒绝，不采用默认API的withDeleted=false行为。
func (s *WorkerIphoneReferenceServiceStore) ReferenceLibrary(ctx context.Context, id string) (*ports.WorkerIphoneReferenceLibrary, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceLibrary](s.q.WorkerIphoneReferenceServiceLibrary(ctx, id))
}

// ReferenceVersions 保留原SQL LIKE与可选after/exact UUID参数，最多2000资产由业务入口校验。
func (s *WorkerIphoneReferenceServiceStore) ReferenceVersions(ctx context.Context, scope ports.WorkerIphoneReferenceScope, limit int, after, id string) ([]ports.WorkerIphoneReferenceServiceAsset, error) {
	var afterID, versionID *string
	if after != "" {
		afterID = &after
	}
	if id != "" {
		versionID = &id
	}
	rows, err := s.q.WorkerIphoneReferenceServiceVersions(ctx, sqlcgen.WorkerIphoneReferenceServiceVersionsParams{OwnerID: scope.OwnerID, LibraryID: scope.LibraryID, HistoricalRoot: scope.HistoricalRoot, Root: scope.Root, AfterID: afterID, VersionID: versionID, BatchLimit: int32(limit)})
	if err != nil {
		return nil, err
	}
	return workerLibraryRows[ports.WorkerIphoneReferenceServiceAsset](rows)
}

// ReferenceImageCandidates 先使用真正编码指纹且校验当前完整checksum，不要求同拍摄时间或文件名。
func (s *WorkerIphoneReferenceServiceStore) ReferenceImageCandidates(ctx context.Context, scope ports.WorkerIphoneReferenceScope, image, id string) ([]ports.WorkerIphoneReferenceServiceAsset, error) {
	rows, err := s.q.WorkerIphoneReferenceServiceImageCandidates(ctx, sqlcgen.WorkerIphoneReferenceServiceImageCandidatesParams{Image: image, VersionID: id, OwnerID: scope.OwnerID, LibraryID: scope.LibraryID})
	if err != nil {
		return nil, err
	}
	return workerLibraryRows[ports.WorkerIphoneReferenceServiceAsset](rows)
}

// ReferenceNearbyCandidates 按原JS Date毫秒截断后构造±2秒范围，查询只在索引候选未命中后执行。
func (s *WorkerIphoneReferenceServiceStore) ReferenceNearbyCandidates(ctx context.Context, scope ports.WorkerIphoneReferenceScope, version ports.WorkerIphoneReferenceServiceAsset) ([]ports.WorkerIphoneReferenceServiceAsset, error) {
	date := version.FileCreatedAt.Truncate(time.Millisecond)
	rows, err := s.q.WorkerIphoneReferenceServiceNearby(ctx, sqlcgen.WorkerIphoneReferenceServiceNearbyParams{OwnerID: scope.OwnerID, LibraryID: scope.LibraryID, AssetType: version.Type, VersionID: version.ID, HistoricalRoot: scope.HistoricalRoot, FromTime: date.Add(-2 * time.Second), ToTime: date.Add(2 * time.Second)})
	if err != nil {
		return nil, err
	}
	return workerLibraryRows[ports.WorkerIphoneReferenceServiceAsset](rows)
}

// ReferenceVisualCandidates 最后只读已有CLIP特征，15秒事务和4 probes保留原回退；没有向量时不启模型。
func (s *WorkerIphoneReferenceServiceStore) ReferenceVisualCandidates(ctx context.Context, scope ports.WorkerIphoneReferenceScope, version ports.WorkerIphoneReferenceServiceAsset) ([]ports.WorkerIphoneReferenceServiceAsset, error) {
	embedding, err := s.q.WorkerIphoneReferenceServiceFeature(ctx, version.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return []ports.WorkerIphoneReferenceServiceAsset{}, nil
	}
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer workerReferenceRollback(tx)
	q := s.q.WithTx(tx)
	if err = q.WorkerIphoneReferenceServiceVisualPolicy(ctx); err != nil {
		return nil, err
	}
	rows, err := q.WorkerIphoneReferenceServiceVisual(ctx, sqlcgen.WorkerIphoneReferenceServiceVisualParams{Embedding: embedding, OwnerID: scope.OwnerID, LibraryID: scope.LibraryID, AssetType: version.Type, VersionID: version.ID, HistoricalRoot: scope.HistoricalRoot})
	if err != nil {
		return nil, err
	}
	result := make([]ports.WorkerIphoneReferenceServiceAsset, 0, len(rows))
	for _, row := range rows {
		if row.Distance <= 0.15 {
			var asset ports.WorkerIphoneReferenceServiceAsset
			if err = json.Unmarshal(row.Asset, &asset); err != nil {
				return nil, err
			}
			result = append(result, asset)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

// workerReferenceRollback 使用独立短超时释放事务，不因请求取消把可能持锁会话直接归还池。
func workerReferenceRollback(tx pgx.Tx) {
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(cleanup)
}

// WithWorkerIphoneReferenceTransaction 在单一真实事务先取得原851发布锁，回调失败整体回滚数据库；已验证文件操作可重入恢复。
func (s *WorkerIphoneReferenceServiceStore) WithWorkerIphoneReferenceTransaction(ctx context.Context, action func(ports.WorkerIphoneReferenceServiceTx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer workerReferenceRollback(tx)
	q := s.q.WithTx(tx)
	if err = q.WorkerIphoneReferenceServiceLock(ctx); err != nil {
		return err
	}
	if err = action(&workerIphoneReferenceServiceTx{&workerIphoneReferenceServiceQueries{q}}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// LockReferenceAsset 在当前851事务加行锁，调用方明确保证先物理源B后逻辑版本A。
func (s *workerIphoneReferenceServiceTx) LockReferenceAsset(ctx context.Context, id string) (*ports.WorkerIphoneReferenceServiceAsset, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceServiceAsset](s.q.WorkerIphoneReferenceServiceLockAsset(ctx, id))
}

// RecordReferenceSnapshot 在同事务再次锁定来源并验证归属/版本/完整checksum；旧键只允许相同路径更新签名。
func (s *workerIphoneReferenceServiceTx) RecordReferenceSnapshot(ctx context.Context, input ports.WorkerIphoneReferenceSnapshotInput) error {
	if len(input.Checksum) != 20 || !filepath.IsAbs(input.Path) || input.Signature == "" {
		return errors.New("Invalid source snapshot evidence")
	}
	asset, err := s.LockReferenceAsset(ctx, input.SourceID)
	if err != nil {
		return err
	}
	if asset == nil {
		return errors.New("no result")
	}
	if asset.OwnerID != input.OwnerID || asset.LibraryID == nil || *asset.LibraryID != input.LibraryID || asset.BackupChecksum != nil || asset.DeletedAt != nil || asset.IsOffline || asset.OriginalPath != input.SourcePath || !bytes.Equal(asset.ContentChecksum, input.Checksum) {
		return errors.New("Source snapshot asset changed")
	}
	existing, err := s.ReferenceSnapshot(ctx, input.SourceID, input.Checksum)
	if err != nil {
		return err
	}
	if existing != nil {
		if existing.Path != input.Path {
			return errors.New("Conflicting source snapshot")
		}
		if existing.Signature == input.Signature {
			return nil
		}
		count, e := s.q.WorkerIphoneReferenceServiceRefreshSnapshot(ctx, sqlcgen.WorkerIphoneReferenceServiceRefreshSnapshotParams{Signature: input.Signature, SourceID: input.SourceID, Checksum: input.Checksum, Path: input.Path})
		if e != nil {
			return e
		}
		if count != 1 {
			return errors.New("no result")
		}
		return nil
	}
	return s.q.WorkerIphoneReferenceServiceInsertSnapshot(ctx, sqlcgen.WorkerIphoneReferenceServiceInsertSnapshotParams{SourceID: input.SourceID, Checksum: input.Checksum, Path: input.Path, Signature: input.Signature})
}

// CreateReferenceStack 只为当前物理源创建原stack，不改变逻辑版本的ID或视频关联。
func (s *workerIphoneReferenceServiceTx) CreateReferenceStack(ctx context.Context, owner, source string) (string, error) {
	return s.q.WorkerIphoneReferenceServiceCreateStack(ctx, sqlcgen.WorkerIphoneReferenceServiceCreateStackParams{OwnerID: owner, SourceID: source})
}

// AssignReferenceStack 更新已锁定物理源，原触发器继续维护updateId/客户端身份。
func (s *workerIphoneReferenceServiceTx) AssignReferenceStack(ctx context.Context, id, stack string) error {
	return s.q.WorkerIphoneReferenceServiceAssignStack(ctx, sqlcgen.WorkerIphoneReferenceServiceAssignStackParams{StackID: stack, AssetID: id})
}

// PublishReference 仅更新原引用列并返回真实clientChecksum，由业务验证与旧逻辑身份完全一致。
func (s *workerIphoneReferenceServiceTx) PublishReference(ctx context.Context, input ports.WorkerIphoneReferencePublication) (ports.WorkerIphoneReferenceIdentity, []byte, error) {
	row, err := s.q.WorkerIphoneReferenceServicePublish(ctx, sqlcgen.WorkerIphoneReferenceServicePublishParams{VersionChecksum: input.VersionChecksum, SourceID: input.SourceID, StagedPath: input.StagedPath, Metadata: input.Metadata, SourceChecksum: input.SourceChecksum, SourcePath: input.SourcePath, StackID: input.StackID, VersionID: input.VersionID})
	return ports.WorkerIphoneReferenceIdentity{ID: row.ID, UpdateID: row.UpdateId}, row.ClientChecksum, err
}

// ReferenceSession 仅读取当前手机归属和reset状态，不读取任何会话凭据。
func (s *workerIphoneReferenceServiceTx) ReferenceSession(ctx context.Context, id string) (*ports.WorkerIphoneReferenceSession, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceSession](s.q.WorkerIphoneReferenceServiceSession(ctx, id))
}

// ReferenceCheckpoints 保留原类型和更新时间门槛；业务按AssetV2确认UUID与同步结束共同授权。
func (s *workerIphoneReferenceServiceTx) ReferenceCheckpoints(ctx context.Context, id string, updated time.Time) ([]ports.WorkerIphoneReferenceCheckpoint, error) {
	rows, err := s.q.WorkerIphoneReferenceServiceCheckpoints(ctx, sqlcgen.WorkerIphoneReferenceServiceCheckpointsParams{SessionID: id, UpdatedAt: updated})
	if err != nil {
		return nil, err
	}
	return workerLibraryRows[ports.WorkerIphoneReferenceCheckpoint](rows)
}

// ReferencePathUsed 不忽略任何仍占原路径的资产，已删/离线/其他用户同样阻止文件清理。
func (s *workerIphoneReferenceServiceTx) ReferencePathUsed(ctx context.Context, path string) (bool, error) {
	return s.q.WorkerIphoneReferenceServicePathUsed(ctx, path)
}

// ReferenceSnapshotConsumers 按原四个索引分支检查pin使用者，保持精确source/checksum/path含义。
func (s *workerIphoneReferenceServiceTx) ReferenceSnapshotConsumers(ctx context.Context, input ports.WorkerIphoneReferenceSnapshotRecord) (bool, error) {
	return s.q.WorkerIphoneReferenceServiceSnapshotConsumers(ctx, sqlcgen.WorkerIphoneReferenceServiceSnapshotConsumersParams{Path: input.Path, SourceID: input.SourceID, Checksum: input.Checksum})
}

// DeleteReferenceRedundantSnapshot 只在引用事务中验证当前版本与可信upload_origin后删除精确自有记录，必须恰好一行。
func (s *workerIphoneReferenceServiceTx) DeleteReferenceRedundantSnapshot(ctx context.Context, id string, input ports.WorkerIphoneReferenceSnapshotRecord) error {
	asset, err := s.LockReferenceAsset(ctx, id)
	if err != nil {
		return err
	}
	if asset == nil {
		return errors.New("no result")
	}
	origin, err := s.ReferenceUpload(ctx, id)
	if err != nil {
		return err
	}
	if input.SourceID != id || asset.BackupSourceID == nil || *asset.BackupSourceID == "" || *asset.BackupSourceID == asset.ID || asset.BackupChecksum == nil || !bytes.Equal(asset.BackupChecksum, input.Checksum) || origin == nil || asset.BackupOriginalPath == nil || origin.OriginalPath != *asset.BackupOriginalPath || !bytes.Equal(origin.Checksum, input.Checksum) {
		return errors.New("Redundant upload snapshot identity changed")
	}
	count, err := s.q.WorkerIphoneReferenceServiceDeleteRedundantSnapshot(ctx, sqlcgen.WorkerIphoneReferenceServiceDeleteRedundantSnapshotParams{SourceID: id, Checksum: input.Checksum, Path: input.Path, Signature: input.Signature})
	if err != nil {
		return err
	}
	if count != 1 {
		return errors.New("Redundant upload snapshot changed before cleanup")
	}
	return nil
}

// RestoreReference 文件和自有pin已完整验证后撤销当前逻辑版本引用，不修改原checksum/clientChecksum或livePhotoVideoId。
func (s *workerIphoneReferenceServiceTx) RestoreReference(ctx context.Context, id, path string, checksum []byte) error {
	return s.q.WorkerIphoneReferenceServiceRestore(ctx, sqlcgen.WorkerIphoneReferenceServiceRestoreParams{Path: path, Checksum: checksum, AssetID: id})
}

// ReferenceExifSize 只更新已有Exif行的原片大小，缺行不创建猜测字段。
func (s *workerIphoneReferenceServiceTx) ReferenceExifSize(ctx context.Context, id string, size int64) error {
	return s.q.WorkerIphoneReferenceServiceExifSize(ctx, sqlcgen.WorkerIphoneReferenceServiceExifSizeParams{Size: size, AssetID: id})
}

// workerReferenceServiceStoreContract 由编译器核对所有安全读/事务能力，不能用仅入队适配替代主体。
var _ ports.WorkerIphoneReferenceServiceStore = (*WorkerIphoneReferenceServiceStore)(nil)
var _ ports.WorkerIphoneReferenceServiceTx = (*workerIphoneReferenceServiceTx)(nil)
