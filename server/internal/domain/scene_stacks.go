package domain

import (
	"regexp"
	"time"
)

// sceneUUIDPattern 保留原 z.uuid() 的版本、变体及 nil/max UUID 规则，不把路径 v4 规则套到证据文件。
var sceneUUIDPattern = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// ValidSceneUUID 校验原清单/DTO 的 UUID 文本，不规范化大小写或替换身份。
func ValidSceneUUID(value string) bool { return sceneUUIDPattern.MatchString(value) }

// SceneEvidenceMember 保存发布时的资产状态；UpdatedAt 原样保留，非法日期使该组失效。
type SceneEvidenceMember struct {
	ID, UpdatedAt string
	StackID       *string
}

// SceneEvidenceGroup 保留发布清单的组顺序及成员顺序，不代表当前已获授权。
type SceneEvidenceGroup struct {
	ID, CoverID string
	Members     []SceneEvidenceMember
}

// SceneManifest 是已验证结构/owner 的外部证据，不缓存任何授权或当前资产状态。
type SceneManifest struct{ Groups []SceneEvidenceGroup }

// SceneAsset 是当前数据库状态副本，仅用于重新核对外部证据。
type SceneAsset struct {
	ID, OwnerID, Type, Visibility string
	StackID                       *string
	UpdatedAt                     time.Time
	Deleted, Offline              bool
}

// SceneStackGroup 是只读外层分组，原生 stack 保持独立。
type SceneStackGroup struct {
	ID      string   `json:"id"`
	CoverID string   `json:"coverId"`
	Members []string `json:"members"`
}

// SceneStackReply 中 available 表示证据可用，不表示请求 ID 存在或获得授权。
type SceneStackReply struct {
	Available bool              `json:"available"`
	Groups    []SceneStackGroup `json:"groups"`
}

// SceneProgress 只发布候选组统计，不能从候选组数推算照片数或运行中的任务数。
type SceneProgress struct {
	Available   bool      `json:"available"`
	Phase       string    `json:"phase"`
	GeneratedAt time.Time `json:"generatedAt"`
	Candidates  int64     `json:"candidates"`
	Successful  int64     `json:"successful"`
	Failed      int64     `json:"failed"`
	Published   int       `json:"published"`
}
