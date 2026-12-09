package futostate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// legacyImportTables 只列出本导入器拥有的九张目标表，不包含应用图库、用户或原迁移账本。
var legacyImportTables = []string{"futo_backups_config", "futo_backups_backends", "futo_backups_repositories", "futo_backups_schedule", "futo_backups_repository_path", "futo_backups_repository_schedule", "futo_backups_integrations_immich_config", "futo_backups_local_metrics", "futo_backups_jobs"}

// legacyImportSnapshot 在ctx下回读九张目标表；ctx、pool、t仅供所属组件测试，不访问主测试库。
func legacyImportSnapshot(t *testing.T, ctx context.Context, pool *pgxpool.Pool) map[string]json.RawMessage {
	t.Helper()
	result := map[string]json.RawMessage{}
	for _, table := range legacyImportTables {
		var raw []byte
		if err := pool.QueryRow(ctx, "SELECT coalesce(jsonb_agg(to_jsonb(t)),'[]'::jsonb)FROM "+pgx.Identifier{table}.Sanitize()+" t").Scan(&raw); err != nil {
			t.Fatal("Import snapshot unavailable")
		}
		result[table] = json.RawMessage(raw)
	}
	return result
}

// TestLegacySQLiteOwnedPostgresImport 在全新专用数据库验证完整导入、坏JSON/晚期约束回滚与超过500任务。
// 未提供所属harness时明确跳过；结果仅写私有测试目录，不能把组件验收当成HTTP启动验收。
func TestLegacySQLiteOwnedPostgresImport(t *testing.T) {
	database, directory, output := os.Getenv("UNIMICH_FUTO_TEST_DATABASE"), os.Getenv("UNIMICH_LEGACY_IMPORT_FIXTURES"), os.Getenv("UNIMICH_LEGACY_IMPORT_RESULT")
	if database == "" {
		t.Skip("Owned PostgreSQL import harness required")
	}
	if !strings.HasPrefix(database, "contract_futostate1970_legacy_") || !filepath.IsAbs(directory) || !filepath.IsAbs(output) {
		t.Fatal("Invalid dedicated import harness")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig("")
	if err != nil || config.ConnConfig.Database != database {
		t.Fatal("Dedicated PostgreSQL configuration mismatch")
	}
	config.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("Dedicated PostgreSQL unavailable")
	}
	defer pool.Close()
	var actualDatabase string
	if err = pool.QueryRow(ctx, `SELECT current_database()`).Scan(&actualDatabase); err != nil || actualDatabase != database {
		t.Fatal("Actual dedicated PostgreSQL database mismatch")
	}
	var tables int
	if err = pool.QueryRow(ctx, `SELECT count(*)FROM pg_tables WHERE schemaname='public'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("Empty dedicated database required")
	}
	state := New(pool, t.TempDir(), "")
	defer state.Close()
	if err = state.migrate(ctx); err != nil {
		t.Fatal("Original PostgreSQL migrations failed")
	}
	type resultCase struct {
		Name           string                     `json:"name"`
		Succeeded      bool                       `json:"succeeded"`
		Archived       bool                       `json:"archived"`
		SourceRetained bool                       `json:"sourceRetained"`
		ArchiveSHA256  string                     `json:"archiveSHA256,omitempty"`
		Tables         map[string]json.RawMessage `json:"tables"`
	}
	results := []resultCase{}
	for _, name := range []string{"full", "invalid-json", "invalid-backend", "many-jobs"} {
		t.Run(name, func(t *testing.T) {
			names := []string{}
			for _, table := range legacyImportTables {
				names = append(names, pgx.Identifier{table}.Sanitize())
			}
			if _, err = pool.Exec(ctx, "TRUNCATE "+strings.Join(names, ",")+" RESTART IDENTITY"); err != nil {
				t.Fatal("Dedicated import reset failed")
			}
			data, e := os.ReadFile(filepath.Join(directory, name+".input.sqlite3"))
			if e != nil {
				t.Fatal("Synthetic fixture missing")
			}
			path := filepath.Join(t.TempDir(), "state.sqlite3")
			if e = os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
			state.path = filepath.Dir(path)
			e = state.legacyBoundary(ctx)
			success := name == "full" || name == "many-jobs"
			if (e == nil) != success {
				t.Fatalf("Import outcome differs: expected success=%v, error=%v", success, e)
			}
			snapshot := legacyImportSnapshot(t, ctx, pool)
			_, sourceError := os.Stat(path)
			archived, archiveError := os.ReadFile(path + ".imported")
			row := resultCase{Name: name, Succeeded: e == nil, Archived: archiveError == nil, SourceRetained: sourceError == nil, Tables: snapshot}
			if success {
				if sourceError == nil || archiveError != nil {
					t.Fatal("Successful import was not archived")
				}
				digest := sha256.Sum256(archived)
				row.ArchiveSHA256 = hex.EncodeToString(digest[:])
				var jobs int
				if err = pool.QueryRow(ctx, `SELECT count(*)FROM futo_backups_jobs`).Scan(&jobs); err != nil || jobs != map[string]int{"full": 4, "many-jobs": 503}[name] {
					t.Fatal("Imported job count differs")
				}
			}
			if !success {
				if sourceError != nil || !os.IsNotExist(archiveError) {
					t.Fatal("Failed import did not retain source")
				}
				for _, raw := range snapshot {
					if string(raw) != "[]" {
						t.Fatal("Failed import left partial PostgreSQL rows")
					}
				}
			}
			results = append(results, row)
		})
	}
	// 原生已有保护：不得覆盖既存.imported；已有PG配置时旧文件不再被解析或重复导入。
	t.Run("existing-state-archive-guard", func(t *testing.T) {
		before := legacyImportSnapshot(t, ctx, pool)
		state.path = t.TempDir()
		path := filepath.Join(state.path, "state.sqlite3")
		if e := os.WriteFile(path, []byte("owned-source-1970"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path+".imported", []byte("owned-archive-1970"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := state.legacyBoundary(ctx); e == nil {
			t.Fatal("Existing archive was overwritten")
		}
		source, _ := os.ReadFile(path)
		archive, _ := os.ReadFile(path + ".imported")
		if string(source) != "owned-source-1970" || string(archive) != "owned-archive-1970" || !reflect.DeepEqual(before, legacyImportSnapshot(t, ctx, pool)) {
			t.Fatal("Archive refusal changed existing state")
		}
		if e := os.Remove(path + ".imported"); e != nil {
			t.Fatal(e)
		}
		if e := state.legacyBoundary(ctx); e != nil {
			t.Fatal("Already imported state tried to parse old file")
		}
		archive, _ = os.ReadFile(path + ".imported")
		if string(archive) != "owned-source-1970" || !reflect.DeepEqual(before, legacyImportSnapshot(t, ctx, pool)) {
			t.Fatal("Existing PostgreSQL state changed on repeated import")
		}
	})
	encoded, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(output, encoded, 0600); err != nil {
		t.Fatal(err)
	}
}
