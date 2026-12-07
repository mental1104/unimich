package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AssetUpdate 保留核心/EXIF/旁车的原阶段顺序，不让 API 进程直接覆盖文件或提前解锁编辑值。
type AssetUpdate struct {
	events    ports.ClientEvents
	store     ports.AssetUpdateStore
	jobs      ports.SidecarJobs
	showJobs  ports.AssetShowJobs
	read      *AssetRead
	mediaRoot string
}

// NewAssetUpdate 为 store/jobs/read/events/showJobs 构造用例；mediaRoot 识别原 Android motion 路径。
// events 接收写入后的通知，showJobs 把解除关联的视频交给原 worker 生成缩略图并通知显示。
func NewAssetUpdate(store ports.AssetUpdateStore, jobs ports.SidecarJobs, read *AssetRead, mediaRoot string, events ports.ClientEvents, showJobs ports.AssetShowJobs) *AssetUpdate {
	return &AssetUpdate{events: events, store: store, jobs: jobs, showJobs: showJobs, read: read, mediaRoot: mediaRoot}
}

// requireMutable 在 ctx 下确认 actor 对 ids 全部具有原 owner/PIN 权限，任何混合批次失败都发生在写入前。
func (s *AssetUpdate) requireMutable(ctx context.Context, actor domain.Actor, ids []string) error {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	allowed, e := s.store.MutableAssetIDs(ctx, actor.User.ID, ids, elevated)
	if e != nil {
		return e
	}
	lookup := stringSet(allowed)
	for _, id := range ids {
		if !lookup[id] {
			return fault(domain.Invalid, "Not found or no asset.update access")
		}
	}
	return nil
}

// Single 在 ctx 下为 actor 更新 id；update 的阶段与原单项实现一致，最终详情仍经读取权限校验。
func (s *AssetUpdate) Single(ctx context.Context, actor domain.Actor, id string, update domain.AssetUpdate) (domain.AssetDetail, error) {
	if e := s.requireMutable(ctx, actor, []string{id}); e != nil {
		return domain.AssetDetail{}, e
	}
	var previous *domain.AssetMutationState
	if update.Fields.SetMotion {
		if update.Fields.MotionID != nil {
			motionID := *update.Fields.MotionID
			if e := s.requireMutable(ctx, actor, []string{motionID}); e != nil {
				return domain.AssetDetail{}, e
			}
			motion, e := s.store.MutationState(ctx, motionID)
			if e != nil {
				return domain.AssetDetail{}, e
			}
			if motion.Type != "VIDEO" {
				return domain.AssetDetail{}, fault(domain.Invalid, "Live photo video must be a video")
			}
			if motion.Visibility == "timeline" {
				hidden := "hidden"
				if _, e = s.store.PatchAssetFields(ctx, actor.User.ID, []string{motionID}, domain.AssetFieldsPatch{Visibility: &hidden}); e != nil {
					return domain.AssetDetail{}, e
				}
				// 仅 timeline -> hidden 时发事件；重复关联已隐藏的视频不重复通知。
				if e = s.events.AssetHidden(ctx, actor.User.ID, motionID); e != nil {
					return domain.AssetDetail{}, e
				}
			}
		} else {
			asset, e := s.store.MutationState(ctx, id)
			if e != nil {
				return domain.AssetDetail{}, e
			}
			if asset.MotionID != nil {
				motion, e := s.store.MutationState(ctx, *asset.MotionID)
				if e != nil && !errors.Is(e, ports.ErrNotFound) {
					return domain.AssetDetail{}, e
				}
				if e == nil {
					if strings.HasPrefix(motion.OriginalPath, filepath.Join(s.mediaRoot, "encoded-video")) {
						return domain.AssetDetail{}, fault(domain.Invalid, "Cannot unlink Android motion photos")
					}
					previous = &motion
				}
			}
		}
	}
	exif := update.EXIF
	if exif.Date != nil {
		exif.Zone = fixedAssetZone(*exif.Date)
	}
	if editedEXIF(exif) {
		if e := s.store.PatchEXIF(ctx, actor.User.ID, []string{id}, exif, true); e != nil {
			return domain.AssetDetail{}, e
		}
		if _, e := s.jobs.WriteSidecar(ctx, id); e != nil {
			return domain.AssetDetail{}, e
		}
	}
	if _, e := s.store.PatchAssetFields(ctx, actor.User.ID, []string{id}, update.Fields); e != nil {
		return domain.AssetDetail{}, e
	}
	if previous != nil {
		asset, e := s.store.MutationState(ctx, id)
		if e != nil {
			return domain.AssetDetail{}, e
		}
		if _, e = s.store.PatchAssetFields(ctx, actor.User.ID, []string{previous.ID}, domain.AssetFieldsPatch{Visibility: &asset.Visibility}); e != nil {
			return domain.AssetDetail{}, e
		}
		if e = s.showJobs.ShowAsset(ctx, previous.ID); e != nil {
			return domain.AssetDetail{}, e
		}
	}
	// 非 EXIF 更新按原行为先发送裸资产事件，再尝试最终详情读取；锁定后的读取失败不能吞掉已发生的事件。
	if !editedEXIF(exif) {
		row, e := s.store.UpdatedAssetRecord(ctx, id, true)
		if e != nil {
			return domain.AssetDetail{}, e
		}
		if e = s.events.AssetUpdated(ctx, actor, row); e != nil {
			return domain.AssetDetail{}, e
		}
	}
	return s.read.Detail(ctx, actor, id)
}

// Bulk 在 ctx 下按 actor 对 update.IDs 的完整权限写入，保留先 EXIF/时区、后核心/相簿、最后旁车的顺序。
func (s *AssetUpdate) Bulk(ctx context.Context, actor domain.Actor, update domain.AssetUpdate) error {
	if e := s.requireMutable(ctx, actor, update.IDs); e != nil {
		return e
	}
	sidecar := editedEXIF(update.EXIF)
	if sidecar {
		if e := s.store.PatchEXIF(ctx, actor.User.ID, update.IDs, update.EXIF, false); e != nil {
			return e
		}
	}
	zone := update.Zone
	if zone == nil && update.EXIF.Date != nil {
		zone = fixedAssetZone(*update.EXIF.Date)
	}
	delta := int64(0)
	if update.Relative != nil {
		delta = *update.Relative
	}
	if delta != 0 || zone != nil {
		if e := s.store.ShiftEXIF(ctx, actor.User.ID, update.IDs, delta, zone); e != nil {
			return e
		}
		sidecar = true
	}
	if _, e := s.store.PatchAssetFields(ctx, actor.User.ID, update.IDs, update.Fields); e != nil {
		return e
	}
	if update.Fields.Visibility != nil && *update.Fields.Visibility == "locked" {
		if e := s.store.RemoveAssetAlbums(ctx, actor.User.ID, update.IDs); e != nil {
			return e
		}
	}
	if sidecar {
		for _, id := range update.IDs {
			if _, e := s.jobs.WriteSidecar(ctx, id); e != nil {
				return e
			}
		}
	}
	if !sidecar {
		seen := map[string]bool{}
		for _, id := range update.IDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			row, e := s.store.UpdatedAssetRecord(ctx, id, false)
			if e != nil {
				return e
			}
			if e = s.events.AssetUpdated(ctx, actor, row); e != nil {
				return e
			}
		}
	}
	return nil
}

// editedEXIF 判断 patch 是否包含原可写 EXIF 字段；显式 null 评级与空 description 都需要旁车处理。
func editedEXIF(patch domain.EXIFPatch) bool {
	return patch.Description != nil || patch.Date != nil || patch.Latitude != nil || patch.Longitude != nil || patch.RatingSet || patch.Zone != nil
}

// assetFixedZoneShape 沿用当前 Luxon ISO 日期/时间及显式偏移形状，只提取固定区，不把 IANA 括号区当固定区。
// 日期有效性与原写入一致，由 PostgreSQL 解析；无显式偏移时不覆盖原 EXIF timeZone。
var assetFixedZoneShape = regexp.MustCompile(`^(?:(?:[+-][0-9]{6}|[0-9]{4})(?:-?[0-9]{2}(?:-?[0-9]{2})?)?|[0-9]{4}-?W[0-9]{2}(?:-?[0-9])?|[0-9]{4}-?[0-9]{3})[Tt][0-9]{2}(?::?[0-9]{2}(?::?[0-9]{2}(?:[.,][0-9]{1,30})?)?)?([Zz]|[+-][0-9]{2}(?::?[0-9]{2})?)$`)

// fixedAssetZone 从 value 的显式 ISO 偏移提取原 UTC/UTC±h[:mm] 名称，返回 nil 表示不覆盖既有时区。
func fixedAssetZone(value string) *string {
	matches := assetFixedZoneShape.FindStringSubmatch(value)
	if len(matches) < 2 {
		return nil
	}
	offset := matches[1]
	zone := "UTC"
	if offset != "Z" && offset != "z" {
		sign := offset[:1]
		digits := strings.ReplaceAll(offset[1:], ":", "")
		hours, _ := strconv.Atoi(digits[:2])
		minutes := 0
		if len(digits) > 2 {
			minutes, _ = strconv.Atoi(digits[2:])
		}
		total := hours*60 + minutes
		if total != 0 {
			zone = fmt.Sprintf("UTC%s%d", sign, total/60)
			if total%60 != 0 {
				zone += fmt.Sprintf(":%d", total%60)
			}
		}
	}
	return &zone
}
