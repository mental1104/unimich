package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// PhotoEditOriginalStore 为已鉴权工作台提交提供原子版本切换，不改变普通非破坏性编辑协议。
type PhotoEditOriginalStore interface {
	PhotoEditOriginalRevision(context.Context, string, string, string) (int64, string, bool, error)
	PreservePhotoEditOriginal(context.Context, domain.AssetDetail, domain.ContentBinding, string) error
	ReplacePhotoEditOriginal(context.Context, domain.AssetDetail, string, int64, domain.ContentBinding, string, string, string) error
}
