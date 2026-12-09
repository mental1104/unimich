package domain

import "time"

// AssetFileRecord 是原 asset_file 的公开元数据，不包含所属资产的内部权限或 updateId。
type AssetFileRecord struct {
	ID, AssetID, Type, Path                string
	CreatedAt, UpdatedAt                   time.Time
	IsEdited, IsProgressive, IsTransparent bool
}

// AssetFileQuery 限定单资产下的文件筛选；nil 表示不筛选，对 false 的筛选不能省略。
type AssetFileQuery struct {
	AssetID                                string
	Type                                   *string
	IsEdited, IsProgressive, IsTransparent *bool
}
