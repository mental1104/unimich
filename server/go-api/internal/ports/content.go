package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// ContentPathStore 仅解析服务端已经鉴权的逻辑原片路径，不提供公开内容存在查询。
type ContentPathStore interface {
	// ContentForPath 返回 path 的独立当前版本，未使用内容存储时返回 nil；歧义必须失败。
	ContentForPath(ctx context.Context, path string) (*domain.ContentPathVersion, error)
}
