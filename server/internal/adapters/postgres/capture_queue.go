package postgres

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/histogram"
)

const (
	CaptureAnalysis  = "capture-analysis"
	CaptureHistogram = "capture-histogram"
)

type CaptureTask = sqlcgen.ClaimCaptureRow
type CaptureSource = sqlcgen.CaptureSourceRow

// 元数据完成与旁路入队通常原子提交。入队失败单独回滚保存点，保留主流程并由分页对账补齐。
func enqueueCaptureAfterMetadata(ctx context.Context, tx pgx.Tx, id, revision string, snapshot []byte) {
	err := pgx.BeginFunc(ctx, tx, func(savepoint pgx.Tx) error {
		q := sqlcgen.New(savepoint)
		if err := q.BoundCaptureDispatch(ctx); err != nil {
			return err
		}
		return q.EnqueueCapture(ctx, sqlcgen.EnqueueCaptureParams{
			Stage: CaptureAnalysis, AssetID: id, Revision: revision, Snapshot: snapshot, TargetVersion: capture.CurrentVersion,
		})
	})
	if err != nil {
		slog.Warn("capture-analysis dispatch deferred to reconciliation")
	}
}

func (s *IdentityStore) EnqueueHistogram(ctx context.Context, id, revision string, snapshot []byte) error {
	return s.queries.EnqueueCapture(ctx, sqlcgen.EnqueueCaptureParams{
		Stage: CaptureHistogram, AssetID: id, Revision: revision, Snapshot: snapshot, TargetVersion: histogram.CurrentVersion,
	})
}

func (s *IdentityStore) ClaimCapture(ctx context.Context, stage string, version, slot int32) (*CaptureTask, error) {
	t, err := s.queries.ClaimCapture(ctx, sqlcgen.ClaimCaptureParams{Stage: stage, Version: version, Slot: slot})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &t, err
}

func (s *IdentityStore) CaptureSource(ctx context.Context, t CaptureTask) (CaptureSource, error) {
	return s.queries.CaptureSource(ctx, sqlcgen.CaptureSourceParams{AssetID: t.AssetID, Revision: t.SourceRevision})
}

// 先锁定资产当前版本，再核对领取租约。更新任务、重写主子行或直方图共同提交。
func (s *IdentityStore) FinishCapture(ctx context.Context, t CaptureTask, reason string, version int32, result *capture.Result, hist *histogram.Result) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		_, err := q.LockCaptureSource(ctx, sqlcgen.LockCaptureSourceParams{AssetID: t.AssetID, Revision: t.SourceRevision})
		state := "completed"
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			state, reason = "skipped", "source_changed"
		case err != nil:
			return err
		case reason != "":
			state = "queued"
			if t.Attempts >= 3 {
				state = "failed"
			}
		}
		n, err := q.FinishCapture(ctx, sqlcgen.FinishCaptureParams{Stage: t.Stage, AssetID: t.AssetID, Generation: t.Generation, Attempts: t.Attempts, Outcome: state, Reason: reason})
		if err != nil || n != 1 || state != "completed" {
			return err
		}
		switch {
		case t.Stage == CaptureAnalysis && result != nil && version >= t.TargetVersion:
			return SaveCaptureResult(ctx, tx, t.AssetID, t.SourceRevision, version, *result)
		case t.Stage == CaptureHistogram && hist != nil && hist.AlgorithmVersion >= t.TargetVersion:
			return SaveCaptureHistogram(ctx, tx, t.AssetID, t.SourceRevision, *hist)
		}
		return errors.New("capture payload missing or outdated")
	})
}

// 每轮只核验 4096 个资产。跳过已排队、运行中及本版本明确失败的任务。
func (s *IdentityStore) ReconcileCapture(ctx context.Context, after string) (string, error) {
	if after == "" {
		after = "00000000-0000-0000-0000-000000000000"
	}
	end, err := s.queries.PipelinePageEnd(ctx, after)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return after, err
	}
	through := end
	if through == "" {
		through = "ffffffff-ffff-ffff-ffff-ffffffffffff"
	}
	for _, p := range []sqlcgen.ReconcileCaptureParams{
		{Lo: after, Hi: through, Stage: CaptureAnalysis, Version: capture.CurrentVersion},
		{Lo: after, Hi: through, Stage: CaptureHistogram, Version: histogram.CurrentVersion},
	} {
		if _, err := s.queries.ReconcileCapture(ctx, p); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return after, err
		}
	}
	return end, nil
}
