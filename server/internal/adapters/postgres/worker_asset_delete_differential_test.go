package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// deletionBoundaryRecorder 记录后续任务和用户房间的协议边界；不冒充真实 BullMQ 消费或 Redis 交付。
type deletionBoundaryRecorder struct {
	failure       string
	jobs          []any
	notifications []any
}

// QueueWorkerMotionDelete 记录原动图任务及 nil 字段省略，failure 仅为显式同步端口注入。
func (r *deletionBoundaryRecorder) QueueWorkerMotionDelete(_ context.Context, id string, flag *bool) error {
	if r.failure == "fail-motion" {
		return errors.New("deletion fixture fail-motion failure")
	}
	r.jobs = append(r.jobs, struct {
		Name string `json:"name"`
		Data any    `json:"data"`
	}{"AssetDelete", struct {
		ID   string `json:"id"`
		Flag *bool  `json:"deleteOnDisk,omitempty"`
	}{id, flag}})
	return nil
}

// DeleteAssetFiles 记录 paths 的确切顺序和重复项；失败不伪造文件已删除。
func (r *deletionBoundaryRecorder) DeleteAssetFiles(_ context.Context, paths []string) error {
	if r.failure == "fail-files" {
		return errors.New("deletion fixture fail-files failure")
	}
	r.jobs = append(r.jobs, struct {
		Name string `json:"name"`
		Data any    `json:"data"`
	}{"FileDelete", struct {
		Files []string `json:"files"`
	}{paths}})
	return nil
}

// NotifyWorkerAssetDeleted 记录原 on_asset_delete(room,id)；同步通知故障在移动历史清理前返回。
func (r *deletionBoundaryRecorder) NotifyWorkerAssetDeleted(_ context.Context, owner, id string) error {
	if r.failure == "fail-notification" {
		return errors.New("deletion fixture fail-notification failure")
	}
	r.notifications = append(r.notifications, struct {
		Event string   `json:"event"`
		Room  string   `json:"room"`
		Data  []string `json:"data"`
	}{"on_asset_delete", owner, []string{id}})
	return nil
}

// deletionJSON 将测试边界值转为与原 Node JSON 相同的结构；t 接收编码错误，业务实现不依赖该转换。
func deletionJSON(t *testing.T, value any) any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	if err = json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

const deletionStateSQL = `SELECT jsonb_build_object('assets',COALESCE((SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM asset a),'[]'::jsonb),'stacks',COALESCE((SELECT jsonb_agg(to_jsonb(s) ORDER BY id) FROM stack s),'[]'::jsonb),'users',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'usage',"quotaUsageInBytes"::text,'updatedAt',to_char("updatedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),'deletedAt',"deletedAt") ORDER BY id) FROM "user"),'[]'::jsonb),'files',COALESCE((SELECT jsonb_agg(to_jsonb(f) ORDER BY id) FROM asset_file f),'[]'::jsonb),'exif',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',"assetId",'size',"fileSizeInByte"::text) ORDER BY "assetId") FROM asset_exif),'[]'::jsonb),'moves',COALESCE((SELECT jsonb_agg(to_jsonb(m) ORDER BY id) FROM move_history m),'[]'::jsonb)) AS state`

// TestWorkerAssetDeletionAgainstTypeScript 对照实际原服务/仓库及两个监听器的数据库终态和边界调用。
// 仅接收专属 loopback 库；每步自动提交，后续任务/通知为记录器，不能把通过称为完整执行链路验收。
func TestWorkerAssetDeletionAgainstTypeScript(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_ASSET_DELETE_REFERENCE")
	if dsn == "" || path == "" {
		t.Skip("Run isolated asset deletion differential")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Kind, Now string
		Cases     []struct {
			Name, Setup string
			Data        json.RawMessage
			Steps       []struct {
				Outcome, Error             string
				Jobs, Notifications, State any
			}
		}
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_asset_delete" || len(reference.Cases) != 30 {
		t.Fatal("Invalid original asset deletion reference")
	}
	now, err := time.Parse(time.RFC3339Nano, reference.Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			if len(fixture.Steps) != 2 {
				t.Fatal("Asset deletion repeat missing")
			}
			for _, step := range fixture.Steps {
				recorder := &deletionBoundaryRecorder{failure: fixture.Name, jobs: []any{}, notifications: []any{}}
				service := application.NewWorkerAssetDeletion(NewIdentityStore(pool), recorder, recorder, func() time.Time { return now })
				outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "AssetDelete", Queue: "backgroundTask", Data: fixture.Data})
				message := ""
				if err != nil {
					message = err.Error()
				}
				if string(outcome) != step.Outcome || message != step.Error {
					t.Fatalf("Deletion result mismatch: %q %q, want %q %q", outcome, message, step.Outcome, step.Error)
				}
				if !reflect.DeepEqual(deletionJSON(t, recorder.jobs), step.Jobs) || !reflect.DeepEqual(deletionJSON(t, recorder.notifications), step.Notifications) {
					t.Fatalf("Deletion boundary mismatch: jobs=%v notifications=%v, want jobs=%v notifications=%v", recorder.jobs, recorder.notifications, step.Jobs, step.Notifications)
				}
				var rawState []byte
				if err := pool.QueryRow(ctx, deletionStateSQL).Scan(&rawState); err != nil {
					t.Fatal(err)
				}
				var state any
				if err := json.Unmarshal(rawState, &state); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(state, step.State) {
					t.Fatalf("Deletion state mismatch: got %v, want %v", state, step.State)
				}
			}
		})
	}
}
