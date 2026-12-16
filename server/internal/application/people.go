package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
)

// People 组合人物版本、资源权限和原派生图任务，不更改原片或人物识别结果。
type People struct {
	store      ports.PersonStore
	assets     *AssetRead
	files      ports.MediaReader
	thumbnails ports.PersonFiles
	jobs       ports.PersonJobs
}

// NewPeople 装配 store/assets/files/thumbnails/jobs，连接及文件句柄的生命周期由上层管理。
func NewPeople(store ports.PersonStore, assets *AssetRead, files ports.MediaReader, thumbnails ports.PersonFiles, jobs ports.PersonJobs) *People {
	return &People{store: store, assets: assets, files: files, thumbnails: thumbnails, jobs: jobs}
}

// require 在 ctx 下检查 actor 对 owner/group 的 permission，保留原 UUID 字符串大小写集合比较。
func (s *People) require(ctx context.Context, actor domain.Actor, ownerID, groupID, permission string) error {
	roles := []string{"admin"}
	if permission == "person.read" {
		roles = []string{"read", "write", "admin"}
	} else if permission == "person.update" {
		roles = []string{"write", "admin"}
	}
	allowed, e := s.store.PersonAccess(ctx, actor.User.ID, ownerID, groupID, roles)
	if e != nil {
		return e
	}
	// 原仓库从 UUID unnest 返回规范小写，随后与请求 tuple 做精确集合比较。
	if !allowed || strings.ToLower(groupID) != groupID || strings.ToLower(ownerID) != ownerID {
		return fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return nil
}

// Get 在 ctx 下加载 actor 自有的 id 命名版本；共享关系不提升为另一 owner 的个人设置权限。
func (s *People) Get(ctx context.Context, actor domain.Actor, id string) (domain.Person, error) {
	if e := s.require(ctx, actor, actor.User.ID, id, "person.read"); e != nil {
		return domain.Person{}, e
	}
	return s.store.Person(ctx, actor.User.ID, id)
}

// Create 在 ctx 下为 actor 创建 patch 的独立命名版本，不生成假面孔或空缩略图文件。
func (s *People) Create(ctx context.Context, actor domain.Actor, patch domain.PersonPatch) (domain.Person, error) {
	return s.store.CreatePerson(ctx, actor.User.ID, patch)
}

// List 在 ctx 下返回 actor 按 query 可见的人物分页；已命名但没有可见面孔的人物仍不会进入列表。
func (s *People) List(ctx context.Context, actor domain.Actor, query domain.PeopleQuery) (domain.PeoplePage, error) {
	return s.store.People(ctx, actor.User.ID, query)
}

// Update 在 ctx 下依原顺序传播共享字段、检查 feature 资产、写本地版本并投递 worker；队列失败不撤回已提交记录。
func (s *People) Update(ctx context.Context, actor domain.Actor, id string, patch domain.PersonPatch) (domain.Person, error) {
	ownerID := actor.User.ID
	if patch.OwnerID != nil {
		ownerID = *patch.OwnerID
	}
	if ownerID != actor.User.ID && (patch.Hidden != nil || patch.Favorite != nil || patch.SetColor || patch.FeatureAssetID != nil) {
		return domain.Person{}, fault(domain.Invalid, "Only name and birthDate can be updated for other users")
	}
	if e := s.require(ctx, actor, ownerID, id, "person.update"); e != nil {
		return domain.Person{}, e
	}
	if patch.OwnerID == nil && (patch.Name != nil || patch.SetBirthDate) {
		if e := s.store.UpdateSharedPersonNames(ctx, actor.User.ID, id, patch); e != nil {
			return domain.Person{}, e
		}
	}
	var faceID *string
	if patch.FeatureAssetID != nil {
		if _, e := s.assets.Detail(ctx, actor, *patch.FeatureAssetID); e != nil {
			return domain.Person{}, e
		}
		face, e := s.store.PersonFeatureFace(ctx, id, *patch.FeatureAssetID)
		if errors.Is(e, ports.ErrNotFound) {
			return domain.Person{}, fault(domain.Invalid, "Invalid assetId for feature face or asset is offline")
		}
		if e != nil {
			return domain.Person{}, e
		}
		faceID = &face
	}
	person, e := s.store.UpdatePerson(ctx, ownerID, id, patch, faceID)
	if e != nil {
		return domain.Person{}, e
	}
	if patch.FeatureAssetID != nil {
		_, e = s.jobs.GeneratePersonThumbnail(ctx, ownerID, id)
	}
	return person, e
}

// Statistics 在 ctx 下检查 actor 对 id 的 person.read 资源权限，scope 由 HTTP 层独立检查。
func (s *People) Statistics(ctx context.Context, actor domain.Actor, id string) (int64, error) {
	if e := s.require(ctx, actor, actor.User.ID, id, "person.read"); e != nil {
		return 0, e
	}
	return s.store.PersonStatistics(ctx, actor.User.ID, id)
}

// Thumbnail 在 ctx 下打开 actor 可读的 id 派生图，流由 HTTP 调用者关闭；缺失文件返回 404。
func (s *People) Thumbnail(ctx context.Context, actor domain.Actor, id string) (MediaDownload, error) {
	if e := s.require(ctx, actor, actor.User.ID, id, "person.read"); e != nil {
		return MediaDownload{}, e
	}
	path, e := s.store.PersonThumbnail(ctx, actor.User.ID, id)
	if e != nil || path == "" {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	stream, stat, e := s.files.OpenMedia(ctx, path)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	return MediaDownload{Stream: stream, Stat: stat, ContentType: "image/jpeg"}, nil
}

// Delete 在 ctx 下先完整检查 actor 对 owner 的 ids 权限，再删除版本和派生图；任何失败不会触及原片。
func (s *People) Delete(ctx context.Context, actor domain.Actor, ids []string, owner *string) error {
	ownerID := actor.User.ID
	if owner != nil {
		ownerID = *owner
	}
	paths := map[string]string{}
	for _, id := range ids {
		if e := s.require(ctx, actor, ownerID, id, "person.delete"); e != nil {
			return e
		}
		p, e := s.store.Person(ctx, ownerID, id)
		if e != nil {
			return e
		}
		paths[p.Thumbnail] = p.ID
	}
	removed, e := s.store.DeletePersonVersions(ctx, ownerID, ids)
	if e != nil {
		return e
	}
	for _, path := range removed {
		if e := s.thumbnails.RemovePersonThumbnail(ctx, ownerID, paths[path], path); e != nil {
			return e
		}
	}
	return s.store.DeleteEmptyPersonGroups(ctx, ids)
}

func (s *People) Graph(ctx context.Context, actor domain.Actor) ([]domain.PeopleEdge, error) {
	if actor.User.ID == "" || actor.SharedLink != nil {
		return nil, &domain.Fault{Kind: domain.Forbidden, Message: "Owner required"}
	}
	return s.store.PeopleGraph(ctx, actor.User.ID)
}
