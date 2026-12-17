package selection

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"
)

type AlbumSection struct {
	ID, Name  string
	Albums    []Album
	HasGroups bool
}

type AlbumDirectory struct {
	Sections    []AlbumSection
	Unavailable bool
}

type categoryState struct {
	Categories []struct{ ID, Name string }
	Groups     []struct{ GroupName, CategoryID string }
	Labels     map[string]string
}

// 和网页相同，按原始分组名查个人分区，别名只参与展示和检索。
func (s Client) Directory(ctx context.Context) (AlbumDirectory, error) {
	albums, err := s.Albums(ctx)
	if err != nil {
		return AlbumDirectory{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var state categoryState
	body, err := s.request(ctx, "GET", "fork/album-categories", nil)
	if err == nil {
		defer body.Close()
		err = json.NewDecoder(io.LimitReader(body, 8<<20)).Decode(&state)
	}
	if err != nil {
		state = categoryState{}
	}
	out := AlbumDirectory{Unavailable: err != nil, Sections: []AlbumSection{}}
	names := map[string]string{"": "默认分区"}
	order := []string{""}
	for _, c := range state.Categories {
		if _, exists := names[c.ID]; exists || strings.TrimSpace(c.Name) == "" {
			continue
		}
		names[c.ID] = c.Name
		order = append(order, c.ID)
	}
	hasGroups := map[string]bool{}
	groups := map[string]string{}
	for _, g := range state.Groups {
		if _, ok := names[g.CategoryID]; ok {
			hasGroups[g.CategoryID] = true
			groups[g.GroupName] = g.CategoryID
		}
	}
	buckets := map[string][]Album{}
	for _, a := range albums {
		key := strings.TrimSpace(a.CustomGroupName)
		id := groups[key]
		a.CustomGroupName = key
		if label := state.Labels[key]; label != "" {
			a.CustomGroupName = label
		}
		buckets[id] = append(buckets[id], a)
	}
	for _, id := range order {
		albums := buckets[id]
		if albums == nil {
			albums = []Album{}
		}
		out.Sections = append(out.Sections, AlbumSection{ID: id, Name: names[id], Albums: albums, HasGroups: hasGroups[id]})
	}
	return out, nil
}
