package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// ContentCatalog 管理全局内容目录和版本事务；不自动迁移、启用功能或执行任何文件删除。
// pool 由进程持有；只有已完成文件验证的同步上传流程可以提交版本。
type ContentCatalog struct {
	pool      *pgxpool.Pool
	locks     *pgxpool.Pool
	ownsLocks bool
}

// NewContentCatalog 借用 pool 构造适配器，不启动后台作业或修改数据库。
func NewContentCatalog(pool *pgxpool.Pool) *ContentCatalog {
	return &ContentCatalog{pool: pool, locks: pool}
}

// NewUploadContentCatalog 为 API 指纹会话单独分配有界锁池；ctx 仅控制构造。
// pool 继续由调用者持有；锁等待不会占满业务事务连接。返回实例必须在请求结束后 Close。
func NewUploadContentCatalog(ctx context.Context, pool *pgxpool.Pool) (*ContentCatalog, error) {
	cfg := pool.Config()
	cfg.MaxConns = 4
	cfg.MinConns = 0
	cfg.MinIdleConns = 0
	locks, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &ContentCatalog{pool: pool, locks: locks, ownsLocks: true}, nil
}

// Close 只关闭本实例拥有的上传锁池，绝不关闭借用的业务连接池。
func (s *ContentCatalog) Close() {
	if s.ownsLocks {
		s.locks.Close()
	}
}

// ContentSession 持有单个指纹的会话锁，文件验证期间不打开数据库事务。
// 调用者必须串行使用并关闭它；不同指纹可以并发，Close 不能与其他方法并发。
type ContentSession struct {
	template   bool
	connection *pgxpool.Conn
	queries    *sqlcgen.Queries
	key        string
	evidence   domain.ContentEvidence
}

// Lock 在 ctx 的取消/超时范围内取得 evidence 对应的全局指纹锁，返回需 Close 的会话。
// evidence 由服务端生成；这里只验证键结构，不把调用者提交的摘要当成文件持有证明。
func (s *ContentCatalog) Lock(ctx context.Context, evidence domain.ContentEvidence) (*ContentSession, error) {
	if evidence.Version != domain.ContentFingerprintVersion || (evidence.Kind != "whole-file" && evidence.Kind != "image-body") || len(evidence.Fingerprint) < 64 || len(evidence.Fingerprint) > 256 {
		return nil, errors.New("Invalid content identity")
	}
	connection, err := s.locks.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	session := &ContentSession{connection: connection, queries: sqlcgen.New(connection), evidence: evidence,
		key: fmt.Sprintf("fork-content:%d:%s:%s", evidence.Version, evidence.Kind, evidence.Fingerprint)}
	if err = session.queries.AcquireContentLock(ctx, session.key); err != nil {
		// 锁请求被取消时不能假定服务器没有取得锁；直接关闭连接，绝不把可能持锁的连接还池。
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Conn().Close(cleanup)
		connection.Release()
		return nil, err
	}
	return session, nil
}

// Close 使用独立清理上下文释放会话锁；失败关闭连接，重复调用不再次释放。
func (s *ContentSession) Close() error {
	if s.connection == nil {
		return nil
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if s.template {
		unlocked, cause := s.queries.ReleaseContentTemplateLock(cleanup)
		if cause != nil || !unlocked {
			_ = s.connection.Conn().Close(cleanup)
			s.connection.Release()
			s.connection = nil
			return errors.New("Content template lock release failed")
		}
	}
	unlocked, err := s.queries.ReleaseContentLock(cleanup, s.key)
	if err == nil && !unlocked {
		err = errors.New("Content session lock was lost")
	}
	if err != nil {
		_ = s.connection.Conn().Close(cleanup)
	}
	s.connection.Release()
	s.connection = nil
	return err
}

// LockTemplate 在 ctx 下复用原模板锁，保护首次迁移的旧路径；不同新上传在没有旧副本时仍可并发。
func (s *ContentSession) LockTemplate(ctx context.Context) error {
	if s.connection == nil {
		return errors.New("Content session closed")
	}
	if s.template {
		return nil
	}
	if err := s.queries.AcquireContentTemplateLock(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.connection.Conn().Close(cleanup)
		s.connection.Release()
		s.connection = nil
		return err
	}
	s.template = true
	return nil
}

// Find 在 ctx 下读取当前指纹的全局候选；缺失返回 nil，deleting 对象仍返回以便调用方拒绝复用。
// 返回内部内容身份，不允许直接序列化为用户可见的资产或判重回执。
func (s *ContentSession) Find(ctx context.Context) (*domain.ContentObject, error) {
	if s.connection == nil {
		return nil, errors.New("Content session closed")
	}
	row, err := s.queries.FindContentObject(ctx, sqlcgen.FindContentObjectParams{FingerprintVersion: int32(s.evidence.Version), Kind: s.evidence.Kind, Fingerprint: s.evidence.Fingerprint})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return contentObject(row), nil
}

// contentObject 将目录行 row 转为不含数据库类型的内部只读结果。
func contentObject(row sqlcgen.ForkContentObject) *domain.ContentObject {
	return &domain.ContentObject{ID: row.ID, Path: row.Path, State: row.State,
		Evidence: domain.ContentEvidence{Version: int(row.FingerprintVersion), Kind: row.Kind, Format: row.Format, Fingerprint: row.Fingerprint, FileSHA256: row.FileSHA256, Size: row.ByteSize}}
}

// Publish 在 ctx 下登记已可靠写入且独立验证的 path；stored 为代表文件证据，必须属于本会话的本体。
// 不覆盖同指纹对象；磁盘写入先于此操作，失败留下的无引用文件由显式恢复流程处理。
func (s *ContentSession) Publish(ctx context.Context, path string, stored domain.ContentEvidence) (*domain.ContentObject, error) {
	if s.connection == nil || stored.Version != s.evidence.Version || stored.Kind != s.evidence.Kind || stored.Format != s.evidence.Format || stored.Fingerprint != s.evidence.Fingerprint || len(stored.FileSHA256) != 32 || stored.Size <= 0 || path == "" {
		return nil, errors.New("Invalid published content")
	}
	row, err := s.queries.CreateContentObject(ctx, sqlcgen.CreateContentObjectParams{FingerprintVersion: int32(stored.Version), Kind: stored.Kind, Format: stored.Format, Fingerprint: stored.Fingerprint, Path: path, FileSHA256: stored.FileSHA256, ByteSize: stored.Size})
	if err != nil {
		return nil, err
	}
	return contentObject(row), nil
}

// CommitVersion 在 ctx 下校验 input 的资产归属和预期版本后原子切换引用，返回新版本 ID。
// 调用方须先用实际代表文件验证 input.Evidence 的完整恢复；旧版本保留引用供原图/历史恢复。
// 内容行锁与回收互斥，资产行锁与同资产 COW 互斥；固定先资产后内容的取锁顺序。
func (s *ContentSession) CommitVersion(ctx context.Context, input domain.ContentVersionCommit) (string, error) {
	if s.connection == nil || input.ExpectedRevision < 0 || input.Evidence.Version != s.evidence.Version || input.Evidence.Kind != s.evidence.Kind || input.Evidence.Fingerprint != s.evidence.Fingerprint || len(input.Evidence.FileSHA1) != 20 || len(input.Evidence.FileSHA256) != 32 || input.Evidence.Size <= 0 || input.Evidence.Kind == "image-body" && len(input.Evidence.Recovery) == 0 {
		return "", errors.New("Invalid content version")
	}
	tx, err := s.connection.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer rollbackContent(tx)
	q := s.queries.WithTx(tx)
	if _, err = q.LockContentAsset(ctx, sqlcgen.LockContentAssetParams{ID: input.AssetID, OwnerId: input.UserID}); err != nil {
		return "", err
	}
	object, err := q.FindContentObject(ctx, sqlcgen.FindContentObjectParams{FingerprintVersion: int32(s.evidence.Version), Kind: s.evidence.Kind, Fingerprint: s.evidence.Fingerprint})
	if err != nil {
		return "", err
	}
	if object.ID != input.ContentID {
		return "", errors.New("Content identity mismatch")
	}
	if _, err = q.LockReadyContent(ctx, input.ContentID); err != nil {
		return "", err
	}
	previous, err := q.CurrentContentVersion(ctx, input.AssetID)
	revision := previous.Revision
	if errors.Is(err, pgx.ErrNoRows) {
		revision, err = 0, nil
	}
	if err != nil {
		return "", err
	}
	// 提交成功但响应丢失时，相同预期版本及完整证据重放返回原版本，不重复增加引用。
	if revision == input.ExpectedRevision+1 && previous.ContentId == input.ContentID && bytes.Equal(previous.FileSHA1, input.Evidence.FileSHA1) && bytes.Equal(previous.FileSHA256, input.Evidence.FileSHA256) && previous.FileSize == input.Evidence.Size && bytes.Equal(previous.Recovery, input.Evidence.Recovery) {
		return previous.ID, nil
	}
	if revision != input.ExpectedRevision {
		return "", errors.New("Content version conflict")
	}
	if err = q.RetainPreviousContentVersion(ctx, input.AssetID); err != nil {
		return "", err
	}
	id, err := q.InsertContentVersion(ctx, sqlcgen.InsertContentVersionParams{AssetId: input.AssetID, ContentId: input.ContentID, Revision: revision + 1, FileSHA1: input.Evidence.FileSHA1, FileSHA256: input.Evidence.FileSHA256, FileSize: input.Evidence.Size, Recovery: input.Evidence.Recovery})
	if err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return id, nil
}

// rollbackContent 为 tx 提供与 HTTP 取消独立的有限回滚，避免池连接遗留事务。
func rollbackContent(tx pgx.Tx) {
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(cleanup)
}

// BeginCollection 在 ctx 下将本会话无引用对象标记为 deleting；存在任何保留版本即拒绝。
// 返回的路径只供受控文件回收器使用；磁盘删除成功后才能调用 FinishCollection。
func (s *ContentSession) BeginCollection(ctx context.Context, id string) (string, error) {
	if s.connection == nil {
		return "", errors.New("Content session closed")
	}
	object, err := s.Find(ctx)
	if err != nil {
		return "", err
	}
	if object == nil || object.ID != id {
		return "", errors.New("Content identity mismatch")
	}
	// 上次已标记但磁盘清理中断时继续同一路径，不退回 ready，也不解除其他内容的引用。
	if object.State == "deleting" {
		return object.Path, nil
	}
	return s.queries.BeginContentCollection(ctx, id)
}

// FinishCollection 在 ctx 下删除 id 的 deleting 目录行，调用者必须已确认物理文件删除成功。
// 不负责删除文件；新增版本被状态与外键双重阻止。
func (s *ContentSession) FinishCollection(ctx context.Context, id string) error {
	if s.connection == nil {
		return errors.New("Content session closed")
	}
	object, err := s.Find(ctx)
	if err != nil {
		return err
	}
	if object == nil {
		return nil
	}
	if object.ID != id {
		return errors.New("Content identity mismatch")
	}
	count, err := s.queries.FinishContentCollection(ctx, id)
	if err == nil && count != 1 {
		return errors.New("Content collection conflict")
	}
	return err
}
