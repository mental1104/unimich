-- 写入前调用方已在同一个事务内校验当前原片版本和任务租约。
-- 重新提取覆盖所有字段，包括由有效值变为未知的列。
-- name: UpsertAssetCapture :exec
INSERT INTO fork_asset_capture (
    asset_id, source_revision, extractor_version,
    wb_mode, wb_variant, temperature_k, wb_shift_layout, wb_shift_1, wb_shift_2,
    wb_fine_tune_raw, wb_source, compensation_ev, compensation_source, metering_mode,
    auto_iso, stabilization_mode, picture_profile, focus_mode, af_area_mode,
    focus_acquired, focus_result_source, af_stable, af_stable_source, af_confidence,
    focus_distance_m, focus_near_m, focus_far_m
) VALUES (
    sqlc.arg(asset_id), sqlc.arg(source_revision), sqlc.arg(extractor_version),
    sqlc.narg(wb_mode), sqlc.narg(wb_variant), sqlc.narg(temperature_k), sqlc.narg(wb_shift_layout),
    sqlc.narg(wb_shift_1)::float8, sqlc.narg(wb_shift_2)::float8, sqlc.narg(wb_fine_tune_raw),
    sqlc.narg(wb_source), sqlc.narg(compensation_ev)::float8, sqlc.narg(compensation_source),
    sqlc.narg(metering_mode), sqlc.narg(auto_iso), sqlc.narg(stabilization_mode),
    sqlc.narg(picture_profile), sqlc.narg(focus_mode), sqlc.narg(af_area_mode),
    sqlc.narg(focus_acquired), sqlc.narg(focus_result_source), sqlc.narg(af_stable),
    sqlc.narg(af_stable_source), sqlc.narg(af_confidence),
    sqlc.narg(focus_distance_m)::float8, sqlc.narg(focus_near_m)::float8, sqlc.narg(focus_far_m)::float8
) ON CONFLICT (asset_id) DO UPDATE SET
    source_revision=excluded.source_revision, extractor_version=excluded.extractor_version,
    extracted_at=excluded.extracted_at, wb_mode=excluded.wb_mode, wb_variant=excluded.wb_variant,
    temperature_k=excluded.temperature_k, wb_shift_layout=excluded.wb_shift_layout,
    wb_shift_1=excluded.wb_shift_1, wb_shift_2=excluded.wb_shift_2, wb_fine_tune_raw=excluded.wb_fine_tune_raw,
    wb_source=excluded.wb_source, compensation_ev=excluded.compensation_ev,
    compensation_source=excluded.compensation_source, metering_mode=excluded.metering_mode,
    auto_iso=excluded.auto_iso, stabilization_mode=excluded.stabilization_mode,
    picture_profile=excluded.picture_profile, focus_mode=excluded.focus_mode,
    af_area_mode=excluded.af_area_mode, focus_acquired=excluded.focus_acquired,
    focus_result_source=excluded.focus_result_source, af_stable=excluded.af_stable,
    af_stable_source=excluded.af_stable_source, af_confidence=excluded.af_confidence,
    focus_distance_m=excluded.focus_distance_m, focus_near_m=excluded.focus_near_m, focus_far_m=excluded.focus_far_m;

-- name: ClearCaptureRegions :exec
DELETE FROM fork_asset_capture_region WHERE asset_id=$1;

-- name: InsertCaptureRegions :copyfrom
INSERT INTO fork_asset_capture_region (
    asset_id, kind, ordinal, source, point_code, reference_width, reference_height,
    center_x, center_y, width, height, diameter
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12);

-- 亮度端点占比由数据库从相同的像素数和通道数组派生。
-- name: UpsertAssetHistogram :exec
INSERT INTO fork_asset_histogram (
    asset_id, source_revision, pixel_source, color_space, algorithm_version,
    width, height, pixel_count, luma_bins, red_bins, green_bins, blue_bins
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
ON CONFLICT (asset_id) DO UPDATE SET
    source_revision=excluded.source_revision, pixel_source=excluded.pixel_source,
    color_space=excluded.color_space, algorithm_version=excluded.algorithm_version,
    width=excluded.width, height=excluded.height, pixel_count=excluded.pixel_count,
    luma_bins=excluded.luma_bins, red_bins=excluded.red_bins,
    green_bins=excluded.green_bins, blue_bins=excluded.blue_bins;
