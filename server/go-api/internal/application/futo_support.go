package application

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// FutoSupport 管理支持模式配置、实际运行次数和每任务独立支持日志；不收集 argv、环境或密钥。
type FutoSupport struct {
	parent context.Context
	store  ports.FutoSupportStore
	cloud  ports.FutoSupportCloud
	logs   ports.FutoSupportLogs
}

// NewFutoSupport 注入进程 parent、持久化 store、真实 cloud 和日志端口；构造本身不读写或联网。
func NewFutoSupport(parent context.Context, store ports.FutoSupportStore, cloud ports.FutoSupportCloud, logs ports.FutoSupportLogs) *FutoSupport {
	return &FutoSupport{parent, store, cloud, logs}
}

// Get 在 ctx 下读取原配置并合并默认字段；远端功能探测失败只返回 streamingAvailable=false。
func (s *FutoSupport) Get(ctx context.Context) (map[string]any, error) {
	raw, e := s.store.FutoOnboardingConfig(ctx, domain.FutoOnboardingKey("support-mode"))
	if e != nil {
		return nil, e
	}
	out := map[string]any{"remainingRuns": 0, "streamToFuto": false, "includePaths": false}
	var value any
	if len(raw) > 0 {
		if e = json.Unmarshal(raw, &value); e != nil {
			return nil, e
		}
	}
	if object, ok := value.(map[string]any); ok {
		for k, v := range object {
			out[k] = v
		}
	}
	// 原对象展开保留数组/字符串的索引属性，数字与布尔没有可枚举属性。
	if array, ok := value.([]any); ok {
		for i, v := range array {
			out[jsonIndex(i)] = v
		}
	}
	if text, ok := value.(string); ok {
		for i, v := range []rune(text) {
			out[jsonIndex(i)] = string(v)
		}
	}
	out["streamingAvailable"] = s.cloud.CloudFeature(ctx, "support-log-streaming")
	return out, nil
}

// Update 在进程生命周期下完整覆盖有效 dto；无权限流上传按原 403 拒绝且不保存，未知字段由 HTTP 层剔除。
func (s *FutoSupport) Update(request context.Context, dto domain.FutoSupportSettings) (map[string]any, error) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(request))
	stop := context.AfterFunc(s.parent, cancel)
	defer stop()
	defer cancel()
	if s.parent.Err() != nil {
		cancel()
	}
	available := s.cloud.CloudFeature(ctx, "support-log-streaming")
	if dto.StreamToFuto && !available {
		return nil, &domain.Fault{Kind: domain.Forbidden, Message: "Streaming support logs to FUTO is not enabled for this account"}
	}
	raw, e := domain.FutoJSON(dto)
	if e != nil {
		return nil, e
	}
	if e = s.store.SetFutoOnboardingConfig(ctx, domain.FutoOnboardingKey("support-mode"), raw); e != nil {
		return nil, e
	}
	return map[string]any{"remainingRuns": dto.RemainingRuns, "streamToFuto": dto.StreamToFuto, "includePaths": dto.IncludePaths, "streamingAvailable": available}, nil
}

// jsonIndex 将非负数组索引编码为原对象展开使用的十进制属性。
func jsonIndex(i int) string { raw, _ := json.Marshal(i); return string(raw) }

// begin 只为原五种任务事务扣次并创建支持日志；任何支持配置/文件/云失败均不得使业务任务失败。
func (s *FutoSupport) begin(ctx context.Context, row domain.FutoJobRecord) *futoSupportSession {
	switch row.Public.Name {
	case "repository-backup", "repository-prune", "repository-restore", "repository-restore-from-point", "repository-snapshot-forget":
	default:
		return nil
	}
	settings, e := s.store.ConsumeFutoSupportRun(ctx)
	if e != nil {
		slog.Warn("Support mode unavailable; job continues")
		return nil
	}
	if settings == nil {
		return nil
	}
	path := strings.TrimSuffix(row.LogPath, ".jsonl")
	if strings.HasSuffix(row.LogPath, ".jsonl") {
		path += ".support.jsonl"
	} else {
		path = row.LogPath
	}
	writer, e := s.logs.CreateFutoSupportLog(ctx, path)
	if e != nil {
		slog.Warn("Support log unavailable; job continues")
		return nil
	}
	var stream ports.FutoSupportStream
	if settings.StreamToFuto {
		open, cancel := context.WithTimeout(ctx, 10*time.Second)
		stream, e = s.cloud.OpenFutoSupport(open, row.Public, *settings)
		cancel()
		if e != nil {
			slog.Warn("Support streaming unavailable; logs stay local")
		}
	}
	return newFutoSupportSession(writer, stream)
}

// futoSupportSession 拥有原本地 16MiB 有界缓冲及远端流；异步写入失败/收尾超时只更新丢弃计数。
type futoSupportSession struct {
	mutex                        sync.Mutex
	writer                       io.WriteCloser
	stream                       ports.FutoSupportStream
	queue                        [][]byte
	pendingBytes                 int
	pendingLines                 int64
	dropped                      int64
	failed, finishing, abandoned bool
	wake                         chan struct{}
	done                         chan struct{}
}

// newFutoSupportSession 将 writer 所有权交给唯一写协程，stream 由 Finish 收尾；不启动跨任务共享记录器。
func newFutoSupportSession(writer io.WriteCloser, stream ports.FutoSupportStream) *futoSupportSession {
	s := &futoSupportSession{writer: writer, stream: stream, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go s.writeLoop()
	return s
}

// writeLoop 串行写入本地文件，任务 Finish 关闭该写端；无界文件系统等待由有限收尾路径中断并计入丢弃。
func (s *futoSupportSession) writeLoop() {
	defer close(s.done)
	defer s.writer.Close()
	for {
		s.mutex.Lock()
		if len(s.queue) == 0 {
			end := s.finishing
			s.mutex.Unlock()
			if end {
				return
			}
			<-s.wake
			continue
		}
		data := s.queue[0]
		s.queue = s.queue[1:]
		s.mutex.Unlock()
		_, e := s.writer.Write(data)
		s.mutex.Lock()
		if !s.abandoned {
			s.pendingBytes -= len(data)
			s.pendingLines--
			if e != nil {
				s.failed = true
				s.dropped++
			}
		}
		s.mutex.Unlock()
	}
}

// Record 保存实际 command/stream/line；本地原路径不删改，远端独立脱敏。不得传入命令参数或凭据。
func (s *futoSupportSession) Record(command, stream, line string) {
	value := domain.FutoSupportLine{Time: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Stream: stream, Command: command, Message: line}
	data, _ := domain.FutoJSON(value)
	data = append(data, '\n')
	s.mutex.Lock()
	if s.failed || s.abandoned || s.finishing || s.pendingBytes > 16*1024*1024 {
		s.dropped++
	} else {
		s.queue = append(s.queue, data)
		s.pendingBytes += len(data)
		s.pendingLines++
	}
	s.mutex.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	if s.stream != nil {
		s.stream.Push(value, stream == "stdout" && strings.HasPrefix(line, `{"message_type":"verbose_status","action":"unchanged"`))
	}
}

// finish 先有限等待云批次，再最多等待本地 30 秒和关闭宽限 1 秒；返回真实丢弃数量，不改变任务成功/失败。
func (s *futoSupportSession) finish() *domain.FutoSupportOutcome {
	out := &domain.FutoSupportOutcome{}
	if s.stream != nil {
		out.SessionID, out.DroppedLines = s.stream.Finish()
	}
	s.mutex.Lock()
	s.finishing = true
	s.mutex.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case <-s.done:
	case <-timer.C:
		s.mutex.Lock()
		s.abandoned = true
		s.dropped += s.pendingLines
		s.queue = nil
		s.mutex.Unlock()
		_ = s.writer.Close()
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
	}
	s.mutex.Lock()
	out.LocalDroppedLines = s.dropped
	s.mutex.Unlock()
	return out
}
