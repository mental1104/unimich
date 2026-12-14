-- 本人原片按主键判定，锁定资产仍需有效的 PIN 解锁状态。
-- name: MediaReadableOwner :one
SELECT EXISTS(SELECT 1 FROM public.asset WHERE id=$1 AND "ownerId"=$2 AND (visibility!='locked' OR sqlc.arg(elevated)::boolean));

-- name: AssetDetail :one
SELECT * FROM public.asset WHERE id=$1;

-- 仅单张照片详情读取拍摄参数。主行和区域取自同一快照，在查询投影中组装可选响应。
-- 旧白平衡仅在尚无结构化结果时兜底，原片变更或成功提取为空时不再复活旧值。
-- name: PhotoDetailWithBalance :one
SELECT sqlc.embed(a), w.value AS white_balance,
    CASE WHEN c.source_revision = fork_capture_revision(a)::text THEN
      nullif(json_strip_nulls(json_build_object(
        'wbMode',c.wb_mode,'wbVariant',c.wb_variant,'temperatureK',c.temperature_k,
        'wbShiftLayout',c.wb_shift_layout,'wbShift1',c.wb_shift_1,'wbShift2',c.wb_shift_2,
        'wbFineTuneRaw',c.wb_fine_tune_raw,'wbSource',c.wb_source,
        'compensationEv',c.compensation_ev,'compensationSource',c.compensation_source,
        'meteringMode',c.metering_mode,'autoIso',c.auto_iso,
        'stabilizationMode',c.stabilization_mode,'pictureProfile',c.picture_profile,
        'focusMode',c.focus_mode,'afAreaMode',c.af_area_mode,
        'focusAcquired',c.focus_acquired,'focusResultSource',c.focus_result_source,
        'afStable',c.af_stable,'afStableSource',c.af_stable_source,'afConfidence',c.af_confidence,
        'focusDistanceM',c.focus_distance_m,'focusNearM',c.focus_near_m,'focusFarM',c.focus_far_m,
        'regions',(SELECT json_agg(json_build_object(
            'kind',r.kind,'ordinal',r.ordinal,'source',r.source,'pointCode',r.point_code,
            'referenceWidth',r.reference_width,'referenceHeight',r.reference_height,
            'centerX',r.center_x,'centerY',r.center_y,'width',r.width,'height',r.height,'diameter',r.diameter
        ) ORDER BY r.kind,r.ordinal) FROM fork_asset_capture_region r WHERE r.asset_id=c.asset_id)
      ))::text, '{}')
    END::json AS capture,
    h.pixel_source, h.color_space, h.algorithm_version, h.pixel_count,
    h.width AS histogram_width, h.height AS histogram_height,
    h.luma_bins, h.red_bins, h.green_bins, h.blue_bins, h.luma0_ratio, h.luma255_ratio
FROM public.asset a
LEFT JOIN fork_asset_capture c ON c.asset_id=a.id AND a.type='IMAGE'
LEFT JOIN public.asset_metadata w ON w."assetId"=a.id AND w.key='fork.white-balance'
    AND a.type='IMAGE' AND c.asset_id IS NULL
LEFT JOIN fork_asset_histogram h ON h.asset_id=a.id AND a.type='IMAGE'
    AND h.source_revision=fork_capture_revision(a)::text
WHERE a.id=$1;

-- name: AssetOwner :one
SELECT id,email,name,"profileImagePath","avatarColor","profileChangedAt",COALESCE(to_json("profileChangedAt")#>>'{}','')::text AS profile_changed_text FROM public."user" WHERE id=$1;

-- name: AssetEXIF :one
SELECT e.*,COALESCE(to_json(e."dateTimeOriginal") #>> '{}','')::text AS original_datetime_text,
COALESCE(to_json(e."modifyDate") #>> '{}','')::text AS modified_datetime_text
FROM public.asset_exif e WHERE e."assetId"=$1;

-- name: AssetTags :many
SELECT t.* FROM public.tag t JOIN public.tag_asset ta ON ta."tagId"=t.id WHERE ta."assetId"=$1;

-- name: AssetPeople :many
SELECT p.* FROM public.asset_face f JOIN public.person p ON p."personGroupId"=f."personGroupId" AND p."ownerId"=$2
WHERE f."assetId"=$1 AND f."deletedAt" IS NULL AND f."isVisible"=true;

-- name: AssetStack :one
SELECT s.id,s."primaryAssetId",(count(a.id)+1)::bigint AS count FROM public.asset current
JOIN public.stack s ON s.id=current."stackId" JOIN public.asset a ON a."stackId"=s.id
AND a.id!=s."primaryAssetId" AND a."deletedAt" IS NULL AND a.visibility='timeline' WHERE current.id=$1 GROUP BY s.id,s."primaryAssetId";

-- name: AssetTasks :many
SELECT * FROM public.fork_asset_task_status WHERE "assetId"=$1 AND "taskName" NOT LIKE 'facial-recognition:%' ORDER BY "taskName";

-- name: AssetOriginal :one
SELECT a."originalFileName",a.type,
COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::varchar AS original_path,
f.path,a."backupMetadata",
(a."backupMetadata" IS NOT NULL)::boolean AS restore_required
FROM public.asset a LEFT JOIN public.asset_file f ON f."assetId"=a.id AND f.type='fullsize' AND f."isEdited"=true AND sqlc.arg(edited)::boolean WHERE a.id=sqlc.arg(id)::uuid AND (a."backupChecksum" IS NULL OR a."isOffline"=false);

-- name: AssetThumbnail :one
SELECT a."originalPath",a."originalFileName",a.type,f.path FROM public.asset a
LEFT JOIN public.asset_file f ON f."assetId"=a.id AND f.type=sqlc.arg(kind)::varchar
WHERE a.id=sqlc.arg(id)::uuid ORDER BY CASE WHEN sqlc.arg(edited)::boolean THEN f."isEdited" END DESC,CASE WHEN NOT sqlc.arg(edited)::boolean THEN f."isEdited" END ASC LIMIT 1;

-- name: AssetVideo :one
SELECT a."originalPath",a."originalFileName",a.type,f.path FROM public.asset a LEFT JOIN public.asset_file f ON f."assetId"=a.id AND f.type='encoded_video' WHERE a.id=$1 AND a.type='VIDEO' ORDER BY f."isEdited" ASC LIMIT 1;
