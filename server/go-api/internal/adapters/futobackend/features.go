package futobackend

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// CloudFeature 在 ctx 下读取固定云后端的实际功能位，忽略其他后端及原 opt-in 遥测开关。
// 原状态调用会捕获提供方错误并回落 false；只有 features[name] 严格等于 true 才启用。
func (c *Client) CloudFeature(ctx context.Context, name string) bool {
	rows, e := c.store.FutoBackends(ctx)
	if e != nil {
		return false
	}
	for _, row := range rows {
		if row.ID != "d0368cdd-39ae-40e1-91d6-d81815c65c7e" {
			continue
		}
		var config domain.FutoBackendConfiguration
		if json.Unmarshal(row.Configuration, &config) != nil || config.Type != "yucca" {
			return false
		}
		raw, e := c.repositoryRequest(ctx, config, "GET", "/api/auth", nil)
		if e != nil {
			return false
		}
		var value struct {
			Features map[string]json.RawMessage `json:"features"`
		}
		if json.Unmarshal(raw, &value) != nil {
			return false
		}
		return bytes.Equal(bytes.TrimSpace(value.Features[name]), []byte("true"))
	}
	return false
}
