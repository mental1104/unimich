package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"slices"
)

// 内部提取结果只通过有 EXIF 权限的资产响应展示，禁止从通用元数据接口覆盖。
func reservedAssetMetadata(key string) bool {
	return key == "fork.resolve-version" || key == "fork.geo-fill" || key == "fork.white-balance"
}

func reservedMetadataError(key string) error {
	if key == "fork.resolve-version" {
		return fault(domain.Invalid, "Reserved Resolve metadata")
	}
	if key == "fork.geo-fill" {
		return fault(domain.Invalid, "Reserved location metadata")
	}
	return fault(domain.Invalid, "Reserved white balance metadata")
}

// AssetMetadata 保留原 owner/PIN 写入、资产读取和批量重复项检查，不将 JSON 元数据混入 EXIF。
type AssetMetadata struct {
	store  ports.AssetMetadataStore
	read   *AssetRead
	update *AssetUpdate
}

// NewAssetMetadata 组合 store 与既有 read/update 权限，实例不拥有连接生命周期。
func NewAssetMetadata(store ports.AssetMetadataStore, read *AssetRead, update *AssetUpdate) *AssetMetadata {
	return &AssetMetadata{store: store, read: read, update: update}
}

// Read 在 ctx 下为 actor 读取 id 的 key；nil 返回全部，缺失指定键返回原 400 文案。
func (s *AssetMetadata) Read(ctx context.Context, actor domain.Actor, id string, key *string) ([]domain.AssetMetadata, error) {
	allowed, e := s.read.allowed(ctx, actor, id)
	if e != nil {
		return nil, e
	}
	if !allowed {
		return nil, fault(domain.Invalid, "Not found or no asset.read access")
	}
	rows, e := s.store.Metadata(ctx, id, key)
	if e != nil {
		return nil, e
	}
	// 补位批次仅用于本人撤销和写回，不经普通详情或共享读取路径公开。
	rows = slices.DeleteFunc(rows, func(item domain.AssetMetadata) bool { return reservedAssetMetadata(item.Key) })
	if key != nil && len(rows) == 0 {
		return nil, fault(domain.Invalid, fmt.Sprintf("Metadata with key \"%s\" not found for asset with id \"%s\"", *key, id))
	}
	return rows, nil
}

// Upsert 在 ctx 下为 actor 写 items；singleID 非 nil 表示单项并使空列表返回 []，批量空列表保留原 500。
func (s *AssetMetadata) Upsert(ctx context.Context, actor domain.Actor, items []domain.AssetMetadata, singleID *string) ([]domain.AssetMetadata, error) {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if reservedAssetMetadata(item.Key) {
			return nil, reservedMetadataError(item.Key)
		}
		ids = append(ids, item.AssetID)
	}
	if singleID != nil {
		ids = []string{*singleID}
	}
	if e := s.update.requireMutable(ctx, actor, ids); e != nil {
		return nil, e
	}
	seen := map[string]bool{}
	for _, item := range items {
		key := item.Key
		if singleID == nil {
			key = fmt.Sprintf("(%s, %s)", item.AssetID, item.Key)
		}
		if seen[key] {
			return nil, fault(domain.Invalid, fmt.Sprintf("Duplicate items are not allowed: \"%s\"", key))
		}
		seen[key] = true
	}
	if len(items) == 0 {
		if singleID != nil {
			return []domain.AssetMetadata{}, nil
		}
		return nil, errors.New("empty bulk metadata insert")
	}
	return s.store.UpsertMetadata(ctx, items)
}

// Delete 在 ctx 下检查 actor 对全部 items 的修改权限，之后才以原事务删除；singleID 使缺失键仍检查资产。
func (s *AssetMetadata) Delete(ctx context.Context, actor domain.Actor, items []domain.AssetMetadata, singleID *string) error {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if reservedAssetMetadata(item.Key) {
			return reservedMetadataError(item.Key)
		}
		ids = append(ids, item.AssetID)
	}
	if singleID != nil {
		ids = []string{*singleID}
	}
	if e := s.update.requireMutable(ctx, actor, ids); e != nil {
		return e
	}
	return s.store.DeleteMetadata(ctx, items)
}
