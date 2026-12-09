package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// WorkerSidecarWriter 使用角色提供的 ExifTool 二进制；不依赖 Node，不拥有媒体目录，不在构造时启动进程。
// 每次任务一个受 ctx/两分钟限制的进程；完整角色与元数据读取共用配额，长期池性能验收尚未完成。
type WorkerSidecarWriter struct {
	binary      string
	concurrency ports.WorkerExifConcurrency
}

// NewWorkerSidecarWriter 借用 binary 的绝对路径，不搜索或安装工具；无效路径在实际写入时按普通失败返回。
func NewWorkerSidecarWriter(binary string) *WorkerSidecarWriter {
	return &WorkerSidecarWriter{binary: binary}
}

// NewWorkerSidecarWriterWithConcurrency 借用binary与角色共享concurrency；nil仅供独立适配器调用。
func NewWorkerSidecarWriterWithConcurrency(binary string, concurrency ports.WorkerExifConcurrency) *WorkerSidecarWriter {
	return &WorkerSidecarWriter{binary: binary, concurrency: concurrency}
}

// workerSidecarEncode 编码固定 EXIF 标签的 JSON 值，沿 WriteTask 的十进制 HTML/单元分隔符规则。
// nil 写空，primitive 数组以 U+001F 分隔；本用例不支持任意结构或外部标签名。
func workerSidecarEncode(value any) (string, error) {
	switch v := value.(type) {
	case nil:
		return "", nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	case string:
		if strings.ContainsRune(v, 0) {
			return "", fmt.Errorf("invalid sidecar tag control character")
		}
		var result strings.Builder
		for _, r := range v {
			// he 保留这些 C1 字符；改为数字实体会被 HTML/ExifTool 按 Windows-1252 重映射。
			if r >= 128 && r <= 159 && r != 129 && r != 141 && r != 143 && r != 144 && r != 157 {
				result.WriteRune(r)
				continue
			}
			if r > 126 || r < 32 || unicode.IsSpace(r) && r != ' ' {
				fmt.Fprintf(&result, "&#%d;", r)
			} else {
				result.WriteRune(r)
			}
		}
		return result.String(), nil
	case []any:
		parts := make([]string, len(v))
		primitive := true
		for i, item := range v {
			switch item.(type) {
			case string, float64:
			default:
				primitive = false
			}
			encoded, err := workerSidecarEncode(item)
			if err != nil {
				return "", err
			}
			parts[i] = encoded
		}
		if !primitive {
			return "[" + strings.Join(parts, ",") + "]", nil
		}
		return strings.Join(parts, "\x1f"), nil
	default:
		return "", fmt.Errorf("invalid sidecar tag value")
	}
}

// workerSidecarWriteArgs 为 path/tags 产生原固定顺序参数；不拼 shell，不允许路径控制字符或未知标签。
// 返回新切片；普通编码错误由写入方法转换为 false，ctx 取消另行传播。
func workerSidecarWriteArgs(path string, tags map[string]any) ([]string, error) {
	if strings.ContainsAny(path, "\r\n\x00") {
		return nil, fmt.Errorf("invalid sidecar path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// JSON 边界归一 typed nil 指针和数组，确保 NULL 不被当作未选中字段或 Go 指针字符串。
	raw, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	args := []string{"-sep", "\x1f", "-E", "-api", "struct=1"}
	count := 0
	for _, name := range []string{"Description", "ImageDescription", "DateTimeOriginal", "GPSLatitude", "GPSLongitude", "Rating", "TagsList"} {
		if value, ok := fields[name]; ok {
			encoded, err := workerSidecarEncode(value)
			if err != nil {
				return nil, err
			}
			args = append(args, "-"+name+"^="+encoded)
			count++
		}
	}
	if count != len(fields) || count == 0 {
		return nil, fmt.Errorf("invalid sidecar tag set")
	}
	return append(args, "-api", "largefilesupport=1", "-overwrite_original", absolute, "-ignoreMinorErrors", "-use", "MWG"), nil
}

// WriteWorkerSidecarTags 在 ctx 下执行真实写入并等待进程退出；失败为 false，不能据此释放编辑锁。
// 不把标签/文件内容、命令参数或工具 stderr 写入日志；父 ctx 取消返回其错误，内部两分钟超时按原普通失败处理。
func (s *WorkerSidecarWriter) WriteWorkerSidecarTags(ctx context.Context, path string, tags map[string]any) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	args, err := workerSidecarWriteArgs(path, tags)
	if err != nil {
		return false, nil
	}
	if !filepath.IsAbs(s.binary) {
		return false, nil
	}
	if s.concurrency != nil {
		release, err := s.concurrency.Acquire(ctx)
		if err != nil {
			return false, err
		}
		defer release()
	}
	processCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(processCtx, s.binary, args...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	command.Stdout = io.Discard
	err = command.Run()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	failed := err != nil
	// 原 stay-open WriteTask 按 stderr 分类，而非单次 CLI 的 exit=1；只有警告/ Nothing to do 仍返回 true。
	// 不能因此把启动失败、信号终止或本地任务超时也当作成功。
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.Exited() && exit.ExitCode() == 1 && processCtx.Err() == nil {
		failed = false
	}
	for _, line := range strings.Split(stderr.String(), "\n") {
		text := strings.ToLower(strings.TrimSpace(line))
		if strings.Contains(text, "error") && !strings.HasPrefix(text, "warning:") {
			failed = true
		}
	}
	if failed {
		slog.Warn("Sidecar metadata write failed")
		return false, nil
	}
	return true, nil
}
