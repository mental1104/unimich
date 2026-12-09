package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/bits"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerDatabaseBootstrapOptions 沿原DB_VECTOR_EXTENSION/DB_SKIP_MIGRATIONS设置启动；空扩展按vchord→vector探测。
// Migrations是原历史维护工具，仅SkipMigrations为true时可省略；调用方不得在生产未授权场景执行此入口。
type WorkerDatabaseBootstrapOptions struct {
	VectorExtension string
	SkipMigrations  bool
	Migrations      ports.WorkerDatabaseMigrations
}

// workerDatabaseExtension 记录pg_available_extensions的原安装/可用版本，不以是否已装来代替可用性选择。
type workerDatabaseExtension struct {
	name, available string
	installed       *string
}

// workerDatabaseBootstrap 借用pool，拥有本次200锁内的向量探针值和已启动vacuum；不启动业务消费者。
type workerDatabaseBootstrap struct {
	pool      *pgxpool.Pool
	extension string
	probes    map[string]int
	vacuums   []<-chan struct{}
}

var workerPostgresVersion = regexp.MustCompile(`(?:^|[^0-9])([0-9]{1,16})(?:\.([0-9]{1,16}))?(?:\.([0-9]{1,16}))?(?:$|[^0-9])`)
var workerExtensionVersion = regexp.MustCompile(`^[v=]?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

// BootstrapWorkerDatabase 执行原DatabaseService优先级-200职责：版本、200锁、扩展、索引、原迁移及预热。
// pool须保留至少三个连接给200锁、业务SQL及独立维护工具；ctx取消中止SQL并等待本次vacuum退出。
// 返回实际扩展/probes/迁移数；失败不得启动部分worker或把错误当作schema已准备。
func BootstrapWorkerDatabase(ctx context.Context, pool *pgxpool.Pool, options WorkerDatabaseBootstrapOptions) (result ports.WorkerDatabaseBootstrapState, err error) {
	if pool == nil || pool.Config().MaxConns < 3 || (!options.SkipMigrations && options.Migrations == nil) {
		return result, errors.New("worker database bootstrap dependencies required")
	}
	if options.VectorExtension != "" && options.VectorExtension != "vector" && options.VectorExtension != "vchord" {
		return result, errors.New("unsupported worker vector extension")
	}
	var version string
	if err = pool.QueryRow(ctx, "SHOW server_version").Scan(&version); err != nil {
		return result, workerStoreFailure(err)
	}
	match := workerPostgresVersion.FindStringSubmatch(version)
	if len(match) == 0 {
		return result, errors.New("invalid PostgreSQL version; expected >=14.0.0")
	}
	major, _ := strconv.ParseUint(match[1], 10, 64)
	if major < 14 || major > 9007199254740991 {
		return result, errors.New("unsupported PostgreSQL version; expected >=14.0.0")
	}
	connection, err := pool.Acquire(ctx)
	if err != nil {
		return result, workerStoreFailure(err)
	}
	// 任何取消/网络异常都可能使会话锁状态不明；只有确认解锁才允许连接重新回池。
	locked := false
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if locked {
			var released bool
			if unlockErr := connection.QueryRow(cleanup, "SELECT pg_advisory_unlock(200)").Scan(&released); unlockErr == nil && released {
				connection.Release()
				return
			} else {
				if unlockErr == nil {
					unlockErr = errors.New("worker migration lock lost")
				}
				err = errors.Join(err, workerStoreFailure(unlockErr))
			}
		}
		_ = connection.Hijack().Close(cleanup)
	}()
	if _, err = connection.Exec(ctx, "SELECT pg_advisory_lock(200)"); err != nil {
		return result, workerStoreFailure(err)
	}
	locked = true
	s := &workerDatabaseBootstrap{pool: pool, probes: map[string]int{"clip_index": 1, "face_index": 1}}
	// 原reindex的vacuum异步；在本角色bootstrap返回前收齐，避免取消后仍有SQL占用共享资源。
	defer func() {
		for _, done := range s.vacuums {
			<-done
		}
	}()
	extensions, err := s.extensionVersions(ctx)
	if err != nil {
		return result, err
	}
	s.extension = options.VectorExtension
	if s.extension == "" {
		for _, candidate := range []string{"vchord", "vector"} {
			if _, ok := extensions[candidate]; ok {
				s.extension = candidate
				break
			}
		}
	}
	chosen, ok := extensions[s.extension]
	if !ok || chosen.available == "" {
		return result, errors.New("required vector extension is not available")
	}
	if err = s.prepareExtension(ctx, chosen); err != nil {
		return result, err
	}
	for _, index := range []string{"clip_index", "face_index"} {
		if err = s.checkIndex(ctx, index); err != nil {
			slog.Warn("Could not run vector reindexing checks; PostgreSQL restart or intermediate upgrade may be required")
			return result, err
		}
	}
	for _, name := range []string{"vchord", "vector"} {
		item, exists := extensions[name]
		if !exists || item.installed == nil || name == s.extension || (name == "vector" && s.extension == "vchord") {
			continue
		}
		if _, dropErr := pool.Exec(ctx, "DROP EXTENSION IF EXISTS "+pgx.Identifier{name}.Sanitize()); dropErr != nil {
			slog.Warn("Unused vector extension could not be dropped", "extension", name)
		}
	}
	if !options.SkipMigrations {
		result.Migrations, err = options.Migrations.RunWorkerDatabaseMigrations(ctx, s.extension)
		if err != nil {
			return result, err
		}
		// 和原实现一样迁移后检查drift，发现差异只告警；比较失败本身阻止启动。
		warnings, driftErr := options.Migrations.CheckWorkerSchemaDrift(ctx, s.extension)
		if driftErr != nil {
			return result, driftErr
		}
		for _, warning := range warnings {
			slog.Warn("Database schema drift", "detail", warning)
		}
		if result.Migrations > 0 {
			s.vacuum(ctx, "", true)
		}
	}
	if s.extension == "vchord" {
		for _, index := range []string{"clip_index", "face_index"} {
			if _, err = pool.Exec(ctx, "SELECT vchordrq_prewarm($1)", index); err != nil {
				return result, workerStoreFailure(err)
			}
		}
	}
	result.Extension, result.CLIPProbes, result.FaceProbes = s.extension, s.probes["clip_index"], s.probes["face_index"]
	return result, nil
}

// extensionVersions 在ctx下读取原两个候选扩展，不查询安装包文件或自行安装服务端二进制。
func (s *workerDatabaseBootstrap) extensionVersions(ctx context.Context) (map[string]workerDatabaseExtension, error) {
	rows, err := s.pool.Query(ctx, `SELECT name,default_version,installed_version FROM pg_available_extensions WHERE name IN ('vchord','vector')`)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	defer rows.Close()
	result := map[string]workerDatabaseExtension{}
	for rows.Next() {
		var item workerDatabaseExtension
		if err := rows.Scan(&item.name, &item.available, &item.installed); err != nil {
			return nil, workerStoreFailure(err)
		}
		result[item.name] = item
	}
	return result, workerStoreFailure(rows.Err())
}

// workerExtensionNumbers 严格读取semver数值及预发布状态；原扩展范围均不接受预发布版本。
// 返回三段版本、是否预发布和解析错误；不接受不完整版本或超过JS安全整数的数字。
func workerExtensionNumbers(value string) ([3]uint64, bool, error) {
	var result [3]uint64
	match := workerExtensionVersion.FindStringSubmatch(value)
	if len(match) == 0 {
		return result, false, errors.New("invalid vector extension version")
	}
	for i := range result {
		if len(match[i+1]) > 1 && match[i+1][0] == '0' {
			return result, false, errors.New("invalid vector extension version")
		}
		number, err := strconv.ParseUint(match[i+1], 10, 64)
		if err != nil || number > 9007199254740991 {
			return result, false, errors.New("invalid vector extension version")
		}
		result[i] = number
	}
	return result, match[4] != "", nil
}

// workerExtensionSupported 保留原pgvector>=0.5<1和VectorChord>=0.3<2的闭开范围，不接受nightly/预发布。
func workerExtensionSupported(extension string, version [3]uint64, prerelease bool) bool {
	if prerelease {
		return false
	}
	if extension == "vchord" {
		return version[0] < 2 && (version[0] > 0 || version[1] >= 3)
	}
	return extension == "vector" && version[0] == 0 && version[1] >= 5
}

// prepareExtension 在ctx下执行原创建/升级策略；升级先去除两个向量索引，禁止不兼容版本或隐式降级。
func (s *workerDatabaseBootstrap) prepareExtension(ctx context.Context, item workerDatabaseExtension) error {
	available, prerelease, err := workerExtensionNumbers(item.available)
	if err != nil {
		return err
	}
	if available == [3]uint64{} && !prerelease {
		return errors.New("nightly vector extension is unsupported")
	}
	if !workerExtensionSupported(s.extension, available, prerelease) {
		return errors.New("available vector extension version is unsupported")
	}
	if item.installed == nil {
		if _, err := s.pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS "+pgx.Identifier{s.extension}.Sanitize()+" CASCADE"); err != nil {
			return workerStoreFailure(err)
		}
		if s.extension == "vchord" {
			var database string
			if err := s.pool.QueryRow(ctx, "SELECT current_database()").Scan(&database); err != nil {
				return workerStoreFailure(err)
			}
			if _, err := s.pool.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{database}.Sanitize()+" SET vchordrq.probes = 1"); err != nil {
				return workerStoreFailure(err)
			}
			if _, err := s.pool.Exec(ctx, "SET vchordrq.probes = 1"); err != nil {
				return workerStoreFailure(err)
			}
		}
		return nil
	}
	installed, installedPrerelease, err := workerExtensionNumbers(*item.installed)
	if err != nil {
		return err
	}
	if installed == [3]uint64{} && !installedPrerelease {
		return errors.New("nightly vector extension is unsupported")
	}
	comparison := 0
	for i := range available {
		if available[i] > installed[i] {
			comparison = 1
			break
		}
		if available[i] < installed[i] {
			comparison = -1
			break
		}
	}
	// 相同数值的稳定可用版晚于已安装预发布版，沿原semver升级规则处理。
	if comparison == 0 && installedPrerelease && !prerelease {
		comparison = 1
	}
	if comparison > 0 {
		for _, index := range []string{"clip_index", "face_index"} {
			if _, err := s.pool.Exec(ctx, "DROP INDEX IF EXISTS "+pgx.Identifier{index}.Sanitize()); err != nil {
				return workerStoreFailure(err)
			}
		}
		quotedVersion := "'" + strings.ReplaceAll(item.available, "'", "''") + "'"
		if _, err := s.pool.Exec(ctx, "ALTER EXTENSION "+pgx.Identifier{s.extension}.Sanitize()+" UPDATE TO "+quotedVersion); err != nil {
			return workerStoreFailure(err)
		}
		for _, index := range []string{"clip_index", "face_index"} {
			if err := s.reindex(ctx, index, 0); err != nil {
				return err
			}
		}
		return nil
	}
	if !workerExtensionSupported(s.extension, installed, installedPrerelease) {
		return errors.New("installed vector extension version is unsupported")
	}
	if comparison < 0 {
		return errors.New("vector extension downgrade is unsupported")
	}
	return nil
}

// workerVectorLists 保留原Math.clz32的整型截断和两个规模阈值，返回原索引聚类列表数。
func workerVectorLists(count float64) int {
	if count < 128000 {
		return 1
	}
	if count < 2048000 {
		return 1 << (32 - bits.LeadingZeros32(uint32(count/1000)))
	}
	return 1 << (33 - bits.LeadingZeros32(uint32(math.Sqrt(count))))
}

// workerVectorTable 只允许原两个固定索引名，不将外部配置作为SQL标识符使用。
func workerVectorTable(index string) string {
	if index == "clip_index" {
		return "smart_search"
	}
	return "face_search"
}

var workerVectorListPattern = regexp.MustCompile(`lists = \[([0-9]+)`)

// checkIndex 在ctx下检查原索引类型和VectorChord规模阈值；实际重建后登记与原相同的进程内探针。
func (s *workerDatabaseBootstrap) checkIndex(ctx context.Context, index string) error {
	var definition string
	err := s.pool.QueryRow(ctx, "SELECT indexdef FROM pg_indexes WHERE indexname=$1", index).Scan(&definition)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.reindex(ctx, index, 0)
	}
	if err != nil {
		return workerStoreFailure(err)
	}
	if s.extension == "vector" {
		if !strings.Contains(strings.ToLower(definition), "using hnsw") {
			return s.reindex(ctx, index, 0)
		}
		return nil
	}
	lists := 1
	if match := workerVectorListPattern.FindStringSubmatch(definition); len(match) > 1 {
		if parsed, err := strconv.Atoi(match[1]); err == nil {
			lists = parsed
		}
	}
	var count int64
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM "+workerVectorTable(index)).Scan(&count); err != nil {
		return workerStoreFailure(err)
	}
	target := workerVectorLists(float64(count))
	if !strings.Contains(strings.ToLower(definition), "using vchordrq") || (lists != target && lists != workerVectorLists(float64(count)*1.2)) {
		s.probes[index] = int(math.Ceil(float64(target) / 8))
		return s.reindex(ctx, index, target)
	}
	s.probes[index] = int(math.Ceil(float64(lists) / 8))
	return nil
}

// reindex 在ctx下保留原两个表的embedding转换、缺列清空和单事务重建；新库无表时不作假成功建表。
// lists为0时按原行数计算；调用者只传固定索引名，不能重建任意业务索引。
func (s *workerDatabaseBootstrap) reindex(ctx context.Context, index string, lists int) error {
	table := workerVectorTable(index)
	rows, err := s.pool.Query(ctx, "SELECT column_name FROM information_schema.columns WHERE table_name=$1", table)
	if err != nil {
		return workerStoreFailure(err)
	}
	hasColumns, embedding := false, false
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return workerStoreFailure(err)
		}
		hasColumns = true
		embedding = embedding || name == "embedding"
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return workerStoreFailure(err)
	}
	if !hasColumns {
		slog.Warn("Vector table absent before migrations", "table", table)
		return nil
	}
	var dimension int
	err = s.pool.QueryRow(ctx, `SELECT f.atttypmod FROM pg_attribute f JOIN pg_class c ON c.oid=f.attrelid WHERE c.relkind='r'::char AND f.attnum>0 AND c.relname=$1::text AND f.attname='embedding'::text`, table).Scan(&dimension)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return workerStoreFailure(err)
	}
	if dimension < 1 || dimension > 65536 {
		dimension = 512
	}
	if lists == 0 {
		var count int64
		if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
			return workerStoreFailure(err)
		}
		lists = workerVectorLists(float64(count))
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer tx.Rollback(context.Background())
	statements := []string{"DROP INDEX IF EXISTS " + index}
	if table == "smart_search" {
		statements = append(statements, "ALTER TABLE smart_search DROP CONSTRAINT IF EXISTS dim_size_constraint")
	}
	if !embedding {
		statements = append(statements, "TRUNCATE TABLE "+table, "ALTER TABLE "+table+" ADD COLUMN embedding real[] NOT NULL")
	}
	statements = append(statements, "ALTER TABLE "+table+" ALTER COLUMN embedding SET DATA TYPE real[]", fmt.Sprintf("ALTER TABLE %s ALTER COLUMN embedding SET DATA TYPE vector(%d)", table, dimension))
	query := fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s USING hnsw(embedding vector_cosine_ops) WITH(ef_construction=300,m=16)", index, table)
	if s.extension == "vchord" {
		query = fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s USING vchordrq(embedding vector_cosine_ops) WITH(options=$$residual_quantization = false\n[build.internal]\nlists = [%d]\nspherical_centroids = true\nbuild_threads = 4\nsampling_factor = 1024\n$$)", index, table, lists)
	}
	statements = append(statements, query)
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement); err != nil {
			return workerStoreFailure(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return workerStoreFailure(err)
	}
	s.vacuum(ctx, table, false)
	return nil
}

// vacuum 与原实现一样将失败降为警告；ctx属于本次bootstrap，记录done供返回前等待，不能遗留后台SQL。
func (s *workerDatabaseBootstrap) vacuum(ctx context.Context, table string, analyze bool) {
	done := make(chan struct{})
	s.vacuums = append(s.vacuums, done)
	go func() {
		defer close(done)
		query := "VACUUM "
		if analyze {
			query += "ANALYZE "
		}
		query += table
		if _, err := s.pool.Exec(ctx, query); err != nil {
			slog.Warn("Database vacuum failed; consider database shm_size", "table", table)
		}
	}()
}
