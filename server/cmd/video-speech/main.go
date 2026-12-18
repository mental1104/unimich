package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/speech"
)

type asset struct {
	key, path   string
	incremental bool
}

func inventory(ctx context.Context) ([]asset, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, "default_transaction_read_only=on")
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, `select a."ownerId"::text||'-'||a.id::text||'-'||encode(coalesce(v."fileSHA1",a."contentChecksum",a.checksum),'hex'),
 coalesce(o.path,(select path from fork_iphone_source_snapshot where "sourceId"=coalesce(a."backupSourceId",a.id) and checksum=a."contentChecksum"),a."originalPath"),
 a."createdAt">=$1::timestamptz
 from asset a left join fork_asset_version v on v."assetId"=a.id and v.current
 left join fork_content_object o on o.id=v."contentId"
 where a.type='VIDEO' and a.visibility='timeline' and a."deletedAt" is null and not a."isOffline" and a.duration>0
 order by a."createdAt",a.id`, os.Getenv("SPEECH_SINCE"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []asset
	for rows.Next() {
		var a asset
		if err := rows.Scan(&a.key, &a.path, &a.incremental); err != nil {
			return nil, err
		}
		all = append(all, a)
	}
	return all, rows.Err()
}

func atomicWrite(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func selectJob(all []asset, files []os.DirEntry, bulk bool) (speech.Status, *asset) {
	states := map[string]string{}
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		key, state, ok := strings.Cut(f.Name(), ".")
		if ok && strings.HasSuffix(state, ".json") {
			states[key] = strings.TrimSuffix(state, ".json")
		}
	}
	s := speech.Status{GeneratedAt: time.Now().UTC(), Total: len(all)}
	var next *asset
	for _, a := range all {
		switch states[a.key] {
		case "subtitles":
			s.Subtitles++
		case "noAudio":
			s.NoAudio++
		case "noSpeech":
			s.NoSpeech++
		case "uncertain":
			s.Uncertain++
		case "failed":
			s.Failed++
		default:
			if a.incremental {
				s.NAS++
			} else {
				s.GPU++
			}
			if next == nil && a.incremental != bulk && ready(a.key) {
				next = &a
			}
		}
	}
	return s, next
}

func ready(key string) bool {
	info, err := os.Stat(key + ".retry")
	return os.IsNotExist(err) || err == nil && time.Since(info.ModTime()) >= 15*time.Minute
}

func process(ctx context.Context, a asset, bulk bool) (result, error) {
	dir, err := os.MkdirTemp("", "speech-")
	if err != nil {
		return result{}, err
	}
	defer os.RemoveAll(dir)
	found, err := audio(ctx, a.path, dir)
	if err != nil {
		return result{}, err
	}
	if !found {
		return result{State: "noAudio"}, nil
	}
	if !bulk {
		return recognize(ctx, dir, "/models", false)
	}
	// 历史任务由宿主机通过 SSH 转发单条 WAV，未收到 GPU 结果绝不回退到 CPU。
	if err := os.Rename(filepath.Join(dir, "audio.wav"), "/tmp/bulk.wav"); err != nil {
		return result{}, err
	}
	defer os.Remove("/tmp/bulk.wav")
	fmt.Println("ready")
	var r result
	decoded := make(chan error, 1)
	go func() { decoded <- json.NewDecoder(os.Stdin).Decode(&r) }()
	select {
	case <-ctx.Done():
		return result{}, ctx.Err()
	case err := <-decoded:
		if err != nil {
			return result{}, invalid
		}
	}
	if r.Device != "cuda" {
		return result{}, invalid
	}
	switch r.State {
	case "subtitles":
		if len(r.Cues) == 0 {
			return result{}, invalid
		}
	case "noSpeech", "uncertain":
		if len(r.Cues) != 0 {
			return result{}, invalid
		}
	default:
		return result{}, invalid
	}
	return r, nil
}

func save(key string, r result) error {
	if len(r.Cues) > 0 {
		if err := atomicWrite(key+".srt", r.srt()); err != nil {
			return err
		}
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := atomicWrite(key+"."+r.State+".json", data); err != nil {
		return err
	}
	os.Remove(key + ".retry")
	return nil
}

func publish(s speech.Status) error {
	s.GeneratedAt = time.Now().UTC()
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return atomicWrite("/progress/status.json", b)
}

// 长片转写期间更新心跳，结束时等待最后一次写入，避免旧状态覆盖新批次。
func heartbeat(s speech.Status) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				if publish(s) != nil {
					log.Print("heartbeat failed")
				}
			}
		}
	}()
	return func() { close(stop); <-done }
}

func run(ctx context.Context, bulk bool) error {
	all, err := inventory(ctx)
	if err != nil {
		return err
	}
	files, err := os.ReadDir(".")
	if err != nil {
		return err
	}
	status, a := selectJob(all, files, bulk)
	if !bulk {
		status.Running = a != nil
		if err := publish(status); err != nil {
			return err
		}
	}
	if a == nil {
		if bulk {
			fmt.Println("empty")
			return nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Minute):
		}
		return nil
	}
	if !bulk {
		stop := heartbeat(status)
		defer stop()
	}
	start := time.Now()
	task, cancel := context.WithTimeout(ctx, 4*time.Hour)
	defer cancel()
	r, err := process(task, *a, bulk)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if bulk {
			return invalid
		}
		prior, _ := os.ReadFile(a.key + ".retry")
		tries, _ := strconv.Atoi(string(prior))
		if tries < 2 {
			log.Print("inference failed; retry scheduled")
			return atomicWrite(a.key+".retry", []byte(strconv.Itoa(tries+1)))
		}
		r = result{State: "failed"}
	}
	if bulk && r.State == "noAudio" {
		fmt.Println("noAudio")
	}
	if r.Device == "" {
		r.Device = "nas"
	}
	if err := save(a.key, r); err != nil {
		return err
	}
	log.Printf("state=%s elapsed=%s cues=%d", r.State, time.Since(start).Round(time.Millisecond), len(r.Cues))
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if runtime.GOOS == "windows" {
		if windows(ctx) != nil {
			log.Fatal("GPU inference failed")
		}
		return
	}
	bulk := len(os.Args) == 2 && os.Args[1] == "bulk"
	for ctx.Err() == nil {
		if err := run(ctx, bulk); err != nil && ctx.Err() == nil {
			if bulk {
				log.Fatal("GPU job interrupted")
			}
			log.Printf("speech worker unavailable (%T)", err)
			select {
			case <-ctx.Done():
			case <-time.After(time.Minute):
			}
		}
		if bulk {
			return
		}
	}
}
