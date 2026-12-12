package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
)

type fillStage struct {
	task, queue, job string
}

var fillStages = []fillStage{
	{"raw-pairing", "nikonPairing", "AssetStackNikonPair"},
	{"metadata-extraction", "metadataExtraction", "AssetExtractMetadata"},
	{"thumbnail-generation", "thumbnailGeneration", "AssetGenerateThumbnails"},
	{"smart-search", "smartSearch", "SmartSearch"},
	{"face-detection", "faceDetection", "AssetDetectFaces"},
	{"ocr", "ocr", "Ocr"},
	{"duplicate-detection", "duplicateDetection", "AssetDetectDuplicates"},
}

func (s fillStage) enabled(ctx context.Context, p *application.ServerInfo) (bool, error) {
	switch s.task {
	case "smart-search":
		v, e := p.WorkerSmartSearchPolicy(ctx, true)
		return v.Enabled, e
	case "face-detection":
		v, e := p.WorkerFaceDetectionPolicy(ctx, true)
		return v.Enabled, e
	case "ocr":
		v, e := p.WorkerOCRPolicy(ctx, true)
		return v.Enabled, e
	case "duplicate-detection":
		v, e := p.WorkerDuplicatePolicy(ctx, true)
		return v.Enabled, e
	}
	return true, nil
}

func (s fillStage) spec(a postgres.PipelineCandidate) bullmq.JobSpec {
	data := map[string]string{"id": a.ID}
	opts := &bullmq.JobOptions{JobID: a.ID}
	switch s.task {
	case "raw-pairing":
		data = map[string]string{"assetId": a.ID, "ownerId": a.OwnerId}
	case "metadata-extraction":
		data["assetType"] = string(a.Type)
	case "thumbnail-generation":
		opts.Deduplication = &bullmq.DeduplicationOptions{ID: "thumbnail-repair-" + a.ID}
	default:
		opts.Attempts = bullmq.Int64(3)
		opts.Backoff = &bullmq.Backoff{Type: "exponential", Delay: 5000}
	}
	return bullmq.JobSpec{Name: s.job, Data: data, Opts: opts}
}

var errPipelineBusy = errors.New("pipeline busy")

func (s fillStage) tick(ctx context.Context, pool *pgxpool.Pool, client *redis.Client, policy *application.ServerInfo, after string) (string, error) {
	enabled, err := s.enabled(ctx, policy)
	if err != nil || !enabled {
		return "", err
	}
	q, err := jobqueue.PipelineQueue(client, s.queue)
	if err != nil {
		return after, err
	}
	defer q.Close()
	idle := func() error {
		ok, e := jobqueue.PipelineIdle(ctx, q)
		if e != nil {
			return e
		}
		if !ok {
			return errPipelineBusy
		}
		return nil
	}
	if err = idle(); err != nil {
		return after, err
	}
	return postgres.BackfillPage(ctx, pool, s.task, after, func(rows []postgres.PipelineCandidate) error {
		if err := idle(); err != nil {
			return err
		}
		jobs := make([]bullmq.JobSpec, len(rows))
		for i, a := range rows {
			jobs[i] = s.spec(a)
		}
		_, err := q.AddBulk(ctx, jobs)
		return err
	})
}

// 只补齐具有可验证前置条件和单资产任务的阶段。未归组人脸不等同于未执行。
// 每次只检查一页，队列忙时让路，扫完后低频巡检。随角色停止并由维护租约约束。
func runPipelineBackfill(ctx context.Context, pool *pgxpool.Pool, client *redis.Client, policy *application.ServerInfo) error {
	if os.Getenv("UNIMICH_PIPELINE_BACKFILL") == "false" {
		<-ctx.Done()
		return nil
	}
	type scan struct {
		after string
		next  time.Time
	}
	scans := make([]scan, len(fillStages))
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	i := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			for range fillStages {
				stage, c := fillStages[i], &scans[i]
				i = (i + 1) % len(fillStages)
				if now.Before(c.next) {
					continue
				}
				step, cancel := context.WithTimeout(ctx, 10*time.Second)
				after, err := stage.tick(step, pool, client, policy, c.after)
				cancel()
				switch {
				case errors.Is(err, errPipelineBusy):
					c.next = now.Add(3 * time.Second)
				case err != nil:
					if ctx.Err() == nil {
						slog.Warn("Pipeline backfill deferred", "queue", stage.queue, "error", err)
					}
					c.next = now.Add(time.Minute)
				default:
					c.after = after
					if after == "" {
						c.next = now.Add(10 * time.Minute)
					}
				}
				break
			}
		}
	}
}
