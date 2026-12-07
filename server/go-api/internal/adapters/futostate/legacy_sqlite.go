package futostate

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

// legacySQLiteManifest 保存冻结原版20份迁移的SQL和来源摘要；不是PG迁移或运行时可配置脚本。
//
//go:embed legacy_sqlite_migrations.json
var legacySQLiteManifest []byte

// legacySQLiteMigration 对应一份原迁移；Kind仅区分固定SQL与原runHistory任务转换。
type legacySQLiteMigration struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Statements []struct {
		SQL        string `json:"sql"`
		Parameters []any  `json:"parameters"`
	} `json:"statements"`
}

// openLegacySQLite 仅打开已存在的path并按原版升级旧文件；ctx取消会中止SQL。
// 成功返回的数据库由调用者关闭；任何失败均关闭连接，不创建替代状态或输出文件内容。
func openLegacySQLite(ctx context.Context, path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.New("legacy SQLite path invalid")
	}
	uri := url.URL{Scheme: "file", Path: absolute, RawQuery: "mode=rw&_pragma=busy_timeout(10000)"}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return nil, errors.New("legacy SQLite open failed")
	}
	db.SetMaxOpenConns(1)
	if err = migrateLegacySQLite(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// migrateLegacySQLite 在ctx下验证原账本，再在SQLite立即事务中执行全部pending迁移。
// db必须指向本次旧文件；未知或缺口账本拒绝，原行和已执行迁移名不重写。
func migrateLegacySQLite(ctx context.Context, db *sql.DB) error {
	var probe string
	if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='kysely_migrations'`).Scan(&probe); err != nil {
		return errors.New("legacy SQLite application marker missing")
	}
	var manifest struct {
		Migrations []legacySQLiteMigration `json:"migrations"`
	}
	if json.Unmarshal(legacySQLiteManifest, &manifest) != nil || len(manifest.Migrations) != 20 {
		return errors.New("legacy SQLite migration references invalid")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return errors.New("legacy SQLite migration transaction failed")
	}
	defer func() { _ = tx.Rollback() }()
	// 原Kysely按迁移名读取并验证前缀；保留未知未来文件，不静默按最新schema解释。
	rows, err := tx.QueryContext(ctx, `SELECT name FROM kysely_migrations ORDER BY name`)
	if err != nil {
		return errors.New("legacy SQLite migration ledger unavailable")
	}
	var applied []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return errors.New("legacy SQLite migration ledger invalid")
		}
		applied = append(applied, name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return errors.New("legacy SQLite migration ledger read failed")
	}
	if len(applied) > len(manifest.Migrations) {
		return errors.New("legacy SQLite migration ledger unsupported")
	}
	for i, name := range applied {
		if name != manifest.Migrations[i].Name {
			return errors.New("legacy SQLite migration ledger unsupported")
		}
	}
	// SQLite立即事务本身串行化迁移；保留原Kysely锁表/初始行供旧工具识别，不重写已存在的锁行。
	if _, err = tx.ExecContext(ctx, `create table if not exists "kysely_migrations_lock" ("id" varchar(255) not null primary key, "is_locked" integer default 0 not null)`); err != nil {
		return errors.New("legacy SQLite migration lock metadata failed")
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO kysely_migrations_lock(id,is_locked) VALUES ('migration_lock',0) ON CONFLICT(id) DO NOTHING`); err != nil {
		return errors.New("legacy SQLite migration lock row failed")
	}
	for _, migration := range manifest.Migrations[len(applied):] {
		if err = ctx.Err(); err != nil {
			return err
		}
		if migration.Kind == "native_run_history_conversion" {
			err = migrateLegacyRunHistory(ctx, tx)
		} else if migration.Kind == "fixed_sql" {
			for _, statement := range migration.Statements {
				if _, err = tx.ExecContext(ctx, statement.SQL, statement.Parameters...); err != nil {
					break
				}
			}
		} else {
			return errors.New("legacy SQLite migration kind unsupported")
		}
		if err != nil {
			return errors.New("legacy SQLite migration execution failed")
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO kysely_migrations(name,timestamp) VALUES (?,?)`, migration.Name, time.Now().UTC().Format("2006-01-02T15:04:05.000Z")); err != nil {
			return errors.New("legacy SQLite migration ledger write failed")
		}
	}
	if err = tx.Commit(); err != nil {
		return errors.New("legacy SQLite migration commit failed")
	}
	return nil
}

// legacyRunHistory 保存原迁移需要的旧运行字段；可空文本保留空串与NULL的区别，不提前解释日期。
type legacyRunHistory struct {
	id, repositoryID, kind      string
	start, end, logPath, status sql.NullString
}

// migrateLegacyRunHistory 将tx里的旧运行转换为原jobs格式，保持backup运行状态和日志路径规则。
// ctx控制事务SQL；旧repositoryId为空的行不导入；任何约束错误交由整个迁移事务回滚。
func migrateLegacyRunHistory(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,repositoryId,type,CAST(start AS TEXT),CAST("end" AS TEXT),logFilePath,status FROM runHistory WHERE repositoryId IS NOT NULL`)
	if err != nil {
		return err
	}
	var runs []legacyRunHistory
	for rows.Next() {
		var run legacyRunHistory
		if err = rows.Scan(&run.id, &run.repositoryID, &run.kind, &run.start, &run.end, &run.logPath, &run.status); err != nil {
			rows.Close()
			return err
		}
		runs = append(runs, run)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, run := range runs {
		var name string
		switch run.kind {
		case "backup":
			name = "repository-backup"
		case "restore":
			name = "repository-restore"
		case "forget":
			name = "repository-prune"
		default:
			return errors.New("legacy run type unsupported")
		}
		status := "incomplete"
		if run.status.Valid {
			status = run.status.String
		}
		if run.status.Valid && run.status.String == "incomplete" && run.kind == "backup" {
			status = "running"
		}
		logPath := filepath.Join("logs", "jobs", run.id+".jsonl")
		if run.logPath.Valid && run.logPath.String != "" {
			logPath = filepath.Join("logs", run.repositoryID, filepath.Base(run.logPath.String))
		}
		queued := ""
		if run.start.Valid {
			queued = run.start.String
		} else if run.end.Valid {
			queued = run.end.String
		}
		data, _ := json.Marshal(struct {
			RepositoryID string `json:"repositoryId"`
		}{run.repositoryID})
		if _, err = tx.ExecContext(ctx, `INSERT INTO jobs(id,name,repositoryId,data,status,logFilePath,queuedAt,start,"end") VALUES (?,?,?,?,?,?,?,?,?)`, run.id, name, run.repositoryID, string(data), status, logPath, queued, run.start, run.end); err != nil {
			return err
		}
	}
	return nil
}
