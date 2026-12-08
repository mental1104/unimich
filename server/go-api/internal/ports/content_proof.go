package ports

import (
	"context"
	"io"
)

// ContentPossessionSources 只供持有证明读取内部候选，不能通过查询结果直接向客户端报告存在性。
type ContentPossessionSources interface {
	// PossessionSource 在 ctx 下打开完整文件候选，未找到返回 nil；调用方必须关闭成功返回的流。
	PossessionSource(ctx context.Context, sha256 []byte, size int64) (io.ReadCloser, error)
}
