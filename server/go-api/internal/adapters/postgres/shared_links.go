package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
)

// sharedModel 将 row 转为独立分享模型，密码和密钥只供本次协议，不记录诊断信息。
func sharedModel(row sqlcgen.SharedLink) domain.SharedLink {
	return domain.SharedLink{ID: row.ID, UserID: row.UserId, Type: row.Type, Description: row.Description, Password: row.Password, Slug: row.Slug, AlbumID: row.AlbumId, Key: row.Key, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, AllowUpload: row.AllowUpload, AllowDownload: row.AllowDownload, ShowMetadata: row.ShowExif}
}

// sharedError 仅把原 slug 唯一约束转为公开 400，其它数据库失败仍为 500，不泄露 SQL 参数。
func sharedError(e error) error {
	var pg *pgconn.PgError
	if errors.As(e, &pg) && pg.ConstraintName == "shared_link_slug_uq" {
		return &domain.Fault{Kind: domain.Invalid, Message: "Failed to save shared link"}
	}
	return databaseError(e)
}

// SharedLink 在 ctx 下按 userID/id 和 mode 装载原关联规则，不把 owner 的全库资产放进分享。
func (s *MediaStore) SharedLink(ctx context.Context, userID, id string, mode domain.SharedProjection) (domain.SharedLinkView, error) {
	row, e := s.q.SharedLinkOwner(ctx, sqlcgen.SharedLinkOwnerParams{UserID: userID, ID: id})
	if e != nil {
		return domain.SharedLinkView{}, databaseError(e)
	}
	view := domain.SharedLinkView{Link: sharedModel(row), Assets: []domain.StackMember{}}
	assets, e := s.q.SharedAssets(ctx, sqlcgen.SharedAssetsParams{ID: id, Mutation: mode == domain.SharedMutation, List: mode == domain.SharedList})
	if e != nil {
		return view, e
	}
	if mode == domain.SharedList && len(assets) > 1 {
		assets = assets[:1]
	}
	for _, a := range assets {
		member := domain.StackMember{Asset: assetReadModel(a.Asset), CreatedText: a.CreatedText, UpdatedText: a.UpdatedText, FileCreatedText: a.FileCreatedText, FileModifiedText: a.FileModifiedText, LocalText: a.LocalText}
		if mode == domain.SharedDetail {
			exif, e := s.q.AssetEXIF(ctx, a.Asset.ID)
			if e != nil {
				return view, e
			}
			member.Asset.EXIF = assetEXIFModel(exif)
		}
		view.Assets = append(view.Assets, member)
	}
	if mode != domain.SharedMutation && row.AlbumId != nil {
		store := NewAlbumStore(s.pool)
		album, e := store.AlbumView(ctx, *row.AlbumId, userID, false, false)
		if e != nil {
			return view, e
		}
		owners := []domain.AlbumMember{}
		profiles := map[string]string{}
		for _, m := range album.Members {
			if m.Role == "owner" {
				owners = append(owners, m)
				text, e := s.q.SharedOwnerProfile(ctx, m.User.ID)
				if e != nil {
					return view, e
				}
				profiles[m.User.ID] = text
			}
		}
		album.Members = owners
		dates, e := s.q.SharedAlbumDates(ctx, *row.AlbumId)
		if e != nil {
			return view, e
		}
		view.Album = &domain.SharedAlbum{View: album, CreatedText: dates.CreatedText, UpdatedText: dates.UpdatedText, ProfileDates: profiles, HasMetadata: mode == domain.SharedDetail}
		if mode == domain.SharedList {
			view.Assets = []domain.StackMember{}
		}
	}
	return view, nil
}

// SharedLinks 在 ctx 下按 userID 和可选 id/album 查询列表封面，详情另行按同一所属用户装载。
func (s *MediaStore) SharedLinks(ctx context.Context, userID string, id, album *string) ([]domain.SharedLinkView, error) {
	ids, e := s.q.SharedLinkIDs(ctx, sqlcgen.SharedLinkIDsParams{UserID: userID, ByID: id != nil, ID: id, ByAlbum: album != nil, AlbumID: album})
	if e != nil {
		return nil, e
	}
	result := make([]domain.SharedLinkView, 0, len(ids))
	for _, id := range ids {
		view, e := s.SharedLink(ctx, userID, id, domain.SharedList)
		if e != nil {
			return nil, e
		}
		result = append(result, view)
	}
	return result, nil
}

// CreateSharedLink 在 ctx 下保留原分阶段写入：记录先持久化，资产重复插入失败不伪装整体回滚。
func (s *MediaStore) CreateSharedLink(ctx context.Context, input domain.SharedLinkCreate) (domain.SharedLinkView, error) {
	l := input.Link
	id, e := s.q.CreateSharedLink(ctx, sqlcgen.CreateSharedLinkParams{UserID: l.UserID, Key: l.Key, Type: l.Type, AlbumID: l.AlbumID, Description: l.Description, Password: l.Password, Slug: l.Slug, ExpiresAt: l.ExpiresAt, AllowUpload: l.AllowUpload, AllowDownload: l.AllowDownload, ShowMetadata: l.ShowMetadata})
	if e != nil {
		return domain.SharedLinkView{}, sharedError(e)
	}
	if len(input.AssetIDs) > 0 {
		if e = s.q.InsertSharedAssets(ctx, sqlcgen.InsertSharedAssetsParams{ID: id, AssetIds: input.AssetIDs}); e != nil {
			return domain.SharedLinkView{}, sharedError(e)
		}
	}
	return s.SharedLink(ctx, l.UserID, id, domain.SharedMutation)
}

// PatchSharedLink 在 ctx 下更新 userID 的 id 后追加 assets，不将重复追加改为成功或覆盖原集合。
func (s *MediaStore) PatchSharedLink(ctx context.Context, userID, id string, p domain.SharedLinkPatch, assets []string) (domain.SharedLinkView, error) {
	if e := s.q.PatchSharedLink(ctx, sqlcgen.PatchSharedLinkParams{ID: id, SetDescription: p.SetDescription, Description: p.Description, SetPassword: p.SetPassword, Password: p.Password, SetExpires: p.SetExpires, ExpiresAt: p.ExpiresAt, Slug: p.Slug, AllowUpload: p.AllowUpload, AllowDownload: p.AllowDownload, ShowMetadata: p.ShowMetadata}); e != nil {
		return domain.SharedLinkView{}, sharedError(e)
	}
	if len(assets) > 0 {
		if e := s.q.InsertSharedAssets(ctx, sqlcgen.InsertSharedAssetsParams{ID: id, AssetIds: assets}); e != nil {
			return domain.SharedLinkView{}, sharedError(e)
		}
	}
	return s.SharedLink(ctx, userID, id, domain.SharedMutation)
}

// DeleteSharedLink 在 ctx 下撤销 id；原关联 FK 级联，媒体保留。
func (s *MediaStore) DeleteSharedLink(ctx context.Context, id string) error {
	return s.q.DeleteSharedLink(ctx, id)
}

// DeleteSharedAssets 在 ctx 下删除 id 的 assets，空数组无操作，返回真实删除集合。
func (s *MediaStore) DeleteSharedAssets(ctx context.Context, id string, assets []string) ([]string, error) {
	if len(assets) == 0 {
		return []string{}, nil
	}
	return s.q.DeleteSharedAssets(ctx, sqlcgen.DeleteSharedAssetsParams{ID: id, AssetIds: assets})
}

// SharedIdentity 在 ctx 下按 key 或 slug 返回关联及原用户模型，过期判断留给应用，避免沿用 session 权限。
func (s *MediaStore) SharedIdentity(ctx context.Context, key []byte, slug *string) (domain.SharedLink, domain.User, error) {
	row, e := s.q.SharedIdentityLink(ctx, sqlcgen.SharedIdentityLinkParams{Key: key, BySlug: slug != nil, Slug: slug})
	if e != nil {
		return domain.SharedLink{}, domain.User{}, databaseError(e)
	}
	user, e := s.q.SharedOwner(ctx, row.UserId)
	return sharedModel(row), userModel(user), databaseError(e)
}

// SharedAssetAccess 在 ctx 下返回 linkID 的 ids 子集，不扩展到该 owner 其他资产。
func (s *MediaStore) SharedAssetAccess(ctx context.Context, linkID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.SharedAssetAccess(ctx, sqlcgen.SharedAssetAccessParams{LinkID: linkID, Ids: ids})
}

// ShareableAssets 在 ctx 下使用原非 PIN 扩展的 userID/ids 分享权限，包括既有相簿和伙伴范围。
func (s *MediaStore) ShareableAssets(ctx context.Context, userID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.ShareableAlbumAssets(ctx, sqlcgen.ShareableAlbumAssetsParams{UserID: userID, Ids: ids})
}

// CanShareAlbum 在 ctx 下仅允许 userID 以 owner/editor 角色分享 album，不授权 viewer 或管理员旁路。
func (s *MediaStore) CanShareAlbum(ctx context.Context, userID, album string) (bool, error) {
	role, e := s.q.AlbumRole(ctx, sqlcgen.AlbumRoleParams{AlbumId: album, UserId: userID})
	if errors.Is(databaseError(e), ports.ErrNotFound) {
		return false, nil
	}
	return album == strings.ToLower(album) && (role == "owner" || role == "editor"), e
}

var _ ports.SharedLinkStore = (*MediaStore)(nil)

// SharedAlbumAccess 在 ctx 下核对 linkID 的当前 albumID，缺失/已撤销返回 false，不使用 owner 成员权限。
func (s *MediaStore) SharedAlbumAccess(ctx context.Context, linkID, albumID string) (bool, error) {
	id, e := s.q.SharedAlbumAccess(ctx, sqlcgen.SharedAlbumAccessParams{LinkID: linkID, AlbumID: albumID})
	if errors.Is(databaseError(e), ports.ErrNotFound) {
		return false, nil
	}
	return e == nil && id != nil && *id == albumID, e
}
