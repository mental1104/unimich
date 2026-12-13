package ports

import (
	"context"

	"github.com/mental1104/immich/server/internal/domain"
)

// GeoFillOriginal 仅从当前账号的确认记录及源版本读取，不接受客户端传入的坐标或文件身份。
type GeoFillOriginal struct {
	Batch, Operation, SourceVersion string
	Revision                        int64
	Latitude, Longitude             float64
	Embedded                        bool
	SHA1, SHA256                    []byte
}

type GeoFillOriginalStore interface {
	PhotoEditOriginalStore
	ReadGeoFillOriginal(ctx context.Context, owner, id, batch, operation string) (GeoFillOriginal, error)
	CommitGeoFillOriginal(ctx context.Context, source domain.AssetDetail, state GeoFillOriginal, binding domain.ContentBinding, path string) error
}

type GeoFillFiles interface {
	// StageGeoFill 只读本次暂存的源文件，返回独立、已核验的 GPS 新版本，由调用方清理。
	StageGeoFill(ctx context.Context, owner string, original domain.StagedMedia, latitude, longitude float64) (domain.StagedMedia, error)
}
