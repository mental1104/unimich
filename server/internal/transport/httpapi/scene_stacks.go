package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
)

// querySceneStacks 校验原 ids UUID 数组及 5000 上限；未知字段丢弃，成功输出原 no-store 头和外层分组。
func (s *Server) querySceneStacks(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	// 原 @Header 在 DTO/业务执行前生效；权限门禁由外层先执行，校验和业务 400 仍需禁止缓存。
	w.Header().Set("Cache-Control", "private, no-store")
	ids, e := sceneIDs(r, 5000)
	if e != nil {
		return e
	}
	value, e := s.sceneStacks.Query(r.Context(), actor, ids)
	if e != nil {
		return e
	}
	writeJSON(w, 201, value)
	return nil
}

func (s *Server) sceneProgress(w http.ResponseWriter, r *http.Request, _ domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, s.sceneStacks.Progress(r.Context()))
	return nil
}
func (s *Server) queryPhotoVersions(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	ids, e := sceneIDs(r, 250)
	if e != nil {
		return e
	}
	versions, e := s.sceneStacks.Versions(r.Context(), actor, ids)
	if e != nil {
		return e
	}
	writeJSON(w, 200, versions)
	return nil
}
func sceneIDs(r *http.Request, limit int) ([]string, error) {
	body, e := passkeyObject(r)
	if e != nil {
		return nil, e
	}
	raw := body["ids"]
	if queueJSONType(raw) != "array" {
		return nil, hlsValidation([]domain.ValidationIssue{operationTypeIssue("array", raw, []any{"ids"})})
	}
	var items []json.RawMessage
	_ = json.Unmarshal(raw, &items)
	issues := []domain.ValidationIssue{}
	if len(items) > limit {
		issues = append(issues, statisticBoundIssue([]any{"ids"}, "array", float64(limit), true))
	}
	ids := make([]string, len(items))
	for i, item := range items {
		path := []any{"ids", i}
		if queueJSONType(item) != "string" {
			issues = append(issues, operationTypeIssue("string", item, path))
			continue
		}
		_ = json.Unmarshal(item, &ids[i])
		if !domain.ValidSceneUUID(ids[i]) {
			issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/" + presetUUIDPattern.String() + "/", JSONPath: path, Message: "Invalid UUID"})
		}
	}
	if len(issues) > 0 {
		return nil, hlsValidation(issues)
	}
	return ids, nil
}
