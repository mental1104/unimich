package ports

import (
	"context"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// GeoFillQuery 按拍摄时间降序翻页。参考照片的绝对时间范围包含 From、不含 Until。
type GeoFillQuery struct {
	Mode, Camera, AlbumID, Cursor string
	Year                          int
	From, Until                   time.Time
}

// GeoFillPhoto 分开保留拍摄时刻与原时间线的当地日期，浏览器无需猜测相机时区。
type GeoFillPhoto struct {
	ID            string   `json:"id"`
	TakenAt       string   `json:"takenAt"`
	LocalDateTime string   `json:"localDateTime"`
	Camera        string   `json:"camera"`
	FileName      string   `json:"fileName"`
	ISO           *int     `json:"iso,omitempty"`
	FNumber       *float64 `json:"fNumber,omitempty"`
	Latitude      *float64 `json:"latitude,omitempty"`
	Longitude     *float64 `json:"longitude,omitempty"`
	Batch         string   `json:"batch,omitempty"`
	Embedded      *bool    `json:"embedded,omitempty"`
}

type GeoFillPage struct {
	Items      []GeoFillPhoto `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
}

type GeoFillOptions struct {
	Cameras []string `json:"cameras"`
	Years   []int    `json:"years"`
}

// GeoHeatBounds 允许 West > East 表示越过日期变更线。
type GeoHeatBounds struct {
	West, South, East, North float64
}

// GeoHeatPoint 以格内一张真实照片作为定位参考，不把统计均值当作拍摄点。
type GeoHeatPoint struct {
	ID        string  `json:"id"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Count     int64   `json:"count"`
}

// GeoFillStore 只允许操作本人时间线。确认和撤销以整组为单位，不写原片或旁车。
type GeoFillStore interface {
	GeoFillList(ctx context.Context, owner string, query GeoFillQuery) (GeoFillPage, error)
	GeoFillOptions(ctx context.Context, owner string) (GeoFillOptions, error)
	GeoFillHeat(ctx context.Context, owner string, bounds *GeoHeatBounds) ([]GeoHeatPoint, error)
	ConfirmGeoFill(ctx context.Context, owner, batch string, ids []string, latitude, longitude float64, location domain.GeodataLocation) error
	UndoGeoFill(ctx context.Context, owner, batch string, ids []string) error
}
