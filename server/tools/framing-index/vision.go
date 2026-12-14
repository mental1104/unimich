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
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

type detection struct {
	Kind             string
	X, Y, Confidence float64
	Box              *struct{ X, Y, Width, Height float64 }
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
		case "eye", "face", "person", "peak", "saliency":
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

func analyze(ctx context.Context, bin string, targets []*asset) error {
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
	if peaksOnly {
		args = append(args, "--peaks-only")
	}
	model := exec.CommandContext(ctx, bin, args...)
	in, err := model.StdinPipe()
	if err != nil {
		return err
	}
	resp, err := model.StdoutPipe()
	if err != nil {
		return err
	}
	if err = model.Start(); err != nil {
		return err
	}
	defer func() { in.Close(); cancel(); model.Wait() }()
	lines := bufio.NewReader(resp)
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
		a.Attempts++
		a.Next = time.Now().Add(time.Duration(a.Attempts*a.Attempts) * time.Minute).Unix()
		fail++
	}
	progress := func() error {
		fmt.Printf("vision n=%d errors=%d remaining=%d MiB=%.1f elapsed=%.2fs results=%v\n", processed, fail, len(byPath), float64(total)/1048576, time.Since(now).Seconds(), counts)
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
		if e = binary.Write(in, binary.BigEndian, uint32(h.Size)); e != nil {
			return e
		}
		if _, e = io.CopyN(in, tr, h.Size); e != nil {
			return e
		}
		line, e := lines.ReadBytes('\n')
		if e != nil {
			return e
		}
		r, ok := readResult(line)
		if !ok {
			failed(a)
			continue
		}
		raw := strings.TrimSpace(string(line))
		if peaksOnly {
			raw, ok = mergeRidge(a.Analysis, r)
			if !ok {
				failed(a)
				continue
			}
		}
		a.Analysis = raw
		a.RidgeRevision = ridgeRevision
		a.Next = 0
		a.Attempts = 0
		total += h.Size
		processed++
		seen := map[string]bool{}
		for _, p := range r.Points {
			if !seen[p.Kind] {
				counts[p.Kind]++
				seen[p.Kind] = true
			}
		}
		if processed%1000 == 0 {
			if err = progress(); err != nil {
				return err
			}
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
	return e
}

// 分段并发流，每段只修改自己的资产，等待各段结束后再保存检查点。
func enrich(ctx context.Context, bin string, targets []*asset, workers int, checkpoint func() error) error {
	if workers < 1 || workers > 4 {
		return errors.New("workers must be 1..4")
	}
	const chunk = 350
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
			go func() { errorsCh <- analyze(ctx, bin, part) }()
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
