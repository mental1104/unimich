package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
)

// presetResponse 是旧列表/创建/更新公开形状，不夹带目录位置。
type presetResponse struct {
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	Conditions        json.RawMessage `json:"conditions"`
	CountsAsOrganized *bool           `json:"countsAsOrganized,omitempty"`
}

// presetCatalogResponse 为目录增加显式可空 folderId 与 coverAssetId，旧接口不受影响。
type presetCatalogResponse struct {
	CreatedAt     string `json:"createdAt,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
	SharedAlbumID string `json:"sharedAlbumId,omitempty"`
	presetResponse
	FolderID     *string `json:"folderId"`
	CoverAssetID *string `json:"coverAssetId"`
}

// presetDTO 将 value 转为原公开规则，不输出 owner/sortOrder。
func presetDTO(value domain.SearchPreset) presetResponse {
	return presetResponse{ID: value.ID, Name: value.Name, Conditions: value.Conditions, CountsAsOrganized: value.CountsAsOrganized}
}

// searchPresetRoutes 注册已保存搜索的 Fork 入口，分享身份默认拒绝，使用原 userPreference scope。
func (s *Server) searchPresetRoutes(r chi.Router) {
	base := "/api/fork/search-presets"
	s.route(r, "GET", base, "userPreference.read", false, s.presetList)
	s.route(r, "POST", base, "userPreference.update", false, s.presetCreate)
	s.route(r, "POST", base+"/cover-preview", "asset.read", false, s.presetCoverPreview)
	s.route(r, "GET", base+"/catalog", "userPreference.read", false, s.presetCatalog)
	s.route(r, "POST", base+"/folders", "userPreference.update", false, s.presetFolderCreate)
	s.route(r, "PATCH", base+"/folders/{id}/position", "userPreference.update", false, s.presetFolderMove)
	s.route(r, "PATCH", base+"/folders/{id}", "userPreference.update", false, s.presetFolderUpdate)
	s.route(r, "DELETE", base+"/folders/{id}", "userPreference.update", false, s.presetFolderDelete)
	s.route(r, "POST", base+"/{id}/share", "album.share", false, s.presetShare)
	s.route(r, "POST", base+"/{id}/share/delta", "album.share", false, s.presetDelta)
	s.route(r, "POST", base+"/{id}/correct-pending", "asset.update", false, s.correctPending)
	s.route(r, "PATCH", base+"/{id}/cover", "userPreference.update", false, s.presetCover)
	s.route(r, "PATCH", base+"/{id}/position", "userPreference.update", false, s.presetMove)
	s.route(r, "PATCH", base+"/{id}", "userPreference.update", false, s.presetUpdate)
	s.route(r, "DELETE", base+"/{id}", "userPreference.update", false, s.presetDelete)
}

// presetList 向 w 返回 actor/r 的旧名称排序列表。
func (s *Server) presetList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.presets.List(r.Context(), actor, false)
	if e != nil {
		return e
	}
	result := make([]presetResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, presetDTO(row))
	}
	writeJSON(w, 200, result)
	return nil
}

// presetCatalog 向 w 返回 actor/r 的位置排序规则与名称排序目录，原读取不保证事务快照。
func (s *Server) presetCatalog(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.presets.List(r.Context(), actor, true)
	if e != nil {
		return e
	}
	folders, e := s.presets.Folders(r.Context(), actor)
	if e != nil {
		return e
	}
	presets := make([]presetCatalogResponse, 0, len(rows))
	for _, row := range rows {
		presets = append(presets, presetCatalogResponse{CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, SharedAlbumID: row.SharedAlbumID, presetResponse: presetDTO(row), FolderID: row.FolderID, CoverAssetID: row.CoverAssetID})
	}
	writeJSON(w, 200, struct {
		Presets []presetCatalogResponse     `json:"presets"`
		Folders []domain.SearchPresetFolder `json:"folders"`
	}{presets, folders})
	return nil
}

// presetInput 解码 r 的完整名称/条件与可选目录；未知顶层字段剔除，条件内部严格白名单。
func presetInput(r *http.Request) (domain.SearchPresetInput, error) {
	var object map[string]json.RawMessage
	if e := decode(r, &object); e != nil {
		return domain.SearchPresetInput{}, e
	}
	if e := requiredInput(object, inputRequirement{Name: "name", Type: "string"}, inputRequirement{Name: "conditions", Type: "object"}); e != nil {
		return domain.SearchPresetInput{}, e
	}
	name, e := presetText(object["name"], 1, 100, true)
	if e != nil {
		return domain.SearchPresetInput{}, e
	}
	conditions, e := presetConditions(object["conditions"])
	if e != nil {
		return domain.SearchPresetInput{}, e
	}
	result := domain.SearchPresetInput{Name: name, Conditions: conditions}
	if raw, ok := object["countsAsOrganized"]; ok {
		if err := json.Unmarshal(raw, &result.CountsAsOrganized); err != nil || result.CountsAsOrganized == nil {
			return domain.SearchPresetInput{}, invalidBody()
		}
	}
	if raw, ok := object["folderId"]; ok {
		result.SetFolder = true
		result.FolderID, e = presetUUID(raw, true)
	}
	return result, e
}

// presetCreate 向 w 返回 actor/r 的新规则，名称冲突保留 409。
func (s *Server) presetCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	input, e := presetInput(r)
	if e != nil {
		return e
	}
	row, e := s.presets.Save(r.Context(), actor, "", input)
	if e != nil {
		return e
	}
	writeJSON(w, 201, presetDTO(row))
	return nil
}

// presetUpdate 校验 actor/r 的 v4 路径和完整 DTO，向 w 返回保存结果。
func (s *Server) presetUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	input, e := presetInput(r)
	if e != nil {
		return e
	}
	row, e := s.presets.Save(r.Context(), actor, id, input)
	if e != nil {
		return e
	}
	writeJSON(w, 200, presetDTO(row))
	return nil
}

// presetFolderName 校验 r 为严格一级目录名称对象，禁止额外 owner/parent 字段。
func presetFolderName(r *http.Request) (string, error) {
	var object map[string]json.RawMessage
	if e := decode(r, &object); e != nil {
		return "", e
	}
	if e := requiredInput(object, inputRequirement{Name: "name", Type: "string"}); e != nil {
		return "", e
	}
	if len(object) != 1 {
		return "", invalidBody()
	}
	return presetText(object["name"], 1, 100, true)
}

// presetFolderSave 为 actor/r 创建或更新 id 的目录，status 区分原 201/200，向 w 返回公开投影。
func (s *Server) presetFolderSave(w http.ResponseWriter, r *http.Request, actor domain.Actor, id string, status int) error {
	name, e := presetFolderName(r)
	if e != nil {
		return e
	}
	row, e := s.presets.SaveFolder(r.Context(), actor, id, name)
	if e != nil {
		return e
	}
	writeJSON(w, status, row)
	return nil
}

// presetFolderCreate 为 actor/r 创建一级目录并向 w 返回 201。
func (s *Server) presetFolderCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.presetFolderSave(w, r, actor, "", 201)
}

// presetFolderUpdate 校验 actor/r 的目录路径，向 w 返回 200 或原 404/409。
func (s *Server) presetFolderUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	return s.presetFolderSave(w, r, actor, id, 200)
}

// presetRemove 校验 actor/r 路径并按 folder 删除，成功向 w 返回 204，规则/目录权限独立。
func (s *Server) presetRemove(w http.ResponseWriter, r *http.Request, actor domain.Actor, folder bool) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	if e = s.presets.Delete(r.Context(), actor, id, folder); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// presetDelete 删除 actor/r 的自有规则并向 w 返回原无正文状态。
func (s *Server) presetDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.presetRemove(w, r, actor, false)
}

// presetFolderDelete 删除 actor/r 的目录，原 FK 保留规则，向 w 返回 204。
func (s *Server) presetFolderDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.presetRemove(w, r, actor, true)
}

// presetMove 严格要求 actor/r 的两个可空定位字段，禁止通过移动覆盖名称或条件。
func (s *Server) presetMove(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	var object map[string]json.RawMessage
	if e = decode(r, &object); e != nil {
		return e
	}
	if e := requiredInput(object, inputRequirement{Name: "folderId", Type: "string", Nullable: true}, inputRequirement{Name: "beforeId", Type: "string", Nullable: true}); e != nil {
		return e
	}
	if len(object) != 2 {
		return invalidBody()
	}
	folder, e := presetUUID(object["folderId"], true)
	if e != nil {
		return e
	}
	before, e := presetUUID(object["beforeId"], true)
	if e != nil {
		return e
	}
	if e = s.presets.Move(r.Context(), actor, id, domain.SearchPresetPosition{FolderID: folder, BeforeID: before}); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// presetCover 严格限定一个可空照片 ID，沿用规则权限和路径校验。
func (s *Server) presetCover(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	var object map[string]json.RawMessage
	if e = decode(r, &object); e != nil {
		return e
	}
	if len(object) != 1 {
		return invalidBody()
	}
	assetID, e := presetUUID(object["assetId"], true)
	if e != nil {
		return e
	}
	if e = s.presets.SetCover(r.Context(), actor, id, assetID); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// presetCoverPreview 读取文字条件下最新照片的 ID；HTTP 搜索条件仍由共用解析器及授权用例验证。
func (s *Server) presetCoverPreview(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	q, e := parseSmartRequest(raw, false)
	if e != nil {
		return e
	}
	id, e := s.unifiedSearch.LatestText(r.Context(), actor, q)
	if e != nil {
		return e
	}
	writeJSON(w, 200, struct {
		AssetID *string `json:"assetId"`
	}{id})
	return nil
}

// presetFolderMove 的正文仅接受可空 beforeId，不能夹带名称、归属或条件。
func (s *Server) presetFolderMove(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	var object map[string]json.RawMessage
	if e = decode(r, &object); e != nil {
		return e
	}
	if len(object) != 1 {
		return invalidBody()
	}
	beforeID, e := presetUUID(object["beforeId"], true)
	if e != nil {
		return e
	}
	if e = s.presets.MoveFolder(r.Context(), actor, id, beforeID); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}
