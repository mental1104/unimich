package domain

import "time"

// Library 保留原外部库字段；读取未加载 assets 时 assetCount 始终为 0，统计由专用接口返回。
type Library struct {
	ID, OwnerID, Name              string
	ImportPaths, ExclusionPatterns []string
	CreatedAt, UpdatedAt           time.Time
	RefreshedAt                    *time.Time
}

// LibraryPatch 区分列表缺失和显式空列表，名称不做 trim。
type LibraryPatch struct {
	Name                           *string
	ImportPaths, ExclusionPatterns *[]string
}

// LibraryStatistics 保存原图像/视频计数和所有未删除文件的大小，hidden 大小仍包含在 usage。
type LibraryStatistics struct {
	Photos int64 `json:"photos"`
	Videos int64 `json:"videos"`
	Total  int64 `json:"total"`
	Usage  int64 `json:"usage"`
}

// LibraryPathValidation 保存逐路径校验结果；成功不输出 message，异常不伪造 valid。
type LibraryPathValidation struct {
	Path    string `json:"importPath"`
	Valid   bool   `json:"isValid"`
	Message string `json:"message,omitempty"`
}
