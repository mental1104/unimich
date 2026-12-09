package postgres

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sidecarWriteProbe 记录真实 SQL/ExifTool 的执行顺序；仅 false 标记使用明确写入边界注入。
type sidecarWriteProbe struct {
	*IdentityStore
	writer     *storage.WorkerSidecarWriter
	trace      [][]any
	writeFalse bool
}

// WorkerSidecarForWrite 在 ctx 下记录资产读取后委托真实仓库，缺失语义不改写。
func (p *sidecarWriteProbe) WorkerSidecarForWrite(ctx context.Context, id string) (*ports.WorkerSidecarWriteAsset, error) {
	p.trace = append(p.trace, []any{"asset"})
	return p.IdentityStore.WorkerSidecarForWrite(ctx, id)
}

// WorkerSidecarLocks 在 ctx 下记录独立锁读取，不从资产快照模拟锁字段。
func (p *sidecarWriteProbe) WorkerSidecarLocks(ctx context.Context, id string) ([]string, error) {
	p.trace = append(p.trace, []any{"locks"})
	return p.IdentityStore.WorkerSidecarLocks(ctx, id)
}

// SaveWorkerSidecar 在 ctx 下真实 upsert；触发器失败后仍保留此前已写文件。
func (p *sidecarWriteProbe) SaveWorkerSidecar(ctx context.Context, id, path string) error {
	p.trace = append(p.trace, []any{"save"})
	return p.IdentityStore.SaveWorkerSidecar(ctx, id, path)
}

// WorkerSidecarSource 记录落盘后的独立文件名读取，不能合并到第一条查询。
func (p *sidecarWriteProbe) WorkerSidecarSource(ctx context.Context, id string) (*ports.WorkerSidecarSource, error) {
	p.trace = append(p.trace, []any{"source"})
	return p.IdentityStore.WorkerSidecarSource(ctx, id)
}

// UnlockWorkerSidecarProperties 在 ctx 下记录实际 properties 后提交原解锁 SQL，不修改调用方切片。
func (p *sidecarWriteProbe) UnlockWorkerSidecarProperties(ctx context.Context, id string, properties []string) error {
	p.trace = append(p.trace, []any{"unlock", properties})
	return p.IdentityStore.UnlockWorkerSidecarProperties(ctx, id, properties)
}

// WriteWorkerSidecarTags 在 ctx 下记录固定标签集合并运行实际工具；显式 false 场景不写媒体。
func (p *sidecarWriteProbe) WriteWorkerSidecarTags(ctx context.Context, path string, tags map[string]any) (bool, error) {
	p.trace = append(p.trace, []any{"write", path, tags})
	if p.writeFalse {
		return false, nil
	}
	return p.writer.WriteWorkerSidecarTags(ctx, path, tags)
}

// sidecarWriteState 在 ctx 下独立读取数据库和 ExifTool JSON 标签；不从应用返回值推断落盘或解锁成功。
func sidecarWriteState(t *testing.T, ctx context.Context, pool *pgxpool.Pool, binary string) any {
	t.Helper()
	var locks, files json.RawMessage
	if err := pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(e)),'[]'::jsonb)FROM(SELECT "assetId",CASE WHEN "lockedProperties" IS NULL THEN NULL ELSE ARRAY(SELECT p FROM unnest("lockedProperties")p ORDER BY p)END AS locks,description,rating,tags FROM asset_exif ORDER BY "assetId")e`).Scan(&locks); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(f)),'[]'::jsonb)FROM(SELECT "assetId",path,"isEdited" FROM asset_file ORDER BY "assetId","isEdited")f`).Scan(&files); err != nil {
		t.Fatal(err)
	}
	const root = "/tmp/unimich-worker-sidecar-write-fixture"
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	xmp := []any{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".xmp") || !entry.Type().IsRegular() {
			continue
		}
		raw, err := exec.CommandContext(ctx, binary, "-j", "-G1", "-XMP:all", filepath.Join(root, entry.Name())).Output()
		if err != nil {
			t.Fatal(err)
		}
		var rows []map[string]any
		if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 {
			t.Fatalf("Invalid XMP read: %v", err)
		}
		delete(rows[0], "SourceFile")
		xmp = append(xmp, map[string]any{"name": entry.Name(), "tags": rows[0]})
	}
	return map[string]any{"locks": locks, "files": files, "xmp": xmp}
}

// TestWorkerSidecarWriteProtocolCase 的 t 对照一个 Node 预置场景的两次真实写入/SQL/标签终态，再由 Node 独立核验。
func TestWorkerSidecarWriteProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_SIDECAR_WRITE_TEST") != "isolated" {
		t.Skip("Run isolated sidecar write harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	raw, err := os.ReadFile("/tmp/worker-sidecar-write-original.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Name       string
			Data       json.RawMessage
			WriteFalse bool
			Steps      []struct {
				Outcome, Error string
				Trace          [][]any
				State          json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_SIDECAR_WRITE_CASE"))
	if err != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid sidecar write case index")
	}
	f := reference.Cases[index]
	binary := os.Getenv("UNIMICH_WORKER_TEST_EXIFTOOL")
	if !strings.HasPrefix(binary, "/usr/src/app/server/node_modules/") {
		t.Fatal("Frozen isolated ExifTool required")
	}
	probe := &sidecarWriteProbe{IdentityStore: NewIdentityStore(pool), writer: storage.NewWorkerSidecarWriter(binary), writeFalse: f.WriteFalse}
	handler := application.NewWorkerSidecarWrite(probe, probe)
	// canonical 统一 typed nil 与 JSON null/数组，不能丢弃字段或忽略参数顺序。
	canonical := func(value any) any {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var result any
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	for step, want := range f.Steps {
		probe.trace = [][]any{}
		outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "sidecar", Name: "SidecarWrite", Data: f.Data})
		message := ""
		if err != nil {
			message = err.Error()
		}
		if string(outcome) != want.Outcome || message != want.Error || !reflect.DeepEqual(canonical(probe.trace), canonical(want.Trace)) {
			t.Fatalf("Sidecar write %s step %d: %q %q trace=%v want %q %q trace=%v", f.Name, step, outcome, message, canonical(probe.trace), want.Outcome, want.Error, canonical(want.Trace))
		}
		actual := sidecarWriteState(t, ctx, pool, binary)
		if !reflect.DeepEqual(canonical(actual), canonical(want.State)) {
			t.Fatalf("Sidecar write state mismatch %s step %d: actual=%v want=%v", f.Name, step, canonical(actual), canonical(want.State))
		}
	}
	t.Logf("Sidecar write case %s matched two real executions", f.Name)
}
