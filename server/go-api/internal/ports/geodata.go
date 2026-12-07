package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// GeodataStore 只读取原地理表及已授权资产；资源导入仍由原 worker 负责。
type GeodataStore interface {
	// LocalizedGeodataNames 在 ctx 下按原顺序返回离线中文目录，空结果必须为非 nil。
	LocalizedGeodataNames(ctx context.Context) ([]domain.GeodataName, error)
	// SearchGeodataPlaces 使用原 trigram 查询 name，返回最多二十个原始地点。
	SearchGeodataPlaces(ctx context.Context, name string) ([]domain.GeodataPlace, error)
	// SearchLocalizedGeodata 使用原别名规则查询 name，返回最多二十个中文地点。
	SearchLocalizedGeodata(ctx context.Context, name string) ([]domain.GeodataPlace, error)
	// ReverseGeodataCity 查找原 25km earth_box 中最近城市，未找到返回 ErrNotFound。
	ReverseGeodataCity(ctx context.Context, latitude, longitude float64) (domain.GeodataCity, error)
	// ReverseGeodataCountry 仅在城市未命中时读取原边界，返回 alpha-3 代码或 ErrNotFound。
	ReverseGeodataCountry(ctx context.Context, latitude, longitude float64) (string, error)
	// MapGeodataMarkers 以 viewer 为本人限定伙伴/相册可见性，返回 query 过滤后的真实标记。
	MapGeodataMarkers(ctx context.Context, viewer string, query domain.MapQuery) ([]domain.MapMarker, error)
}

// CountryNames 保留原 countryInfo.txt 的 alpha-2/alpha-3 映射及失败重试，不执行网络请求。
type CountryNames interface {
	// CountryName 在 ctx 下查 code；alpha3 为真使用三字母表，未知代码返回 nil，读取错误不降级为成功。
	CountryName(ctx context.Context, code string, alpha3 bool) (*string, error)
}
