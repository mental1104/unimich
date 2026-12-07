package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// QueueSnapshot 在 ctx 下读取 name 的实际 BullMQ 计数及暂停标记；不写 Redis metadata 或伪造数据库进度。
func (s *ManualJobs) QueueSnapshot(ctx context.Context, name string) (domain.QueueStatus, error) {
	q := s.queues[name]
	if q == nil {
		return domain.QueueStatus{}, errors.New("unsupported queue")
	}
	counts, err := q.JobCounts(ctx, bullmq.StateActive, bullmq.StateCompleted, bullmq.StateFailed, bullmq.StateDelayed, bullmq.StateWaiting, bullmq.StatePaused)
	if err != nil {
		return domain.QueueStatus{}, err
	}
	paused, err := q.IsPaused(ctx)
	if err != nil {
		return domain.QueueStatus{}, err
	}
	return domain.QueueStatus{Name: name, IsPaused: paused, Statistics: domain.QueueStatistics{Active: counts[bullmq.StateActive], Completed: counts[bullmq.StateCompleted], Failed: counts[bullmq.StateFailed], Delayed: counts[bullmq.StateDelayed], Waiting: counts[bullmq.StateWaiting], Paused: counts[bullmq.StatePaused]}}, nil
}

// PendingLibraryImports 在 ctx 下先分页读取任务线名，再读取导入负载；不把大型资产重查任务的数据全部拉入 API。
// 同一路径按 libraryId 去重；读取期间已经完成删除的任务跳过，其资产由后续数据库查询统计。
func (s *ManualJobs) PendingLibraryImports(ctx context.Context) ([]domain.LibraryImportPath, error) {
	q := s.queues["library"]
	ids, err := q.JobIDs(ctx, 0, -1, false, bullmq.StateActive, bullmq.StateWaiting, bullmq.StateDelayed, bullmq.StatePrioritized, bullmq.StatePaused)
	if err != nil {
		return nil, err
	}
	seen := make(map[domain.LibraryImportPath]bool)
	result := make([]domain.LibraryImportPath, 0)
	for offset := 0; offset < len(ids); offset += 500 {
		page := ids[offset:min(offset+500, len(ids))]
		pipeline := s.client.Pipeline()
		names := make([]*redis.StringCmd, 0, len(page))
		for _, id := range page {
			names = append(names, pipeline.HGet(ctx, "immich_bull:library:"+id, "name"))
		}
		if _, err = pipeline.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
			return nil, err
		}
		for index, command := range names {
			name, e := command.Result()
			if errors.Is(e, redis.Nil) {
				continue
			}
			if e != nil {
				return nil, e
			}
			if name != "LibrarySyncFiles" {
				continue
			}
			job, e := q.Job(ctx, page[index])
			if e != nil {
				return nil, e
			}
			if job == nil || job.Name != "LibrarySyncFiles" {
				continue
			}
			var data struct {
				LibraryID string    `json:"libraryId"`
				Paths     *[]string `json:"paths"`
			}
			if e = json.Unmarshal(job.Data, &data); e != nil {
				return nil, e
			}
			if data.Paths == nil || data.LibraryID == "" {
				return nil, errors.New("invalid library import payload")
			}
			for _, path := range *data.Paths {
				item := domain.LibraryImportPath{LibraryID: data.LibraryID, Path: path}
				if !seen[item] {
					seen[item] = true
					result = append(result, item)
				}
			}
		}
	}
	return result, nil
}
