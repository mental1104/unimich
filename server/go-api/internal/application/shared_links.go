package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
	"time"
)

// SharedLinks 组合分享管理与独立身份认证；分享身份不继承 owner 的会话或整库权限。
type SharedLinks struct{ store ports.SharedLinkStore }

// NewSharedLinks 为 store 构造应用，不创建链接、会话或数据库连接。
func NewSharedLinks(store ports.SharedLinkStore) *SharedLinks { return &SharedLinks{store: store} }

// find 在 ctx 下查 userID 的 id，缺失按原 findOrFail 返回 400。
func (s *SharedLinks) find(ctx context.Context, userID, id string, mode domain.SharedProjection) (domain.SharedLinkView, error) {
	view, e := s.store.SharedLink(ctx, userID, id, mode)
	if errors.Is(e, ports.ErrNotFound) {
		e = fault(domain.Invalid, "Shared link not found")
	}
	return view, e
}

// List 在 ctx 下返回 actor 的 id/album 过滤结果，不将分享身份作为管理账号。
func (s *SharedLinks) List(ctx context.Context, actor domain.Actor, id, album *string) ([]domain.SharedLinkView, error) {
	return s.store.SharedLinks(ctx, actor.User.ID, id, album)
}

// Get 在 ctx 下读取 actor 拥有的 id，允许已过期链接供拥有者管理。
func (s *SharedLinks) Get(ctx context.Context, actor domain.Actor, id string) (domain.SharedLinkView, error) {
	return s.find(ctx, actor.User.ID, id, domain.SharedDetail)
}

// Create 在 ctx 下检查 actor 的显式资源分享权限，再产生 50 随机字节；input 的空描述/slug 按原行为存 null。
func (s *SharedLinks) Create(ctx context.Context, actor domain.Actor, input domain.SharedLinkCreate) (domain.SharedLinkView, error) {
	if input.Link.Type == "ALBUM" {
		ok, e := s.store.CanShareAlbum(ctx, actor.User.ID, *input.Link.AlbumID)
		if e != nil {
			return domain.SharedLinkView{}, e
		}
		if !ok {
			return domain.SharedLinkView{}, fault(domain.Invalid, "Not found or no album.share access")
		}
	} else {
		allowed, e := s.store.ShareableAssets(ctx, actor.User.ID, input.AssetIDs)
		if e != nil {
			return domain.SharedLinkView{}, e
		}
		set := stringSet(allowed)
		for _, id := range input.AssetIDs {
			if !set[id] {
				return domain.SharedLinkView{}, fault(domain.Invalid, "Not found or no asset.share access")
			}
		}
	}
	input.Link.UserID = actor.User.ID
	input.Link.Key = make([]byte, 50)
	if _, e := rand.Read(input.Link.Key); e != nil {
		return domain.SharedLinkView{}, e
	}
	return s.store.CreateSharedLink(ctx, input)
}

// Update 在 ctx 下先按 actor/id 查范围，再应用 patch；slug 的省略清空由 DTO 层传 nil。
func (s *SharedLinks) Update(ctx context.Context, actor domain.Actor, id string, patch domain.SharedLinkPatch) (domain.SharedLinkView, error) {
	if _, e := s.find(ctx, actor.User.ID, id, domain.SharedDetail); e != nil {
		return domain.SharedLinkView{}, e
	}
	return s.store.PatchSharedLink(ctx, actor.User.ID, id, patch, nil)
}

// Delete 在 ctx 下撤销 actor 的 id，不删除其媒体；匿名后续认证将重新查库并失效。
func (s *SharedLinks) Delete(ctx context.Context, actor domain.Actor, id string) error {
	if _, e := s.find(ctx, actor.User.ID, id, domain.SharedDetail); e != nil {
		return e
	}
	return s.store.DeleteSharedLink(ctx, id)
}

// Assets 在 ctx 下为 actor 的 individual 分享 id 增减 ids；保留源重复项结果和非事务插入失败语义。
func (s *SharedLinks) Assets(ctx context.Context, actor domain.Actor, id string, ids []string, remove bool) ([]domain.SharedAssetResult, error) {
	view, e := s.find(ctx, actor.User.ID, id, domain.SharedDetail)
	if e != nil {
		return nil, e
	}
	if view.Link.Type != "INDIVIDUAL" {
		return nil, fault(domain.Invalid, "Invalid shared link type")
	}
	result := make([]domain.SharedAssetResult, 0, len(ids))
	p := domain.SharedLinkPatch{SetDescription: true, Description: view.Link.Description, SetPassword: true, Password: view.Link.Password, SetExpires: true, ExpiresAt: view.Link.ExpiresAt, Slug: view.Link.Slug}
	if remove {
		removed, e := s.store.DeleteSharedAssets(ctx, id, ids)
		if e != nil {
			return nil, e
		}
		set := stringSet(removed)
		for _, id := range ids {
			r := domain.SharedAssetResult{AssetID: id, Success: set[id]}
			if !r.Success {
				r.Error = "not_found"
			}
			result = append(result, r)
		}
		_, e = s.store.PatchSharedLink(ctx, actor.User.ID, id, p, nil)
		return result, e
	}
	existing := map[string]bool{}
	for _, m := range view.Assets {
		existing[m.Asset.ID] = true
	}
	pending := []string{}
	for _, id := range ids {
		if !existing[id] {
			pending = append(pending, id)
		}
	}
	allowed, e := s.store.ShareableAssets(ctx, actor.User.ID, pending)
	if e != nil {
		return nil, e
	}
	set := stringSet(allowed)
	added := []string{}
	for _, id := range ids {
		r := domain.SharedAssetResult{AssetID: id}
		if existing[id] {
			r.Error = "duplicate"
		} else if !set[id] {
			r.Error = "no_permission"
		} else {
			r.Success = true
			added = append(added, id)
		}
		result = append(result, r)
	}
	_, e = s.store.PatchSharedLink(ctx, actor.User.ID, id, p, added)
	return result, e
}

// decodeSharedKey 保留 Node Buffer 的 hex/base64url 输入：100 字符走 hex，base64 允许标准字母表及忽略非法字符。
func decodeSharedKey(value string) []byte {
	if len(value) == 100 {
		result := []byte{}
		for i := 0; i+1 < len(value); i += 2 {
			b, e := hex.DecodeString(value[i : i+2])
			if e != nil {
				break
			}
			result = append(result, b...)
		}
		return result
	}
	value = strings.SplitN(value, "=", 2)[0]
	var b strings.Builder
	for _, c := range value {
		switch {
		case c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/':
			b.WriteRune(c)
		case c == '-':
			b.WriteByte('+')
		case c == '_':
			b.WriteByte('/')
		}
	}
	text := b.String()
	if len(text)%4 == 1 {
		text = text[:len(text)-1]
	}
	result, _ := base64.RawStdEncoding.DecodeString(text)
	return result
}

// Authenticate 在 ctx 下用 key（优先）或 slug 生成独立 actor，过期/不存在返回源 401；不校验媒体访问密码。
func (s *SharedLinks) Authenticate(ctx context.Context, key, slug string) (domain.Actor, error) {
	var bySlug *string
	message := "Invalid share key"
	if key == "" {
		bySlug = &slug
		message = "Invalid share slug"
	}
	link, user, e := s.store.SharedIdentity(ctx, decodeSharedKey(key), bySlug)
	if e != nil && !errors.Is(e, ports.ErrNotFound) {
		return domain.Actor{}, e
	}
	if e != nil || link.ExpiresAt != nil && !link.ExpiresAt.After(time.Now()) {
		return domain.Actor{}, fault(domain.Unauthenticated, message)
	}
	return domain.Actor{User: user, SharedLink: &link}, nil
}

// sharedToken 为 link 生成原 id-password SHA-256 base64 Cookie 内容；不建立额外服务器会话。
func sharedToken(link domain.SharedLink) string {
	password := ""
	if link.Password != nil {
		password = *link.Password
	}
	sum := sha256.Sum256([]byte(link.ID + "-" + password))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// Mine 在 ctx 下为 actor 的分享身份校验 tokens 密码 Cookie，再加载详情；普通用户调用返回 403。
func (s *SharedLinks) Mine(ctx context.Context, actor domain.Actor, tokens []string) (domain.SharedLinkView, error) {
	if actor.SharedLink == nil {
		return domain.SharedLinkView{}, fault(domain.Forbidden, "Forbidden")
	}
	view, e := s.find(ctx, actor.User.ID, actor.SharedLink.ID, domain.SharedDetail)
	if e != nil {
		return view, e
	}
	if view.Link.Password != nil && *view.Link.Password != "" {
		found := false
		for _, token := range tokens {
			if token == sharedToken(view.Link) {
				found = true
				break
			}
		}
		if !found {
			return view, fault(domain.Unauthenticated, "Password required")
		}
	}
	return view, nil
}

// Login 在 ctx 下验证 actor 当前分享的 password，返回详情及需合并到 Cookie 的令牌；原表/响应仍沿用明文密码契约。
func (s *SharedLinks) Login(ctx context.Context, actor domain.Actor, password string) (domain.SharedLinkView, string, error) {
	if actor.SharedLink == nil {
		return domain.SharedLinkView{}, "", fault(domain.Forbidden, "Forbidden")
	}
	view, e := s.find(ctx, actor.User.ID, actor.SharedLink.ID, domain.SharedDetail)
	if e != nil {
		return view, "", e
	}
	if view.Link.Password == nil || *view.Link.Password == "" {
		return view, "", fault(domain.Invalid, "Shared link is not password protected")
	}
	if password != *view.Link.Password {
		return view, "", fault(domain.Unauthenticated, "Invalid password")
	}
	return view, sharedToken(view.Link), nil
}
