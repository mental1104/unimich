package application

import (
	"context"
	"encoding/base64"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/url"
)

// Web 只聚合公开分享页元信息；不读取未分享资产，也不继承拥有者的媒体权限。
type Web struct {
	Links *SharedLinks
	Info  *ServerInfo
}

// Metadata 在ctx下重新认证key或slug；带密码的分享不输出任何元信息，无效链接让页面返回404。
// defaultDomain来自当前受信任请求来源，仅在未配置server.externalDomain时用于公开图片URL。
func (s *Web) Metadata(ctx context.Context, key, slug, defaultDomain string) (*domain.WebMetadata, error) {
	actor, e := s.Links.Authenticate(ctx, key, slug)
	if e != nil {
		return nil, e
	}
	if actor.SharedLink == nil || (actor.SharedLink.Password != nil && *actor.SharedLink.Password != "") {
		return nil, nil
	}
	view, e := s.Links.Get(ctx, actor, actor.SharedLink.ID)
	if e != nil {
		return nil, e
	}
	config, e := s.Info.Configuration(ctx, "admin", false)
	if e != nil {
		return nil, e
	}
	base, _ := configValue(config, "server", "externalDomain").(string)
	if base == "" {
		base = defaultDomain
	}
	if base == "" {
		base = "https://my.immich.app"
	}
	title := "Public Share"
	count := len(view.Assets)
	assetID := ""
	if len(view.Assets) > 0 {
		assetID = view.Assets[0].Asset.ID
	}
	if view.Album != nil {
		title = view.Album.View.Album.Name
		if view.Album.View.Album.ThumbnailID != nil && *view.Album.View.Album.ThumbnailID != "" {
			assetID = *view.Album.View.Album.ThumbnailID
		}
		if count == 0 {
			count = int(view.Album.View.Metadata.Count)
		}
	}
	description := fmt.Sprintf("%d shared photos & videos", count)
	if view.Link.Description != nil && *view.Link.Description != "" {
		description = *view.Link.Description
	}
	path := "/feature-panel.png"
	if assetID != "" {
		path = "/api/assets/" + assetID + "/thumbnail?key=" + base64.RawURLEncoding.EncodeToString(view.Link.Key)
	}
	origin, e := url.Parse(base)
	if e != nil || origin.Scheme == "" || origin.Host == "" {
		return nil, fmt.Errorf("invalid shared metadata origin")
	}
	relative, _ := url.Parse(path)
	return &domain.WebMetadata{Title: title, Description: description, ImageURL: origin.ResolveReference(relative).String()}, nil
}
