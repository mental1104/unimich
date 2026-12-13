package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"time"
)

// TimelineDateTotals 在 ctx 下统一在线图片和视频范围及数据库 integer 溢出语义。
func (s *MediaStore) TimelineDateTotals(ctx context.Context) (domain.TimelineDateTotals, error) {
	r, e := s.q.TimelineDateTotals(ctx)
	return domain.TimelineDateTotals{HiddenVideos: int64(r.HiddenVideos), VideoDatabaseOnly: int64(r.VideoDatabaseOnly), VideoConfirmed: int64(r.VideoConfirmed), VideoProcessed: int64(r.VideoProcessed), VideoExisting: int64(r.VideoExisting), VideoMissing: int64(r.VideoMissing), VideoFailed: int64(r.VideoFailed), Videos: int64(r.Videos), VideoDates: int64(r.VideoDates), Written: int64(r.Written), Existing: int64(r.Existing), DatabaseOnly: int64(r.DatabaseOnly), Linked: int64(r.Linked), Protected: int64(r.Protected - r.Linked), Unsupported: int64(r.Unsupported), Total: int64(r.Total), Frozen: int64(r.Frozen), Completed: int64(r.Completed), Skipped: int64(r.Skipped), Failed: int64(r.Failed), Running: int64(r.Running), Queued: int64(r.Queued)}, e
}

// TimelineDateImage 在 ctx 下检查原在线图片和视频条件，管理员不附加 owner/PIN 条件。
func (s *MediaStore) TimelineDateImage(ctx context.Context, id string) (bool, error) {
	return s.q.TimelineDateImage(ctx, id)
}

// FailedTimelineDates 返回 ctx 下最多 100 条在线图片和视频失败记录。
func (s *MediaStore) FailedTimelineDates(ctx context.Context) ([]string, error) {
	return s.q.FailedTimelineDates(ctx)
}

// RecheckProtectedDate 复用日期完成条件，重复事件或任务状态变化时不覆盖新结果。
func (s *MediaStore) RecheckProtectedDate(ctx context.Context, id string) error {
	_, err := s.q.FinishTimelineDisplayDate(ctx, sqlcgen.FinishTimelineDisplayDateParams{
		AssetID: id, Reason: string(domain.TimelineExifProtected), Recheck: true,
	})
	return err
}

// DiscoverTimelineDates 在 ctx 下保留原时间边界和候选顺序，已有 queued/running 行不重复提升代次。
func (s *MediaStore) DiscoverTimelineDates(ctx context.Context, backfill bool, activated time.Time, budget int32) ([]domain.TimelineDateCandidate, error) {
	rows, e := s.q.DiscoverTimelineDates(ctx, sqlcgen.DiscoverTimelineDatesParams{Backfill: backfill, ActivatedAt: activated, Budget: budget})
	if e != nil {
		return nil, e
	}
	out := make([]domain.TimelineDateCandidate, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.TimelineDateCandidate{ID: r.ID, HasTask: r.TaskStatus != ""})
	}
	return out, nil
}
