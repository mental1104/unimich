package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
)

// WorkerFileDelete 保留原逐项 await、忽略空值及逐文件失败继续的语义；取消必须阻止后续删除。
type WorkerFileDelete struct{ files ports.WorkerFileDeletion }

// NewWorkerFileDelete 借用可信文件端口 files；没有队列、目录扫描或递归删除能力。
func NewWorkerFileDelete(files ports.WorkerFileDeletion) *WorkerFileDelete {
	return &WorkerFileDelete{files: files}
}

// workerFileDeleteItems 解码原可迭代 files 字段；数组保留 null/false/0，字符串按 JS for-of 码点遍历。
// raw 是已解析 JSON 的字段切片，缺失/null/非可迭代值返回原 files is not iterable 文本。
func workerFileDeleteItems(raw json.RawMessage) ([]any, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, errors.New("files is not iterable")
	}
	if raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, err
		}
		items := []any{}
		for _, character := range value {
			items = append(items, string(character))
		}
		return items, nil
	}
	if raw[0] != '[' {
		return nil, errors.New("files is not iterable")
	}
	var items []any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&items); err != nil {
		return nil, err
	}
	return items, nil
}

// HandleWorkerJob 只处理 backgroundTask/FileDelete；文件级错误只记警告，任务仍返回原 success。
// job.Data 中 falsy 项跳过，truthy 非字符串按原无文件副作用的参数错误处理；ctx 取消不能被吞成成功。
func (s *WorkerFileDelete) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "FileDelete" {
		return "", errors.New("unsupported worker file deletion job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var payload struct {
		Files json.RawMessage `json:"files"`
	}
	if err := json.Unmarshal(job.Data, &payload); err != nil {
		return "", err
	}
	items, err := workerFileDeleteItems(payload.Files)
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if item == nil || item == false || item == "" {
			continue
		}
		if number, ok := item.(json.Number); ok {
			value, _ := number.Float64()
			if value == 0 {
				continue
			}
		}
		path, ok := item.(string)
		if !ok {
			slog.Warn("Unable to remove file from disk", "error", "file path must be a string")
			continue
		}
		if err := s.files.UnlinkWorkerFile(ctx, path); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return "", err
			}
			slog.Warn("Unable to remove file from disk", "error", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
