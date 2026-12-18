package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// SearchPresets 管理当前用户登记，不执行搜索或改变媒体权限。
type SearchPresets struct{ store ports.SearchPresetStore }

// NewSearchPresets 绑定 store，不创建默认规则或后台任务。
func NewSearchPresets(store ports.SearchPresetStore) *SearchPresets {
	return &SearchPresets{store: store}
}

// presetError 将 err 转为原 folder/preset 名称冲突或缺失错误，其余内部错误保留。
func presetError(err error, folder bool) error {
	kind, label := "preset", "Search preset"
	if folder {
		kind = "folder"
		label = "Search folder"
	}
	if errors.Is(err, ports.ErrSearchPresetConflict) {
		return fault(domain.Conflict, "Search "+kind+" name already exists")
	}
	if errors.Is(err, ports.ErrNotFound) {
		return fault(domain.Missing, label+" not found")
	}
	return err
}

// checkFolder 在 ctx 下为 userID 验证可选 folderID；nil 代表未分组或未更改。
func (s *SearchPresets) checkFolder(ctx context.Context, userID string, folderID *string) error {
	if folderID == nil {
		return nil
	}
	ok, e := s.store.SearchPresetFolderExists(ctx, userID, *folderID)
	if e != nil {
		return e
	}
	if !ok {
		return fault(domain.Missing, "Search folder not found")
	}
	return nil
}

// List 在 ctx 下为 actor 读取旧名称排序列表或 catalog 的位置排序列表。
func (s *SearchPresets) List(ctx context.Context, actor domain.Actor, catalog bool) ([]domain.SearchPreset, error) {
	return s.store.SearchPresets(ctx, actor.User.ID, catalog)
}

// Folders 在 ctx 下返回 actor 的一级目录，不推断原片目录关系。
func (s *SearchPresets) Folders(ctx context.Context, actor domain.Actor) ([]domain.SearchPresetFolder, error) {
	return s.store.SearchPresetFolders(ctx, actor.User.ID)
}

// Save 在 ctx 下为 actor 创建或更新 id 的 input，先检查目录，再检查规则与唯一名称。
func (s *SearchPresets) Save(ctx context.Context, actor domain.Actor, id string, input domain.SearchPresetInput) (domain.SearchPreset, error) {
	if e := s.checkFolder(ctx, actor.User.ID, input.FolderID); e != nil {
		return domain.SearchPreset{}, e
	}
	var value domain.SearchPreset
	input.SessionEdit = actor.Session != nil && actor.Key == nil && actor.SharedLink == nil
	var e error
	if id == "" {
		value, e = s.store.CreateSearchPreset(ctx, actor.User.ID, input)
	} else {
		value, e = s.store.UpdateSearchPreset(ctx, actor.User.ID, id, input)
	}
	return value, presetError(e, false)
}

// SaveFolder 在 ctx 下为 actor 创建或改名 id/name，不允许嵌套目录。
func (s *SearchPresets) SaveFolder(ctx context.Context, actor domain.Actor, id, name string) (domain.SearchPresetFolder, error) {
	value, e := s.store.SaveSearchPresetFolder(ctx, actor.User.ID, id, name)
	return value, presetError(e, true)
}

// Delete 在 ctx 下删除 actor 的 id；folder 决定资源类型，缺失保持原 404。
func (s *SearchPresets) Delete(ctx context.Context, actor domain.Actor, id string, folder bool) error {
	var ok bool
	var e error
	if folder {
		ok, e = s.store.DeleteSearchPresetFolder(ctx, actor.User.ID, id)
	} else {
		ok, e = s.store.DeleteSearchPreset(ctx, actor.User.ID, id)
	}
	if e != nil {
		return e
	}
	if !ok {
		return presetError(ports.ErrNotFound, folder)
	}
	return nil
}

// Move 在 ctx 下移动 actor 的 id 至 p，任何无效/过期锚点保持原 404。
func (s *SearchPresets) Move(ctx context.Context, actor domain.Actor, id string, p domain.SearchPresetPosition) error {
	ok, e := s.store.MoveSearchPreset(ctx, actor.User.ID, id, p)
	if e != nil {
		return e
	}
	if !ok {
		return fault(domain.Missing, "Search rule position not found")
	}
	return nil
}

// SetCover 只修改 actor 的规则展示设置，不覆盖并发编辑的名称、条件或排序。
func (s *SearchPresets) SetCover(ctx context.Context, actor domain.Actor, id string, assetID *string) error {
	ok, e := s.store.SetSearchPresetCover(ctx, actor.User.ID, id, assetID)
	if e != nil {
		return e
	}
	if !ok {
		return fault(domain.Missing, "Search preset or cover not found")
	}
	return nil
}

// MoveFolder 仅调整 actor 的目录顺序，未知目录和无效锚点统一返回 404。
func (s *SearchPresets) MoveFolder(ctx context.Context, actor domain.Actor, id string, beforeID *string) error {
	ok, e := s.store.MoveSearchPresetFolder(ctx, actor.User.ID, id, beforeID)
	if e != nil {
		return e
	}
	if !ok {
		return fault(domain.Missing, "Search folder position not found")
	}
	return nil
}

// Share 只接受本人登录会话。创建共享目录不会主动邀请任何人。
func (s *SearchPresets) Share(ctx context.Context, actor domain.Actor, id string) (string, error) {
	store, ok := s.store.(ports.SmartShareStore)
	if !ok || actor.Session == nil || actor.SharedLink != nil || actor.Key != nil {
		return "", fault(domain.Forbidden, "Login session required")
	}
	album, err := store.SharePreset(ctx, actor.User.ID, id)
	return album, presetError(err, false)
}

// ShareDelta 仅允许所有者登录会话预览或确认追加。
func (s *SearchPresets) ShareDelta(ctx context.Context, actor domain.Actor, id, album, revision string) (domain.ShareDelta, error) {
	store, ok := s.store.(ports.SmartShareStore)
	if !ok || actor.Session == nil || actor.SharedLink != nil || actor.Key != nil {
		return domain.ShareDelta{}, fault(domain.Forbidden, "Login session required")
	}
	result, err := store.ShareDelta(ctx, actor.User.ID, id, album, revision)
	return result, presetError(err, false)
}
