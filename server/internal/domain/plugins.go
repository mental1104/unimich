package domain

import (
	"encoding/json"
	"time"
)

// Plugin 是全局插件目录的公开投影，模板由独立入口展开，不携带 WASM 或安装摘要。
type Plugin struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Author      string           `json:"author"`
	Version     string           `json:"version"`
	CreatedAt   time.Time        `json:"createdAt"`
	UpdatedAt   time.Time        `json:"updatedAt"`
	Methods     []PluginMethod   `json:"methods"`
	Templates   []PluginTemplate `json:"templates"`
}

// PluginMethod 保留原 JSON Schema 与 UI 提示的任意结构；Schema=null 仍输出，不按 OpenAPI optional 擅自省略。
type PluginMethod struct {
	Key           string          `json:"key"`
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	Types         []string        `json:"types"`
	UIHints       []string        `json:"uiHints"`
	Schema        json.RawMessage `json:"schema"`
	HostFunctions bool            `json:"hostFunctions"`
}

// PluginTemplate 保存原模板；步骤 enabled 是可选值，显式 true/false 均须保留。
type PluginTemplate struct {
	Name        string               `json:"name"`
	Title       string               `json:"title"`
	Description string               `json:"description"`
	Trigger     string               `json:"trigger"`
	Steps       []PluginTemplateStep `json:"steps"`
	UIHints     []string             `json:"uiHints"`
}

// PluginTemplateStep 的 Config 缺失或 null 在 HTTP 均返回 null；Enabled 缺失才省略。
type PluginTemplateStep struct {
	Method  string          `json:"method"`
	Config  json.RawMessage `json:"config"`
	Enabled *bool           `json:"enabled,omitempty"`
}

// PluginQuery 保存源精确匹配字段；空字符串经 HTTP 归一为 nil，不新增模糊搜索。
type PluginQuery struct{ ID, Name, Title, Description, Version *string }

// PluginMethodQuery 的 Trigger 在应用层按原类型兼容过滤，不改变原 SQL 按 name 排序。
type PluginMethodQuery struct{ ID, Name, Title, Description, Type, PluginName, PluginVersion, Trigger *string }
