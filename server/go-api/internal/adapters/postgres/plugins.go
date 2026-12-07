package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// Plugins 在 ctx 下批量读取 query 的公开目录，不进行逐方法 N+1 读取或载入可执行字节。
func (s *MediaStore) Plugins(ctx context.Context, query domain.PluginQuery) ([]domain.Plugin, error) {
	rows, e := s.q.Plugins(ctx, sqlcgen.PluginsParams{ID: query.ID, Name: query.Name, Title: query.Title, Description: query.Description, Version: query.Version})
	if e != nil {
		return nil, e
	}
	out := make([]domain.Plugin, 0, len(rows))
	for _, raw := range rows {
		var plugin domain.Plugin
		if e = json.Unmarshal(raw, &plugin); e != nil {
			return nil, e
		}
		out = append(out, plugin)
	}
	return out, nil
}

// PluginMethods 在 ctx 下按 query 过滤原公开元信息，JSON Schema 保留为边界 JSON，不重建或裁剪 schema。
func (s *MediaStore) PluginMethods(ctx context.Context, query domain.PluginMethodQuery) ([]domain.PluginMethod, error) {
	rows, e := s.q.PluginMethods(ctx, sqlcgen.PluginMethodsParams{ID: query.ID, Name: query.Name, Title: query.Title, Description: query.Description, Type: query.Type, PluginName: query.PluginName, PluginVersion: query.PluginVersion})
	if e != nil {
		return nil, e
	}
	out := make([]domain.PluginMethod, 0, len(rows))
	for _, raw := range rows {
		var method domain.PluginMethod
		if e = json.Unmarshal(raw, &method); e != nil {
			return nil, e
		}
		out = append(out, method)
	}
	return out, nil
}
