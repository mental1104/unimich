package application

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerWorkflowAssets 将插件 changes.asset 投影到现有资产编辑应用，不绕过 EXIF 锁和旁车事件。
type WorkerWorkflowAssets struct{ update *AssetUpdate }

// NewWorkerWorkflowAssets 复用 update；只允许原工作流 write 明确列出的字段。
func NewWorkerWorkflowAssets(update *AssetUpdate) *WorkerWorkflowAssets {
	return &WorkerWorkflowAssets{update: update}
}

// WriteWorkerWorkflowAsset 为 owner 编辑 id，null 的日期/GPS/描述按原 ?? undefined 忽略，rating null 保留。
func (s *WorkerWorkflowAssets) WriteWorkerWorkflowAsset(ctx context.Context, owner, id string, raw json.RawMessage) error {
	// 原属性访问对 JSON 标量/数组得到 undefined；仍执行空编辑，而非提前伪造插件协议错误。
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] != '{' {
		raw = json.RawMessage(`{}`)
	}
	var input struct {
		Favorite   *bool   `json:"isFavorite"`
		Visibility *string `json:"visibility"`
		EXIF       struct {
			Date        *string         `json:"dateTimeOriginal"`
			Latitude    *float64        `json:"latitude"`
			Longitude   *float64        `json:"longitude"`
			Description *string         `json:"description"`
			Rating      json.RawMessage `json:"rating"`
		} `json:"exifInfo"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return err
	}
	patch := domain.AssetUpdate{Fields: domain.AssetFieldsPatch{Favorite: input.Favorite, Visibility: input.Visibility}, EXIF: domain.EXIFPatch{Date: input.EXIF.Date, Latitude: input.EXIF.Latitude, Longitude: input.EXIF.Longitude, Description: input.EXIF.Description}}
	if len(input.EXIF.Rating) != 0 {
		patch.EXIF.RatingSet = true
		if err := json.Unmarshal(input.EXIF.Rating, &patch.EXIF.Rating); err != nil {
			return err
		}
	}
	// 原工作流写回使用 dummy session 与 hasElevatedPermission=true；沿现 Go PIN 权限表达同等能力。
	elevated := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	actor := domain.Actor{User: domain.User{ID: owner}, Session: &domain.Session{ID: "00000000-0000-0000-0000-000000000000", PINExpiresAt: &elevated}}
	_, err := s.update.Single(ctx, actor, id, patch)
	return err
}
