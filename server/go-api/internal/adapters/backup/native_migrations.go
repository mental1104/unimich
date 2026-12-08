package backup

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

//go:embed native_migrations.json
var nativeMigrationManifest []byte

// nativeMigrationStatement 是冻结编译器产生的SQL与绑定参数；不从API请求构造表名或脚本。
type nativeMigrationStatement struct {
	SQL        string            `json:"sql"`
	Parameters []json.RawMessage `json:"parameters"`
}

// nativeSchemaMigration 保留原迁移名/查询顺序，动态数据分支在下方固定switch处理。
type nativeSchemaMigration struct {
	Name       string                     `json:"name"`
	Statements []nativeMigrationStatement `json:"statements"`
}

// nativeSchemaManifest 同时保存原vector/vchord初始DDL，其他迁移两种扩展下相同。
type nativeSchemaManifest struct {
	Migrations    []nativeSchemaMigration    `json:"migrations"`
	InitialVector []nativeMigrationStatement `json:"initialVector"`
}

// runNativeMigrations 在ctx下借用conn执行原主应用迁移，保留allowUnorderedMigrations语义及原锁/账本。
// 全部pending迁移同事务；未知未来名字先拒绝，不靠补账本伪造schema成功。
func runNativeMigrations(ctx context.Context, conn *pgx.Conn) error {
	var manifest nativeSchemaManifest
	if json.Unmarshal(nativeMigrationManifest, &manifest) != nil || len(manifest.Migrations) != 133 {
		return errors.New("Restore migration resources invalid")
	}
	var expected struct {
		Names []string `json:"names"`
	}
	if json.Unmarshal(migrationManifest, &expected) != nil || len(expected.Names) != len(manifest.Migrations) {
		return errors.New("Restore migration names invalid")
	}
	for i, migration := range manifest.Migrations {
		if migration.Name != expected.Names[i] {
			return errors.New("Restore migration names changed")
		}
	}
	if _, err := conn.Exec(ctx, `WITH set_timeout AS(SELECT set_config('lock_timeout','3600000',true))SELECT pg_advisory_lock(3853314791062309107)FROM set_timeout`); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(cleanup, `SELECT pg_advisory_unlock(3853314791062309107)`)
	}()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS kysely_migrations(name varchar(255) NOT NULL PRIMARY KEY,timestamp varchar(255) NOT NULL);CREATE TABLE IF NOT EXISTS kysely_migrations_lock(id varchar(255) NOT NULL PRIMARY KEY,is_locked integer DEFAULT 0 NOT NULL);INSERT INTO kysely_migrations_lock(id,is_locked)VALUES('migration_lock',0)ON CONFLICT(id)DO NOTHING;`); err != nil {
		return err
	}
	known := map[string]bool{}
	for _, migration := range manifest.Migrations {
		known[migration.Name] = true
	}
	applied := map[string]bool{}
	rows, err := tx.Query(ctx, `SELECT name FROM kysely_migrations ORDER BY name`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		if !known[name] {
			rows.Close()
			return fmt.Errorf("Migration \"%s\" was already applied to this database but is not in this version of Immich (3.4.2). This usually means the database was migrated by a newer version. Downgrades are not supported.", name)
		}
		applied[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, migration := range manifest.Migrations {
		if applied[migration.Name] {
			continue
		}
		if err = applyNativeMigration(ctx, tx, migration, manifest.InitialVector); err != nil {
			return fmt.Errorf("Migration %s failed: %w", migration.Name, err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO kysely_migrations(name,timestamp)VALUES($1,$2)`, migration.Name, time.Now().UTC().Format("2006-01-02T15:04:05.000Z")); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// applyNativeMigration 在tx中处理原四类动态分支，其他查询保留冻结顺序；ctx取消即终止。
func applyNativeMigration(ctx context.Context, tx pgx.Tx, migration nativeSchemaMigration, vector []nativeMigrationStatement) error {
	statements := migration.Statements
	switch migration.Name {
	case "1744910873969-InitialMigration":
		var previous *string
		if err := tx.QueryRow(ctx, `SELECT to_regclass('migrations')::text`).Scan(&previous); err != nil {
			return err
		}
		if previous != nil {
			var name string
			if err := tx.QueryRow(ctx, `SELECT name FROM migrations ORDER BY timestamp DESC LIMIT 1`).Scan(&name); err != nil || name != "AddMissingIndex1744910873956" {
				return errors.New("Invalid upgrade path. For more information, see https://docs.immich.app/errors/#typeorm-upgrade")
			}
			return nil
		}
		extension := os.Getenv("DB_VECTOR_EXTENSION")
		if extension == "" {
			var chord, ordinary bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_available_extensions WHERE name='vchord'),EXISTS(SELECT 1 FROM pg_available_extensions WHERE name='vector')`).Scan(&chord, &ordinary); err != nil {
				return err
			}
			if chord {
				extension = "vchord"
			} else if ordinary {
				extension = "vector"
			} else {
				return errors.New("No vector extension found. Available extensions: vchord, vector")
			}
		}
		if extension == "vector" {
			statements = vector
		} else if extension != "vchord" {
			return fmt.Errorf("Unsupported vector extension: '%s'", extension)
		}
	case "1746636476623-DropExtraIndexes":
		return migrateOriginalIndexes(ctx, tx, statements)
	case "1752759108283-ConvertToAbsolutePaths":
		if os.Getenv("IMMICH_MEDIA_LOCATION") != "" {
			return nil
		}
	case "1764483051488-OCRBigramsForCJK":
		return migrateOriginalOCR(ctx, tx)
	}
	for _, statement := range statements {
		if err := execNativeMigrationStatement(ctx, tx, statement); err != nil {
			return err
		}
	}
	return nil
}

// execNativeMigrationStatement 将捕获参数解码成PG类型；整数不先变成float64，JSON对象保持绑定值。
// statement仅来自嵌入清单，执行失败直接回滚调用者事务，不重试/忽略DDL错误。
func execNativeMigrationStatement(ctx context.Context, tx pgx.Tx, statement nativeMigrationStatement) error {
	args := make([]any, len(statement.Parameters))
	for i, raw := range statement.Parameters {
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		if number, ok := value.(float64); ok {
			if integer, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
				value = integer
			} else {
				value = number
			}
		}
		args[i] = value
	}
	_, err := tx.Exec(ctx, statement.SQL, args...)
	return err
}

// migrateOriginalIndexes 读取当前数据库名及实际旧PK名，代入固定DDL；只用驱动引用元数据标识符。
func migrateOriginalIndexes(ctx context.Context, tx pgx.Tx, statements []nativeMigrationStatement) error {
	var database string
	if err := tx.QueryRow(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		return err
	}
	var constraint *string
	rows, err := tx.Query(ctx, `SELECT constraint_name FROM information_schema.table_constraints WHERE table_schema='public' AND table_name='naturalearth_countries' AND constraint_type='PRIMARY KEY'`)
	if err != nil {
		return err
	}
	if rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		constraint = &name
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, statement := range statements {
		if strings.Contains(statement.SQL, `"unimich_migration_reference_constraint"`) {
			if constraint == nil {
				continue
			}
			statement.SQL = strings.ReplaceAll(statement.SQL, `"unimich_migration_reference_constraint"`, pgx.Identifier{*constraint}.Sanitize())
		}
		statement.SQL = strings.ReplaceAll(statement.SQL, `"unimich_migration_reference_database"`, pgx.Identifier{database}.Sanitize())
		if err = execNativeMigrationStatement(ctx, tx, statement); err != nil {
			return err
		}
	}
	return nil
}

// migrateOriginalOCR 按原5000资产一批重建OCR索引；复用相同UTF16/CJK分词，不触发ML重新识别。
func migrateOriginalOCR(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `TRUNCATE ocr_search`); err != nil {
		return err
	}
	var after *string
	for {
		rows, err := tx.Query(ctx, `SELECT "assetId"::text,string_agg(text,' ') FROM asset_ocr WHERE($1::text IS NULL OR "assetId">$1::text::uuid)GROUP BY "assetId" ORDER BY "assetId" LIMIT 5000`, after)
		if err != nil {
			return err
		}
		type item struct{ id, text string }
		items := []item{}
		for rows.Next() {
			var value item
			if err = rows.Scan(&value.id, &value.text); err != nil {
				rows.Close()
				return err
			}
			items = append(items, value)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		for _, value := range items {
			if _, err = tx.Exec(ctx, `INSERT INTO ocr_search("assetId",text)VALUES($1::text::uuid,$2)`, value.id, domain.OCRSearchTokens(value.text)); err != nil {
				return err
			}
		}
		last := items[len(items)-1].id
		after = &last
	}
}
