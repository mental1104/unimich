package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Plugins 提供原全局目录/方法/模板查询；登录与 plugin.read scope 由 HTTP 层控制，不虚构每用户插件归属。
type Plugins struct{ store ports.PluginStore }

// NewPlugins 为 store 装配只读用例，不持有插件执行器或连接生命周期。
func NewPlugins(store ports.PluginStore) *Plugins { return &Plugins{store} }

// Search 在 ctx 下按 query 返回全局插件目录，不额外过滤 enabled。
func (s *Plugins) Search(ctx context.Context, query domain.PluginQuery) ([]domain.Plugin, error) {
	return s.store.Plugins(ctx, query)
}

// Get 在 ctx 下读取 id，源无 owner 集合检查，合法大写 UUID 可直接通过数据库匹配；缺失返回原 400。
func (s *Plugins) Get(ctx context.Context, id string) (domain.Plugin, error) {
	rows, e := s.store.Plugins(ctx, domain.PluginQuery{ID: &id})
	if e != nil {
		return domain.Plugin{}, e
	}
	if len(rows) == 0 {
		return domain.Plugin{}, fault(domain.Invalid, "Plugin not found")
	}
	return rows[0], nil
}

// Methods 在 ctx 下先按 query 查目录，再按原四个触发器的 AssetV1 类型兼容过滤，保持数据库排序。
func (s *Plugins) Methods(ctx context.Context, query domain.PluginMethodQuery) ([]domain.PluginMethod, error) {
	methods, e := s.store.PluginMethods(ctx, query)
	if e != nil {
		return nil, fault(domain.Internal, "Failed to search plugin methods")
	}
	if query.Trigger == nil {
		return methods, nil
	}
	out := make([]domain.PluginMethod, 0, len(methods))
	for _, method := range methods {
		for _, kind := range method.Types {
			if kind == "AssetV1" {
				out = append(out, method)
				break
			}
		}
	}
	return out, nil
}
