package domain

import "encoding/json"

// FutoRepositoryRecord 对应原本地仓库行；远端 ID 与本地 ID 不可混用，密钥以远端 ID 派生。
type FutoRepositoryRecord struct {
	ID, RemoteID, BackendID string
	Name                    *string
	RetentionPolicy         json.RawMessage
	FutoPlacement
}

// FutoRepositoryUpdate 保存原创建/部分更新 DTO；nil 区分缺失与明确空列表或 null。
type FutoRepositoryUpdate struct {
	Name            *string         `json:"name,omitempty"`
	Worm            *bool           `json:"worm,omitempty"`
	Site            *string         `json:"site,omitempty"`
	Paths           *[]string       `json:"paths,omitempty"`
	RetentionPolicy json.RawMessage `json:"retentionPolicy,omitempty"`
}

// FutoRemoteRepository 保留云响应的原 JSON 与其本地索引字段，原协议扩展字段不被剥除。
type FutoRemoteRepository struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
	FutoPlacement
	Wire json.RawMessage `json:"-"`
}

// FutoRepositoryPaths 对应原路径行，无排序或自动规范化。
type FutoRepositoryPaths struct{ RepositoryID, Path string }

// FutoRepositoryMetric 保留原统计 JSON，时间字符串及 null 由 PostgreSQL 适配器投影。
type FutoRepositoryMetric struct {
	RepositoryID string
	Value        json.RawMessage
}
