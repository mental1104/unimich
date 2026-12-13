// 临时计算进程只访问 SSH 标准流和本机私有暂存目录，不连接数据库或生产卷。
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/history"
)

type helper struct {
	binary, root, exiv                 string
	exivAudit, exivStage, exivFallback atomic.Int64
	args                               []string
	counts                             [7]atomic.Int64
	fallback                           atomic.Int64
}

func (h *helper) process(ctx context.Context, op history.Op, p []byte) []byte {
	switch op {
	case history.VideoDate:
		if history.MovieDate(p) {
			return []byte{1}
		}
		return []byte{0}
	case history.AuditDate:
		if len(p) == 0 || len(p) > history.AuditPrefix {
			return nil
		}
		child, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if date, _, ok := history.ExivDate(child, h.exiv, h.root, p, false); ok {
			h.exivAudit.Add(1)
			return append([]byte{1}, date...)
		}
		if h.exiv != "" {
			h.exivFallback.Add(1)
		}
		cmd := exec.CommandContext(child, h.binary, "-config", "", "-j", "-n", "-G0:1", "-EXIF:DateTimeOriginal", "-Error", "-")
		cmd.Dir = h.root
		cmd.Stdin = bytes.NewReader(p)
		raw, err := cmd.Output()
		var rows []map[string]any
		if err != nil || json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || rows[0]["ExifTool:Error"] != nil {
			return nil
		}
		date, _ := rows[0]["EXIF:ExifIFD:DateTimeOriginal"].(string)
		if len(date) > 64 {
			return nil
		}
		return append([]byte{1}, date...)
	case history.Pair:
		return postgres.CompareHistory(p)
	case history.Preview:
		return postgres.HistoryGrid(ctx, p)
	case history.ReadDate, history.WriteDate:
	default:
		return nil
	}
	line, data, ok := bytes.Cut(p, []byte{'\n'})
	var hdr history.Header
	if !ok || len(line) > 1<<20 || json.Unmarshal(line, &hdr) != nil || !history.ImagePath("image"+hdr.Ext) || len(hdr.Ext) > 5 || strings.ContainsAny(hdr.Ext, "/\\") || len(data) > history.MaxFile {
		return nil
	}
	dir, e := os.MkdirTemp(h.root, "item-")
	if e != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "image"+hdr.Ext)
	if os.WriteFile(path, data, 0600) != nil {
		return nil
	}
	child, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	run := func(args ...string) []byte {
		cmd := exec.CommandContext(child, h.binary, append([]string{"-config", ""}, args...)...)
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, e := cmd.Output()
		if e != nil || stderr.Len() != 0 {
			return nil
		}
		return out
	}
	if op == history.ReadDate {
		args := append([]string{}, h.args...)
		if len(args) == 0 || args[len(args)-1] != "/__UNIMICH_TIMELINE_SOURCE__" {
			return nil
		}
		args[len(args)-1] = path
		out := run(args...)
		var rows []map[string]any
		if len(out) > 1<<20 || json.Unmarshal(out, &rows) != nil || len(rows) != 1 || rows[0]["SourceFile"] != path {
			return nil
		}
		return out
	}
	preserve := len(hdr.Values) >= 4 && hdr.Values[len(hdr.Values)-1] == history.PreserveXMP
	if preserve {
		hdr.Values = hdr.Values[:len(hdr.Values)-1]
	}
	microsoft := len(hdr.Values) == 4 && hdr.Values[3] == history.MicrosoftWarning
	if !microsoft && len(hdr.Values) != 3 {
		return nil
	}
	date, offset, ident := hdr.Values[0], hdr.Values[1], hdr.Values[2]
	if _, e := time.Parse("2006:01:02 15:04:05-07:00", date+offset); e != nil {
		return nil
	}
	// 命令和标签固定，输入只提供值，绝不接受外部命令行或目标路径。
	args := []string{"-sep", "\x1f", "-E", "-api", "struct=2", "-EXIF:DateTimeOriginal=" + date, "-EXIF:OffsetTimeOriginal=" + offset}
	if !preserve {
		args = append(args, "-XMP-exif:DateTimeOriginal="+date+offset)
	}
	args = append(args, "-XMP-dc:Identifier="+ident, "-overwrite_original", "--", path)
	// 仅在 NAS 已确认单一 MicrosoftPhoto 警告且副本未变时允许受限重试。
	if microsoft {
		probe := run("-a", "-s", "-s", "-Warning", "-Error", "--", path)
		if strings.TrimSpace(string(probe)) != "Warning: "+history.MicrosoftWarning {
			return nil
		}
		write := func(a []string) (string, error) {
			cmd := exec.CommandContext(child, h.binary, append([]string{"-config", ""}, a...)...)
			cmd.Dir = dir
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			return stderr.String(), err
		}
		msg, err := write(args)
		if err != nil {
			if !strings.EqualFold(hdr.Ext, ".png") || !history.IFDWarning(msg, path, false) {
				return nil
			}
			unchanged, e := history.File(path)
			if e != nil || !bytes.Equal(unchanged, data) {
				return nil
			}
			msg, err = write(append([]string{"-m"}, args...))
			if err != nil || !history.IFDWarning(msg, path, true) {
				return nil
			}
		} else if msg != "" && msg != "Warning: "+history.MicrosoftWarning+" - "+path+"\n" {
			return nil
		}
	} else if run(args...) == nil {
		return nil
	}
	b, e := history.File(path)
	if e != nil {
		return nil
	}
	if d, z, ok := history.ExivDate(child, h.exiv, h.root, b, true); ok && d == date && z == offset {
		h.exivStage.Add(1)
		return b
	}
	if h.exiv != "" {
		h.exivFallback.Add(1)
	}
	check := run("-s3", "-EXIF:DateTimeOriginal", "-EXIF:OffsetTimeOriginal", "--", path)
	if strings.TrimSpace(string(check)) != date+"\n"+offset {
		return nil
	}
	return b
}

func (h *helper) stream(ctx context.Context, peer string, m []byte) error {
	c := exec.CommandContext(ctx, "/usr/bin/ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8", "-o", "ServerAliveInterval=10", "-o", "ServerAliveCountMax=2", peer, "/usr/local/bin/docker exec -i immich_worker /usr/local/bin/unimich-worker --history-bridge")
	r, e := c.StdoutPipe()
	if e != nil {
		return e
	}
	w, e := c.StdinPipe()
	if e != nil {
		return e
	}
	if e = c.Start(); e != nil {
		return e
	}
	defer func() { w.Close(); c.Process.Kill(); c.Wait() }()
	if e = history.Send(w, m); e != nil {
		return e
	}
	for {
		var code [1]byte
		if _, e = io.ReadFull(r, code[:]); e != nil {
			return e
		}
		if code[0] == 0 {
			if _, e = w.Write([]byte{0}); e != nil {
				return e
			}
			continue
		}
		p, e := history.Receive(r, history.MaxPacket)
		if e != nil {
			return e
		}
		result := h.process(ctx, history.Op(code[0]), p)
		if e = history.Send(w, result); e != nil {
			return e
		}
		if len(result) == 0 {
			h.fallback.Add(1)
		} else {
			h.counts[code[0]].Add(1)
		}
	}
}

func manifest(path string) ([]byte, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	out := []byte{1}
	for _, line := range strings.Fields(string(b)) {
		if len(line) != 66 || line[1] != '|' || (line[0] != '1' && line[0] != '2' && line[0] != '6' && line[0] != '8') {
			return nil, errors.New("invalid manifest")
		}
		id, e := hex.DecodeString(line[2:])
		if e != nil {
			return nil, e
		}
		out = append(out, line[0]-'0')
		out = append(out, id...)
	}
	if len(out) == 1 || len(out) > 8<<20 {
		return nil, errors.New("invalid manifest size")
	}
	return out, nil
}
func (h *helper) report() {
	log.Printf("pair=%d preview=%d date_read=%d date_stage=%d audit=%d local_fallback=%d exiv_audit=%d exiv_stage=%d exiftool_fallback=%d video=%d", h.counts[1].Load(), h.counts[2].Load(), h.counts[3].Load(), h.counts[4].Load(), h.counts[5].Load(), h.fallback.Load(), h.exivAudit.Load(), h.exivStage.Load(), h.exivFallback.Load(), h.counts[6].Load())
}
func main() {
	slots := flag.Int("slots", 4, "parallel streams")
	peer := flag.String("peer", "nas", "SSH host alias")
	limit := flag.Duration("duration", time.Hour, "maximum session duration")
	flag.Parse()
	if *slots < 1 || *slots > 10 || strings.HasPrefix(*peer, "-") {
		log.Fatal("invalid options")
	}
	root, e := os.Getwd()
	if e != nil {
		log.Fatal(e)
	}
	h := helper{binary: filepath.Join(root, "tools", "exiftool"), root: filepath.Join(root, "scratch")}
	if os.MkdirAll(h.root, 0700) != nil {
		log.Fatal("scratch unavailable")
	}
	var args struct{ Date []string }
	b, e := os.ReadFile("args.json")
	if e != nil || json.Unmarshal(b, &args) != nil {
		log.Fatal("invalid argument file")
	}
	h.args = args.Date
	exiv := filepath.Join(root, "tools", "exiv2")
	if info, err := os.Stat(exiv); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
		h.exiv = exiv
	}
	m, e := manifest("pending")
	if e != nil {
		log.Fatal(e)
	}
	log.Printf("snapshot=%x entries=%d streams=%d", sha256.Sum256(m), (len(m)-1)/33, *slots)
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, *limit)
	defer cancel()
	var wg sync.WaitGroup
	for range *slots {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for retry := 0; retry < 5 && ctx.Err() == nil; retry++ {
				if h.stream(ctx, *peer, m) != nil && ctx.Err() == nil {
					log.Print("stream closed")
					select {
					case <-time.After(5 * time.Second):
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-done:
			h.report()
			if ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "streams exhausted")
				os.Exit(1)
			}
			return
		case <-t.C:
			h.report()
		}
	}
}
