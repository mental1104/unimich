package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
)

// Faces 组合人物版本、面孔持久化、原资产读写权限与缩略图生产，不执行机器学习或改写原片。
type Faces struct {
	store  ports.FaceStore
	people *People
	read   *AssetRead
	update *AssetUpdate
}

// NewFaces 为 store/people/read/update 构造用例，不拥有连接与队列生命周期。
func NewFaces(store ports.FaceStore, people *People, read *AssetRead, update *AssetUpdate) *Faces {
	return &Faces{store, people, read, update}
}

// requireOwner 在 ctx 下确认 actor 拥有 id 的未删除资产；permission 仅决定原错误文案，不替代 HTTP scope。
func (s *Faces) requireOwner(ctx context.Context, actor domain.Actor, id, permission string) error {
	allowed, e := s.store.FaceOwner(ctx, actor.User.ID, id)
	if e != nil {
		return e
	}
	if !allowed || strings.ToLower(id) != id {
		return fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return nil
}

// newFeature 在 ctx 下为 p 选择原首个可见面孔再投递 worker；无面孔时不清空原值或伪造缩略图。
func (s *Faces) newFeature(ctx context.Context, p domain.Person) error {
	id, e := s.store.FirstPersonFace(ctx, p.ID)
	if errors.Is(e, ports.ErrNotFound) {
		return nil
	}
	if e != nil {
		return e
	}
	if _, e = s.people.store.UpdatePerson(ctx, p.OwnerID, p.ID, domain.PersonPatch{}, &id); e != nil {
		return e
	}
	_, e = s.people.jobs.GeneratePersonThumbnail(ctx, p.OwnerID, p.ID)
	return e
}

// Create 在 ctx 下检查 actor 的 asset.update 与本人 person.read，再保存 input 手工框并按需投递特征图。
func (s *Faces) Create(ctx context.Context, actor domain.Actor, input domain.FaceCreate) error {
	if e := s.update.requireMutable(ctx, actor, []string{input.AssetID}); e != nil {
		return e
	}
	if e := s.people.require(ctx, actor, actor.User.ID, input.PersonID, "person.read"); e != nil {
		return e
	}
	frame, e := s.store.FaceFrame(ctx, input.AssetID)
	if e != nil {
		return e
	}
	person, e := s.people.store.Person(ctx, actor.User.ID, input.PersonID)
	if e != nil {
		return e
	}
	box, e := originalFaceBox(input, frame)
	if e != nil {
		return e
	}
	if e = s.store.CreateFace(ctx, input.AssetID, input.PersonID, box); e != nil {
		return e
	}
	if person.FaceID == nil {
		return s.newFeature(ctx, person)
	}
	return nil
}

// List 在 ctx 下为 actor 读取 assetID 的面孔，使用实际编辑映射框；人物只采用查看者本地命名。
func (s *Faces) List(ctx context.Context, actor domain.Actor, assetID string) ([]domain.Face, error) {
	allowed, e := s.read.allowed(ctx, actor, assetID)
	if e != nil {
		return nil, e
	}
	// 原 requireAccess 将输入 UUID 与数据库规范 UUID 精确比较；此处只做权限查询，不额外加载资产详情。
	if !allowed || strings.ToLower(assetID) != assetID {
		return nil, fault(domain.Invalid, "Not found or no asset.read access")
	}
	faces, e := s.store.Faces(ctx, actor.User.ID, assetID)
	if e != nil {
		return nil, e
	}
	frame, e := s.store.FaceFrame(ctx, assetID)
	if e != nil {
		return nil, e
	}
	if !frame.HasEXIF {
		return nil, errors.New("asset EXIF required for face projection")
	}
	for i := range faces {
		faces[i].Box = displayedFaceBox(faces[i].Box, frame)
	}
	return faces, nil
}

// Reassign 在 ctx 下把 actor 拥有的 faceID 转至 targetGroup；依源阶段更新新旧特征图，返回重读后的目标版本。
func (s *Faces) Reassign(ctx context.Context, actor domain.Actor, targetGroup, faceID string) (domain.Person, error) {
	if e := s.people.require(ctx, actor, actor.User.ID, targetGroup, "person.update"); e != nil {
		return domain.Person{}, e
	}
	if e := s.requireOwner(ctx, actor, faceID, "person.create"); e != nil {
		return domain.Person{}, e
	}
	face, e := s.store.Face(ctx, actor.User.ID, faceID)
	if e != nil {
		return domain.Person{}, e
	}
	target, e := s.people.store.Person(ctx, actor.User.ID, targetGroup)
	if e != nil {
		return target, e
	}
	if e = s.store.ReassignFace(ctx, faceID, targetGroup); e != nil {
		return target, e
	}
	if target.FaceID == nil {
		if e = s.newFeature(ctx, target); e != nil {
			return target, e
		}
	}
	if face.Person != nil && face.Person.FaceID != nil && *face.Person.FaceID == faceID {
		if e = s.newFeature(ctx, *face.Person); e != nil {
			return target, e
		}
	}
	return s.people.store.Person(ctx, actor.User.ID, targetGroup)
}

// Delete 在 ctx 下仅处理 actor 有 face.delete 资源权限的 id，force 控制真实删除；不扩大到其人物其他面孔。
func (s *Faces) Delete(ctx context.Context, actor domain.Actor, id string, force bool) error {
	if e := s.requireOwner(ctx, actor, id, "face.delete"); e != nil {
		return e
	}
	return s.store.DeleteFace(ctx, id, force)
}
