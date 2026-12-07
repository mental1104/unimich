package jobqueue

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const iphonePreparationName = "fork-iphone-fingerprints"

// IphonePreparation 只拥有独立生产队列；共享 client 借自 ManualJobs，不关闭它、不设置消费者并发。
type IphonePreparation struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewIphonePreparation 使用原 Redis 地址和前缀初始化生产句柄；enabled=false 不读取或改写遗留队列。
// 返回值须在 ManualJobs 前关闭，初始化失败不返回半有效生产端。
func (s *ManualJobs) NewIphonePreparation(addr, username, password string, db int, enabled bool) (*IphonePreparation, error) {
	out := &IphonePreparation{client: s.client}
	if !enabled {
		return out, nil
	}
	keep := new(bullmq.RemoveOnFinish)
	if e := json.Unmarshal([]byte("false"), keep); e != nil {
		return nil, e
	}
	q, e := bullmq.NewQueue(iphonePreparationName, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Addr: addr, Username: username, Password: password, DB: db, Prefix: "immich_bull", PoolSize: 2}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: keep, RemoveOnFail: keep, StackTraceLimit: bullmq.Int64(0)}})
	if e != nil {
		return nil, e
	}
	out.queue = q
	return out, nil
}

// Enabled 返回本进程是否拥有原队列句柄，不访问 Redis。
func (s *IphonePreparation) Enabled() bool { return s.queue != nil }

// Close 仅关闭本队列，不清除任务、进度或共享连接。
func (s *IphonePreparation) Close() error {
	if s.queue != nil {
		return s.queue.Close()
	}
	return nil
}

// Paused 在 ctx 下读取原生暂停标记，错误传播。
func (s *IphonePreparation) Paused(ctx context.Context) (bool, error) { return s.queue.IsPaused(ctx) }

// Pause 在 ctx 下暂停队列；执行中原批次自行在文件边界停止。
func (s *IphonePreparation) Pause(ctx context.Context) error { return s.queue.Pause(ctx) }

// Resume 在 ctx 下恢复队列，不删除原任务。
func (s *IphonePreparation) Resume(ctx context.Context) error { return s.queue.Resume(ctx) }

// Job 在 ctx 下读取 id 的原生作业及对象进度；数字进度保留为 null，缺失返回 Exists=false。
func (s *IphonePreparation) Job(ctx context.Context, id string) (domain.IphonePreparationJob, error) {
	j, e := s.queue.Job(ctx, id)
	if e != nil || j == nil {
		return domain.IphonePreparationJob{}, e
	}
	state, e := j.State(ctx)
	out := domain.IphonePreparationJob{Exists: true, State: string(state)}
	raw := strings.TrimSpace(j.Progress.Raw())
	if len(raw) > 0 && (raw[0] == '{' || raw[0] == '[' || raw == "null") {
		out.Batch = json.RawMessage(raw)
	}
	return out, e
}

// iphoneContinuationLimit 保留 Number(raw) 的空白、十进制及非十进制前缀转换，再应用原 1..5000 安全整数约束。
// raw 为 Redis 字符串；缺失默认值由调用者提供，非法输入返回原公开业务错误。
func iphoneContinuationLimit(raw string) (int, error) {
	text := strings.TrimFunc(raw, func(r rune) bool {
		return r == '\ufeff' || r == '\u2028' || r == '\u2029' || r == '\u0009' || r == '\u000a' || r == '\u000b' || r == '\u000c' || r == '\u000d' || unicode.Is(unicode.Zs, r)
	})
	value, e := strconv.ParseFloat(text, 64)
	if text == "" {
		value = 0
		e = nil
	}
	if len(text) > 2 && text[0] == '0' {
		base := 0
		switch text[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			var n uint64
			n, e = strconv.ParseUint(text[2:], base, 64)
			value = float64(n)
		}
	}
	// Go 还接受带 p 指数的十六进制浮点与下划线；原 Number 不接受，必须显式限制。
	decimal := regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
	prefixed := regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[bB][01]+|[oO][0-7]+)$`)
	if (!decimal.MatchString(text) && !prefixed.MatchString(text)) || e != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.Trunc(value) != value || value < 1 || value > 5000 {
		return 0, &domain.Fault{Kind: domain.Invalid, Message: "Invalid fingerprint continuation limit"}
	}
	return int(value), nil
}

// Control 在 ctx 下读取 id 的原哈希；缺失 limit 默认 5000，损坏记录不自修复或覆盖。
func (s *IphonePreparation) Control(ctx context.Context, id string) (domain.IphonePreparationControl, error) {
	values, e := s.client.HMGet(ctx, "immich_bull:"+iphonePreparationName+":continuation-"+id, "enabled", "limit").Result()
	if e != nil {
		return domain.IphonePreparationControl{}, e
	}
	raw := "5000"
	if values[1] != nil {
		raw = values[1].(string)
	}
	limit, e := iphoneContinuationLimit(raw)
	return domain.IphonePreparationControl{Enabled: values[0] == "true", Limit: limit}, e
}

// SetControl 在 ctx 下将 id 的模式与 limit 原子写为原字符串，不删除哈希其他字段。
func (s *IphonePreparation) SetControl(ctx context.Context, id string, enabled bool, limit int) error {
	return s.client.HSet(ctx, "immich_bull:"+iphonePreparationName+":continuation-"+id, "enabled", strconv.FormatBool(enabled), "limit", strconv.Itoa(limit)).Err()
}

// Add 在 ctx 下以库 id 作为原 jobId，投递指定文件数上限的 prepare 批次，不读取媒体。
func (s *IphonePreparation) Add(ctx context.Context, id string, limit int) error {
	_, e := addObserved(ctx, s.queue, "prepare", struct {
		LibraryID string `json:"libraryId"`
		Limit     int    `json:"limit"`
	}{id, limit}, &bullmq.JobOptions{JobID: id})
	return e
}

// Remove 仅移除已由调用者在 852 锁中确认完成的 id，锁定状态错误继续传播。
func (s *IphonePreparation) Remove(ctx context.Context, id string) error {
	j, e := s.queue.Job(ctx, id)
	if e != nil || j == nil {
		return e
	}
	return j.Remove(ctx, true)
}

// Retry 在 ctx 下重投 id 的原 failed 任务，不手动重置 attempts/progress 或替换原 data。
func (s *IphonePreparation) Retry(ctx context.Context, id string) error {
	j, e := s.queue.Job(ctx, id)
	if e != nil || j == nil {
		return e
	}
	return j.Retry(ctx, bullmq.StateFailed, nil)
}
