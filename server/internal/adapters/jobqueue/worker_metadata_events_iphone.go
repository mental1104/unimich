package jobqueue

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerMetadataReferenceProducer 迁移原iPhone事件match生产端，保留原队列和60秒生产准入锁；不消费或巡检。
type WorkerMetadataReferenceProducer struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewWorkerMetadataReferenceProducer 按已验证原配置创建生产端；enabled=false不连接Redis或修改旧队列。
// addr/username/password/db沿原缓存配置，返回资源由调用方Close，构造失败回收部分资源。
func NewWorkerMetadataReferenceProducer(addr, username, password string, db int, enabled bool) (*WorkerMetadataReferenceProducer, error) {
	if !enabled {
		return &WorkerMetadataReferenceProducer{}, nil
	}
	client := newProducerRedisClient(addr, username, password, db, 4)
	keep := new(bullmq.RemoveOnFinish)
	if err := json.Unmarshal([]byte("false"), keep); err != nil {
		_ = client.Close()
		return nil, err
	}
	queue, err := bullmq.NewQueue("fork-iphone-references", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: keep, RemoveOnFail: keep, StackTraceLimit: bullmq.Int64(0)}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &WorkerMetadataReferenceProducer{queue, client}, nil
}

// WorkerMetadataReferenceGeneration 在ctx下读取原共享索引代次，缺失等价0；非法值按JS Number为NaN，序列化作业时为null。
func (s *WorkerMetadataReferenceProducer) WorkerMetadataReferenceGeneration(ctx context.Context) (float64, error) {
	if s.queue == nil {
		return 0, errors.New("iPhone reference queue is disabled")
	}
	raw, err := s.client.Get(ctx, "immich_bull:fork-iphone-references:image-generation").Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil && !math.IsInf(value, 0) {
		return math.NaN(), nil
	}
	return value, nil
}

// QueueWorkerMetadataReference 在ctx下为row生产原match版本；generation来自入队前原共享代次读取。
// 保持400背压、稳定time/clip身份、只重放原completed未命中/能力升级作业；最后释放仅本token持有的锁。
func (s *WorkerMetadataReferenceProducer) QueueWorkerMetadataReference(ctx context.Context, row ports.WorkerMetadataReferenceCandidate, generation float64) (err error) {
	if s.queue == nil {
		return errors.New("iPhone reference queue is disabled")
	}
	key := "immich_bull:fork-iphone-references:producer-admission"
	token := rand.Text()
	accepted, err := s.client.SetNX(ctx, key, token, 60*time.Second).Result()
	if err != nil || !accepted {
		return err
	}
	defer func() {
		if releaseErr := s.client.Eval(ctx, "if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) else return 0 end", []string{key}, token).Err(); releaseErr != nil {
			err = releaseErr
		}
	}()
	counts, err := s.queue.JobCounts(ctx, bullmq.StateWaiting, bullmq.StateActive, bullmq.StatePrioritized, bullmq.StateDelayed)
	if err != nil {
		return err
	}
	var pending int64
	for _, count := range counts {
		pending += count
	}
	if pending >= 400 {
		return nil
	}
	suffix := "time"
	if row.HasEmbedding {
		suffix = "clip"
	}
	jobID := "match-" + row.ID + "-" + row.UpdateID + "-" + suffix
	encodedGeneration := json.RawMessage("null")
	if !math.IsNaN(generation) && !math.IsInf(generation, 0) {
		encodedGeneration, _ = json.Marshal(generation)
	}
	data := struct {
		Action           string          `json:"action"`
		ID               string          `json:"id"`
		UpdateID         string          `json:"updateId"`
		HasEmbedding     bool            `json:"hasEmbedding"`
		Generation       json.RawMessage `json:"generation"`
		FormatCapability int             `json:"formatCapability"`
	}{"match", row.ID, row.UpdateID, row.HasEmbedding, encodedGeneration, 3}
	previous, err := s.queue.Job(ctx, jobID)
	if err != nil {
		return err
	}
	if previous != nil {
		state, stateErr := previous.State(ctx)
		if stateErr != nil {
			return stateErr
		}
		if state == bullmq.StateCompleted {
			var old struct {
				Action           string   `json:"action"`
				Generation       *float64 `json:"generation"`
				FormatCapability *float64 `json:"formatCapability"`
			}
			var outcome struct {
				Status string `json:"status"`
			}
			if err = json.Unmarshal(previous.Data, &old); err != nil {
				return err
			}
			if len(previous.ReturnValue) > 0 {
				if err = json.Unmarshal(previous.ReturnValue, &outcome); err != nil {
					return err
				}
			}
			oldGeneration, oldFormat := 0.0, 1.0
			if old.Generation != nil {
				oldGeneration = *old.Generation
			}
			if old.FormatCapability != nil {
				oldFormat = *old.FormatCapability
			}
			indexAdvanced := old.Action == "match" && (outcome.Status == "unmatched" || outcome.Status == "conflict") && oldGeneration < generation
			formatsAdvanced := outcome.Status == "unsupported" && oldFormat < 3
			if indexAdvanced || formatsAdvanced {
				if err = previous.UpdateData(ctx, data); err != nil {
					return err
				}
				if err = previous.Retry(ctx, bullmq.StateCompleted, nil); err != nil {
					state, stateErr = previous.State(ctx)
					if stateErr != nil {
						return stateErr
					}
					if state != bullmq.StateWaiting && state != bullmq.StateActive && state != bullmq.StateCompleted {
						return err
					}
				}
			}
		}
	}
	_, err = s.queue.AddBulk(ctx, []bullmq.JobSpec{{Name: "match", Data: data, Opts: &bullmq.JobOptions{JobID: jobID, Priority: bullmq.Int64(1)}}})
	return err
}

// Close 回收自有资源，不清理旧完成/失败记录、准入键或共享索引代次；停用对象可直接关闭。
func (s *WorkerMetadataReferenceProducer) Close() error {
	if s.queue == nil {
		return nil
	}
	return errors.Join(s.queue.Close(), s.client.Close())
}

var _ ports.WorkerMetadataReferenceJobs = (*WorkerMetadataReferenceProducer)(nil)
