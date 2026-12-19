package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
)

// trashResponse 保留回收站接口的 count，具体输入长度/实际更新语义由应用层确定。
type trashResponse struct {
	Count int64 `json:"count"`
}

// assetLifecycleRoutes 为 router 注册真实删除和恢复入口，控制器 scope 均为 asset.delete。
func (s *Server) assetLifecycleRoutes(router chi.Router) {
	s.route(router, "GET", "/api/fork/backup/deletions", "asset.read", false, s.backupDeletions)
	s.route(router, "DELETE", "/api/assets", "asset.delete", false, s.deleteAssets)
	s.route(router, "POST", "/api/trash/restore/assets", "asset.delete", false, s.restoreAssets)
	s.route(router, "POST", "/api/trash/restore", "asset.delete", false, s.restoreTrash)
	s.route(router, "POST", "/api/trash/empty", "asset.delete", false, s.emptyTrash)
}

// deleteAssets 校验 r 的必填 ids 与可选 force，为 actor 标记删除并向 w 返回原 204。
func (s *Server) deleteAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		IDs   []string `json:"ids" required:"true"`
		Force *bool    `json:"force"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.IDs == nil || !albumIDs(body.IDs) {
		return invalidBody()
	}
	force := body.Force != nil && *body.Force
	if e := s.assetLifecycle.Delete(r.Context(), actor, body.IDs, force); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// restoreAssets 校验 r 的 ids，为 actor 恢复指定资产，w 返回原输入计数语义。
func (s *Server) restoreAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		IDs []string `json:"ids" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.IDs == nil || !albumIDs(body.IDs) {
		return invalidBody()
	}
	count, e := s.assetLifecycle.Restore(r.Context(), actor, body.IDs)
	if e != nil {
		return e
	}
	writeJSON(w, 200, trashResponse{Count: count})
	return nil
}

// restoreTrash 按原控制器忽略 r 的正文，仅恢复 actor 自己的回收站，w 返回实际数量。
func (s *Server) restoreTrash(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	count, e := s.assetLifecycle.RestoreAll(r.Context(), actor)
	if e != nil {
		return e
	}
	writeJSON(w, 200, trashResponse{Count: count})
	return nil
}

// emptyTrash 按原控制器忽略 r 的正文，标记 actor 的回收站并交原 worker 清理，w 返回实际标记数量。
func (s *Server) emptyTrash(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	count, e := s.assetLifecycle.Empty(r.Context(), actor)
	if e != nil {
		return e
	}
	writeJSON(w, 200, trashResponse{Count: count})
	return nil
}

func (s *Server) backupDeletions(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	tokens, err := s.assetLifecycle.BackupDeletions(r.Context(), actor)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, map[string]any{"version": 1, "tokens": tokens})
	return nil
}
