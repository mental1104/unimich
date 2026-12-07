package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"strings"
)

// folderRoutes 在 r 注册原两个 folder.read 入口；共享链接不在其允许范围。
func (s *Server) folderRoutes(r chi.Router) {
	s.route(r, "GET", "/api/view/folder/unique-paths", "folder.read", false, s.folderPaths)
	s.route(r, "GET", "/api/view/folder", "folder.read", false, s.folderAssets)
}

// folderPaths 向 w 返回 actor 的去重路径，r 仅提供本次 context。
func (s *Server) folderPaths(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.folders.Paths(r.Context(), actor)
	if e != nil {
		return e
	}
	writeJSON(w, 200, rows)
	return nil
}

// folderAssets 将 r 中重复 path 按原 lodash 数组转字符串语义以逗号连接，缺失/空值查询根目录；向 w 返回裸资产。
func (s *Server) folderAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	path := strings.Join(r.URL.Query()["path"], ",")
	rows, e := s.folders.Assets(r.Context(), actor, path)
	if e != nil {
		return e
	}
	result := make([]stackAssetResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, stackAssetResponse{assetResponse: assetDTO(row, actor)})
	}
	writeJSON(w, 200, result)
	return nil
}
