package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// PinEvidence 在 ctx 下按服务端完整读取的 SHA-256 查找已落盘的方法，返回固定口径的证据。
// 不向客户端公开命中；多个不同历史身份或未知枚举一律拒绝，不能猜测升级算法。
func (s *ContentCatalog) PinEvidence(ctx context.Context, e domain.ContentEvidence) (domain.ContentEvidence, error) {
	if _, err := e.Method(); err != nil {
		return domain.ContentEvidence{}, err
	}
	rows, err := sqlcgen.New(s.pool).RecordedContentMethods(ctx, e.FileSHA256)
	if err != nil {
		return domain.ContentEvidence{}, err
	}
	if len(rows) == 0 {
		return e, nil
	}
	if len(rows) != 1 || rows[0].Kind == nil || rows[0].Format == nil || rows[0].Fingerprint == nil {
		return domain.ContentEvidence{}, errors.New("Conflicting recorded content methods")
	}
	return e.WithRecordedIdentity(*rows[0].Kind, *rows[0].Format, *rows[0].Fingerprint)
}

// pinInventoryMethod 只为 source 的相同完整文件恢复最后成功口径，失败记录也不能导致策略丢失。
// ctx 控制单行读取；未曾成功建立证据时允许本次首次选择，已存在的本体规则发生漂移则报错。
func (s *ContentCatalog) pinInventoryMethod(ctx context.Context, source domain.ContentInventorySource, e domain.ContentEvidence) (domain.ContentEvidence, error) {
	if _, err := e.Method(); err != nil {
		return domain.ContentEvidence{}, err
	}
	row, err := sqlcgen.New(s.pool).RecordedInventoryMethod(ctx, sqlcgen.RecordedInventoryMethodParams{AssetId: source.ID, FileSHA256: e.FileSHA256})
	if errors.Is(err, pgx.ErrNoRows) {
		return e, nil
	}
	if err != nil {
		return domain.ContentEvidence{}, err
	}
	if row.Kind == nil || row.Format == nil || row.Fingerprint == nil {
		return domain.ContentEvidence{}, errors.New("Incomplete recorded content method")
	}
	return e.WithRecordedIdentity(*row.Kind, *row.Format, *row.Fingerprint)
}
