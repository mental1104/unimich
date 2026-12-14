package main

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

type detection struct {
	Kind       string   `json:"kind"`
	X          float64  `json:"x"`
	Y          float64  `json:"y"`
	Confidence float64  `json:"confidence"`
	Box        *bodyBox `json:"box,omitempty"`
}
type visionResult struct {
	Width, Height int
	Points        []detection
}

func readResult(line []byte) (visionResult, bool) {
	var r visionResult
	if json.Unmarshal(line, &r) != nil || r.Width < 1 || r.Height < 1 || len(r.Points) > 24 || r.Points == nil {
		return r, false
	}
	for _, p := range r.Points {
		switch p.Kind {
		case "eye", "face", "person", "peak", "saliency", "silhouette", "shoulders", "hips", "knees", "ankles":
		default:
			return r, false
		}
		if p.X < 0 || p.X > 1 || p.Y < 0 || p.Y > 1 || p.Confidence < 0 || p.Confidence > 1 {
			return r, false
		}
	}
	return r, true
}

const ridgeRevision = 1

func candidates(rows map[string]*asset) []*asset {
	var queue []*asset
	now := time.Now().Unix()
	for _, a := range rows {
		// 仅补算旧版未找到峰顶的雪山候选。重算失败时仍保留已有的其他点。
		revisit := (a.Snow >= .35 || a.snowConfirmed) && a.RidgeRevision < ridgeRevision && !strings.Contains(a.Analysis, `"peak"`)
		if (a.Analysis == "" || revisit) && a.Attempts < 3 && a.Next <= now && (a.Priority || a.SeedSnow || a.SeedPortrait || max(a.Snow, a.Portrait) >= .35) {
			queue = append(queue, a)
		}
	}
	sort.Slice(queue, func(i, j int) bool {
		a, b := queue[i], queue[j]
		if a.Priority != b.Priority {
			return a.Priority
		}
		if (a.SeedPortrait || a.SeedSnow) != (b.SeedPortrait || b.SeedSnow) {
			return a.SeedPortrait || a.SeedSnow
		}
		x, y := max(a.Snow, a.Portrait), max(b.Snow, b.Portrait)
		if x != y {
			return x > y
		}
		return a.ID < b.ID
	})
	return queue
}

func mergeRidge(old string, result visionResult) (string, bool) {
	var frame ports.FramingAnalysis
	if json.Unmarshal([]byte(old), &frame) != nil || frame.Width != result.Width || frame.Height != result.Height {
		return old, false
	}
	if len(result.Points) == 0 {
		return old, true
	}
	if len(result.Points) != 1 || result.Points[0].Kind != "peak" {
		return old, false
	}
	if len(frame.Points) >= 24 {
		return old, true
	}
	p := result.Points[0]
	frame.Points = append(frame.Points, ports.FramingSubject{
		Kind: p.Kind, Confidence: p.Confidence, FramingPoint: ports.FramingPoint{X: p.X, Y: p.Y},
	})
	data, err := json.Marshal(frame)
	return string(data), err == nil
}

func applyVision(a *asset, line []byte, bodyOnly, peaksOnly bool) ([]detection, bool) {
	r, ok := readResult(line)
	if !ok {
		return nil, false
	}
	raw := strings.TrimSpace(string(line))
	if bodyOnly {
		raw, ok = mergeBody(a.Analysis, r)
		if !ok {
			return nil, false
		}
		// 日志仅统计确实追加的结果，剔除位置冲突时被拒绝的点。
		if raw == a.Analysis {
			r.Points = nil
		} else {
			merged, _ := readResult([]byte(raw))
			r.Points = r.Points[:0]
			for _, p := range merged.Points {
				if isBodyPoint(p.Kind) {
					r.Points = append(r.Points, p)
				}
			}
		}
		a.BodyRevision = bodyRevision
		a.BodyNext, a.BodyAttempts = 0, 0
	} else if a.Analysis != "" {
		// 完整分析和峰顶补算混批时仅追加峰顶，保留已有的身体和其他视觉点。
		if !peaksOnly {
			peaks := r.Points[:0]
			for _, p := range r.Points {
				if p.Kind == "peak" {
					peaks = append(peaks, p)
				}
			}
			r.Points = peaks
		}
		raw, ok = mergeRidge(a.Analysis, r)
		if !ok {
			return nil, false
		}
	}
	a.Analysis = raw
	if !bodyOnly {
		a.RidgeRevision = ridgeRevision
		a.Next = 0
		a.Attempts = 0
	}

	return r.Points, true
}

func analyze(ctx context.Context, bin string, targets []*asset, bodyOnly bool) error {
	if len(targets) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var args []string
	peaksOnly := true
	for _, a := range targets {
		if a.Analysis == "" {
			peaksOnly = false
			break
		}
	}
	if photoMode {
		peaksOnly = false
	}
	if bodyOnly {
		args = append(args, "--body-only")
	} else if peaksOnly {
		args = append(args, "--peaks-only")
	}
	var in io.WriteCloser
	var resp io.ReadCloser
	if delegate {
		in = wireOut
		resp = photoInput
	} else {
		model := exec.CommandContext(ctx, bin, args...)
		model.Stderr = os.Stderr
		model.WaitDelay = 5 * time.Second
		var err error
		in, err = model.StdinPipe()
		if err != nil {
			return err
		}
		resp, err = model.StdoutPipe()
		if err != nil {
			return err
		}
		if err = model.Start(); err != nil {
			return err
		}
		defer func() { in.Close(); model.Wait() }()
	}
	lines := bufio.NewReaderSize(resp, 65536)
	if photoMode {
		if e := handshake(in, lines); e != nil {
			return e
		}
	}
	// 一批一条 SSH，管道背压限制预览驻留。只允许清单中的普通文件，按路径而非流中位置关联。
	var list strings.Builder
	byPath := map[string]*asset{}
	for _, a := range targets {
		if !safeThumb.MatchString(a.path) {
			return errors.New("unexpected path")
		}
		list.WriteString(a.path)
		list.WriteByte(0)
		byPath[a.path] = a
	}
	read := remote(ctx, "cd /volume2/docker/immich/thumbs && tar -c -f - --no-recursion --null -T -")
	read.Stdin = strings.NewReader(list.String())
	out, err := read.StdoutPipe()
	if err != nil {
		return err
	}
	if err = read.Start(); err != nil {
		return err
	}
	defer func() {
		if read.ProcessState == nil {
			cancel()
			read.Wait()
		}
	}()
	tr := tar.NewReader(out)
	now := time.Now()
	processed, fail := 0, 0
	var total int64
	counts := map[string]int{}
	failed := func(a *asset) {
		if bodyOnly {
			bodyFailure(a)
			fail++
			return
		}
		a.Attempts++
		progressState.record(a.Attempts)
		a.Next = time.Now().Add(time.Duration(a.Attempts*a.Attempts) * time.Minute).Unix()
		fail++
	}
	progress := func() error {
		fmt.Printf("vision body=%t n=%d errors=%d remaining=%d MiB=%.1f elapsed=%.2fs results=%v\n", bodyOnly, processed, fail, len(byPath), float64(total)/1048576, time.Since(now).Seconds(), counts)
		return nil
	}
	// 单个发布者按发送顺序接收，辅助机可并行分析。每张回复只关联队首的资产。
	type frame struct {
		asset *asset
		size  int64
	}
	pending := make([]frame, 0, 48)
	var pendingBytes int64
	consume := func() error {
		a, size := pending[0].asset, pending[0].size
		pending = pending[1:]
		pendingBytes -= size
		line, e := lines.ReadSlice('\n')
		if e != nil {
			if bodyOnly {
				failed(a)
			}
			return e
		}
		var points []detection
		var ok bool
		if photoMode {
			points, ok, e = acceptPhoto(a, line, reviewRoot())
			if e != nil {
				return e
			}
		} else {
			points, ok = applyVision(a, line, bodyOnly, peaksOnly)
		}
		if !ok {
			failed(a)
			return nil
		}
		total += size
		processed++
		progressState.record(0)
		seen := map[string]bool{}
		for _, p := range points {
			if !seen[p.Kind] {
				counts[p.Kind]++
				seen[p.Kind] = true
			}
		}
		if processed%1000 == 0 {
			return progress()
		}
		return nil
	}
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		a, ok := byPath[h.Name]
		if !ok {
			return errors.New("unexpected tar entry")
		}
		delete(byPath, h.Name)
		if h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > 32<<20 {
			failed(a)
			continue
		}
		for pendingBytes+h.Size > 64<<20 {
			if err := consume(); err != nil {
				return err
			}
		}
		if photoMode {
			if _, e = in.Write([]byte{photoFlags(a)}); e != nil {
				return e
			}
		}
		if e = binary.Write(in, binary.BigEndian, uint32(h.Size)); e != nil {
			if bodyOnly {
				failed(a)
			}
			return e
		}
		if _, e = io.CopyN(in, tr, h.Size); e != nil {
			if bodyOnly {
				failed(a)
			}
			return e
		}
		pending = append(pending, frame{a, h.Size})
		pendingBytes += h.Size
		if !prefetch || len(pending) >= 48 {
			if err := consume(); err != nil {
				return err
			}
		}
	}
	for len(pending) > 0 {
		if err := consume(); err != nil {
			return err
		}
	}
	if _, err = io.Copy(io.Discard, out); err != nil {
		return err
	}
	e := read.Wait()
	for _, a := range byPath {
		failed(a)
	}
	if err = progress(); err != nil {
		return err
	}
	if photoMode && fail > 0 && processed == 0 {
		return errors.Join(e, errors.New("all photography results failed"))
	}
	return e
}

// 分段并发流，每段只修改自己的资产，等待各段结束后再保存检查点。
func enrich(ctx context.Context, bin string, targets []*asset, workers int, bodyOnly bool, checkpoint func() error) error {
	if workers < 1 || workers > 4 {
		return errors.New("workers must be 1..4")
	}
	chunk := 350
	if delegate {
		chunk = len(targets)
	}
	for len(targets) > 0 {
		total := min(chunk*workers, len(targets))
		batch := targets[:total]
		targets = targets[total:]
		errorsCh := make(chan error, workers)
		jobs := 0
		for len(batch) > 0 {
			n := min(chunk, len(batch))
			part := batch[:n]
			batch = batch[n:]
			jobs++
			go func() { errorsCh <- analyze(ctx, bin, part, bodyOnly) }()
		}
		var groupErr error
		for range jobs {
			groupErr = errors.Join(groupErr, <-errorsCh)
		}
		if err := checkpoint(); err != nil {
			return err
		}
		fmt.Printf("checkpoint remaining=%d\n", len(targets))
		if groupErr != nil {
			return groupErr
		}
	}
	return nil
}
