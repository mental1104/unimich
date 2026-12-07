package backup

import (
	"compress/gzip"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed restore-migrations.json
var migrationManifest []byte

// PostgresRestore 借用原数据库配置和 backups 文件端口，以真实 PostgreSQL 客户端执行恢复，不启动 Node。
type PostgresRestore struct {
	config   *pgx.ConnConfig
	files    ports.DatabaseRestoreFiles
	location string
}

// NewPostgresRestore 复制 config 的连接参数，files/location 指向同一媒体根；构造时不连接、读写或记录凭据。
func NewPostgresRestore(config *pgx.ConnConfig, files ports.DatabaseRestoreFiles, location string) *PostgresRestore {
	return &PostgresRestore{config: config.Copy(), files: files, location: location}
}

// postgresRestoreOperation 拥有独立维护锁连接；SQL 终止旧 API 连接时排除此 PID，避免把自身互斥锁释放。
type postgresRestoreOperation struct {
	parent      *PostgresRestore
	conn        *pgx.Conn
	queries     *sqlcgen.Queries
	coordinator *pgx.Conn
	version     string
}

// AcquireRestore 随 ctx 获取原 621 advisory lock；未获锁立即关闭连接，不伪造恢复受理或并发执行。
func (s *PostgresRestore) AcquireRestore(ctx context.Context) (ports.RestoreOperation, bool, error) {
	// 普通恢复保留原目标库621锁；目录库连接不可用时仍允许普通恢复，集群恢复稍后安全拒绝。
	coordinatorConfig := s.config.Copy()
	coordinatorConfig.Database = "postgres"
	coordinator, coordinatorErr := pgx.ConnectConfig(ctx, coordinatorConfig)
	if coordinatorErr == nil {
		locked, lockErr := sqlcgen.New(coordinator).RestoreTryCoordinatorLock(ctx, s.config.Database)
		if lockErr != nil || !locked {
			_ = coordinator.Close(ctx)
			return nil, false, lockErr
		}
	} else if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	keepCoordinator := false
	defer func() {
		if coordinator != nil && !keepCoordinator {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = coordinator.Close(cleanup)
		}
	}()
	conn, e := pgx.ConnectConfig(ctx, s.config.Copy())
	if e != nil {
		return nil, false, e
	}
	queries := sqlcgen.New(conn)
	acquired, e := queries.RestoreTryLock(ctx)
	if e != nil || !acquired {
		_ = conn.Close(ctx)
		return nil, false, e
	}
	keepCoordinator = true
	return &postgresRestoreOperation{parent: s, conn: conn, queries: queries, coordinator: coordinator}, true, nil
}

// Close 释放本操作独占连接及原维护锁；即使业务 ctx 已取消，也使用有限独立超时完成回收。
func (s *postgresRestoreOperation) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var result error
	if s.conn != nil {
		_ = s.queries.RestoreUnlock(ctx)
		result = s.conn.Close(ctx)
	}
	if s.coordinator != nil {
		result = errors.Join(result, s.coordinator.Close(ctx))
	}
	return result
}

// postgresLaunch 返回实际 server_version 对应的原客户端路径/参数；password 只在子进程环境中传递。
func (s *postgresRestoreOperation) postgresLaunch(ctx context.Context, bin string, single bool) (string, []string, string, error) {
	version := s.version
	if version == "" {
		var e error
		version, e = s.queries.RestorePostgresVersion(ctx)
		if e != nil {
			return "", nil, "", e
		}
		s.version = version
	}
	major, e := strconv.Atoi(strings.Split(version, ".")[0])
	if e != nil || major < 14 || major > 18 {
		return "", nil, "", fmt.Errorf("Unsupported PostgreSQL version: %s", version)
	}
	cfg := s.parent.config
	args := []string{"--username", cfg.User, "--host", cfg.Host, "--port", strconv.Itoa(int(cfg.Port))}
	if bin == "psql" {
		args = append(args, "--dbname")
	}
	args = append(args, cfg.Database)
	if bin == "pg_dump" {
		args = append(args, "--clean", "--if-exists")
	} else {
		if single {
			args = append(args, "--single-transaction", "--set", "ON_ERROR_STOP=on")
		}
		args = append(args, "--echo-all", "--output=/dev/null")
	}
	return fmt.Sprintf("/usr/lib/postgresql/%d/bin/%s", major, bin), args, version, nil
}

// environment 只给 pg_dump/psql 传必需的运行参数，避免把整份服务环境或密码拼进命令行/诊断。
func (s *postgresRestoreOperation) environment() []string {
	return []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + s.parent.config.Password, "PGSSLMODE=disable", "LC_ALL=C", "LANG=C"}
}

// createRestorePoint 随 ctx 流式生成当前数据库的 gzip 恢复点；失败清理精确 .tmp，完整写完才发布。
func (s *postgresRestoreOperation) createRestorePoint(ctx context.Context) (string, error) {
	bin, args, version, e := s.postgresLaunch(ctx, "pg_dump", false)
	if e != nil {
		return "", e
	}
	name := "restore-point-immich-db-backup-" + time.Now().Format("20060102T150405") + "-v3.4.2-pg" + strings.Fields(version)[0] + ".sql.gz"
	file, e := s.parent.files.CreateRestorePoint(ctx, name)
	if e != nil {
		return "", e
	}
	complete := false
	defer func() {
		if !complete {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.parent.files.DiscardRestorePoint(cleanup, name)
		}
	}()
	compression := gzip.NewWriter(file)
	command := exec.CommandContext(ctx, bin, args...)
	command.Env = s.environment()
	command.Stdout = compression
	stderr := &boundedErrorBuffer{}
	command.Stderr = stderr
	e = command.Run()
	compressionErr := compression.Close()
	fileErr := file.Close()
	if e != nil {
		return "", commandError(bin, e, stderr)
	}
	if compressionErr != nil {
		return "", compressionErr
	}
	if fileErr != nil {
		return "", fileErr
	}
	if e = s.parent.files.PublishRestorePoint(ctx, name); e != nil {
		return "", e
	}
	complete = true
	return name, nil
}

// legacyClusterDump 对原 -v版本- 命名保留 <=2.4.x 的集群导出模式；无法解析的版本保持普通单事务恢复。
func legacyClusterDump(name string) bool {
	match := regexp.MustCompile(`-v(.*)-`).FindStringSubmatch(name)
	if len(match) < 2 {
		return false
	}
	version := strings.SplitN(strings.TrimPrefix(match[1], "v"), "+", 2)[0]
	parts := strings.Split(version, ".")
	if len(parts) != 3 || strings.Contains(version, "-") {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 1 && part[0] == '0' {
			return false
		}
		if _, e := strconv.ParseUint(part, 10, 53); e != nil {
			return false
		}
	}
	major, e := strconv.Atoi(parts[0])
	if e != nil {
		return false
	}
	minor, e := strconv.Atoi(parts[1])
	return e == nil && (major < 2 || major == 2 && minor <= 4)
}

// sqlPrefix 终止旧业务连接并重建 public；保留本操作锁 PID，集群旧导出则按源切换 postgres 数据库。
func (s *postgresRestoreOperation) sqlPrefix(cluster bool) string {
	if cluster {
		return "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid();\n\\c postgres\n"
	}
	prefix := fmt.Sprintf("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND pid<>%d;\n", s.conn.PgConn().PID())
	owner := pgx.Identifier{s.parent.config.User}.Sanitize()
	return prefix + "DROP SCHEMA public CASCADE;\nCREATE SCHEMA public;\nGRANT ALL ON SCHEMA public TO " + owner + ";\nGRANT ALL ON SCHEMA public TO public;\n"
}

// input 随 ctx 打开精确 name，gzip 输入的 CRC/解压错误必须传播给 psql 取消路径，不能作为普通 EOF 提交空库。
func (s *postgresRestoreOperation) input(ctx context.Context, name string) (io.Reader, func(), error) {
	file, _, e := s.parent.files.OpenBackup(ctx, name)
	if e != nil {
		return nil, nil, e
	}
	if strings.HasSuffix(name, ".gz") {
		compression, e := gzip.NewReader(file)
		if e != nil {
			file.Close()
			return nil, nil, e
		}
		return compression, func() { compression.Close(); file.Close() }, nil
	}
	return file, func() { file.Close() }, nil
}

// runSQL 用真实 psql 消费 input，modern=true 保留单事务/错误即退出；任何读取/解压失败先终止进程再关闭 stdin。
// progress 仅接收 task 和数值，不保存 stdout 的 SQL；ctx 取消会终止子进程和所有复制/采样 goroutine。
func (s *postgresRestoreOperation) runSQL(ctx context.Context, input io.Reader, modern bool, task string, progress func(string, float64)) error {
	bin, args, _, e := s.postgresLaunch(ctx, "psql", modern)
	if e != nil {
		return e
	}
	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	command := exec.CommandContext(processCtx, bin, args...)
	command.Env = s.environment()
	tap := newSQLProgress(input)
	command.Stdout = tap
	stderr := &boundedErrorBuffer{}
	command.Stderr = stderr
	stdin, e := command.StdinPipe()
	if e != nil {
		return e
	}
	if e = command.Start(); e != nil {
		stdin.Close()
		return commandError(bin, e, stderr)
	}
	copied := make(chan error, 1)
	// 复制方拥有 stdin 的关闭；失败先 kill，防止 --single-transaction 在截断输入 EOF 时提交。
	go func() {
		_, copyErr := io.Copy(stdin, tap.reader())
		if copyErr != nil {
			cancel()
		}
		_ = stdin.Close()
		copied <- copyErr
	}()
	stop, done := make(chan struct{}), make(chan struct{})
	// 采样方只读取计数，返回前先停止并等待，防止旧 restore 分数覆盖 migrations/rollback 后继阶段。
	go func() {
		defer close(done)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-processCtx.Done():
				return
			case <-ticker.C:
				progress(task, tap.fraction())
			}
		}
	}()
	commandErr := command.Wait()
	copyErr := <-copied
	close(stop)
	<-done
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if copyErr != nil {
		if errors.Is(copyErr, syscall.EPIPE) && commandErr != nil {
			return commandError(bin, commandErr, stderr)
		}
		// 原 Node gunzip 把 CRC 失败表述为 incorrect data check，保持维护私有错误正文。
		if errors.Is(copyErr, gzip.ErrChecksum) {
			return errors.New("incorrect data check")
		}
		return copyErr
	}
	if commandErr != nil {
		return commandError(bin, commandErr, stderr)
	}
	progress(task, tap.fraction())
	return nil
}

// validateRestoredSchema 在ctx下执行原主应用pending迁移，再验证管理员和独立API健康；迁移失败交给恢复点回滚。
func (s *postgresRestoreOperation) validateRestoredSchema(ctx context.Context) error {
	if e := runNativeMigrations(ctx, s.conn); e != nil {
		return e
	}
	hasAdmin, e := s.queries.HasAdmin(ctx)
	if e != nil {
		return e
	}
	if !hasAdmin {
		return errors.New("Server health check failed, no admin exists.")
	}
	return checkRestoredAPI(ctx)
}

// Restore 随 ctx 按原顺序检查文件、创建恢复点、真实 psql 恢复、账本/管理员/独立 API 健康检查；后置校验失败执行真实恢复点回滚。
// progress 的阶段名沿用 backup/restore/migrations/rollback；现代 SQL 执行失败由单事务回滚，不能把非零退出当成功。
func (s *postgresRestoreOperation) Restore(ctx context.Context, name string, progress func(string, float64)) error {
	if !domain.ValidBackupName(name) {
		return errors.New("Invalid backup file format!")
	}
	file, _, e := s.parent.files.OpenBackup(ctx, name)
	if e != nil {
		return fmt.Errorf("ENOENT: no such file or directory, stat '%s'", filepath.Join(s.parent.location, "backups", name))
	}
	file.Close()
	cluster := legacyClusterDump(name)
	// 旧集群导出必须能在目标库被删除期间持锁；无目录库权限时在任何写入前失败。
	if cluster && s.coordinator == nil {
		return errors.New("Legacy cluster database restore requires access to the postgres database")
	}
	if _, _, _, e = s.postgresLaunch(ctx, "psql", !legacyClusterDump(name)); e != nil {
		return e
	}
	progress("backup", 0.05)
	point, e := s.createRestorePoint(ctx)
	if e != nil {
		return e
	}
	input, closeInput, e := s.input(ctx, name)
	if e != nil {
		return e
	}
	if cluster {
		// 目录库锁仍然持有；释放目标库连接，避免其阻止pg_dumpall中的DROP DATABASE。
		if e = s.conn.Close(ctx); e != nil {
			closeInput()
			return e
		}
		s.conn, s.queries = nil, nil
	}
	combined := io.MultiReader(strings.NewReader(s.sqlPrefix(cluster)), input)
	e = s.runSQL(ctx, newOwnerReader(combined, pgx.Identifier{s.parent.config.User}.Sanitize()), !cluster, "restore", progress)
	closeInput()
	if e != nil {
		return e
	}
	if cluster {
		// psql退出后重连新目标库并重新获取原621锁，再执行迁移、健康检查及可能的恢复点回滚。
		s.conn, e = pgx.ConnectConfig(ctx, s.parent.config.Copy())
		if e != nil {
			return e
		}
		s.queries = sqlcgen.New(s.conn)
		locked, lockErr := s.queries.RestoreTryLock(ctx)
		if lockErr != nil {
			return lockErr
		}
		if !locked {
			return errors.New("Restored database maintenance lock unavailable")
		}
	}
	progress("migrations", 0.9)
	e = s.validateRestoredSchema(ctx)
	if e == nil {
		return nil
	}
	validationErr := e
	progress("rollback", 0)
	rollback, closeRollback, e := s.input(ctx, point)
	if e != nil {
		return fmt.Errorf("Restore validation failed; rollback input failed: %w", e)
	}
	defer closeRollback()
	if e = s.runSQL(ctx, io.MultiReader(strings.NewReader(s.sqlPrefix(false)), rollback), true, "rollback", progress); e != nil {
		return fmt.Errorf("Restore validation failed; rollback failed: %w", e)
	}
	return validationErr
}
