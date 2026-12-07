package application

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"math"
	"sync"
	"time"
)

// futoJobContext 同步真实日志、结果与瞬时进度，互斥锁保护工具输出线程和 HTTP/事件读取。
// 不通过 SQL 或计时器伪造工具 summary；writer 由执行器在任务终态前关闭。
type futoJobContext struct {
	ctx          context.Context
	writer       io.WriteCloser
	mutex        sync.Mutex
	outcome      domain.FutoJobOutcome
	progress     *domain.FutoJobProgress
	expected     *int64
	scanFinished bool
}

// supportFinished 在任务终态持久化前保存已关闭支持会话的真实结果，不改变日志进度或业务 summary。
func (j *futoJobContext) supportFinished(outcome *domain.FutoSupportOutcome) {
	j.mutex.Lock()
	defer j.mutex.Unlock()
	j.outcome.Support = outcome
}

// newFutoJobContext 绑定任务 ctx 和拥有的 writer，errors 始终以 [] 开始。
func newFutoJobContext(ctx context.Context, writer io.WriteCloser) *futoJobContext {
	return &futoJobContext{ctx: ctx, writer: writer, outcome: domain.FutoJobOutcome{Errors: []string{}}}
}

// futoInteger 读取原工具 JSON 数字，缺失/null 返回 nil，不把缺失字节数改成零。
func futoInteger(raw json.RawMessage) *int64 {
	var value *int64
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

// Log 保存原实际事件并更新公开汇总；未知事件仍写日志，不据此生成成功结果。
func (j *futoJobContext) Log(raw json.RawMessage) {
	j.mutex.Lock()
	defer j.mutex.Unlock()
	_, _ = j.writer.Write(append(append([]byte(nil), raw...), '\n'))
	// 原 forgetByPolicy 输出分组数组，按真实 keep/remove 数量汇总；不是 message_type 对象。
	if first := bytes.TrimSpace(raw); len(first) > 0 && first[0] == '[' {
		var groups []struct {
			Keep   []json.RawMessage `json:"keep"`
			Remove []json.RawMessage `json:"remove"`
		}
		if json.Unmarshal(first, &groups) == nil {
			kept, removed := int64(0), int64(0)
			for _, group := range groups {
				kept += int64(len(group.Keep))
				removed += int64(len(group.Remove))
			}
			j.outcome.Summary = &domain.FutoJobSummary{Type: "prune", Kept: &kept, Removed: &removed}
		}
		return
	}
	var event map[string]json.RawMessage
	if json.Unmarshal(raw, &event) != nil {
		return
	}
	var kind string
	_ = json.Unmarshal(event["message_type"], &kind)
	switch kind {
	case "status":
		var percent *float64
		_ = json.Unmarshal(event["percent_done"], &percent)
		bytesDone := futoInteger(event["bytes_done"])
		if bytesDone == nil {
			bytesDone = futoInteger(event["bytes_restored"])
		}
		total := futoInteger(event["total_bytes"])
		if total == nil && j.expected != nil {
			total = j.expected
			if bytesDone != nil {
				v := math.Min(float64(*bytesDone)/float64(*j.expected), 0.99)
				percent = &v
				if *bytesDone >= *j.expected {
					total = nil
				}
			}
		}
		if percent != nil {
			v := math.Min(*percent, 1)
			percent = &v
		}
		if j.expected != nil || event["seconds_remaining"] != nil || event["bytes_restored"] != nil {
			j.scanFinished = true
		}
		files := []string{}
		_ = json.Unmarshal(event["current_files"], &files)
		if files == nil {
			files = []string{}
		}
		j.progress = &domain.FutoJobProgress{PercentDone: percent, Scanning: !j.scanFinished, BytesDone: bytesDone, TotalBytes: total, CurrentFiles: files}
	case "summary":
		one := float64(1)
		done := futoInteger(event["total_bytes_processed"])
		// 恢复 summary 没有 total_bytes_processed，保留上一次真实 status 的字节，不用 nil 覆盖。
		if j.progress == nil {
			j.progress = &domain.FutoJobProgress{}
		}
		j.progress.PercentDone = &one
		j.progress.Scanning = false
		j.progress.EstimatedEndAt = nil
		j.progress.CurrentFiles = []string{}
		if done != nil {
			j.progress.BytesDone = done
			j.progress.TotalBytes = done
		}
		if j.outcome.Summary == nil {
			if _, backup := event["files_new"]; backup {
				var snapshot *string
				_ = json.Unmarshal(event["snapshot_id"], &snapshot)
				j.outcome.Summary = &domain.FutoJobSummary{Type: "backup", FilesNew: futoInteger(event["files_new"]), FilesChanged: futoInteger(event["files_changed"]), TotalFilesProcessed: futoInteger(event["total_files_processed"]), TotalBytesProcessed: done, SnapshotID: snapshot}
			} else {
				j.outcome.Summary = &domain.FutoJobSummary{Type: "restore", FilesRestored: futoRestoreCount(event["files_restored"]), FilesSkipped: futoRestoreCount(event["files_skipped"]), BytesRestored: futoRestoreCount(event["bytes_restored"])}
			}
		}
	case "error":
		var nested struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(event["error"], &nested)
		message := nested.Message
		if message == "" {
			_ = json.Unmarshal(event["message"], &message)
		}
		if message == "" {
			message = "Unknown error"
		}
		var item string
		_ = json.Unmarshal(event["item"], &item)
		if item != "" {
			message = item + ": " + message
		}
		j.outcome.Errors = append(j.outcome.Errors, message)
	case "raw":
		var message string
		_ = json.Unmarshal(event["message"], &message)
		j.outcome.Errors = append(j.outcome.Errors, message)
	}
}

// futoRestoreCount 将原 summary 的缺失/null 计数 raw 映射为 0；存在值仍来自真实工具，不估算文件或字节。
func futoRestoreCount(raw json.RawMessage) *int64 {
	value := futoInteger(raw)
	if value == nil {
		zero := int64(0)
		return &zero
	}
	return value
}

// sampledFutoLog 为非 nil execution 返回原备份/恢复共用采样回调；工具适配器串行调用，状态仅由闭包持有。
// 过滤 verbose_status；不足一秒且百分比变化不足 1% 时跳过 status，summary/error 始终保存。
func sampledFutoLog(execution *futoJobContext) func(json.RawMessage) {
	lastAt := time.Time{}
	lastPercent := float64(-1)
	return func(raw json.RawMessage) {
		var event struct {
			Kind    string  `json:"message_type"`
			Percent float64 `json:"percent_done"`
		}
		_ = json.Unmarshal(raw, &event)
		if event.Kind == "verbose_status" {
			return
		}
		if event.Kind == "status" {
			if event.Percent < 1 && time.Since(lastAt) < time.Second && math.Abs(event.Percent-lastPercent) < 0.01 {
				return
			}
			lastAt = time.Now()
			lastPercent = event.Percent
		}
		execution.Log(raw)
	}
}

// Error 将真实任务错误写成原 error 事件，message 已由执行器去除秘密，不接受命令环境。
func (j *futoJobContext) Error(message string) {
	raw, _ := domain.FutoJSON(map[string]any{"message_type": "error", "error": map[string]string{"message": message}})
	j.Log(raw)
}

// Snapshot 返回互不共享的当前结果/进度编码，调用方可安全交给 SQL 和 Socket.IO。
func (j *futoJobContext) Snapshot() (json.RawMessage, *domain.FutoJobProgress) {
	j.mutex.Lock()
	defer j.mutex.Unlock()
	raw, _ := domain.FutoJSON(j.outcome)
	var progress *domain.FutoJobProgress
	if j.progress != nil {
		encoded, _ := json.Marshal(j.progress)
		_ = json.Unmarshal(encoded, &progress)
	}
	return raw, progress
}

// Expected 保存原上次备份总字节数供真实工具状态估算；nil 或零值不设置估算。
func (j *futoJobContext) Expected(bytes *int64) {
	j.mutex.Lock()
	defer j.mutex.Unlock()
	if bytes != nil && *bytes > 0 {
		j.expected = bytes
	}
}
