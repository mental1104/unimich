package postgres

import (
	"context"
	"encoding/json"
)

// ReadWorkerVersionState 读取 ctx 下原键，缺失返回 nil；SQL 错误保持原 Node message。
func (s *IdentityStore) ReadWorkerVersionState(ctx context.Context) (json.RawMessage, error) {
	raw, err := s.ServerMetadata(ctx, "version-check-state")
	return raw, workerStoreFailure(err)
}

// SaveWorkerVersionState 独立提交 value 的覆盖保存，失败不发送后续通知；不清理其他元数据。
func (s *IdentityStore) SaveWorkerVersionState(ctx context.Context, value json.RawMessage) error {
	return workerStoreFailure(s.queries.SaveWorkerVersionState(ctx, value))
}
