package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/transport/socketio"
)

// 仅使用隔离 Valkey 和单连接临时表，合成素材检验真实跨进程协议。
func TestWorkerHLSRoundTrip(t *testing.T) {
	addr, dsn := os.Getenv("HLS_TEST_VALKEY"), os.Getenv("HLS_TEST_POSTGRES")
	if addr == "" || dsn == "" {
		t.Skip("requires isolated HLS test services")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	must(err)
	if cfg.ConnConfig.Database != "hls_test" {
		t.Fatal("requires hls_test")
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	must(err)
	defer pool.Close()
	root := t.TempDir()
	input := filepath.Join(root, "source.mp4")
	cmd := exec.CommandContext(ctx, "ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25", "-f", "lavfi", "-i", "sine=frequency=440", "-t", "9", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", input)
	cmd.Stderr = os.Stderr
	must(cmd.Run())
	const id = "11111111-1111-4111-8111-111111111111"
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE asset(id uuid,type text,"originalPath" text);
 CREATE TEMP TABLE asset_video("assetId" uuid,"timeBase" int,index smallint);
 CREATE TEMP TABLE asset_audio("assetId" uuid,index smallint);
 CREATE TEMP TABLE asset_exif("assetId" uuid,"exifImageWidth" int,"exifImageHeight" int,orientation text);
 CREATE TEMP TABLE asset_keyframe("assetId" uuid,"packetCount" int,"totalDuration" int,"outputFrames" int);
 CREATE TEMP TABLE video_stream_session(id uuid primary key,"assetId" uuid,"expiresAt" timestamptz);`)
	must(err)
	_, err = pool.Exec(ctx, `INSERT INTO asset VALUES($1,'VIDEO',$2)`, id, input)
	must(err)
	_, err = pool.Exec(ctx, `INSERT INTO asset_video SELECT id,1000,0 FROM asset;
 INSERT INTO asset_audio SELECT id,1 FROM asset;
 INSERT INTO asset_exif SELECT id,320,240,'1' FROM asset;
 INSERT INTO asset_keyframe SELECT id,225,9000,225 FROM asset;`)
	must(err)
	api, err := socketio.New(ctx, addr, "", "", 0, func(context.Context, *http.Request) (domain.Actor, error) {
		return domain.Actor{}, errors.New("unused")
	}, nil)
	must(err)
	defer api.Close()
	bus, err := events.NewConfigBus(addr, "", "", 0)
	must(err)
	defer bus.Close()
	dirs := storage.NewWorkerHLSDirectories(root, root)
	worker, err := application.NewWorkerHLS(ctx, postgres.NewWorkerHLSStore(pool), dirs, bus, "ffmpeg", false)
	must(err)
	defer worker.Close()
	role := workerRole{hls: worker}
	sub, err := bus.SubscribeWorkerServer(ctx, role.applyServerEvent)
	must(err)
	defer sub.Close()
	for k, preview := range []bool{true, false, true} {
		session := fmt.Sprintf("22222222-2222-4222-8222-%012d", k)
		event := domain.HLSEvent{SessionID: session, OwnerID: id, AssetID: id, Preview: &preview}
		send := func(name, key string) {
			t.Helper()
			wait := api.ListenHLS(key, 15*time.Second)
			defer wait.Close()
			must(api.SendHLS(ctx, name, event))
			must(wait.Wait(ctx))
		}
		send("HlsSessionRequest", "session:"+session)
		send("HlsSessionRequest", "session:"+session)
		v := 17
		codec := "h264"
		if k == 2 {
			v = 16
			codec = "hevc"
		}
		if !preview {
			v = 2
		}
		event.OwnerID = ""
		event.Preview = nil
		event.VariantIndex = &v
		dir, err := dirs.HLSDirectory(id, session, v)
		must(err)
		for _, i := range []int{0, 0, 3, 4, 8} {
			event.SegmentIndex = &i
			must(api.SendHLS(ctx, "HlsHeartbeat", domain.HLSEvent{SessionID: session}))
			if i == 0 {
				initWait := api.ListenHLS(fmt.Sprintf("%s:%d:init", session, v), 5*time.Second)
				must(api.SendHLS(ctx, "HlsSegmentRequest", event))
				must(initWait.Wait(ctx))
				initWait.Close()
			}
			send("HlsSegmentRequest", fmt.Sprintf("%s:%d:%d", session, v, i))
			init, err := os.ReadFile(filepath.Join(dir, "init.mp4"))
			must(err)
			seg, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("seg_%d.m4s", i)))
			must(err)
			file := filepath.Join(root, "out.mp4")
			must(os.WriteFile(file, append(init, seg...), 0600))
			out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "stream=codec_name,start_time", "-of", "csv=p=0", file).CombinedOutput()
			must(err)
			t.Logf("preview=%t segment=%d %s", preview, i, out)
			if !strings.Contains(string(out), fmt.Sprintf("%s,%d.", codec, i)) || strings.Contains(string(out), "aac") == preview {
				t.Fatal("invalid HLS timestamps or audio")
			}
			must(exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-xerror", "-i", file, "-f", "null", "-").Run())
		}
		must(api.SendHLS(ctx, "HlsSessionEnd", domain.HLSEvent{SessionID: session}))
		for deadline := time.Now().Add(3 * time.Second); ; {
			var count int
			must(pool.QueryRow(ctx, "SELECT count(*) FROM video_stream_session").Scan(&count))
			if _, err := os.Stat(dir); count == 0 && os.IsNotExist(err) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("HLS session leaked")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}
