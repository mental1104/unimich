package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
	"time"
)

// AssetEdits 实现原非破坏性图片编辑，原片/派生图生命周期仍由原 worker 管理。
type AssetEdits struct {
	store  ports.AssetEditStore
	read   *AssetRead
	update *AssetUpdate
	jobs   ports.AssetEditJobs
}

// NewAssetEdits 装配 store/read/update 权限与 jobs 生产者，连接生命周期由上层负责。
func NewAssetEdits(store ports.AssetEditStore, read *AssetRead, update *AssetUpdate, jobs ports.AssetEditJobs) *AssetEdits {
	return &AssetEdits{store, read, update, jobs}
}

// require 在 ctx 下检查 actor 对 id 的原 permission，读使用 asset.read，写使用本人/PIN，不额外要求 asset.update scope。
func (s *AssetEdits) require(ctx context.Context, actor domain.Actor, id, permission string) error {
	var allowed bool
	var e error
	if permission == "asset.read" {
		allowed, e = s.read.allowed(ctx, actor, id)
	} else {
		elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
		var ids []string
		ids, e = s.update.store.MutableAssetIDs(ctx, actor.User.ID, []string{id}, elevated)
		allowed = stringSet(ids)[id]
	}
	if e != nil {
		return e
	}
	if !allowed || strings.ToLower(id) != id {
		return fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return nil
}

// Get 在 ctx 下为 actor 读取 id 的原序列，不因编辑 scope 而泄漏无权资产。
func (s *AssetEdits) Get(ctx context.Context, actor domain.Actor, id string) ([]domain.AssetEdit, error) {
	if e := s.require(ctx, actor, id, "asset.read"); e != nil {
		return nil, e
	}
	return s.store.AssetEdits(ctx, id)
}

// Replace 在 ctx 下校验 actor/id 图片类型及 crop 边界，事务替换 edits 后投递原 worker；任务失败不撤销已提交编辑。
func (s *AssetEdits) Replace(ctx context.Context, actor domain.Actor, id string, edits []domain.AssetEdit) ([]domain.AssetEdit, error) {
	if e := s.require(ctx, actor, id, "asset.edit.create"); e != nil {
		return nil, e
	}
	state, e := s.store.AssetEditState(ctx, id)
	if errors.Is(e, ports.ErrNotFound) {
		return nil, fault(domain.Invalid, "Asset not found")
	}
	if e != nil {
		return nil, e
	}
	if state.Type != "IMAGE" {
		return nil, fault(domain.Invalid, "Only images can be edited")
	}
	if state.MotionID != nil {
		return nil, fault(domain.Invalid, "Editing live photos is not supported")
	}
	if (state.ProjectionType != nil && *state.ProjectionType == "EQUIRECTANGULAR") || strings.HasSuffix(strings.ToLower(state.OriginalFileName), ".insp") {
		return nil, fault(domain.Invalid, "Editing panorama images is not supported")
	}
	if strings.HasSuffix(strings.ToLower(state.OriginalPath), ".gif") {
		return nil, fault(domain.Invalid, "Editing GIF images is not supported")
	}
	if strings.HasSuffix(strings.ToLower(state.OriginalPath), ".svg") {
		return nil, fault(domain.Invalid, "Editing SVG images is not supported")
	}
	width, height := state.Width, state.Height
	if state.Orientation != nil {
		switch *state.Orientation {
		case "5", "6", "7", "8", "-90", "90":
			width, height = height, width
		}
	}
	if width == 0 || height == 0 {
		return nil, fault(domain.Invalid, "Asset dimensions are not available for editing")
	}
	for index, edit := range edits {
		if edit.Action != "crop" {
			continue
		}
		if index != 0 {
			return nil, fault(domain.Invalid, "Crop action must be the first edit action")
		}
		var crop domain.FaceEditParameters
		if e = json.Unmarshal(edit.Parameters, &crop); e != nil {
			return nil, e
		}
		if crop.X+crop.Width > float64(width) || crop.Y+crop.Height > float64(height) {
			return nil, fault(domain.Invalid, "Crop parameters are out of bounds")
		}
	}
	rows, e := s.store.ReplaceAssetEdits(ctx, id, edits)
	if e != nil {
		return nil, e
	}
	e = s.jobs.GenerateEditedThumbnails(ctx, id)
	return rows, e
}

// Delete 在 ctx 下为 actor 清空 id 编辑并生产原恢复任务；不删除原片或直接操作派生文件。
func (s *AssetEdits) Delete(ctx context.Context, actor domain.Actor, id string) error {
	if e := s.require(ctx, actor, id, "asset.edit.delete"); e != nil {
		return e
	}
	if _, e := s.update.store.MutationState(ctx, id); e != nil {
		if errors.Is(e, ports.ErrNotFound) {
			return fault(domain.Invalid, "Asset not found")
		}
		return e
	}
	if _, e := s.store.ReplaceAssetEdits(ctx, id, []domain.AssetEdit{}); e != nil {
		return e
	}
	return s.jobs.GenerateEditedThumbnails(ctx, id)
}
