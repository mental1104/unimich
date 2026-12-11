package content

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
)

// Collector 只回收全局不可变目录中已无保留版本引用的对象，不访问历史原片。
type Collector struct {
	catalog *postgres.ContentCatalog
	files   *storage.ContentFiles
}

func NewCollector(catalog *postgres.ContentCatalog, files *storage.ContentFiles) *Collector {
	return &Collector{catalog, files}
}

// Collect 有界处理候选；共用上传指纹锁，标记deleting后才删文件，失败保留可恢复状态。
func (s *Collector) Collect(ctx context.Context, limit int) error {
	objects, err := s.catalog.UnreferencedObjects(ctx, limit)
	if err != nil {
		return err
	}
	for _, object := range objects {
		lease, err := s.catalog.Lock(ctx, object.Evidence)
		if err != nil {
			return err
		}
		err = func() error {
			current, err := lease.Find(ctx)
			if err != nil {
				return err
			}
			if current == nil || current.ID != object.ID {
				return nil
			}
			path, err := lease.BeginCollection(ctx, object.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if path != current.Path {
				return errors.New("Content collection path mismatch")
			}
			current.State = "deleting"
			if err = s.files.RemoveCollected(ctx, *current); err != nil {
				return err
			}
			return lease.FinishCollection(ctx, current.ID)
		}()
		closed := lease.Close()
		if err != nil {
			return err
		}
		if closed != nil {
			return closed
		}
	}
	return nil
}
