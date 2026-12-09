package ports

import "context"

// RawPairingStore 在 ctx 下按原事务锁与照片规则归组；返回空 ID 表示未变更，不删除媒体。
type RawPairingStore interface {
	AutoStackRawPair(ctx context.Context, assetID, ownerID string) (string, error)
}

// RawPairingText 复用与原 Node 同版 ICU 的小写与稳定路径排序；输入输出数量必须对应。
// ctx 取消须停止外部工具，排序下标是原输入的完整置换，不借用输入缓冲。
type RawPairingText interface {
	Lower(ctx context.Context, names []string) ([]string, error)
	SortedIndices(ctx context.Context, names []string) ([]int, error)
}
