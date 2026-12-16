package selection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

type Filter struct {
	Query, Type, Album string
	Favorite           bool
	Page               int
}

type Item struct {
	ID, OriginalFileName, Type, FileCreatedAt string
	Width, Height                             int
	IsFavorite, Supported                     bool
}

type Results struct {
	Items    []Item
	NextPage string
}

type Album struct{ ID, AlbumName string }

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
