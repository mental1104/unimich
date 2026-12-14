package metadata

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/domain"
)

const maxCaptureResponse = 64 << 10

var (
	errCaptureSource = errors.New("invalid or changed capture source")
	errCaptureTool   = errors.New("capture ExifTool read failed")
)

// CaptureReader 由一个历史回填槽独占。一次只读一张图片，失败时丢弃整个进程，
// 下一张按需重启。增量处理直接复用 Worker 已读标签，不启动此进程。
type CaptureReader struct {
	binary string
	args   string
	slot   chan struct{}
	closed bool
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	reader *bufio.Reader
	seq    uint64
}

// NewCaptureReader 仅准备白名单，直到第一次读取才启动 ExifTool。
func NewCaptureReader(binary string) *CaptureReader {
	args := "-json\n-G1:4\n-a\n-fast\n-ignoreMinorErrors\n-api\nLargeFileSupport=1\n-FileType\n-FileTypeExtension\n-Error\n"
	return &CaptureReader{
		binary: binary,
		args:   args + "-" + strings.Join(capture.TagNames(), "\n-") + "\n",
		slot:   make(chan struct{}, 1),
	}
}

func (r *CaptureReader) start() error {
	if !filepath.IsAbs(r.binary) {
		return errCaptureTool
	}
	// 不加载宿主配置。stderr 保持 nil，由系统丢弃，避免管道写满或输出原片路径。
	cmd := exec.Command(r.binary, "-config", "", "-stay_open", "True", "-@", "-")
	in, err := cmd.StdinPipe()
	if err != nil {
		return errCaptureTool
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return errCaptureTool
	}
	if err := cmd.Start(); err != nil {
		return errCaptureTool
	}
	r.cmd, r.stdin, r.stdout = cmd, in, out
	r.reader = bufio.NewReaderSize(out, maxCaptureResponse)
	return nil
}

func (r *CaptureReader) abort() {
	// 同时关闭管道，保证启动器的子进程继承管道时阻塞中的读写也会解除。
	_ = r.cmd.Process.Kill()
	_ = r.stdin.Close()
	_ = r.stdout.Close()
}

func (r *CaptureReader) reset() {
	if r.cmd == nil {
		return
	}
	r.abort()
	_ = r.cmd.Wait()
	r.cmd, r.stdin, r.stdout, r.reader = nil, nil, nil, nil
}

// Close 回收槽内的常驻进程，可重复调用。
func (r *CaptureReader) Close() error {
	r.slot <- struct{}{}
	defer func() { <-r.slot }()
	r.closed = true
	r.reset()
	return nil
}

// Read 校验原片身份后仅返回白名单二进制快照，错误不携带路径或工具输出。
func (r *CaptureReader) Read(ctx context.Context, absolutePath string) ([]byte, error) {
	if !filepath.IsAbs(absolutePath) || strings.ContainsAny(absolutePath, "\r\n\x00") {
		return nil, errCaptureSource
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	select {
	case r.slot <- struct{}{}:
		defer func() { <-r.slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.closed {
		return nil, errCaptureTool
	}
	before, err := os.Stat(absolutePath)
	if err != nil || !before.Mode().IsRegular() || before.Size() == 0 {
		return nil, errCaptureSource
	}
	if r.cmd == nil {
		if err := r.start(); err != nil {
			return nil, err
		}
	}

	// 只取消本次请求。必须等到回调退出，才可重启下一进程或释放槽位。
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		r.abort()
		close(done)
	})
	snapshot, err := r.exchange(absolutePath)
	if !stop() {
		<-done
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		r.reset()
		return nil, err
	}
	after, err := os.Stat(absolutePath)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil, errCaptureSource
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return snapshot, nil
}

func (r *CaptureReader) exchange(path string) ([]byte, error) {
	r.seq++
	num := strconv.FormatUint(r.seq, 10)
	if _, err := io.WriteString(r.stdin, r.args+path+"\n-execute"+num+"\n"); err != nil {
		return nil, errCaptureTool
	}
	// 每次命令带独立序号，禁止把上一份或多份响应当作本次结果。
	marker := []byte("{ready" + num + "}")
	var response bytes.Buffer
	for {
		line, err := r.reader.ReadSlice('\n')
		if err != nil || response.Len()+len(line) > maxCaptureResponse {
			return nil, errCaptureTool
		}
		if bytes.HasPrefix(line, []byte("{ready")) {
			if !bytes.Equal(bytes.TrimSpace(line), marker) {
				return nil, errCaptureTool
			}
			break
		}
		response.Write(line)
	}
	var rows []map[string]any
	if json.Unmarshal(response.Bytes(), &rows) != nil || len(rows) != 1 {
		return nil, errCaptureTool
	}
	row := rows[0]
	format, _ := row["File:FileType"].(string)
	// ExifTool 的格式名可能是 Extended WEBP。优先用它根据内容给出的标准扩展名，
	// 不能仅凭文件名把损坏文件、视频或旁车判为可读取的照片。
	ext, _ := row["File:FileTypeExtension"].(string)
	if ext == "" {
		ext = format
	}
	if row["SourceFile"] != path || format == "" || domain.MediaType("."+ext) != "IMAGE" {
		return nil, errCaptureSource
	}
	return capture.Snapshot(row)
}
