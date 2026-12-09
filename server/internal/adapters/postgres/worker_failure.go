package postgres

import (
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
)

// workerStoreError 保留 Node pg 的 message 作为任务失败文本，同时通过 Unwrap 保留真实 SQLSTATE 根因。
type workerStoreError struct{ cause *pgconn.PgError }

// Error 不在原 failedReason/任务账本中添加 Go 驱动额外的 ERROR/SQLSTATE 包装。
func (e *workerStoreError) Error() string { return e.cause.Message }

// Unwrap 保留数据库分类与根因诊断能力，不把已规范化错误变成不可恢复业务错误。
func (e *workerStoreError) Unwrap() error { return e.cause }

// workerStoreFailure 只规范化真实 PostgreSQL 服务端错误；取消、网络及业务错误保持原身份。
func workerStoreFailure(err error) error {
	if err == nil {
		return nil
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return &workerStoreError{cause: pg}
	}
	return err
}
