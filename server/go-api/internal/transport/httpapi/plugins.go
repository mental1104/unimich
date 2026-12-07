package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// pluginRoutes 注册原四个全局目录入口；没有安装、修改、执行或启停占位接口。
func (s *Server) pluginRoutes(r chi.Router) {
	s.route(r, "GET", "/api/plugins", "plugin.read", false, s.pluginSearch)
	s.route(r, "GET", "/api/plugins/methods", "plugin.read", false, s.pluginMethods)
	s.route(r, "GET", "/api/plugins/templates", "plugin.read", false, s.pluginTemplates)
	s.route(r, "GET", "/api/plugins/{id}", "plugin.read", false, s.pluginGet)
}

// pluginDTO 将 row 映射原公开字段，隐藏原 templates、enabled 和插件安装信息，时间为 JS 毫秒 UTC。
func pluginDTO(row domain.Plugin) map[string]any {
	return map[string]any{"id": row.ID, "name": row.Name, "title": row.Title, "description": row.Description, "author": row.Author, "version": row.Version, "createdAt": dateTime(row.CreatedAt), "updatedAt": dateTime(row.UpdatedAt), "methods": row.Methods}
}

// pluginSearch 验证 actor/r 的精确查询；源 z.boolean 不接受 enabled 查询字符串，其余空文本不筛选。
func (s *Server) pluginSearch(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	query := domain.PluginQuery{}
	for field, target := range map[string]**string{"id": &query.ID, "name": &query.Name, "title": &query.Title, "description": &query.Description, "version": &query.Version} {
		values, ok := r.URL.Query()[field]
		if !ok {
			continue
		}
		if len(values) != 1 {
			return invalidBody()
		}
		value := values[0]
		if field == "id" && !validID(value) {
			return invalidBody()
		}
		if value != "" {
			*target = &value
		}
	}
	if _, ok := r.URL.Query()["enabled"]; ok {
		return invalidBody()
	}
	rows, e := s.plugins.Search(r.Context(), query)
	if e != nil {
		return e
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, pluginDTO(row))
	}
	writeJSON(w, 200, out)
	return nil
}

// pluginGet 校验 actor/r UUID 后读取公共插件元信息；合法 UUID 大小写不构成源资源权限拒绝。
func (s *Server) pluginGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	row, e := s.plugins.Get(r.Context(), id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, pluginDTO(row))
	return nil
}

// pluginMethods 校验 actor/r 的方法、类型及触发器过滤，w 返回原 name 顺序及完整 schema，不暴露方法数据库 ID。
func (s *Server) pluginMethods(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	query := domain.PluginMethodQuery{}
	for field, target := range map[string]**string{"id": &query.ID, "name": &query.Name, "title": &query.Title, "description": &query.Description, "type": &query.Type, "trigger": &query.Trigger, "pluginName": &query.PluginName, "pluginVersion": &query.PluginVersion} {
		values, ok := r.URL.Query()[field]
		if !ok {
			continue
		}
		if len(values) != 1 {
			return invalidBody()
		}
		value := values[0]
		switch field {
		case "id":
			if !validID(value) {
				return invalidBody()
			}
		case "type":
			if value != "AssetV1" {
				return invalidBody()
			}
		case "trigger":
			if !workflowTrigger(value) {
				return invalidBody()
			}
		}
		if value != "" {
			*target = &value
		}
	}
	if _, ok := r.URL.Query()["enabled"]; ok {
		return invalidBody()
	}
	rows, e := s.plugins.Methods(r.Context(), query)
	if e != nil {
		return e
	}
	writeJSON(w, 200, rows)
	return nil
}

// pluginTemplates 展开 actor/r 可读的原模板，默认 config=null、uiHints=[]，只省略缺失的 enabled。
func (s *Server) pluginTemplates(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	plugins, e := s.plugins.Search(r.Context(), domain.PluginQuery{})
	if e != nil {
		return e
	}
	out := []map[string]any{}
	for _, plugin := range plugins {
		for _, template := range plugin.Templates {
			hints := template.UIHints
			if hints == nil {
				hints = []string{}
			}
			out = append(out, map[string]any{"key": plugin.Name + "#" + template.Name, "title": template.Title, "description": template.Description, "trigger": template.Trigger, "steps": template.Steps, "uiHints": hints})
		}
	}
	writeJSON(w, 200, out)
	return nil
}
