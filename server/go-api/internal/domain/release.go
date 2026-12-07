package domain

import "encoding/json"

// ReleaseVersion 保留原服务器版本DTO；预发布第二标识可能是原SemVer数字、字符串或null，不强制转换。
type ReleaseVersion struct {
	Major        int64 `json:"major"`
	Minor        int64 `json:"minor"`
	Patch        int64 `json:"patch"`
	Prerelease   any   `json:"prerelease"`
	FeatureLevel int   `json:"featureLevel"`
}

// ReleaseNotification 是连接时原发布通知；CheckedAt保留缺失/null/原JSON，Type为原semver差异分类或null。
type ReleaseNotification struct {
	IsAvailable    bool            `json:"isAvailable"`
	CheckedAt      json.RawMessage `json:"checkedAt,omitempty"`
	ServerVersion  ReleaseVersion  `json:"serverVersion"`
	ReleaseVersion ReleaseVersion  `json:"releaseVersion"`
	Type           *string         `json:"type"`
}
