package futostate

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// legacySQLiteSnapshot 保存原工具实际输出的schema和表行；账本只比较迁移名，运行生成的timestamp不伪装成固定值。
type legacySQLiteSnapshot struct {
	Schema []map[string]any `json:"schema"`
	Tables map[string]any   `json:"tables"`
}

// snapshotLegacySQLite 读取db中固定SQLite目录和对应表行；t用于报告夹具错误，返回可与原版JSON直接比较的结构。
func snapshotLegacySQLite(t *testing.T, db *sql.DB) legacySQLiteSnapshot {
	t.Helper()
	var snapshot legacySQLiteSnapshot
	snapshot.Tables = map[string]any{}
	rows, err := db.Query(`SELECT json_object('type',type,'name',name,'tbl_name',tbl_name,'sql',sql) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type,name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var text string
		if err = rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		var item map[string]any
		if err = json.Unmarshal([]byte(text), &item); err != nil {
			t.Fatal(err)
		}
		snapshot.Schema = append(snapshot.Schema, item)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	for _, item := range snapshot.Schema {
		if item["type"] != "table" {
			continue
		}
		name := item["name"].(string)
		if name == "kysely_migrations" {
			rows, err = db.Query(`SELECT json_object('name',name) FROM kysely_migrations ORDER BY name`)
		} else {
			quote := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
			columns, e := db.Query("SELECT name FROM pragma_table_info(?) ORDER BY cid", name)
			if e != nil {
				t.Fatal(e)
			}
			var names []string
			for columns.Next() {
				var value string
				if e = columns.Scan(&value); e != nil {
					t.Fatal(e)
				}
				names = append(names, `"`+strings.ReplaceAll(value, `"`, `""`)+`"`)
			}
			if e = columns.Err(); e != nil {
				t.Fatal(e)
			}
			columns.Close()
			rows, err = db.Query("SELECT json_array(" + strings.Join(names, ",") + ") FROM " + quote + " ORDER BY rowid")
		}
		if err != nil {
			t.Fatal(err)
		}
		values := []any{}
		for rows.Next() {
			var text string
			if err = rows.Scan(&text); err != nil {
				t.Fatal(err)
			}
			var value any
			if err = json.Unmarshal([]byte(text), &value); err != nil {
				t.Fatal(err)
			}
			values = append(values, value)
		}
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		snapshot.Tables[name] = values
	}
	return snapshot
}

// TestLegacySQLiteFrozenMigrationReference 在副本中运行20份原迁移，与冻结worker实际升级的schema/任务行逐项比较。
// 专用fixture目录只含合成数据；未提供时明确跳过，普通单测不能冒充原版对照已经执行。
func TestLegacySQLiteFrozenMigrationReference(t *testing.T) {
	directory := os.Getenv("UNIMICH_LEGACY_SQLITE_REFERENCE_DIR")
	if directory == "" {
		t.Skip("Frozen SQLite reference fixtures not provided")
	}
	for _, name := range []string{"empty-marker", "run-history"} {
		t.Run(name, func(t *testing.T) {
			input, err := os.ReadFile(filepath.Join(directory, name+".input.sqlite3"))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "state.sqlite3")
			if err = os.WriteFile(path, input, 0600); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(directory, name+".expected.json"))
			if err != nil {
				t.Fatal(err)
			}
			var expected legacySQLiteSnapshot
			if err = json.Unmarshal(data, &expected); err != nil {
				t.Fatal(err)
			}
			db, err := openLegacySQLite(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			actual := snapshotLegacySQLite(t, db)
			if !reflect.DeepEqual(actual, expected) {
				a, _ := json.MarshalIndent(actual, "", "  ")
				_ = os.WriteFile(filepath.Join(t.TempDir(), "actual.json"), a, 0600)
				t.Fatalf("Frozen SQLite snapshot differs: schema equal=%v, tables equal=%v", reflect.DeepEqual(actual.Schema, expected.Schema), reflect.DeepEqual(actual.Tables, expected.Tables))
			}
			if err = migrateLegacySQLite(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(snapshotLegacySQLite(t, db), actual) {
				t.Fatal("Repeated migration changed state")
			}
		})
	}
}

// TestLegacySQLiteRejectsUnownedFiles 验证不存在/无应用标记/未知账本不会被当成新安装覆盖。
// t持有所有临时文件；错误时不得创建替代文件或提交迁移副作用。
func TestLegacySQLiteRejectsUnownedFiles(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.sqlite3")
	if db, err := openLegacySQLite(context.Background(), missing); err == nil {
		db.Close()
		t.Fatal("Missing SQLite accepted")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("Missing database was created")
	}
	for _, schema := range []string{`CREATE TABLE unrelated(id text)`, `CREATE TABLE kysely_migrations(name text,timestamp text);INSERT INTO kysely_migrations VALUES ('future-migration','1970-01-02')`} {
		path := filepath.Join(t.TempDir(), "state.sqlite3")
		db, err := sql.Open("sqlite3", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(schema); err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if db, err = openLegacySQLite(context.Background(), path); err == nil {
			db.Close()
			t.Fatal("Unowned or future database accepted")
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(before) != string(after) {
			t.Fatal("Rejected SQLite file changed")
		}
	}
}
