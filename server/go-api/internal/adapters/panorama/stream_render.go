package panorama

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

var segmentFile = regexp.MustCompile(`^(low|medium|high)-\d{6}\.ts$`)

// fixedSeconds 复现原Number.toFixed(6)对正时长的舍入，精确二进制中点向较大值取整。
// 不能用Go默认的中点偶数舍入，否则0.0078125等合法分片会改变已发布清单字节。
func fixedSeconds(value float64) string {
	ratio := new(big.Rat).SetFloat64(value)
	ratio.Mul(ratio, big.NewRat(1000000, 1))
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(ratio.Num(), ratio.Denom(), remainder)
	if new(big.Int).Lsh(remainder, 1).Cmp(ratio.Denom()) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	digits := quotient.String()
	if len(digits) <= 6 {
		digits = strings.Repeat("0", 7-len(digits)) + digits
	}
	return digits[:len(digits)-6] + "." + digits[len(digits)-6:]
}

// streamSegment 是已验证的内部编码分片，不能将清单任意URI当作可读服务器路径。
type streamSegment struct {
	File          string
	Seconds       float64
	Discontinuity bool
}

// segments 解析内部清单的原分片规则；无效时长、越界文件名或缺少下一行均拒绝当前批次。
func segments(text string) ([]streamSegment, error) {
	out := []streamSegment{}
	discontinuity := false
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line == "#EXT-X-DISCONTINUITY" {
			discontinuity = true
		}
		if !strings.HasPrefix(line, "#EXTINF:") {
			continue
		}
		parts := strings.SplitN(strings.TrimPrefix(line, "#EXTINF:"), ",", 2)
		seconds := number(parts[0])
		i++
		if i >= len(lines) || !segmentFile.MatchString(lines[i]) || !finite(seconds) || seconds <= 0 {
			return nil, errors.New("Invalid HLS segment")
		}
		out = append(out, streamSegment{lines[i], seconds, discontinuity})
		discontinuity = false
	}
	return out, nil
}

// streamBatch 保存单档新分片与全部已提交分片，三档验证完成前不发布metadata。
type streamBatch struct {
	Name       string
	Added, All []streamSegment
	Seconds    float64
}

// streamProbe 是原ffprobe输出投影；start_time缺失与空串区分，以保留Number(undefined)的拒绝。
type streamProbe struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		Type          string `json:"codec_type"`
		Width, Height int
		Rate          string          `json:"avg_frame_rate"`
		Start         json.RawMessage `json:"start_time"`
	} `json:"streams"`
}

// probeNumber 区分原ffprobe起点的缺失、显式null和字符串；仅转换该固定协议标量，不接受命令或路径。
func probeNumber(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return math.NaN()
	}
	if string(raw) == "null" {
		return 0
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return number(text)
	}
	var value float64
	if json.Unmarshal(raw, &value) == nil {
		return value
	}
	return math.NaN()
}

// rate 复现两个十进制帧率分量的除法；缺失分母产生NaN，交给原时间戳校验拒绝。
func rate(text string) float64 {
	p := strings.Split(text, "/")
	if len(p) < 2 {
		return math.NaN()
	}
	return number(p[0]) / number(p[1])
}

// RenderStream 在原共享锁内生成约十二秒窗口；完整验证三档后才以metadata作为唯一发布点。
// notify只写STARTED/CACHED；ctx取消保留未提交现场及旧清单，重试不得删除已提交窗口。
func (f *Files) RenderStream(ctx context.Context, p domain.PanoramaReference, tools Tools, device string, notify io.Writer) (result error) {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := f.validate(p); e != nil {
		return e
	}
	dir := directory(p)
	existing := metadata(p)
	if existing != nil && existing.Complete && hasInitialSegments(p) {
		_, e := io.WriteString(notify, "CACHED\n")
		return e
	}
	var record streamRecord
	if existing != nil && existing.Manifest != nil && *existing.Manifest != 0 {
		record = *existing
		record.State = domain.PanoramaProcessing
	} else {
		if e := os.RemoveAll(dir); e != nil {
			return e
		}
		failures := int64(0)
		if existing != nil && existing.Failures != nil {
			failures = *existing.Failures
		}
		record = streamRecord{Key: p.Key, State: domain.PanoramaProcessing, StartedAt: time.Now().UnixMilli(), Failures: &failures}
	}
	staging := filepath.Join(dir, ".batch")
	if e := writeAtomic(ctx, filepath.Join(p.Root, "active.json"), stateRecord{p.Key, domain.PanoramaProcessing}); e != nil {
		return e
	}
	if e := writeAtomic(ctx, filepath.Join(p.Root, p.Key+".stream.json"), record); e != nil {
		return e
	}
	if _, e := io.WriteString(notify, "STARTED\n"); e != nil {
		return e
	}
	// 原进程中断不会提交新manifest；取消不能误写成已完成或破坏旧检查点。
	defer func() {
		if result == nil || ctx.Err() != nil {
			return
		}
		record.State = domain.PanoramaFailed
		now := time.Now().UnixMilli()
		record.FinishedAt = &now
		failures := int64(1)
		if record.Failures != nil {
			failures = *record.Failures + 1
		}
		record.Failures = &failures
		for _, entry := range []struct {
			Name  string
			Value any
		}{{p.Key + ".stream.json", record}, {p.Key + ".json", stateRecord{p.Key, domain.PanoramaFailed}}, {"active.json", stateRecord{p.Key, domain.PanoramaFailed}}} {
			if e := writeAtomic(ctx, filepath.Join(p.Root, entry.Name), entry.Value); e != nil {
				result = e
				return
			}
		}
		message := strings.ReplaceAll(strings.ReplaceAll(result.Error(), p.Input, "[input]"), dir, "[cache]")
		if e := os.WriteFile(filepath.Join(p.Root, p.Key+".stream-error.txt"), []byte(message), 0600); e != nil {
			result = e
		}
	}()
	if e := reserve(ctx, p.Root); e != nil {
		return e
	}
	if e := os.MkdirAll(dir, 0777); e != nil {
		return e
	}
	if e := os.RemoveAll(staging); e != nil {
		return e
	}
	if e := os.Mkdir(staging, 0777); e != nil {
		return e
	}
	if e := os.WriteFile(filepath.Join(dir, ".access"), nil, 0666); e != nil {
		return e
	}
	var data streamProbe
	if e := probe(ctx, tools.Probe, []string{"-v", "error", "-show_entries", "format=duration:stream=codec_type,width,height,avg_frame_rate,start_time", "-of", "json", p.Input}, time.Minute, &data); e != nil {
		return e
	}
	video := data.Streams[:0]
	audio := false
	for _, item := range data.Streams {
		if item.Type == "audio" {
			audio = true
		}
		if item.Type == "video" {
			video = append(video, item)
		}
	}
	if len(video) != 2 || video[0].Width == 0 || video[0].Width != video[0].Height || video[1].Width != video[1].Height || video[1].Width != video[0].Width {
		return errors.New("Unsupported INSV layout")
	}
	fps, backFPS := rate(video[0].Rate), rate(video[1].Rate)
	first, second := math.NaN(), math.NaN()
	if video[0].Start != nil {
		first = probeNumber(video[0].Start)
	}
	if video[1].Start != nil {
		second = probeNumber(video[1].Start)
	}
	if !finite(fps) || fps <= 0 || !finite(backFPS) || math.Abs(fps-backFPS) > 0.001 || !finite(first) || !finite(second) || math.Abs(first-second) > 0.25/fps {
		return errors.New("Unsupported stream timestamps")
	}
	duration := number(data.Format.Duration)
	if !finite(duration) {
		record.DurationSeconds = json.RawMessage("null")
	} else {
		record.DurationSeconds, _ = domain.FutoJSON(duration)
	}
	if !finite(duration) || duration <= 0 {
		return errors.New("Missing duration")
	}
	if e := writeAtomic(ctx, filepath.Join(p.Root, p.Key+".stream.json"), record); e != nil {
		return e
	}
	if e := export(ctx, filepath.Join(tools.SDK, "lib/ld-linux-x86-64.so.2"), []string{"--library-path", filepath.Join(tools.SDK, "lib"), filepath.Join(tools.SDK, "bin/insta360-export"), "--shader", p.Input, filepath.Join(staging, ".stitch.glsl"), "1920", "960"}); e != nil {
		return e
	}
	start := float64(0)
	if record.GeneratedSeconds != nil {
		start = *record.GeneratedSeconds
	}
	frames := math.Floor(fps*2 + 0.5)
	seconds := math.Min(frames*6/fps, duration-start)
	if seconds <= 0 {
		return errors.New("Invalid stream window")
	}
	manifest := int64(0)
	if record.Manifest != nil {
		manifest = *record.Manifest
	}
	args, e := StreamArguments(p, frames, audio, &Window{Start: start, Seconds: seconds, Segment: manifest, Directory: staging}, device)
	if e != nil {
		return e
	}
	if e = export(ctx, tools.Encoder, args); e != nil {
		return e
	}
	batches := make([]streamBatch, 0, 3)
	for _, item := range renditions {
		raw, e := os.ReadFile(filepath.Join(staging, item.Name+".m3u8"))
		if e != nil {
			return e
		}
		added, e := segments(string(raw))
		if e != nil {
			return e
		}
		previous := []streamSegment{}
		if manifest != 0 {
			text, e := f.Playlist(ctx, p, item.Name+".m3u8")
			if e != nil {
				return e
			}
			previous, e = segments(text)
			if e != nil {
				return e
			}
		}
		sum := float64(0)
		for _, s := range added {
			sum += s.Seconds
		}
		if !strings.Contains(string(raw), "#EXT-X-ENDLIST") || len(added) == 0 || math.Abs(sum-seconds) > math.Max(0.25, 2/fps) {
			return errors.New("Incomplete HLS window")
		}
		for _, s := range added {
			info, e := os.Stat(filepath.Join(staging, s.File))
			if e != nil {
				return e
			}
			if info.Size() == 0 {
				return errors.New("Empty HLS segment")
			}
		}
		if int64(len(previous)) != manifest {
			return errors.New("Invalid HLS checkpoint")
		}
		if len(previous) > 0 {
			added[0].Discontinuity = true
		}
		all := append(previous, added...)
		batches = append(batches, streamBatch{item.Name, added, all, sum})
	}
	for _, batch := range batches {
		if len(batch.All) != len(batches[0].All) || math.Abs(batch.Seconds-batches[0].Seconds) > 1/fps {
			return errors.New("Unaligned HLS windows")
		}
	}
	generated := start + batches[0].Seconds
	complete := math.Abs(generated-duration) <= math.Max(0.05, 1/fps)
	committed := int64(len(batches[0].All))
	manifestDir := filepath.Join(dir, ".manifest-"+strconv.FormatInt(committed, 10))
	if e = os.MkdirAll(manifestDir, 0777); e != nil {
		return e
	}
	for _, batch := range batches {
		for _, s := range batch.Added {
			if e = os.Rename(filepath.Join(staging, s.File), filepath.Join(dir, s.File)); e != nil {
				return e
			}
		}
		var playlist strings.Builder
		max := float64(0)
		for _, s := range batch.All {
			if s.Seconds > max {
				max = s.Seconds
			}
		}
		playlist.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:" + strconv.FormatFloat(math.Ceil(max), 'f', 0, 64) + "\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:EVENT\n#EXT-X-INDEPENDENT-SEGMENTS\n")
		for _, s := range batch.All {
			if s.Discontinuity {
				playlist.WriteString("#EXT-X-DISCONTINUITY\n")
			}
			playlist.WriteString("#EXTINF:" + fixedSeconds(s.Seconds) + ",\n" + s.File + "\n")
		}
		if complete {
			playlist.WriteString("#EXT-X-ENDLIST\n")
		}
		if e = os.WriteFile(filepath.Join(manifestDir, batch.Name+".m3u8"), []byte(playlist.String()), 0666); e != nil {
			return e
		}
	}
	master, e := os.ReadFile(filepath.Join(staging, "master.m3u8"))
	if e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(manifestDir, "master.m3u8"), master, 0666); e != nil {
		return e
	}
	// 三档文件及清单全部就绪后才发布checkpoint；前面的新增文件尚不可由旧清单引用。
	record.State = domain.PanoramaReady
	record.Manifest = &committed
	record.GeneratedSeconds = &generated
	record.Complete = complete
	zero := int64(0)
	record.Failures = &zero
	now := time.Now().UnixMilli()
	record.FinishedAt = &now
	if e = writeAtomic(ctx, filepath.Join(p.Root, p.Key+".stream.json"), record); e != nil {
		return e
	}
	if e = writeAtomic(ctx, filepath.Join(p.Root, p.Key+".json"), stateRecord{p.Key, domain.PanoramaReady}); e != nil {
		return e
	}
	if e = writeAtomic(ctx, filepath.Join(p.Root, "active.json"), stateRecord{p.Key, domain.PanoramaReady}); e != nil {
		return e
	}
	return os.RemoveAll(staging)
}
