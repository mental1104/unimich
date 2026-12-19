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

	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/speech"
)

type asset struct {
	key, path, id, state string
	checksum             []byte
	duration             int
	incremental          bool
}

func inventory(ctx context.Context, bulk bool) ([]asset, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, "default_transaction_read_only=on")
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	// 全量按当前版本读取待办页；增量每两分钟汇总一次全库状态。
	query := `select a.id::text,coalesce(v."fileSHA1",a."contentChecksum",a.checksum),a.duration,
 case when t.id is null or (t.state='subtitles' and s."transcriptId" is distinct from t.id) then coalesce(o.path,(select path from fork_iphone_source_snapshot where "sourceId"=coalesce(a."backupSourceId",a.id) and checksum=a."contentChecksum"),a."originalPath") else '' end,
 a."createdAt">=$1::timestamptz,case when t.state='subtitles' and s."transcriptId" is distinct from t.id then '' else coalesce(t.state,'') end
 from asset a left join fork_asset_version v on v."assetId"=a.id and v.current
 left join fork_content_object o on o.id=v."contentId"
 left join fork_video_transcript t on t."assetId"=a.id and t."sourceChecksum"=coalesce(v."fileSHA1",a."contentChecksum",a.checksum)
 and t."pipelineVersion"='speech-v1' and t."streamIndex"=0
 left join fork_video_transcript_search s on s."assetId"=a.id
 where a.type='VIDEO' and a.visibility='timeline' and a."deletedAt" is null and not a."isOffline" and a.duration>0`
	if bulk {
		query += ` and a."createdAt"<$1::timestamptz and (t.id is null or (t.state='subtitles' and s."transcriptId" is distinct from t.id))`
		// 先全局排序再分页，确保跨页的普通视频也排在 INSV 前。
		query += ` order by lower(right(a."originalFileName",5))='.insv',a."createdAt",a.id limit 32`
	} else {
		query += ` order by a."createdAt",a.id`
	}
	rows, err := conn.Query(ctx, query, os.Getenv("SPEECH_SINCE"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []asset
	for rows.Next() {
		var a asset
		if err := rows.Scan(&a.id, &a.checksum, &a.duration, &a.path, &a.incremental, &a.state); err != nil {
			return nil, err
		}
		a.key = fmt.Sprintf("%s-%x", a.id, a.checksum)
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

func selectJob(all []asset, bulk bool) (speech.Status, *asset) {
	s := speech.Status{GeneratedAt: time.Now().UTC(), Total: len(all)}
	var next *asset
	for _, a := range all {
		switch a.state {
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
		return result{}, badAudio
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
	return validateGPU(r)
}

func validateGPU(r result) (result, error) {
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
	all, err := inventory(ctx, bulk)
	if err != nil {
		return err
	}
	status, a := selectJob(all, bulk)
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
	return finish(ctx, *a, r, err, bulk, start)
}

func finish(ctx context.Context, a asset, r result, err error, bulk bool, start time.Time) error {
	if err != nil {
		if bulk && err != badAudio {
			return invalid
		}
		prior, _ := os.ReadFile(a.key + ".retry")
		tries, _ := strconv.Atoi(string(prior))
		if bulk {
			fmt.Println("audioError")
		}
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
	if err := save(ctx, a, r); err != nil {
		return err
	}
	os.Remove(a.key + ".retry")
	log.Printf("state=%s elapsed=%s cues=%d", r.State, time.Since(start).Round(time.Millisecond), len(r.Cues))
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(os.Args) > 1 && os.Args[1] == "stream" {
		if len(os.Args) != 3 {
			log.Fatal("invalid stream arguments")
		}
		n, err := strconv.Atoi(os.Args[2])
		if err != nil || n < 1 {
			log.Fatal("invalid stream size")
		}
		if runtime.GOOS == "windows" {
			err = serve(ctx, n)
		} else {
			err = stream(ctx, n)
		}
		if err != nil {
			log.Fatalf("stream interrupted (%T)", err)
		}
		return
	}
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
