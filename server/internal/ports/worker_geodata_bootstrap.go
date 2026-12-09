package ports

import (
	"context"
	"encoding/json"
	"iter"

	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerGeodataCity 是原GeoNames导入行，不含用户资产或真实EXIF信息。
type WorkerGeodataCity struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	AlternateNames   string  `json:"alternateNames"`
	Latitude         float64 `json:"latitude"`
	Longitude        float64 `json:"longitude"`
	CountryCode      string  `json:"countryCode"`
	Admin1Code       string  `json:"admin1Code"`
	Admin2Code       string  `json:"admin2Code"`
	ModificationDate string  `json:"modificationDate"`
	Admin1Name       *string `json:"admin1Name"`
	Admin2Name       *string `json:"admin2Name"`
}

// WorkerGeodataCountry 保存原NaturalEarth环多边形；Coordinates使用PostgreSQL polygon文本而非GeoJSON近似。
type WorkerGeodataCountry struct {
	Admin       string `json:"admin"`
	Alpha3      string `json:"admin_a3"`
	Type        string `json:"type"`
	Coordinates string `json:"coordinates"`
}

// WorkerGeodataBootstrapFiles 仅读镜像内公开资源；逐行迭代可取消且必须关闭自身文件。
type WorkerGeodataBootstrapFiles interface {
	ReadWorkerGeodataResource(context.Context, string) ([]byte, error)
	WorkerGeodataResourceLines(context.Context, string) iter.Seq2[string, error]
}

// WorkerGeodataBootstrapStore 保留原100会话锁及各导入事务边界；导入只更新公开地理数据表和系统版本。
type WorkerGeodataBootstrapStore interface {
	WithWorkerGeodataImportLock(context.Context, func(context.Context) error) error
	WorkerGeodataMetadata(context.Context, string) (json.RawMessage, error)
	SaveWorkerGeodataMetadata(context.Context, string, json.RawMessage) error
	ClearWorkerGeodataLocalized(context.Context) error
	ReplaceWorkerGeodataLocalized(context.Context, []domain.GeodataName, string) error
	ImportWorkerGeodataCities(context.Context, iter.Seq2[[]WorkerGeodataCity, error]) error
	ImportWorkerGeodataCountries(context.Context, []WorkerGeodataCountry) error
}
