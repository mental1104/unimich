package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// SearchExplore 在 ctx 下分别回读城市/最近创建资产，并只加载原探索使用的 EXIF、人物和标签。
func (s *MediaStore) SearchExplore(ctx context.Context, viewer string) ([]domain.ExploreGroup, error) {
	cities, e := s.q.ExploreCityAssetIDs(ctx, viewer)
	if e != nil {
		return nil, e
	}
	recent, e := s.q.ExploreRecentAssetIDs(ctx, viewer)
	if e != nil {
		return nil, e
	}
	groups := []domain.ExploreGroup{{Field: "exifInfo.city"}, {Field: "createdAt"}}
	for i, ids := range [][]string{cities, recent} {
		items, e := s.searchItems(ctx, viewer, ids, searchResultOptions{EXIF: true, People: true})
		if e != nil {
			return nil, e
		}
		for j := range items {
			tags, e := s.q.StackTags(ctx, items[j].ID)
			if e != nil {
				return nil, e
			}
			items[j].Tags = make([]domain.Tag, 0, len(tags))
			for _, t := range tags {
				tag := tagModel(t.Tag)
				tag.CreatedText = t.CreatedText
				tag.UpdatedText = t.UpdatedText
				items[j].Tags = append(items[j].Tags, tag)
			}
		}
		groups[i].Assets = items
	}
	return groups, nil
}

// SearchCityAssets 在 ctx 下读取原城市代表 ID，再只装配搜索资产和 EXIF；不增加详情人物、标签或 stack 关联。
func (s *MediaStore) SearchCityAssets(ctx context.Context, viewer string) ([]domain.AssetDetail, error) {
	ids, e := s.q.SearchCityAssetIDs(ctx, viewer)
	if e != nil {
		return nil, e
	}
	return s.searchItems(ctx, viewer, ids, searchResultOptions{EXIF: true})
}

// SearchPeopleByName 在 ctx 下按原数据库排名加载本人完整共享投影；不让批量投影的无序结果改变搜索次序。
func (s *MediaStore) SearchPeopleByName(ctx context.Context, viewer, name string, hidden, regular bool) ([]domain.Person, error) {
	ids, e := s.q.SearchPersonNameIDs(ctx, sqlcgen.SearchPersonNameIDsParams{Regular: regular, ViewerID: viewer, Name: name, WithHidden: hidden})
	if e != nil {
		return nil, e
	}
	rows, e := s.q.ReadPersonVersions(ctx, sqlcgen.ReadPersonVersionsParams{OwnerId: viewer, Column2: ids})
	if e != nil {
		return nil, e
	}
	byID := map[string]domain.Person{}
	for _, raw := range rows {
		p, e := decodePerson(raw)
		if e != nil {
			return nil, e
		}
		byID[p.ID] = p
	}
	out := make([]domain.Person, 0, len(ids))
	for _, id := range ids {
		if p, ok := byID[id]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// SearchSuggestions 在 ctx 下调用固定字段 SQL，返回真实去重字符串；空结果编码 []，IncludeNull 由用例追加。
func (s *MediaStore) SearchSuggestions(ctx context.Context, viewer string, q domain.SearchSuggestion) ([]*string, error) {
	rows, e := s.q.SearchEXIFSuggestions(ctx, sqlcgen.SearchEXIFSuggestionsParams{Kind: q.Type, ViewerID: viewer, Country: q.Country, State: q.State, Make: q.Make, Model: q.Model, LensModel: q.LensModel})
	if e != nil {
		return nil, e
	}
	out := make([]*string, 0, len(rows))
	for _, value := range rows {
		v := value
		out = append(out, &v)
	}
	return out, nil
}
