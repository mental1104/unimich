package backup

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// FutoDump 借用原安装连接配置、日常输出端口和媒体路径，不持有迁移/恢复锁，也不打印连接凭据。
type FutoDump struct {
	config   *pgx.ConnConfig
	files    ports.FutoDatabaseDumpFiles
	location string
}

// NewFutoDump 复制 config 并注入 files/location；构造时不读写数据库、备份文件或目录。
func NewFutoDump(config *pgx.ConnConfig, files ports.FutoDatabaseDumpFiles, location string) *FutoDump {
	return &FutoDump{config: config.Copy(), files: files, location: location}
}

// Dump 在 ctx 下调用原版本 pg_dump，再以原 pigz --rsyncable 流式压缩、关闭并原子发布。
// 返回原日常绝对路径；所有失败回收本次 .tmp，密码只传进程环境，SQL/stdout 不进入诊断。
func (s *FutoDump) Dump(ctx context.Context) (string, error) {
	conn, e := pgx.ConnectConfig(ctx, s.config.Copy())
	if e != nil {
		return "", e
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Close(cleanup)
	}()
	// 仅复用已验证的原客户端选择和密码环境，不获取 621 恢复锁，也不执行数据库恢复。
	launcher := &postgresRestoreOperation{parent: &PostgresRestore{config: s.config}, conn: conn, queries: sqlcgen.New(conn)}
	bin, args, version, e := launcher.postgresLaunch(ctx, "pg_dump", false)
	if e != nil {
		return "", e
	}
	name := "immich-db-backup-" + time.Now().Format("20060102T150405") + "-v3.4.2-pg" + strings.Fields(version)[0] + ".sql.gz"
	file, e := s.files.CreateDatabaseDump(ctx, name)
	if e != nil {
		return "", e
	}
	complete := false
	defer func() {
		if !complete {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.files.DiscardDatabaseDump(cleanup, name)
		}
	}()
	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	parallelism := runtime.NumCPU() * 3 / 4
	if parallelism < 1 {
		parallelism = 1
	}
	if parallelism > 32 {
		parallelism = 32
	}
	compression := exec.CommandContext(processCtx, "/usr/bin/pigz", "--rsyncable", "--processes", strconv.Itoa(parallelism))
	compression.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "LANG=C"}
	compression.Stdout = file
	compressionError := &boundedErrorBuffer{}
	compression.Stderr = compressionError
	input, e := compression.StdinPipe()
	if e != nil {
		_ = file.Close()
		return "", e
	}
	if e = compression.Start(); e != nil {
		_ = input.Close()
		_ = file.Close()
		return "", commandError("pigz", e, compressionError)
	}
	command := exec.CommandContext(processCtx, bin, args...)
	command.Env = launcher.environment()
	command.Stdout = input
	stderr := &boundedErrorBuffer{}
	command.Stderr = stderr
	e = command.Run()
	_ = input.Close()
	// 导出失败终止仍在等待输入的压缩器；两端真正退出后关闭文件，失败不发布半份备份。
	if e != nil {
		cancel()
	}
	compressed := compression.Wait()
	closed := file.Close()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e != nil {
		return "", commandError(bin, e, stderr)
	}
	if compressed != nil {
		return "", commandError("pigz", compressed, compressionError)
	}
	if closed != nil {
		return "", closed
	}
	if e = s.files.PublishDatabaseDump(ctx, name); e != nil {
		return "", e
	}
	complete = true
	return filepath.Join(s.location, "backups", name), nil
}

// Cleanup 在 ctx 下读取实际日常/失败名称；keepLast 按原 JS slice 截断/负数/越界规则处理，不误删上传或恢复点。
func (s *FutoDump) Cleanup(ctx context.Context, keepLast float64) error {
	names, e := s.files.DatabaseDumpNames(ctx)
	if e != nil {
		return e
	}
	routine, failed := []string{}, []string{}
	for _, name := range names {
		if domain.RoutineBackupName(name) {
			routine = append(routine, name)
		}
		if domain.FailedBackupName(name) {
			failed = append(failed, name)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(routine)))
	start := math.Trunc(keepLast)
	if math.IsNaN(start) {
		start = 0
	}
	if start < 0 {
		start = float64(len(routine)) + start
	}
	if start < 0 {
		start = 0
	}
	if start > float64(len(routine)) {
		start = float64(len(routine))
	}
	remove := append(routine[int(start):], failed...)
	return s.files.DeleteDatabaseDumpFiles(ctx, remove)
}
