package httpapi

import (
	"bytes"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// assetMetadataRoutes 注册六个原键值接口，读取和写入分别使用原 asset.read/update scope。
func (s *Server) assetMetadataRoutes(r chi.Router) {
	s.route(r, "GET", "/api/assets/{id}/metadata", "asset.read", false, s.readAssetMetadata)
	s.route(r, "GET", "/api/assets/{id}/metadata/{key}", "asset.read", false, s.readAssetMetadata)
	s.route(r, "PUT", "/api/assets/{id}/metadata", "asset.update", false, s.upsertAssetMetadata)
	s.route(r, "PUT", "/api/assets/metadata", "asset.update", false, s.upsertAssetMetadata)
	s.route(r, "DELETE", "/api/assets/{id}/metadata/{key}", "asset.update", false, s.deleteAssetMetadata)
	s.route(r, "DELETE", "/api/assets/metadata", "asset.update", false, s.deleteAssetMetadata)
}

// metadataParams 校验已在路由边界解码的资产UUID及可选key，不重复解码百分号或用query覆盖路径键。
func metadataParams(r *http.Request) (string, *string, error) {
	id := chi.URLParam(r, "id")
	if id != "" && !validID(id) {
		return "", nil, invalidBody()
	}
	raw := chi.URLParam(r, "key")
	if raw == "" {
		return id, nil, nil
	}
	return id, &raw, nil
}

// parseMetadataItems 解码 r 的 items，singleID 限定资产；deleting 时忽略 value，所有必填字段保持大小写精确。
func parseMetadataItems(r *http.Request, singleID string, deleting bool) ([]domain.AssetMetadata, error) {
	var body map[string]json.RawMessage
	if e := decode(r, &body); e != nil {
		return nil, e
	}
	if e := requiredInput(body, inputRequirement{Name: "items", Type: "array"}); e != nil {
		return nil, e
	}
	raw, ok := body["items"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, invalidBody()
	}
	var entries []map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return nil, invalidBody()
	}
	result := make([]domain.AssetMetadata, 0, len(entries))
	for _, entry := range entries {
		item := domain.AssetMetadata{AssetID: singleID}
		key, ok := entry["key"]
		if !ok || string(key) == "null" || json.Unmarshal(key, &item.Key) != nil {
			return nil, invalidBody()
		}
		if singleID == "" {
			id, ok := entry["assetId"]
			if !ok || json.Unmarshal(id, &item.AssetID) != nil || !validID(item.AssetID) {
				return nil, invalidBody()
			}
		}
		if !deleting {
			value := bytes.TrimSpace(entry["value"])
			if len(value) == 0 || value[0] != '{' {
				return nil, invalidBody()
			}
			item.Value = value
		}
		result = append(result, item)
	}
	return result, nil
}

// assetMetadataResponse 保留原SQL选择/返回列的顺序，使同一元数据的响应字节与强ETag稳定；单资产不公开assetId。
type assetMetadataResponse struct {
	AssetID   string          `json:"assetId,omitempty"`
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt string          `json:"updatedAt"`
}

// metadataDTO 将item的数据库时间转换成原JS毫秒ISO字符串，bulk决定是否公开资产ID及其原首列位置。
func metadataDTO(item domain.AssetMetadata, bulk bool) assetMetadataResponse {
	result := assetMetadataResponse{Key: item.Key, Value: item.Value, UpdatedAt: dateTime(item.UpdatedAt)}
	if bulk {
		result.AssetID = item.AssetID
	}
	return result
}

// readAssetMetadata 为 actor 读取 r 的资产或指定键，向 w 返回对象或数组，不暴露 updateId。
func (s *Server) readAssetMetadata(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, key, e := metadataParams(r)
	if e != nil {
		return e
	}
	rows, e := s.assetMetadata.Read(r.Context(), actor, id, key)
	if e != nil {
		return e
	}
	if key != nil {
		writeJSON(w, 200, metadataDTO(rows[0], false))
		return nil
	}
	result := make([]assetMetadataResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, metadataDTO(row, false))
	}
	writeJSON(w, 200, result)
	return nil
}

// upsertAssetMetadata 验证 r 后为 actor 写入 JSON 对象，向 w 保留单项/批量响应形状。
func (s *Server) upsertAssetMetadata(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, _, e := metadataParams(r)
	if e != nil {
		return e
	}
	items, e := parseMetadataItems(r, id, false)
	if e != nil {
		return e
	}
	var single *string
	if id != "" {
		single = &id
	}
	rows, e := s.assetMetadata.Upsert(r.Context(), actor, items, single)
	if e != nil {
		return e
	}
	result := make([]assetMetadataResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, metadataDTO(row, single == nil))
	}
	writeJSON(w, 200, result)
	return nil
}

// deleteAssetMetadata 为 actor 删除 r 的单键或批次，向 w 返回 204；不存在键保持幂等成功。
func (s *Server) deleteAssetMetadata(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, key, e := metadataParams(r)
	if e != nil {
		return e
	}
	var items []domain.AssetMetadata
	var single *string
	if id != "" {
		if key == nil {
			return invalidBody()
		}
		single = &id
		items = []domain.AssetMetadata{{AssetID: id, Key: *key}}
	} else {
		items, e = parseMetadataItems(r, "", true)
		if e != nil {
			return e
		}
	}
	if e = s.assetMetadata.Delete(r.Context(), actor, items, single); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}
