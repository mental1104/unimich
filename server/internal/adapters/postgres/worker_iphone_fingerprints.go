package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerIphoneFingerprintStore 复用已验证统计/852锁，并增加两条原消费者查询；pool始终由角色持有。
type WorkerIphoneFingerprintStore struct{ *MediaStore }

// NewWorkerIphoneFingerprintStore 借用pool与备份配置，不持锁、不查询原片或启动后台任务。
func NewWorkerIphoneFingerprintStore(pool *pgxpool.Pool, backup config.IphoneBackup) *WorkerIphoneFingerprintStore {
	return &WorkerIphoneFingerprintStore{NewWorkerMediaStore(pool, backup)}
}

// WorkerIphoneFingerprintCandidates 读取真实按type/path/id排序的原乐观快照，保留所有原过滤条件。
func (s *WorkerIphoneFingerprintStore) WorkerIphoneFingerprintCandidates(ctx context.Context, library string, limit int) ([]ports.WorkerIphoneFingerprintCandidate, error) {
	rows, err := s.q.WorkerIphoneFingerprintCandidates(ctx, sqlcgen.WorkerIphoneFingerprintCandidatesParams{LibraryID: library, BatchLimit: int32(limit)})
	if err != nil {
		return nil, err
	}
	return workerLibraryRows[ports.WorkerIphoneFingerprintCandidate](rows)
}

// PublishWorkerIphoneFingerprint 返回真正条件写入行数，过期快照返回false，由业务报告ASSET_CHANGED而不是覆盖。
func (s *WorkerIphoneFingerprintStore) PublishWorkerIphoneFingerprint(ctx context.Context, library string, row ports.WorkerIphoneFingerprintCandidate, checksum []byte) (bool, error) {
	count, err := s.q.PublishWorkerIphoneFingerprint(ctx, sqlcgen.PublishWorkerIphoneFingerprintParams{Checksum: checksum, AssetID: row.ID, LibraryID: library, Path: row.OriginalPath, UpdateID: row.UpdateID})
	return count == 1, err
}
