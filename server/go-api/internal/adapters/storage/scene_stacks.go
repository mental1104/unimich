package storage

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// SceneEvidenceFiles 只读取固定 Root 下 owner.json；每次重新读取并核验，不缓存授权或当前数据库状态。
type SceneEvidenceFiles struct{ Root string }

// sceneManifestFile 对原必需/nullable 字段显式建模，未知字段与原 z.object 一样忽略。
type sceneManifestFile struct {
	Version *float64           `json:"version"`
	OwnerID *string            `json:"ownerId"`
	Policy  *string            `json:"policy"`
	Groups  *[]json.RawMessage `json:"groups"`
}

// sceneManifestGroup 要求 ID/coverId 和至少两个成员；成员重复/封面不在组内由查询阶段判无效。
type sceneManifestGroup struct {
	ID      *string            `json:"id"`
	CoverID *string            `json:"coverId"`
	Members *[]json.RawMessage `json:"members"`
}

// sceneManifestMember 用 RawMessage 区分缺失 stackId 与原明确 null。
type sceneManifestMember struct {
	ID        *string         `json:"id"`
	UpdatedAt *string         `json:"updatedAt"`
	StackID   json.RawMessage `json:"stackId"`
}

// scenePolicyPattern 只验证发布策略指纹形状，不自行生成或选择策略。
var scenePolicyPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// sceneObject 只解码 fields 中大小写完全一致的键；Go 默认大小写折叠不能替代原 z.object 的未知字段丢弃。
// raw 必须为非 null 对象，target 为本适配器固定结构指针；错误按证据不可用处理，不输出正文。
func sceneObject(raw []byte, fields []string, target any) bool {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return false
	}
	selected := make(map[string]json.RawMessage, len(fields))
	for _, key := range fields {
		if value, exists := object[key]; exists {
			selected[key] = value
		}
	}
	filtered, e := json.Marshal(selected)
	return e == nil && json.Unmarshal(filtered, target) == nil
}

// ReadSceneManifest 在 ctx 下读取固定 owner 证据；文件错误、结构错误及 owner 不符均软失败，最多读取 32MiB。
func (s *SceneEvidenceFiles) ReadSceneManifest(ctx context.Context, owner string) (*domain.SceneManifest, error) {
	if !domain.ValidSceneUUID(owner) {
		return nil, nil
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	f, e := os.Open(filepath.Join(s.Root, owner+".json"))
	if e != nil {
		return nil, nil
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > 32*1024*1024 {
		return nil, nil
	}
	raw, e := io.ReadAll(io.LimitReader(f, 32*1024*1024+1))
	if e != nil || len(raw) > 32*1024*1024 {
		return nil, nil
	}
	var wire sceneManifestFile
	if !sceneObject(raw, []string{"version", "ownerId", "policy", "groups"}, &wire) || wire.Version == nil || *wire.Version != 1 || wire.OwnerID == nil || *wire.OwnerID != owner || !domain.ValidSceneUUID(*wire.OwnerID) || wire.Policy == nil || !scenePolicyPattern.MatchString(*wire.Policy) || wire.Groups == nil {
		return nil, nil
	}
	manifest := &domain.SceneManifest{Groups: []domain.SceneEvidenceGroup{}}
	for _, rawGroup := range *wire.Groups {
		var g sceneManifestGroup
		if !sceneObject(rawGroup, []string{"id", "coverId", "members"}, &g) {
			return nil, nil
		}
		if g.ID == nil || !domain.ValidSceneUUID(*g.ID) || g.CoverID == nil || !domain.ValidSceneUUID(*g.CoverID) || g.Members == nil || len(*g.Members) < 2 {
			return nil, nil
		}
		group := domain.SceneEvidenceGroup{ID: *g.ID, CoverID: *g.CoverID, Members: []domain.SceneEvidenceMember{}}
		for _, rawMember := range *g.Members {
			var m sceneManifestMember
			if !sceneObject(rawMember, []string{"id", "updatedAt", "stackId"}, &m) {
				return nil, nil
			}
			if m.ID == nil || !domain.ValidSceneUUID(*m.ID) || m.UpdatedAt == nil || len(m.StackID) == 0 {
				return nil, nil
			}
			var stack *string
			if json.Unmarshal(m.StackID, &stack) != nil || stack != nil && !domain.ValidSceneUUID(*stack) {
				return nil, nil
			}
			group.Members = append(group.Members, domain.SceneEvidenceMember{ID: *m.ID, UpdatedAt: *m.UpdatedAt, StackID: stack})
		}
		manifest.Groups = append(manifest.Groups, group)
	}
	return manifest, nil
}
