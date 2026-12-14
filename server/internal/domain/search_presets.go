package domain

import "encoding/json"

// SearchPreset 保存经过固定原子条件校验的协议 JSON，不执行 SQL 或更改资产范围。
type SearchPreset struct {
	CreatedAt, UpdatedAt string
	ID, Name             string
	SharedAlbumID        string
	CountsAsOrganized    *bool
	Conditions           json.RawMessage
	CoverAssetID         *string
	FolderID             *string
}

// SearchPresetInput 保留 folderId 缺失与显式 null 的区别；PATCH 的名称和条件仍为必填。
type SearchPresetInput struct {
	Name              string
	Conditions        json.RawMessage
	CountsAsOrganized *bool
	FolderID          *string
	SetFolder         bool
	SessionEdit       bool
}

// SearchPresetFolder 是当前用户一级目录的公开投影。
type SearchPresetFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SearchPresetPosition 是目标目录与前置锚点；nil 分别表示未分组与末尾。
type SearchPresetPosition struct{ FolderID, BeforeID *string }
