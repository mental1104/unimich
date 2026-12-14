package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/histogram"
)

// SaveCaptureResult 使用调用方已校验原片版本和任务租约的事务，区域与主行一起替换。
// 空结果也保留版本，防止继续显示旧白平衡或上一次提取的对焦点。
func SaveCaptureResult(ctx context.Context, tx pgx.Tx, id, revision string, version int32, result capture.Result) error {
	q := sqlcgen.New(tx)
	if err := q.UpsertAssetCapture(ctx, sqlcgen.UpsertAssetCaptureParams{
		AssetID: id, SourceRevision: revision, ExtractorVersion: version,
		WbMode: result.WBMode, WbVariant: result.WBVariant, TemperatureK: result.TemperatureK,
		WbShiftLayout: result.WBShiftLayout, WbShift1: result.WBShift1, WbShift2: result.WBShift2,
		WbFineTuneRaw: result.WBFineTuneRaw, WbSource: result.WBSource,
		CompensationEv: result.CompensationEV, CompensationSource: result.CompensationSource,
		MeteringMode: result.MeteringMode, AutoIso: result.AutoISO, StabilizationMode: result.StabilizationMode,
		PictureProfile: result.PictureProfile, FocusMode: result.FocusMode, AfAreaMode: result.AFAreaMode,
		FocusAcquired: result.FocusAcquired, FocusResultSource: result.FocusResultSource,
		AfStable: result.AFStable, AfStableSource: result.AFStableSource, AfConfidence: result.AFConfidence,
		FocusDistanceM: result.FocusDistanceM, FocusNearM: result.FocusNearM, FocusFarM: result.FocusFarM,
	}); err != nil {
		return err
	}
	if err := q.ClearCaptureRegions(ctx, id); err != nil {
		return err
	}
	if len(result.Regions) == 0 {
		return nil
	}
	rows := make([]sqlcgen.InsertCaptureRegionsParams, len(result.Regions))
	for i, r := range result.Regions {
		rows[i] = sqlcgen.InsertCaptureRegionsParams{
			AssetID: id, Kind: r.Kind, Ordinal: r.Ordinal, Source: r.Source,
			PointCode: r.PointCode, ReferenceWidth: r.ReferenceWidth, ReferenceHeight: r.ReferenceHeight,
			CenterX: r.CenterX, CenterY: r.CenterY, Width: r.Width, Height: r.Height, Diameter: r.Diameter,
		}
	}
	_, err := q.InsertCaptureRegions(ctx, rows)
	return err
}

// SaveCaptureHistogram 独立刷新像素统计，不改动当前的拍摄参数和对焦区域。
func SaveCaptureHistogram(ctx context.Context, tx pgx.Tx, id, revision string, hist histogram.Result) error {
	return sqlcgen.New(tx).UpsertAssetHistogram(ctx, sqlcgen.UpsertAssetHistogramParams{
		AssetID: id, SourceRevision: revision, PixelSource: hist.PixelSource, ColorSpace: hist.ColorSpace,
		AlgorithmVersion: hist.AlgorithmVersion, Width: hist.Width, Height: hist.Height, PixelCount: hist.PixelCount,
		LumaBins: hist.LumaBins[:], RedBins: hist.RedBins[:], GreenBins: hist.GreenBins[:], BlueBins: hist.BlueBins[:],
	})
}

// attachCaptureDetail 只消费已通过版本检查的详情投影。历史白平衡的容错行为保持不变。
func attachCaptureDetail(asset *domain.AssetDetail, detail sqlcgen.PhotoDetailWithBalanceRow) error {
	if asset.Type != "IMAGE" {
		return nil
	}
	if asset.EXIF == nil {
		if len(detail.Capture) == 0 && detail.PixelSource == nil {
			return nil
		}
		asset.EXIF = &domain.AssetEXIF{}
	}
	exif := asset.EXIF
	if len(detail.Capture) > 0 {
		var result capture.Result
		if err := json.Unmarshal(detail.Capture, &result); err != nil {
			return err
		}
		exif.Capture = &result
		exif.WhiteBalance = result.WhiteBalance()
	} else if len(detail.WhiteBalance) > 0 {
		if err := json.Unmarshal(detail.WhiteBalance, &exif.WhiteBalance); err != nil {
			exif.WhiteBalance = nil
		}
	}
	if detail.PixelSource == nil {
		return nil
	}
	// LEFT JOIN 使 sqlc 字段均可空。若结构不完整则拒绝截断、补零或计算伪造比例。
	if detail.ColorSpace == nil || detail.AlgorithmVersion == nil || detail.PixelCount == nil ||
		detail.HistogramWidth == nil || detail.HistogramHeight == nil || detail.Luma0Ratio == nil || detail.Luma255Ratio == nil ||
		len(detail.LumaBins) != 256 || len(detail.RedBins) != 256 || len(detail.GreenBins) != 256 || len(detail.BlueBins) != 256 {
		return errors.New("incomplete histogram projection")
	}
	exif.Histogram = &domain.AssetHistogram{
		Result: histogram.Result{
			PixelSource: *detail.PixelSource, ColorSpace: *detail.ColorSpace, AlgorithmVersion: *detail.AlgorithmVersion,
			Width: *detail.HistogramWidth, Height: *detail.HistogramHeight, PixelCount: *detail.PixelCount,
			LumaBins: [256]int32(detail.LumaBins), RedBins: [256]int32(detail.RedBins),
			GreenBins: [256]int32(detail.GreenBins), BlueBins: [256]int32(detail.BlueBins),
		},
		Luma0Ratio: *detail.Luma0Ratio, Luma255Ratio: *detail.Luma255Ratio,
	}
	return nil
}
