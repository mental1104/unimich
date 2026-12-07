// Package panorama 实现原按需全景缓存和OS锁协议；状态读取不能启动媒体进程或修改原片。
package panorama

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

const (
	PreviewVersion = "template-v1-1920x960"
	StreamVersion  = "template-v2-qsv-vulkan-hls"
)

var streamFilename = regexp.MustCompile(`^(master\.m3u8|(?:low|medium|high)(?:\.m3u8|-\d{6}\.ts))$`)
var cacheKey = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Files 持有固定私有缓存根目录，借用调用者context；不持有数据库、HTTP或媒体进程。
type Files struct{ root string }

// NewFiles 使用 root 初始化缓存；空值沿用原默认，不创建目录或启动任何进程。
func NewFiles(root string) *Files {
	if root == "" {
		root = "/data/insta360-preview"
	}
	return &Files{root: root}
}

// fingerprint 保留原 JSON.stringify([id,input,size,mtimeMs,version]) 的字节摘要。
// size/mtime 按原Node double建模；id/input/version只来自已授权查询和固定版本。
func fingerprint(id, input string, size, mtime float64, version string) (string, error) {
	raw, e := domain.FutoJSON([]any{id, input, size, mtime, version})
	if e != nil {
		return "", e
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Locate 在 ctx 下读取已授权 input 的原文件stat；取消时停止后续处理，不修改源文件时间。
// version 为空时使用原MP4版本；stat错误保留为内部错误，由对应HTTP文件入口统一映射。
func (f *Files) Locate(ctx context.Context, id, input, version string) (domain.PanoramaReference, error) {
	if e := ctx.Err(); e != nil {
		return domain.PanoramaReference{}, e
	}
	if version == "" {
		version = PreviewVersion
	}
	info, e := os.Stat(input)
	if e != nil {
		return domain.PanoramaReference{}, e
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return domain.PanoramaReference{}, errors.New("source stat unavailable")
	}
	mtime := float64(stat.Mtim.Sec)*1000 + float64(stat.Mtim.Nsec)/1e6
	key, e := fingerprint(id, input, float64(info.Size()), mtime, version)
	return domain.PanoramaReference{Root: f.root, Key: key, Input: input}, e
}

// validate 防止非服务端构造的缓存身份跨根目录访问；不解析或重写已授权源文件路径。
func (f *Files) validate(p domain.PanoramaReference) error {
	if p.Root != f.root || !cacheKey.MatchString(p.Key) {
		return errors.New("invalid panorama reference")
	}
	return nil
}

// Output 返回已校验缓存身份的MP4路径；不会打开文件或触发生成。
func (f *Files) Output(p domain.PanoramaReference) (string, error) {
	if e := f.validate(p); e != nil {
		return "", e
	}
	return filepath.Join(p.Root, p.Key+".mp4"), nil
}

// directory 返回本格式独立的HLS目录，身份须先经validate。
func directory(p domain.PanoramaReference) string { return filepath.Join(p.Root, p.Key+".hls") }

// stateRecord 对应原active.json和单片json；只识别私有文件原有字段，不把未知字段发送给客户端。
type stateRecord struct {
	Key   string               `json:"key"`
	State domain.PanoramaState `json:"state"`
}

// streamRecord 保留原窗口状态；Manifest=nil表示旧格式，Duration保留未提供与显式null。
type streamRecord struct {
	Key              string               `json:"key"`
	State            domain.PanoramaState `json:"state"`
	Complete         bool                 `json:"complete"`
	DurationSeconds  json.RawMessage      `json:"durationSeconds,omitempty"`
	StartedAt        int64                `json:"startedAt"`
	FinishedAt       *int64               `json:"finishedAt,omitempty"`
	Manifest         *int64               `json:"manifest,omitempty"`
	GeneratedSeconds *float64             `json:"generatedSeconds,omitempty"`
	Failures         *int64               `json:"failures,omitempty"`
}

// readState 将缺失、半条和无效JSON当作未发布状态，不泄露文件解析错误。
func readState(file string) *stateRecord {
	raw, e := os.ReadFile(file)
	if e != nil {
		return nil
	}
	var v *stateRecord
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v
}

// metadata 将缺失或半条JSON视为无元数据；不把state ready本身当作已提交媒体证据。
func metadata(p domain.PanoramaReference) *streamRecord {
	raw, e := os.ReadFile(filepath.Join(p.Root, p.Key+".stream.json"))
	if e != nil {
		return nil
	}
	var v *streamRecord
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v
}

// lockHeld 用同一个render.lock做非阻塞OS锁探测；acquired时立即关闭文件释放，不持锁执行读取。
// 它与原flock命令一样可能创建锁文件，但不会写状态、投递任务或启动渲染。
func lockHeld(root string) (bool, error) {
	file, e := os.OpenFile(filepath.Join(root, "render.lock"), os.O_CREATE|os.O_RDWR, 0666)
	if e != nil {
		return false, e
	}
	defer file.Close()
	e = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(e, syscall.EWOULDBLOCK) || errors.Is(e, syscall.EAGAIN) {
		return true, nil
	}
	return false, e
}

// Inspect 在ctx下只读MP4状态；非空文件优先，其次核对active键和实际OS锁，陈旧processing视为failed。
func (f *Files) Inspect(ctx context.Context, p domain.PanoramaReference) (domain.PanoramaState, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	output, e := f.Output(p)
	if e != nil {
		return "", e
	}
	if info, e := os.Stat(output); e == nil && info.Size() > 0 {
		return domain.PanoramaReady, nil
	}
	active := readState(filepath.Join(p.Root, "active.json"))
	if active != nil && active.Key == p.Key && active.State == domain.PanoramaProcessing {
		held, e := lockHeld(p.Root)
		if e != nil {
			return "", e
		}
		if held {
			return domain.PanoramaProcessing, nil
		}
		return domain.PanoramaFailed, nil
	}
	previous := readState(filepath.Join(p.Root, p.Key+".json"))
	if previous != nil && previous.State == domain.PanoramaFailed {
		return domain.PanoramaFailed, nil
	}
	return domain.PanoramaIdle, nil
}

// manifestDirectory 只使用已提交metadata选择清单代；旧完整缓存读取原根目录。
func manifestDirectory(p domain.PanoramaReference, r *streamRecord) string {
	if r != nil && r.Manifest != nil && *r.Manifest != 0 {
		return filepath.Join(directory(p), ".manifest-"+strconv.FormatInt(*r.Manifest, 10))
	}
	return directory(p)
}

// hasInitialSegments 核对同一个清单代和三档首片全部非空；孤立状态文件或未提交批次不能构成ready。
func hasInitialSegments(p domain.PanoramaReference) bool {
	r := metadata(p)
	m := manifestDirectory(p, r)
	files := []string{filepath.Join(m, "master.m3u8")}
	for _, name := range []string{"low", "medium", "high"} {
		files = append(files, filepath.Join(m, name+".m3u8"), filepath.Join(directory(p), name+"-000000.ts"))
	}
	for _, file := range files {
		info, e := os.Stat(file)
		if e != nil || info.Size() <= 0 {
			return false
		}
	}
	return true
}

// InspectStream 在ctx下区分已提交窗口、活动生成及失败，部分ready可继续播放而complete仍为false。
func (f *Files) InspectStream(ctx context.Context, p domain.PanoramaReference) (domain.PanoramaState, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	if e := f.validate(p); e != nil {
		return "", e
	}
	r := metadata(p)
	if r != nil && (r.Complete || r.Manifest != nil && *r.Manifest != 0) && hasInitialSegments(p) {
		return domain.PanoramaReady, nil
	}
	job, e := f.Inspect(ctx, p)
	if e != nil {
		return "", e
	}
	if job == domain.PanoramaProcessing {
		if hasInitialSegments(p) {
			return domain.PanoramaReady, nil
		}
		return job, nil
	}
	if job == domain.PanoramaFailed || r != nil && r.State == domain.PanoramaFailed {
		return domain.PanoramaFailed, nil
	}
	return domain.PanoramaIdle, nil
}

// StreamStatus 在ctx下输出原状态字段；缺失duration省略，失败记录中的显式null原样保留。
func (f *Files) StreamStatus(ctx context.Context, p domain.PanoramaReference) (domain.PanoramaStreamStatus, error) {
	state, e := f.InspectStream(ctx, p)
	if e != nil {
		return domain.PanoramaStreamStatus{}, e
	}
	out := domain.PanoramaStreamStatus{State: state}
	if r := metadata(p); r != nil {
		out.Complete = r.Complete
		out.DurationSeconds = append(json.RawMessage(nil), r.DurationSeconds...)
	}
	return out, nil
}

// StreamFile 返回固定清单/TS文件名的受限路径；不接受目录穿越、额外后缀或不固定的分片位数。
func (f *Files) StreamFile(p domain.PanoramaReference, name string) (string, error) {
	if e := f.validate(p); e != nil {
		return "", e
	}
	if !streamFilename.MatchString(name) {
		return "", errors.New("invalid stream file")
	}
	return filepath.Join(directory(p), name), nil
}

// Playlist 在ctx下读取已提交代的清单；不读取.batch或未发布的下一代，返回原UTF-8文本。
func (f *Files) Playlist(ctx context.Context, p domain.PanoramaReference, name string) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	if _, e := f.StreamFile(p, name); e != nil {
		return "", e
	}
	if !strings.HasSuffix(name, ".m3u8") {
		return "", errors.New("invalid stream playlist")
	}
	raw, e := os.ReadFile(filepath.Join(manifestDirectory(p, metadata(p)), name))
	return string(raw), e
}

// Touch 在ctx下仅续期MP4缓存，mtime保留原JS Date毫秒精度，连续Range的ETag/Last-Modified不因续期改变。
func (f *Files) Touch(ctx context.Context, p domain.PanoramaReference) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	file, e := f.Output(p)
	if e != nil {
		return e
	}
	info, e := os.Stat(file)
	if e != nil {
		return e
	}
	// 原 utimes 接受 stat.mtime 的 JS Date，先截断到毫秒；不把纳秒精度误当原有协议。
	stamp, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cache stat unavailable")
	}
	mtime := float64(stamp.Mtim.Sec)*1000 + float64(stamp.Mtim.Nsec)/1e6
	return os.Chtimes(file, time.UnixMilli(time.Now().UnixMilli()), time.UnixMilli(int64(math.Trunc(mtime))))
}

// TouchStream 在ctx下更新HLS访问标记，不接触原片或已发布分片的时间。
func (f *Files) TouchStream(ctx context.Context, p domain.PanoramaReference) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := f.validate(p); e != nil {
		return e
	}
	now := time.UnixMilli(time.Now().UnixMilli())
	return os.Chtimes(filepath.Join(directory(p), ".access"), now, now)
}
