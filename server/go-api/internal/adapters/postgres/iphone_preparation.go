package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// IphonePreparationCounts 在 ctx 下读取 id 的原统计；数据库失败传播，不伪造零进度。
func (s *MediaStore) IphonePreparationCounts(ctx context.Context, id string) (domain.IphonePreparationCounts, error) {
	row, e := s.q.IphonePreparationCounts(ctx, &id)
	return domain.IphonePreparationCounts{Total: row.Total, Ready: row.Ready, Pending: row.Total - row.Ready}, e
}

// WithIphonePreparationLock 借用独立连接持有原单参数 852，执行 callback；ctx 取消可终止锁等待。
// 清理使用独立超时，解锁失败销毁连接，禁止把可能持锁的会话归还连接池。
func (s *MediaStore) WithIphonePreparationLock(ctx context.Context, callback func() error) (err error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(852)); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, e := conn.Exec(cleanup, "SELECT pg_advisory_unlock($1)", int64(852)); e != nil {
			_ = conn.Conn().Close(cleanup)
			err = errors.Join(err, e)
		}
	}()
	return callback()
}
