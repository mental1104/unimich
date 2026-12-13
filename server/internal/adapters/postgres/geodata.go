package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// LocalizedGeodataNames 在 ctx 下转换原中文目录；空目录仍返回 JSON 数组，不做内存替代导入。
func (s *MediaStore) LocalizedGeodataNames(ctx context.Context) ([]domain.GeodataName, error) {
	rows, e := s.q.LocalizedGeodataNames(ctx)
	result := make([]domain.GeodataName, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.GeodataName{GeonameID: r.GeonameId, Kind: r.Kind, Scope: r.Scope, Name: r.Name, Country: r.Country, State: r.State, LocalizedName: r.LocalizedName, Aliases: r.Aliases})
	}
	return result, e
}

// SearchGeodataPlaces 用 ctx/name 执行固定 sqlc trigram 查询；保留原排序及可省略的行政区字段。
func (s *MediaStore) SearchGeodataPlaces(ctx context.Context, name string) ([]domain.GeodataPlace, error) {
	rows, e := s.q.SearchGeodataPlaces(ctx, name)
	result := make([]domain.GeodataPlace, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.GeodataPlace{ID: r.ID, Name: r.Name, Latitude: r.Latitude, Longitude: r.Longitude, Admin1Name: r.Admin1Name, Admin2Name: r.Admin2Name})
	}
	return result, e
}

// SearchLocalizedGeodata 用 ctx/name 保留中文精确别名优先顺序，不在 Go 中重排 PostgreSQL 结果。
func (s *MediaStore) SearchLocalizedGeodata(ctx context.Context, name string) ([]domain.GeodataPlace, error) {
	rows, e := s.q.SearchLocalizedGeodata(ctx, name)
	result := make([]domain.GeodataPlace, 0, len(rows))
	for _, r := range rows {
		country, localized := r.Country, r.LocalizedName
		result = append(result, domain.GeodataPlace{ID: r.ID, Name: r.Name, Latitude: r.Latitude, Longitude: r.Longitude, Admin1Name: r.Admin1Name, Admin2Name: r.Admin2Name, Country: &country, LocalizedName: &localized})
	}
	return result, e
}

// ReverseGeodataCity 在 ctx 下查询 latitude/longitude 的原最近城市；无行转换为统一 ErrNotFound。
func (s *MediaStore) ReverseGeodataCity(ctx context.Context, latitude, longitude float64) (domain.GeodataCity, error) {
	row, e := s.q.ReverseGeodataCity(ctx, sqlcgen.ReverseGeodataCityParams{Latitude: latitude, Longitude: longitude})
	return domain.GeodataCity{Code: row.CountryCode, Name: row.Name, State: row.Admin1Name}, databaseError(e)
}

// ReverseGeodataCountry 在 ctx 下查询 latitude/longitude 的原国家边界，返回 alpha-3 或统一无行错误。
func (s *MediaStore) ReverseGeodataCountry(ctx context.Context, latitude, longitude float64) (string, error) {
	row, e := s.q.ReverseGeodataCountry(ctx, sqlcgen.ReverseGeodataCountryParams{Latitude: latitude, Longitude: longitude})
	return row, databaseError(e)
}

// MapGeodataMarkers 在 ctx 下将 viewer/query 绑定固定 SQL 参数，WHERE 已保证经纬度非空；不泄露无权访问的行。
func (s *MediaStore) MapGeodataMarkers(ctx context.Context, viewer string, query domain.MapQuery) ([]domain.MapMarker, error) {
	rows, e := s.q.MapGeodataMarkers(ctx, sqlcgen.MapGeodataMarkersParams{Ratings: query.Ratings, ViewerID: viewer, WithPartners: query.WithPartners, WithSharedAlbums: query.WithSharedAlbums, Archived: query.Archived, Favorite: query.Favorite, AfterDate: query.After, BeforeDate: query.Before})
	result := make([]domain.MapMarker, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.MapMarker{ID: r.ID, Lat: *r.Lat, Lon: *r.Lon, City: r.City, State: r.State, Country: r.Country})
	}
	return result, e
}
