package backup

import (
	"context"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// UnsupportedWorkerPostgresError 保留原唯一转为JobStatus.Failed的版本错误，其他失败不能被吞成failed。
type UnsupportedWorkerPostgresError struct{ Version string }

// Error 返回原固定版本诊断；Version只来自服务器SHOW，不包含连接凭据。
func (e *UnsupportedWorkerPostgresError) Error() string {
	return "Unsupported PostgreSQL version: " + e.Version
}

// UnsupportedWorkerPostgres 供应用识别原错误类型，不耦合进程适配包。
func (e *UnsupportedWorkerPostgresError) UnsupportedWorkerPostgres() bool { return true }

// workerPostgresCoerce 保留node-semver默认coerce的左侧数字边界与每段16位长度，不接受前导零或超安全整数。
var workerPostgresCoerce = regexp.MustCompile(`(^|[^0-9])([0-9]{1,16})(?:\.([0-9]{1,16}))?(?:\.([0-9]{1,16}))?($|[^0-9])`)

// BuildWorkerDatabaseBackupLaunch 根据connection/version构造原pg_dump参数；不连接数据库或启动程序。
// URL只去除uselibpqcompat并保留其他原查询参数；URL密码沿WHATWG URL.password保持百分号编码，不额外修复原行为。
func BuildWorkerDatabaseBackupLaunch(connection ports.WorkerDatabaseBackupConnection, version string) (ports.WorkerDatabaseBackupCommands, error) {
	match := workerPostgresCoerce.FindStringSubmatch(version)
	major := 0
	if len(match) > 0 {
		valid := true
		for _, part := range match[2:5] {
			if part == "" {
				continue
			}
			n, err := strconv.ParseUint(part, 10, 64)
			if err != nil || n > 9007199254740991 || len(part) > 1 && part[0] == '0' {
				valid = false
			}
		}
		if valid {
			major, _ = strconv.Atoi(match[2])
		}
	}
	if major < 14 || major >= 19 {
		return ports.WorkerDatabaseBackupCommands{}, &UnsupportedWorkerPostgresError{version}
	}
	args := []string{}
	username, password := connection.Username, connection.Password
	if connection.URL != "" {
		raw := connection.URL
		parsed, err := url.Parse(raw)
		if err == nil && parsed.Scheme != "" {
			query := strings.Split(parsed.RawQuery, "&")
			keep := make([]string, 0, len(query))
			userQuery := ""
			for _, item := range query {
				key, value, _ := strings.Cut(item, "=")
				key, _ = url.QueryUnescape(key)
				if key == "uselibpqcompat" {
					continue
				}
				if key == "user" && userQuery == "" {
					userQuery, _ = url.QueryUnescape(value)
				}
				keep = append(keep, item)
			}
			parsed.RawQuery = strings.Join(keep, "&")
			raw = parsed.String()
			username, password = "", ""
			if parsed.User != nil {
				userinfo := parsed.User.String()
				username, password, _ = strings.Cut(userinfo, ":")
			}
			if username == "" {
				username = userQuery
			}
			if username == "" {
				username = "postgres"
			}
		} else {
			username, password = "postgres", ""
		}
		args = append(args, raw)
	} else {
		args = append(args, "--username", username, "--host", connection.Host, "--port", strconv.Itoa(int(connection.Port)), connection.Database)
	}
	args = append(args, "--clean", "--if-exists")
	return ports.WorkerDatabaseBackupCommands{Binary: fmt.Sprintf("/usr/lib/postgresql/%d/bin/pg_dump", major), Arguments: args, Username: username, Password: password, Version: version, Major: major}, nil
}

// WorkerDatabaseDump 使用原连接参数、版本查询和媒体根执行一次真实pg_dump，不获取每任务锁或执行恢复。
type WorkerDatabaseDump struct {
	connection  ports.WorkerDatabaseBackupConnection
	version     ports.WorkerDatabaseBackupVersion
	files       ports.WorkerDatabaseBackupFiles
	location    string
	clock       ports.WorkerDatabaseBackupClock
	lookPath    func(string) (string, error)
	parallelism func() int
}

// NewWorkerDatabaseDump 借用version/files/clock，保存原connection与location；构造时不访问文件或数据库。
func NewWorkerDatabaseDump(connection ports.WorkerDatabaseBackupConnection, version ports.WorkerDatabaseBackupVersion, files ports.WorkerDatabaseBackupFiles, location string, clock ports.WorkerDatabaseBackupClock) *WorkerDatabaseDump {
	if clock == nil {
		clock = time.Now
	}
	return &WorkerDatabaseDump{connection: connection, version: version, files: files, location: location, clock: clock, lookPath: exec.LookPath, parallelism: workerBackupParallelism}
}

// CompressionCommand 只选择当前PATH中的pigz或gzip，保留原rsyncable和floor(0.75*affinity)的1..32进程边界。
func (s *WorkerDatabaseDump) CompressionCommand() (string, []string) {
	if _, err := s.lookPath("pigz"); err == nil {
		processes := s.parallelism() * 3 / 4
		if processes < 1 {
			processes = 1
		}
		if processes > 32 {
			processes = 32
		}
		return "pigz", []string{"--rsyncable", "--processes", strconv.Itoa(processes)}
	}
	return "gzip", []string{"--rsyncable"}
}

// RunWorkerDatabaseBackup 在ctx下先读取实际服务器版本再选择工具，沿原本地时间/旧持久化前缀命名。
// 两个子进程以真实OS管道串联，任一失败/取消杀停并等待两端退出；临时流fsync关闭后才原子发布。
func (s *WorkerDatabaseDump) RunWorkerDatabaseBackup(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	version, err := s.version.WorkerDatabaseBackupVersion(ctx)
	if err != nil {
		return "", err
	}
	launch, err := BuildWorkerDatabaseBackupLaunch(s.connection, version)
	if err != nil {
		return "", err
	}
	name := "immich-db-backup-" + s.clock().Format("20060102T150405") + "-v3.4.2-pg" + strings.SplitN(version, " ", 2)[0] + ".sql.gz"
	command, args := s.CompressionCommand()
	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	complete := false
	defer func() {
		if !complete {
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			_ = s.files.DiscardDatabaseDump(cleanup, name)
		}
	}()
	dumpRead, dumpWrite, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer dumpRead.Close()
	defer dumpWrite.Close()
	gzipRead, gzipWrite, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer gzipRead.Close()
	defer gzipWrite.Close()
	dump := exec.CommandContext(processCtx, launch.Binary, launch.Arguments...)
	dump.Env = []string{"PATH=" + os.Getenv("PATH"), "PGPASSWORD=" + launch.Password}
	dump.Stdout = dumpWrite
	dumpError := &boundedErrorBuffer{}
	dump.Stderr = dumpError
	compression := exec.CommandContext(processCtx, command, args...)
	compression.Stdin = dumpRead
	compression.Stdout = gzipWrite
	compressionError := &boundedErrorBuffer{}
	compression.Stderr = compressionError
	if err := dump.Start(); err != nil {
		return "", err
	}
	_ = dumpWrite.Close()
	if err := compression.Start(); err != nil {
		cancel()
		_ = dump.Wait()
		return "", err
	}
	_ = dumpRead.Close()
	_ = gzipWrite.Close()
	type result struct {
		binary string
		err    error
		stderr *boundedErrorBuffer
	}
	done := make(chan result, 2)
	// 每端独立等待；失败立即取消另一端，避免压缩器提前退出后dump阻塞在管道。
	go func() {
		err := dump.Wait()
		if err != nil {
			cancel()
		}
		done <- result{launch.Binary, err, dumpError}
	}()
	go func() {
		err := compression.Wait()
		if err != nil {
			cancel()
		}
		done <- result{command, err, compressionError}
	}()
	file, openErr := s.files.CreateWorkerDatabaseDump(ctx, name)
	var copyErr, closeErr error
	if openErr == nil {
		_, copyErr = io.Copy(file, gzipRead)
		if copyErr != nil {
			cancel()
		}
		closeErr = file.Close()
	} else {
		cancel()
	}
	first, second := <-done, <-done
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if openErr != nil {
		return "", openErr
	}
	if copyErr != nil {
		return "", copyErr
	}
	if first.err != nil {
		return "", commandError(first.binary, first.err, first.stderr)
	}
	if second.err != nil {
		return "", commandError(second.binary, second.err, second.stderr)
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := s.files.PublishDatabaseDump(ctx, name); err != nil {
		return "", err
	}
	complete = true
	return filepath.Join(s.location, "backups", name), nil
}

var _ ports.WorkerDatabaseBackupRunner = (*WorkerDatabaseDump)(nil)
var _ error = (*UnsupportedWorkerPostgresError)(nil)
