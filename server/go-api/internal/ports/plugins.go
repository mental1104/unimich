package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// PluginStore 只查询原插件目录，不加载/执行 WASM，也不提供未经源控制器定义的安装或启停写接口。
type PluginStore interface {
	// Plugins 在 ctx 下按 query 精确过滤，全局插件按 name 排序，嵌套方法保留原未指定排序。
	Plugins(ctx context.Context, query domain.PluginQuery) ([]domain.Plugin, error)
	// PluginMethods 在 ctx 下按 query 的 SQL 字段过滤，Trigger 留给应用按原兼容规则处理。
	PluginMethods(ctx context.Context, query domain.PluginMethodQuery) ([]domain.PluginMethod, error)
}
