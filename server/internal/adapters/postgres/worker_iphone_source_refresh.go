package postgres

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// workerIphoneSourceRefreshQueries 将每次读取固定到当前pool或事务，禁止持锁回调另借连接。
type workerIphoneSourceRefreshQueries struct{ q *sqlcgen.Queries }

// WorkerIphoneSourceRefreshStore 借用角色pool，为源复核提供851事务，不拥有连接池生命周期。
type WorkerIphoneSourceRefreshStore struct {
	*workerIphoneSourceRefreshQueries
	pool *pgxpool.Pool
}

// workerIphoneSourceRefreshTx 只由持有851锁的事务构造，所有读写都绑定同一连接。
type workerIphoneSourceRefreshTx struct {
	*workerIphoneSourceRefreshQueries
}

// NewWorkerIphoneSourceRefreshStore 绑定pool但不读取资产、文件或执行迁移。
func NewWorkerIphoneSourceRefreshStore(pool *pgxpool.Pool) *WorkerIphoneSourceRefreshStore {
	return &WorkerIphoneSourceRefreshStore{&workerIphoneSourceRefreshQueries{sqlcgen.New(pool)}, pool}
}

// SourceRefreshLibrary 保留已删除库行供应用拒绝；ctx取消终止当前查询。
func (s *workerIphoneSourceRefreshQueries) SourceRefreshLibrary(ctx context.Context, id string) (*ports.WorkerIphoneReferenceLibrary, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceLibrary](s.q.WorkerIphoneReferenceServiceLibrary(ctx, id))
}

// SourceRefreshAsset 返回当前连接完整安全投影，缺行返回nil，不将离线状态静默过滤。
func (s *workerIphoneSourceRefreshQueries) SourceRefreshAsset(ctx context.Context, id string) (*ports.WorkerIphoneReferenceServiceAsset, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceServiceAsset](s.q.WorkerIphoneReferenceServiceAsset(ctx, id))
}

// WithWorkerIphoneSourceRefreshTransaction 在ctx下先取851锁再调用action；提交结果未知时保留新恢复文件。
func (s *WorkerIphoneSourceRefreshStore) WithWorkerIphoneSourceRefreshTransaction(ctx context.Context, action func(ports.WorkerIphoneSourceRefreshTx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer workerReferenceRollback(tx)
	q := s.q.WithTx(tx)
	if err = q.WorkerIphoneReferenceServiceLock(ctx); err != nil {
		return err
	}
	if err = action(&workerIphoneSourceRefreshTx{&workerIphoneSourceRefreshQueries{q}}); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		if errors.Is(err, pgx.ErrTxCommitRollback) {
			return err
		}
		return &ports.WorkerIphoneSourceCommitUncertain{Cause: err}
	}
	return nil
}

// LockSourceRefreshAsset 在既有851事务中锁定物理源；引用行由后续Versions按ID锁定。
func (s *workerIphoneSourceRefreshTx) LockSourceRefreshAsset(ctx context.Context, id string) (*ports.WorkerIphoneReferenceServiceAsset, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceServiceAsset](s.q.WorkerIphoneReferenceServiceLockAsset(ctx, id))
}

// SourceRefreshUpload 读取最初可信上传配方及恢复身份，包括已被用户删除的历史ID。
func (s *workerIphoneSourceRefreshTx) SourceRefreshUpload(ctx context.Context, id string) (*ports.WorkerIphoneSourceOrigin, error) {
	return workerReferenceOptional[ports.WorkerIphoneSourceOrigin](s.q.WorkerIphoneSourceRefreshUpload(ctx, id))
}

// SourceRefreshSnapshot 按精确source/checksum键读取不可变底稿，缺行返回nil。
func (s *workerIphoneSourceRefreshTx) SourceRefreshSnapshot(ctx context.Context, id string, checksum []byte) (*ports.WorkerIphoneReferenceSnapshotRecord, error) {
	return workerReferenceOptional[ports.WorkerIphoneReferenceSnapshotRecord](s.q.WorkerIphoneReferenceServiceSnapshot(ctx, sqlcgen.WorkerIphoneReferenceServiceSnapshotParams{SourceID: id, Checksum: checksum}))
}

// SourceRefreshVersions 按稳定ID锁定所有引用，应用分别验证归属、删除状态和完整恢复证明。
func (s *workerIphoneSourceRefreshTx) SourceRefreshVersions(ctx context.Context, id string) ([]ports.WorkerIphoneReferenceServiceAsset, error) {
	rows, err := s.q.WorkerIphoneSourceRefreshVersions(ctx, id)
	if err != nil {
		return nil, err
	}
	return workerLibraryRows[ports.WorkerIphoneReferenceServiceAsset](rows)
}

// InsertSourceRefreshSnapshot 只插入已逐字验证的新底稿键，不覆盖冲突的旧路径。
func (s *workerIphoneSourceRefreshTx) InsertSourceRefreshSnapshot(ctx context.Context, p ports.WorkerIphoneReferenceSnapshotRecord) error {
	return s.q.WorkerIphoneReferenceServiceInsertSnapshot(ctx, sqlcgen.WorkerIphoneReferenceServiceInsertSnapshotParams{SourceID: p.SourceID, Checksum: p.Checksum, Path: p.Path, Signature: p.Signature})
}

// CreateSourceRefreshRecoveredAsset 用原可信snapshot登记本次私有恢复文件；路径SHA1只作物理身份。
func (s *workerIphoneSourceRefreshTx) CreateSourceRefreshRecoveredAsset(ctx context.Context, p ports.WorkerIphoneSourceRecoveredAsset) error {
	checksum := sha1.Sum([]byte("path:" + p.Path))
	return s.q.WorkerIphoneSourceRefreshCreateRecovered(ctx, sqlcgen.WorkerIphoneSourceRefreshCreateRecoveredParams{ID: p.ID, OwnerID: p.OwnerID, LibraryID: p.LibraryID, Path: p.Path, PathChecksum: checksum[:], ContentChecksum: p.Checksum, Snapshot: p.Snapshot})
}

// MarkSourceRefreshRecovered 锁定上传账本，已有不同恢复身份时失败，绝不覆盖用户已删除的原恢复版本。
func (s *workerIphoneSourceRefreshTx) MarkSourceRefreshRecovered(ctx context.Context, id, recovered string) error {
	previous, err := s.q.WorkerIphoneSourceRefreshRecoveredLock(ctx, id)
	if err != nil {
		return err
	}
	if previous != nil {
		if *previous != recovered {
			return errors.New("Upload origin already recovered")
		}
		return nil
	}
	return s.q.WorkerIphoneSourceRefreshMarkRecovered(ctx, sqlcgen.WorkerIphoneSourceRefreshMarkRecoveredParams{ID: id, RecoveredID: recovered})
}

// PublishSourceRefreshChecksum 将本次实际SHA1与逐项证明ID绑定到事务GUC，更新源后立即清空证明。
func (s *workerIphoneSourceRefreshTx) PublishSourceRefreshChecksum(ctx context.Context, id string, checksum []byte, versions []string) error {
	proof, err := json.Marshal(struct {
		SourceID string   `json:"sourceId"`
		Checksum string   `json:"checksum"`
		Versions []string `json:"versions"`
	}{id, hex.EncodeToString(checksum), versions})
	if err != nil {
		return err
	}
	if err = s.q.WorkerIphoneSourceRefreshProof(ctx, string(proof)); err != nil {
		return err
	}
	if err = s.q.WorkerIphoneReferenceUpdateContent(ctx, sqlcgen.WorkerIphoneReferenceUpdateContentParams{ID: id, Checksum: checksum}); err != nil {
		return err
	}
	return s.q.WorkerIphoneSourceRefreshProof(ctx, "")
}

// PublishSourceRefreshProved 只更新仍指向原源的已证明引用，不重写其客户端checksum或配方。
func (s *workerIphoneSourceRefreshTx) PublishSourceRefreshProved(ctx context.Context, id, source, path string, checksum []byte) error {
	return s.q.WorkerIphoneSourceRefreshProved(ctx, sqlcgen.WorkerIphoneSourceRefreshProvedParams{ID: id, SourceID: source, Path: path, Checksum: checksum})
}

// SetSourceRefreshOffline 只切换状态确有变化且仍引用原源的资产，避免额外同步版本。
func (s *workerIphoneSourceRefreshTx) SetSourceRefreshOffline(ctx context.Context, id, source string, offline bool) error {
	return s.q.WorkerIphoneSourceRefreshOffline(ctx, sqlcgen.WorkerIphoneSourceRefreshOfflineParams{ID: id, SourceID: source, Offline: offline})
}

// RecheckSourceRefreshRetained 在提交前确认旧图像保留版本的实际摘要没有被触发器改变。
func (s *workerIphoneSourceRefreshTx) RecheckSourceRefreshRetained(ctx context.Context, ids []string) ([]ports.WorkerIphoneReferenceServiceAsset, error) {
	rows, err := s.q.WorkerIphoneSourceRefreshRetained(ctx, ids)
	if err != nil {
		return nil, err
	}
	return workerLibraryRows[ports.WorkerIphoneReferenceServiceAsset](rows)
}

var _ ports.WorkerIphoneSourceRefreshStore = (*WorkerIphoneSourceRefreshStore)(nil)
var _ ports.WorkerIphoneSourceRefreshTx = (*workerIphoneSourceRefreshTx)(nil)
