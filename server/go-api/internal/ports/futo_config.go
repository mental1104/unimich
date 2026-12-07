package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoConfigStore 只操作原 throttle/restic override 键及仓库放置；不读取加密秘密或新建安装身份。
type FutoConfigStore interface {
	FutoBandwidth(context.Context) (*domain.FutoBandwidth, error)
	SetFutoBandwidth(context.Context, domain.FutoBandwidth) error
	FutoConnectionsOverride(context.Context) (*int, error)
	SetFutoConnectionsOverride(context.Context, *int) error
	FutoPlacements(context.Context) ([]domain.FutoPlacement, error)
}

// FutoConnectionResolver 解析真实远端发现配置；自动值返回原来源，未知拓扑回退全局。
type FutoConnectionResolver interface {
	Resolve(context.Context, domain.FutoPlacement) (float64, string)
}

// FutoResticOptionsResolver 为实际命令额外读取原pack大小；区别于配置页对未知放置的全局回退。
type FutoResticOptionsResolver interface {
	FutoConnectionResolver
	// PackSize 在ctx下读取层级配置；发现不可用时返回nil，未知站点/集群返回原错误，不改共享缓存。
	PackSize(context.Context, domain.FutoPlacement) (*int, error)
}
