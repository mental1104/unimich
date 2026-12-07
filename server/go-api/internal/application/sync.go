package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strconv"
	"strings"
	"time"
)

// Sync 维护会话确认并下发真实增量，不在发送成功后自行推进客户端确认。
type Sync struct{ store ports.SyncStore }

// NewSync 为 store 构造同步用例，不读取或清理任何检查点。
func NewSync(store ports.SyncStore) *Sync { return &Sync{store: store} }

// syncSession 取 actor 的真实会话 ID，API Key 即使具备 scope 也按原服务拒绝。
func syncSession(actor domain.Actor) (string, error) {
	if actor.Session == nil {
		return "", fault(domain.Forbidden, "Sync endpoints cannot be used with API keys")
	}
	return actor.Session.ID, nil
}

// Acks 在 ctx 下读取 actor 当前会话的确认，不能从请求指定他人会话。
func (s *Sync) Acks(ctx context.Context, actor domain.Actor) ([]domain.SyncAck, error) {
	id, e := syncSession(actor)
	if e != nil {
		return nil, e
	}
	return s.store.SyncAcks(ctx, id)
}

// SetAcks 在 ctx 下按原顺序处理 actor 的 acks，同类型最后一个值生效；reset 立即清除并忽略后续项。
func (s *Sync) SetAcks(ctx context.Context, actor domain.Actor, acks []string) error {
	id, e := syncSession(actor)
	if e != nil {
		return e
	}
	values := []domain.SyncAck{}
	positions := map[string]int{}
	for _, ack := range acks {
		parts := strings.SplitN(ack, "|", 4)
		kind := parts[0]
		if kind == "SyncResetV1" {
			return s.store.ResetSync(ctx, id)
		}
		if !syncEntity(kind) {
			return fault(domain.Invalid, "Invalid ack type: "+kind)
		}
		value := domain.SyncAck{Type: kind, Ack: ack}
		if index, ok := positions[kind]; ok {
			values[index] = value
		} else {
			positions[kind] = len(values)
			values = append(values, value)
		}
	}
	return s.store.SetSyncAcks(ctx, id, values)
}

// DeleteAcks 在 ctx 下只清除 actor 本会话的 types，nil 沿用原全部删除语义。
func (s *Sync) DeleteAcks(ctx context.Context, actor domain.Actor, types []string) error {
	id, e := syncSession(actor)
	if e != nil {
		return e
	}
	return s.store.DeleteSyncAcks(ctx, id, types)
}

// syncEntity 检查 kind 是否属于原协议全部实体，不能因未实现对应流就拒绝合法确认类型。
func syncEntity(kind string) bool {
	for _, value := range domain.SyncEntityTypes {
		if value == kind {
			return true
		}
	}
	return false
}

// Stream 在 ctx 下按 actor 当前会话和 request 的类型下发帧，emit 同步写入并传播背压/断连错误。
func (s *Sync) Stream(ctx context.Context, actor domain.Actor, request domain.SyncRequest, emit func(domain.SyncFrame) error) error {
	sessionID, e := syncSession(actor)
	if e != nil {
		return e
	}
	if request.Reset {
		if e = s.store.ResetSync(ctx, sessionID); e != nil {
			return e
		}
	}
	pending, e := s.store.SyncPending(ctx, sessionID)
	if e != nil {
		return e
	}
	if pending {
		return emit(domain.SyncFrame{Type: "SyncResetV1", Ack: "SyncResetV1|reset", Data: domain.SyncEmpty{}})
	}
	saved, e := s.store.SyncAcks(ctx, sessionID)
	if e != nil {
		return e
	}
	checkpoints := map[string]string{}
	for _, ack := range saved {
		checkpoints[ack.Type] = ack.Ack
	}
	if staleSync(checkpoints["SyncCompleteV1"]) {
		return emit(domain.SyncFrame{Type: "SyncResetV1", Ack: "SyncResetV1|reset", Data: domain.SyncEmpty{}})
	}
	nowID, e := s.store.SyncNow(ctx)
	if e != nil {
		return e
	}
	requested := map[string]bool{}
	for _, kind := range request.Types {
		requested[kind] = true
	}
	for _, kind := range domain.SyncTypesOrder {
		if !requested[kind] {
			continue
		}
		if e = s.streamType(ctx, actor.User.ID, sessionID, nowID, kind, checkpoints, emit); e != nil {
			return e
		}
	}
	return emit(domain.SyncFrame{Type: "SyncCompleteV1", Ack: "SyncCompleteV1|" + nowID, Data: domain.SyncEmpty{}})
}

// staleSync 按原 UUID v7 前十二位时间判断 ack 是否早于 30 天；无效时间不伪造成已过期。
func staleSync(ack string) bool {
	if ack == "" {
		return false
	}
	parts := strings.SplitN(ack, "|", 3)
	if len(parts) < 2 {
		return false
	}
	digits := strings.ReplaceAll(parts[1], "-", "")
	if len(digits) > 12 {
		digits = digits[:12]
	}
	end := 0
	for end < len(digits) {
		c := digits[end]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			break
		}
		end++
	}
	if end == 0 {
		return false
	}
	millis, e := strconv.ParseUint(digits[:end], 16, 64)
	return e == nil && time.UnixMilli(int64(millis)).Before(time.Now().Add(-30*24*time.Hour))
}

// syncAfter 从 checkpoints 读取 kind 的原始位置，只解析第二段；服务端没有擅自增加 ack UUID 验证。
func syncAfter(checkpoints map[string]string, kind string) (*string, error) {
	ack, ok := checkpoints[kind]
	if !ok {
		return nil, nil
	}
	parts := strings.SplitN(ack, "|", 3)
	if len(parts) < 2 {
		return nil, errors.New("invalid saved synchronization checkpoint")
	}
	value := parts[1]
	return &value, nil
}

// streamType 在 ctx 下下发 kind 对应的真实变化；userID/nowID 限定窗口，checkpoints 只读，emit 返回写入结果。
func (s *Sync) streamType(ctx context.Context, userID, sessionID, nowID, kind string, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	switch kind {
	case "AssetsV1":
		return fault(domain.Invalid, "SyncRequestType.AssetsV1 is deprecated, use SyncRequestType.AssetsV2 instead")
	case "PartnerAssetsV1":
		return fault(domain.Invalid, "SyncRequestType.PartnerAssetsV1 is deprecated, use SyncRequestType.PartnerAssetsV2 instead")
	case "AlbumAssetsV1":
		return fault(domain.Invalid, "SyncRequestType.AlbumAssetsV1 is deprecated, use SyncRequestType.AlbumAssetsV2 instead")
	case "AssetFacesV1":
		return fault(domain.Invalid, "SyncRequestType.AssetFacesV1 is deprecated, use SyncRequestType.AssetFacesV2 instead")
	case "AssetsV2":
		if e := s.assetDeletes(ctx, userID, nowID, checkpoints, emit); e != nil {
			return e
		}
		return s.assets(ctx, userID, nowID, checkpoints, emit)
	case "AssetExifsV1":
		return s.exifs(ctx, userID, nowID, checkpoints, emit)
	case "AuthUsersV1", "AuthUsersV2", "UsersV1":
		return s.users(ctx, userID, nowID, kind, checkpoints, emit)
	case "PartnersV1", "StacksV1", "PartnerAssetsV2", "PartnerStacksV1", "AlbumAssetsV2", "AlbumsV1", "AlbumsV2", "AlbumUsersV1", "AlbumToAssetsV1", "AlbumAssetExifsV1", "AssetOcrV1", "PartnerAssetExifsV1", "MemoriesV1", "MemoriesV2", "MemoryToAssetsV1", "MemoryToAssetsV2", "PeopleV1", "AssetFacesV2", "AssetFacesV3", "UserMetadataV1", "AssetMetadataV1", "AssetEditsV1":
		return s.streamAdditional(ctx, userID, sessionID, nowID, kind, checkpoints, emit)
	default:
		return errors.New("synchronization entity is not implemented")
	}
}

// assets 在 ctx 下按 userID/nowID 和已确认位置分页发送本人资产；emit 成功不写检查点。
func (s *Sync) assets(ctx context.Context, userID, nowID string, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	after, e := syncAfter(checkpoints, "AssetV2")
	if e != nil {
		return e
	}
	for {
		rows, e := s.store.SyncAssets(ctx, userID, nowID, after)
		if e != nil {
			return e
		}
		for _, row := range rows {
			if e = emit(domain.SyncFrame{Type: "AssetV2", Ack: "AssetV2|" + row.UpdateID, Data: row}); e != nil {
				return e
			}
			value := row.UpdateID
			after = &value
		}
		if len(rows) < domain.SyncPageSize {
			return nil
		}
	}
}

// assetDeletes 在 ctx 下先下发 userID 的 nowID 前永久删除审计，emit 错误立即停止后续批次。
func (s *Sync) assetDeletes(ctx context.Context, userID, nowID string, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	after, e := syncAfter(checkpoints, "AssetDeleteV1")
	if e != nil {
		return e
	}
	for {
		rows, e := s.store.SyncAssetDeletes(ctx, userID, nowID, after)
		if e != nil {
			return e
		}
		for _, row := range rows {
			if e = emit(domain.SyncFrame{Type: "AssetDeleteV1", Ack: "AssetDeleteV1|" + row.UpdateID, Data: row}); e != nil {
				return e
			}
			value := row.UpdateID
			after = &value
		}
		if len(rows) < domain.SyncPageSize {
			return nil
		}
	}
}

// exifs 在 ctx 下按 userID/nowID 和 EXIF 独立确认分页发送，不能借资产确认跳过 EXIF 变化。
func (s *Sync) exifs(ctx context.Context, userID, nowID string, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	after, e := syncAfter(checkpoints, "AssetExifV1")
	if e != nil {
		return e
	}
	for {
		rows, e := s.store.SyncEXIFs(ctx, userID, nowID, after)
		if e != nil {
			return e
		}
		for _, row := range rows {
			if e = emit(domain.SyncFrame{Type: "AssetExifV1", Ack: "AssetExifV1|" + row.UpdateID, Data: row}); e != nil {
				return e
			}
			value := row.UpdateID
			after = &value
		}
		if len(rows) < domain.SyncPageSize {
			return nil
		}
	}
}

// users 在 ctx 下发送 kind 规定的公开用户或本人私有用户，userID/nowID 与 checkpoints 控制窗口。
func (s *Sync) users(ctx context.Context, userID, nowID, kind string, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	if kind == "UsersV1" {
		after, e := syncAfter(checkpoints, "UserDeleteV1")
		if e != nil {
			return e
		}
		for {
			rows, e := s.store.SyncUserDeletes(ctx, nowID, after)
			if e != nil {
				return e
			}
			for _, row := range rows {
				if e = emit(domain.SyncFrame{Type: "UserDeleteV1", Ack: "UserDeleteV1|" + row.UpdateID, Data: row}); e != nil {
					return e
				}
				value := row.UpdateID
				after = &value
			}
			if len(rows) < domain.SyncPageSize {
				break
			}
		}
	}
	entity := "UserV1"
	if kind == "AuthUsersV1" {
		entity = "AuthUserV1"
	}
	if kind == "AuthUsersV2" {
		entity = "AuthUserV2"
	}
	after, e := syncAfter(checkpoints, entity)
	if e != nil {
		return e
	}
	for {
		rows, e := s.store.SyncUsers(ctx, userID, nowID, after, kind != "UsersV1")
		if e != nil {
			return e
		}
		for _, row := range rows {
			if e = emit(domain.SyncFrame{Type: entity, Ack: entity + "|" + row.UpdateID, Data: row}); e != nil {
				return e
			}
			value := row.UpdateID
			after = &value
		}
		if len(rows) < domain.SyncPageSize {
			return nil
		}
	}
}
