package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// SceneEvidence 只从固定服务端根目录读取已验证用户的证据；损坏/缺失返回 nil，不访问客户端提供的路径。
type SceneEvidence interface {
	ReadSceneManifest(context.Context, string) (*domain.SceneManifest, error)
	ReadSceneProgress(context.Context) domain.SceneProgress
}

// SceneStackStore 在请求时独立校验实际授权及资产状态，不让证据文件代替权限。
type SceneStackStore interface {
	// SceneReadableIDs 返回 actor 对 ids 可读的原数据库 UUID 字符串，保持原大小写敏感集合比较。
	SceneReadableIDs(context.Context, domain.Actor, []string) ([]string, error)
	// SceneAssets 返回 ids 当前状态；缺失资产不生成替代项，ctx 取消中止查询。
	SceneAssets(context.Context, []string) ([]domain.SceneAsset, error)
	PhotoVersionStacks(context.Context, string, []string) ([]string, error)
}
