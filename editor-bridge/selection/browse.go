package selection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

type Filter struct {
	Query, Type, Album string
	Favorite           bool
	Page               int
}

type Item struct {
	ID, OriginalFileName, Type, FileCreatedAt, LocalDateTime string
	Width, Height                                            int
	IsFavorite, Supported, IsOffline                         bool
	Stack                                                    *StackInfo
}

type Results struct {
	Items    []Item
	NextPage string
}

type Album struct {
	ID, AlbumName, CustomGroupName string
	AssetCount                     int
}

func (s Client) Albums(ctx context.Context) ([]Album, error) {
	body, err := s.request(ctx, "GET", "albums", nil)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var albums []Album
	err = json.NewDecoder(io.LimitReader(body, 32<<20)).Decode(&albums)
	return albums, err
}

func (s Client) Search(ctx context.Context, f Filter) (Results, error) {
	if f.Page < 1 || (f.Type != "" && f.Type != "IMAGE" && f.Type != "VIDEO") || (f.Album != "" && !uuid.MatchString(f.Album)) {
		return Results{}, errors.New("invalid search filter")
	}
	path := "search/metadata"
	args := map[string]any{"size": 48, "page": f.Page}
	if q := strings.TrimSpace(f.Query); q != "" {
		args["query"] = q
		path = "search/smart"
	}
	if f.Album != "" {
		args["albumIds"] = []string{f.Album}
	}
	if f.Type != "" {
		args["type"] = f.Type
	}
	if f.Favorite {
		args["isFavorite"] = true
	}
	payload, err := json.Marshal(args)
	if err != nil {
		return Results{}, err
	}
	body, err := s.request(ctx, "POST", path, bytes.NewReader(payload))
	if err != nil {
		return Results{}, err
	}
	defer body.Close()
	var out struct{ Assets Results }
	if err = json.NewDecoder(io.LimitReader(body, 32<<20)).Decode(&out); err != nil {
		return Results{}, err
	}
	for i, item := range out.Assets.Items {
		out.Assets.Items[i].Supported = valid(item.ID, item.OriginalFileName) && ((item.Type == "IMAGE" && photo.MatchString(item.OriginalFileName)) || (item.Type == "VIDEO" && video.MatchString(item.OriginalFileName)))
	}
	return out.Assets, nil
}

func (s Client) Thumbnail(ctx context.Context, id string) (io.ReadCloser, error) {
	if !uuid.MatchString(id) {
		return nil, errors.New("invalid asset ID")
	}
	return s.request(ctx, "GET", "assets/"+id+"/thumbnail?size=thumbnail", nil)
}

// AlbumSnapshot 只使用相簿条件，完整读取后才允许创建批次。类型过滤在核对总数后生效。
func (s Client) AlbumSnapshot(ctx context.Context, id, kind string) ([]string, error) {
	items, err := s.AlbumItems(ctx, id, kind)
	if err != nil {
		return nil, err
	}
	ids, _, err := s.DeliveryIDs(ctx, items, false)
	return ids, err
}

func (s Client) AlbumItems(ctx context.Context, id, kind string) ([]Item, error) {
	if !uuid.MatchString(id) || (kind != "" && kind != "IMAGE" && kind != "VIDEO") {
		return nil, errors.New("无效的相簿或媒体类型")
	}
	type metadata struct {
		ID, UpdatedAt string
		AssetCount    int
	}
	read := func() (metadata, error) {
		var a metadata
		body, err := s.request(ctx, "GET", "albums/"+id, nil)
		if err == nil {
			defer body.Close()
			err = json.NewDecoder(io.LimitReader(body, 32<<20)).Decode(&a)
		}
		if err != nil || a.ID != id || a.AssetCount < 0 {
			return a, errors.New("无法读取相簿，请刷新相簿并检查权限")
		}
		return a, nil
	}
	before, err := read()
	if err != nil {
		return nil, err
	}
	changed := errors.New("相簿内容有变化或无法完整读取，请刷新后重试")
	seen := map[string]bool{}
	var items []Item
	for page := 1; ; page++ {
		result, err := s.Search(ctx, Filter{Album: id, Page: page})
		if err != nil {
			return nil, errors.New("相簿分页读取失败，未发送，请重试")
		}
		for _, a := range result.Items {
			if seen[a.ID] || !uuid.MatchString(a.ID) || len(seen) >= before.AssetCount {
				return nil, changed
			}
			seen[a.ID] = true
			if (a.Type != "IMAGE" && a.Type != "VIDEO") || (kind != "" && a.Type != kind) {
				continue
			}
			if !a.Supported {
				return nil, errors.New("相簿含不支持的素材，未发送：" + a.OriginalFileName)
			}
			items = append(items, a)
		}
		if result.NextPage == "" {
			break
		}
		if len(result.Items) == 0 || result.NextPage != strconv.Itoa(page+1) {
			return nil, changed
		}
	}
	after, err := read()
	if err != nil {
		return nil, err
	}
	if after != before || len(seen) != before.AssetCount {
		return nil, changed
	}
	if len(items) == 0 {
		return nil, errors.New("相簿内没有符合类型的照片或视频")
	}
	return items, nil
}
