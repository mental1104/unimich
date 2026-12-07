package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// syncEntityPlan 是原普通实体的固定删除/更新顺序，不是可扩展运行时注册器。
type syncEntityPlan struct {
	deleteQuery, upsertQuery domain.SyncReadQuery
	deleteType, upsertType   string
	albumVersion             int
	onThisDayOnly            bool
}

// syncAdditionalPlan 把原请求类型映射到明确的sqlc查询和实体标签；未知类型不能退化成空流成功。
func syncAdditionalPlan(kind string) (syncEntityPlan, bool) {
	switch kind {
	case "PartnersV1":
		return syncEntityPlan{deleteQuery: domain.SyncQueryPartnerGetDeletes, upsertQuery: domain.SyncQueryPartnerGetUpserts, deleteType: "PartnerDeleteV1", upsertType: "PartnerV1"}, true
	case "StacksV1":
		return syncEntityPlan{deleteQuery: domain.SyncQueryStackGetDeletes, upsertQuery: domain.SyncQueryStackGetUpserts, deleteType: "StackDeleteV1", upsertType: "StackV1"}, true
	case "AlbumsV1", "AlbumsV2":
		version, entity := 2, "AlbumV2"
		if kind == "AlbumsV1" {
			version, entity = 1, "AlbumV1"
		}
		return syncEntityPlan{deleteQuery: domain.SyncQueryAlbumGetDeletes, upsertQuery: domain.SyncQueryAlbumGetUpserts, deleteType: "AlbumDeleteV1", upsertType: entity, albumVersion: version}, true
	case "MemoriesV1", "MemoriesV2":
		entity := "MemoryV2"
		if kind == "MemoriesV1" {
			entity = "MemoryV1"
		}
		return syncEntityPlan{deleteQuery: domain.SyncQueryMemoryGetDeletes, upsertQuery: domain.SyncQueryMemoryGetUpserts, deleteType: "MemoryDeleteV1", upsertType: entity, onThisDayOnly: kind == "MemoriesV1"}, true
	case "MemoryToAssetsV1", "MemoryToAssetsV2":
		query, entity := domain.SyncQueryMemoryToAssetGetUpserts, "MemoryToAssetV2"
		if kind == "MemoryToAssetsV1" {
			query, entity = domain.SyncQueryMemoryToAssetGetUpsertsV1, "MemoryToAssetV1"
		}
		return syncEntityPlan{deleteQuery: domain.SyncQueryMemoryToAssetGetDeletes, upsertQuery: query, deleteType: "MemoryToAssetDeleteV1", upsertType: entity}, true
	case "PeopleV1":
		return syncEntityPlan{deleteQuery: domain.SyncQueryPersonGetDeletes, upsertQuery: domain.SyncQueryPersonGetUpserts, deleteType: "PersonDeleteV1", upsertType: "PersonV1"}, true
	case "AssetFacesV2", "AssetFacesV3":
		deletes, upserts, entity := domain.SyncQueryAssetFaceGetDeletesV2, domain.SyncQueryAssetFaceGetUpsertsV2, "AssetFaceV2"
		if kind == "AssetFacesV3" {
			deletes, upserts, entity = domain.SyncQueryAssetFaceGetDeletesV3, domain.SyncQueryAssetFaceGetUpsertsV3, "AssetFaceV3"
		}
		return syncEntityPlan{deleteQuery: deletes, upsertQuery: upserts, deleteType: "AssetFaceDeleteV1", upsertType: entity}, true
	case "UserMetadataV1":
		return syncEntityPlan{deleteQuery: domain.SyncQueryUserMetadataGetDeletes, upsertQuery: domain.SyncQueryUserMetadataGetUpserts, deleteType: "UserMetadataDeleteV1", upsertType: "UserMetadataV1"}, true
	case "AssetMetadataV1":
		return syncEntityPlan{deleteQuery: domain.SyncQueryAssetMetadataGetDeletes, upsertQuery: domain.SyncQueryAssetMetadataGetUpserts, deleteType: "AssetMetadataDeleteV1", upsertType: "AssetMetadataV1"}, true
	case "AssetEditsV1":
		return syncEntityPlan{deleteQuery: domain.SyncQueryAssetEditGetDeletes, upsertQuery: domain.SyncQueryAssetEditGetUpserts, deleteType: "AssetEditDeleteV1", upsertType: "AssetEditV1"}, true
	case "AssetOcrV1":
		return syncEntityPlan{deleteQuery: domain.SyncQueryAssetOcrGetDeletes, upsertQuery: domain.SyncQueryAssetOcrGetUpserts, deleteType: "AssetOcrDeleteV1", upsertType: "AssetOcrV1"}, true
	default:
		return syncEntityPlan{}, false
	}
}

// syncProjectionString 从固定投影读取确切字符串，未知/空类型不伪造用户、相簿或回填范围。
func syncProjectionString(data domain.SyncProjection, key string) (string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data.JSON, &fields); err != nil {
		return "", err
	}
	var value string
	if err := json.Unmarshal(fields[key], &value); err != nil {
		return "", err
	}
	return value, nil
}

// syncReadPages 在ctx下每次读取至多256行并同步emit，只有消费成功后才推进本次内存游标，不写客户端ACK。
func (s *Sync) syncReadPages(ctx context.Context, query domain.SyncReadQuery, options domain.SyncReadOptions, emit func(domain.SyncProjectionRow) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := s.store.SyncProjectionPage(ctx, query, options)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err = emit(row); err != nil {
				return err
			}
		}
		if len(rows) < domain.SyncPageSize {
			return nil
		}
		lastRow := rows[len(rows)-1]
		last := lastRow.Cursor
		if last == "" || options.AfterID != nil && *options.AfterID == last && (lastRow.TieID == "" || options.AfterTieID != nil && *options.AfterTieID == lastRow.TieID) {
			return errors.New("synchronization cursor did not advance")
		}
		options.AfterID = &last
		// 相簿更新可能重复同一资产游标；仅本次流的下一页附带关联键，不能写进客户端ACK。
		options.AfterTieID = nil
		if lastRow.TieID != "" {
			tie := lastRow.TieID
			options.AfterTieID = &tie
		}
	}
}

// syncProjectedEntity 以原检查点读取固定实体页；frameType只来自原协议枚举，transform仅处理该版本明确的兼容字段。
func (s *Sync) syncProjectedEntity(ctx context.Context, userID, nowID string, query domain.SyncReadQuery, frameType string, checkpoints map[string]string, emit func(domain.SyncFrame) error, transform func(domain.SyncProjectionRow) (domain.SyncProjection, bool, error)) error {
	if query == "" {
		return nil
	}
	after, err := syncAfter(checkpoints, frameType)
	if err != nil {
		return err
	}
	return s.syncReadPages(ctx, query, domain.SyncReadOptions{UserID: userID, NowID: nowID, AfterID: after}, func(row domain.SyncProjectionRow) error {
		data, keep := row.Data, true
		if transform != nil {
			var err error
			data, keep, err = transform(row)
			if err != nil {
				return err
			}
		}
		if !keep {
			return nil
		}
		return emit(domain.SyncFrame{Type: frameType, Ack: frameType + "|" + row.Cursor, Data: data})
	})
}

// syncOrdinary 在ctx下执行原删除先于更新的顺序；旧相簿补ownerId，旧回忆只发on_this_day，不能静默扩大可见范围。
func (s *Sync) syncOrdinary(ctx context.Context, userID, nowID string, plan syncEntityPlan, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	if err := s.syncProjectedEntity(ctx, userID, nowID, plan.deleteQuery, plan.deleteType, checkpoints, emit, nil); err != nil {
		return err
	}
	return s.syncProjectedEntity(ctx, userID, nowID, plan.upsertQuery, plan.upsertType, checkpoints, emit, func(row domain.SyncProjectionRow) (domain.SyncProjection, bool, error) {
		if plan.onThisDayOnly {
			kind, err := syncProjectionString(row.Data, "type")
			if err != nil {
				return domain.SyncProjection{}, false, err
			}
			if kind != "on_this_day" {
				return row.Data, false, nil
			}
		}
		if plan.albumVersion == 0 {
			return row.Data, true, nil
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(row.Data.JSON, &fields); err != nil {
			return domain.SyncProjection{}, false, err
		}
		if string(fields["description"]) == "null" {
			fields["description"] = json.RawMessage(`""`)
		}
		if plan.albumVersion == 1 {
			id, err := syncProjectionString(row.Data, "id")
			if err != nil {
				return domain.SyncProjection{}, false, err
			}
			members, err := s.store.SyncProjectionPage(ctx, domain.SyncQueryAlbumGetAlbumUsers, domain.SyncReadOptions{OriginID: id})
			if err != nil {
				return domain.SyncProjection{}, false, err
			}
			found := false
			for _, member := range members {
				role, err := syncProjectionString(member.Data, "role")
				if err != nil {
					return domain.SyncProjection{}, false, err
				}
				if role == "owner" {
					owner, err := syncProjectionString(member.Data, "userId")
					if err != nil {
						return domain.SyncProjection{}, false, err
					}
					fields["ownerId"], _ = json.Marshal(owner)
					found = true
					break
				}
			}
			if !found {
				return domain.SyncProjection{}, false, errors.New("synchronized album owner missing")
			}
		}
		raw, err := json.Marshal(fields)
		return domain.SyncProjection{JSON: raw}, true, err
	})
}

// syncBackfillPlan 保存原相簿/伙伴回填查询及实体名；只在固定请求switch中构造。
type syncBackfillPlan struct {
	origins, backfill, upserts, deletes               domain.SyncReadQuery
	originField, backfillType, upsertType, deleteType string
}

// syncBackfillCheckpoint 取原三段ACK：空extra等同无起点，complete只在同一createId时跳过。
func syncBackfillCheckpoint(checkpoints map[string]string, kind string) (create string, start *string) {
	parts := strings.Split(checkpoints[kind], "|")
	if len(parts) > 1 {
		create = parts[1]
	}
	if len(parts) > 2 && parts[2] != "" {
		start = &parts[2]
	}
	return
}

// syncBackfill 在ctx下读取新关系并回填既有记录；无数据ACK时按原版保存最后关系complete，不伪造已发送数据。
func (s *Sync) syncBackfill(ctx context.Context, userID, sessionID, nowID string, plan syncBackfillPlan, end *string, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	create, start := syncBackfillCheckpoint(checkpoints, plan.backfillType)
	var after *string
	if create != "" {
		after = &create
	}
	origins, err := s.store.SyncProjectionPage(ctx, plan.origins, domain.SyncReadOptions{UserID: userID, NowID: nowID, AfterID: after})
	if err != nil {
		return err
	}
	if end == nil {
		if len(origins) == 0 {
			return nil
		}
		last := origins[len(origins)-1].Cursor
		return s.store.SetSyncAcks(ctx, sessionID, []domain.SyncAck{{Type: plan.backfillType, Ack: plan.backfillType + "|" + last + "|complete"}})
	}
	for _, origin := range origins {
		if origin.Cursor == create && start != nil && *start == "complete" {
			continue
		}
		var from *string
		if origin.Cursor == create {
			from = start
		}
		id, err := syncProjectionString(origin.Data, plan.originField)
		if err != nil {
			return err
		}
		err = s.syncReadPages(ctx, plan.backfill, domain.SyncReadOptions{UserID: userID, NowID: nowID, AfterID: from, BeforeID: *end, OriginID: id}, func(row domain.SyncProjectionRow) error {
			return emit(domain.SyncFrame{Type: plan.backfillType, Ack: plan.backfillType + "|" + origin.Cursor + "|" + row.Cursor, Data: row.Data})
		})
		if err != nil {
			return err
		}
		if err = emit(domain.SyncFrame{Type: "SyncAckV1", Ack: plan.backfillType + "|" + origin.Cursor + "|complete", Data: domain.SyncEmpty{}}); err != nil {
			return err
		}
	}
	return nil
}

// streamAdditional 覆盖原31类型中补充的22分支；每个分支按原删除/回填/更新/创建与ACK顺序执行。
func (s *Sync) streamAdditional(ctx context.Context, userID, sessionID, nowID, kind string, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	if plan, ok := syncAdditionalPlan(kind); ok {
		return s.syncOrdinary(ctx, userID, nowID, plan, checkpoints, emit)
	}
	plan := syncBackfillPlan{}
	switch kind {
	case "PartnerAssetsV2":
		plan = syncBackfillPlan{origins: domain.SyncQueryPartnerGetCreatedAfter, backfill: domain.SyncQueryPartnerAssetGetBackfill, upserts: domain.SyncQueryPartnerAssetGetUpserts, deletes: domain.SyncQueryPartnerAssetGetDeletes, originField: "sharedById", backfillType: "PartnerAssetBackfillV2", upsertType: "PartnerAssetV2", deleteType: "PartnerAssetDeleteV1"}
	case "PartnerAssetExifsV1":
		plan = syncBackfillPlan{origins: domain.SyncQueryPartnerGetCreatedAfter, backfill: domain.SyncQueryPartnerAssetExifGetBackfill, upserts: domain.SyncQueryPartnerAssetExifGetUpserts, originField: "sharedById", backfillType: "PartnerAssetExifBackfillV1", upsertType: "PartnerAssetExifV1"}
	case "PartnerStacksV1":
		plan = syncBackfillPlan{origins: domain.SyncQueryPartnerGetCreatedAfter, backfill: domain.SyncQueryPartnerStackGetBackfill, upserts: domain.SyncQueryPartnerStackGetUpserts, deletes: domain.SyncQueryPartnerStackGetDeletes, originField: "sharedById", backfillType: "PartnerStackBackfillV1", upsertType: "PartnerStackV1", deleteType: "PartnerStackDeleteV1"}
	case "AlbumUsersV1":
		plan = syncBackfillPlan{origins: domain.SyncQueryAlbumGetCreatedAfter, backfill: domain.SyncQueryAlbumUserGetBackfill, upserts: domain.SyncQueryAlbumUserGetUpserts, deletes: domain.SyncQueryAlbumUserGetDeletes, originField: "id", backfillType: "AlbumUserBackfillV1", upsertType: "AlbumUserV1", deleteType: "AlbumUserDeleteV1"}
	case "AlbumToAssetsV1":
		plan = syncBackfillPlan{origins: domain.SyncQueryAlbumGetCreatedAfter, backfill: domain.SyncQueryAlbumToAssetGetBackfill, upserts: domain.SyncQueryAlbumToAssetGetUpserts, deletes: domain.SyncQueryAlbumToAssetGetDeletes, originField: "id", backfillType: "AlbumToAssetBackfillV1", upsertType: "AlbumToAssetV1", deleteType: "AlbumToAssetDeleteV1"}
	case "AlbumAssetsV2", "AlbumAssetExifsV1":
		return s.syncAlbumAssetFlow(ctx, userID, sessionID, nowID, kind, checkpoints, emit)
	default:
		return errors.New("unknown additional synchronization request")
	}
	if err := s.syncProjectedEntity(ctx, userID, nowID, plan.deletes, plan.deleteType, checkpoints, emit, nil); err != nil {
		return err
	}
	end, err := syncAfter(checkpoints, plan.upsertType)
	if err != nil {
		return err
	}
	if err = s.syncBackfill(ctx, userID, sessionID, nowID, plan, end, checkpoints, emit); err != nil {
		return err
	}
	return s.syncProjectedEntity(ctx, userID, nowID, plan.upserts, plan.upsertType, checkpoints, emit, nil)
}

// syncAlbumAssetFlow 在ctx下分别处理相簿资产/EXIF的关联创建游标与实体更新游标，首个创建前发更新窗口ACK。
func (s *Sync) syncAlbumAssetFlow(ctx context.Context, userID, sessionID, nowID, kind string, checkpoints map[string]string, emit func(domain.SyncFrame) error) error {
	plan := syncBackfillPlan{origins: domain.SyncQueryAlbumGetCreatedAfter, originField: "id"}
	var creates, updates domain.SyncReadQuery
	var createType, updateType string
	if kind == "AlbumAssetsV2" {
		plan.backfill, plan.backfillType = domain.SyncQueryAlbumAssetGetBackfill, "AlbumAssetBackfillV2"
		creates, updates = domain.SyncQueryAlbumAssetGetCreates, domain.SyncQueryAlbumAssetGetUpdates
		createType, updateType = "AlbumAssetCreateV2", "AlbumAssetUpdateV2"
	} else {
		plan.backfill, plan.backfillType = domain.SyncQueryAlbumAssetExifGetBackfill, "AlbumAssetExifBackfillV1"
		creates, updates = domain.SyncQueryAlbumAssetExifGetCreates, domain.SyncQueryAlbumAssetExifGetUpdates
		createType, updateType = "AlbumAssetExifCreateV1", "AlbumAssetExifUpdateV1"
	}
	createAfter, err := syncAfter(checkpoints, createType)
	if err != nil {
		return err
	}
	if err = s.syncBackfill(ctx, userID, sessionID, nowID, plan, createAfter, checkpoints, emit); err != nil {
		return err
	}
	if createAfter != nil {
		updateAfter, err := syncAfter(checkpoints, updateType)
		if err != nil {
			return err
		}
		err = s.syncReadPages(ctx, updates, domain.SyncReadOptions{UserID: userID, NowID: nowID, AfterID: updateAfter, BeforeID: *createAfter}, func(row domain.SyncProjectionRow) error {
			return emit(domain.SyncFrame{Type: updateType, Ack: updateType + "|" + row.Cursor, Data: row.Data})
		})
		if err != nil {
			return err
		}
	}
	first := true
	return s.syncReadPages(ctx, creates, domain.SyncReadOptions{UserID: userID, NowID: nowID, AfterID: createAfter}, func(row domain.SyncProjectionRow) error {
		if first {
			if err := emit(domain.SyncFrame{Type: "SyncAckV1", Ack: updateType + "|" + nowID, Data: domain.SyncEmpty{}}); err != nil {
				return err
			}
			first = false
		}
		return emit(domain.SyncFrame{Type: createType, Ack: createType + "|" + row.Cursor, Data: row.Data})
	})
}
