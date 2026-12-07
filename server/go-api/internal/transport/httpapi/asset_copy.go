package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// assetCopyRoutes 注册原复制和管理员全局解绑入口，不新增 SDK 或协议字段。
func (s *Server) assetCopyRoutes(r chi.Router) {
	s.route(r, "PUT", "/api/assets/copy", "asset.copy", false, s.copyAsset)
	s.route(r, "POST", "/api/admin/auth/unlink-all", "adminAuth.unlinkAll", true, s.unlinkAllOAuthAccounts)
}

// copyAsset 校验 r 的两个 UUID 与五个原默认 true 开关，按原 schema 顺序保留完整错误；actor 已过 scope 门禁。
func (s *Server) copyAsset(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	if queueJSONType(raw) != "object" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	request := domain.AssetCopyRequest{Albums: true, SharedLinks: true, Sidecar: true, Stack: true, Favorite: true}
	issues := []domain.ValidationIssue{}
	for _, key := range []string{"sourceId", "targetId", "sharedLinks", "albums", "sidecar", "stack", "favorite"} {
		value, exists := fields[key]
		if key == "sourceId" || key == "targetId" {
			if queueJSONType(value) != "string" {
				issues = append(issues, operationTypeIssue("string", value, []any{key}))
				continue
			}
			var id string
			_ = json.Unmarshal(value, &id)
			if !validID(id) {
				issues = append(issues, operationUUIDIssue([]any{key}))
			}
			if key == "sourceId" {
				request.SourceID = id
			} else {
				request.TargetID = id
			}
			continue
		}
		if !exists {
			continue
		}
		if queueJSONType(value) != "boolean" {
			issues = append(issues, operationTypeIssue("boolean", value, []any{key}))
			continue
		}
		var enabled bool
		_ = json.Unmarshal(value, &enabled)
		switch key {
		case "albums":
			request.Albums = enabled
		case "sharedLinks":
			request.SharedLinks = enabled
		case "sidecar":
			request.Sidecar = enabled
		case "stack":
			request.Stack = enabled
		case "favorite":
			request.Favorite = enabled
		}
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	if e := s.assetCopy.Copy(r.Context(), actor, request); e != nil {
		var fault *domain.Fault
		if errors.As(e, &fault) {
			return e
		}
		return &domain.Fault{Kind: domain.Internal, Message: "Failed to copy asset"}
	}
	w.WriteHeader(204)
	return nil
}

// unlinkAllOAuthAccounts 为 actor 执行原全局解绑；不解析业务正文，不改变现有登录 token。
func (s *Server) unlinkAllOAuthAccounts(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := s.identity.UnlinkAllOAuthAccounts(r.Context(), actor); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}
