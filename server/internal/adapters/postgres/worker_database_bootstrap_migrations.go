package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerHistoricalMigrations 在200锁内调用一次性历史维护工具；凭据只经stdin传输，不进入命令行或日志。
// 构造不连接数据库；原迁移依赖通过显式打包提供，不能退回完整TypeScript worker。
type WorkerHistoricalMigrations struct {
	node, script string
	connection   workerMigrationConnection
}

// workerMigrationConnection 只序列化本次维护的连接parts，不提供URL或向调用方输出凭据。
type workerMigrationConnection struct {
	Host     string `json:"host"`
	Port     uint16 `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	Database string `json:"database"`
	SSL      bool   `json:"ssl"`
}

var _ ports.WorkerDatabaseMigrations = (*WorkerHistoricalMigrations)(nil)

// NewWorkerHistoricalMigrations 借用pool连接配置，node和script必须是镜像内绝对路径且可用。
// 目前原Go连接为无TLS；有TLS时拒绝以免维护连接悄悄降级，调用方应先补齐相同TLS配置。
func NewWorkerHistoricalMigrations(pool *pgxpool.Pool, node, script string) (*WorkerHistoricalMigrations, error) {
	if pool == nil || !filepath.IsAbs(node) || !filepath.IsAbs(script) {
		return nil, errors.New("historical migration tools require absolute paths")
	}
	if _, err := exec.LookPath(node); err != nil {
		return nil, errors.New("database migration Node executable unavailable")
	}
	if info, err := os.Stat(script); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("historical migration script unavailable")
	}
	connection := pool.Config().ConnConfig
	if connection.TLSConfig != nil {
		return nil, errors.New("historical migration TLS configuration not supported")
	}
	return &WorkerHistoricalMigrations{node: node, script: script, connection: workerMigrationConnection{
		Host: connection.Host, Port: connection.Port, Username: connection.User,
		Password: connection.Password, Database: connection.Database,
	}}, nil
}

// RunWorkerDatabaseMigrations 在ctx下执行原Migrator，返回本次实际新增迁移数；原账本缺项或工具失败均阻止启动。
func (s *WorkerHistoricalMigrations) RunWorkerDatabaseMigrations(ctx context.Context, extension string) (int, error) {
	var result struct {
		Migrations int `json:"migrations"`
	}
	if err := s.run(ctx, "migrate", extension, &result); err != nil {
		return 0, err
	}
	if result.Migrations < 0 {
		return 0, errors.New("invalid migration count")
	}
	return result.Migrations, nil
}

// CheckWorkerSchemaDrift 在ctx下调用原schemaFromDatabase/schemaDiff；只返回原警告，不修改schema。
func (s *WorkerHistoricalMigrations) CheckWorkerSchemaDrift(ctx context.Context, extension string) ([]string, error) {
	var result struct {
		Warnings []string `json:"warnings"`
	}
	if err := s.run(ctx, "drift", extension, &result); err != nil {
		return nil, err
	}
	return result.Warnings, nil
}

// run 为固定mode启动一次维护进程并等待退出；命令只含固定工具路径，stdout仅允许一份完整JSON结果。
// stderr借用进程诊断通道，stdin和数据库参数不拼接到任何shell语句；取消直接终止本次子进程。
func (s *WorkerHistoricalMigrations) run(ctx context.Context, mode, extension string, result any) error {
	if extension != "vector" && extension != "vchord" {
		return errors.New("unsupported migration vector extension")
	}
	input, err := json.Marshal(struct {
		Mode            string                    `json:"mode"`
		VectorExtension string                    `json:"vectorExtension"`
		Connection      workerMigrationConnection `json:"connection"`
	}{mode, extension, s.connection})
	if err != nil {
		return errors.New("database maintenance input failed")
	}
	command := exec.CommandContext(ctx, s.node, s.script)
	command.Stdin = bytes.NewReader(input)
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, os.Stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("historical database maintenance failed")
	}
	decoder := json.NewDecoder(&output)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return errors.New("invalid database maintenance result")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("unexpected database maintenance output")
	}
	return nil
}
