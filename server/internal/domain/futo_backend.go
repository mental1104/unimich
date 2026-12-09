package domain

import "encoding/json"

// FutoBackendConfiguration 是原配置 JSON 的已知投影，原始可选值用于保留历史 null/缺失差异。
// AccessToken 只交给配置对应的云提供方，不进入后端 DTO、事件或日志。
type FutoBackendConfiguration struct {
	Type        string          `json:"type"`
	Path        json.RawMessage `json:"path"`
	Endpoint    json.RawMessage `json:"endpoint"`
	URL         json.RawMessage `json:"url"`
	AccessToken json.RawMessage `json:"accessToken"`
}

// FutoBackendRecord 保存原 ID 和内部配置，不将提供方凭据直接序列化给客户端。
type FutoBackendRecord struct {
	ID            string
	Configuration json.RawMessage
}

// FutoBackend 是原公开 DTO；字段顺序与创建事件一致，error 只包含原提供方可序列化错误。
type FutoBackend struct {
	Type        string          `json:"type"`
	ID          string          `json:"id"`
	Description json.RawMessage `json:"description,omitempty"`
	IsOnline    bool            `json:"isOnline"`
	Error       json.RawMessage `json:"error,omitempty"`
}
