-- 原metadata排队仅接受新行/失败/跳过，force才重置attempts与递增代次；RETURNING过滤必须用于实际投递。
-- name: QueueWorkerMetadataTasks :many
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt") SELECT unnest(sqlc.arg(ids)::uuid[]),'metadata-extraction','queued',sqlc.arg(now)::timestamptz ON CONFLICT("assetId","taskName")DO UPDATE SET status='queued',attempts=CASE WHEN sqlc.arg(force)::boolean THEN 0 ELSE fork_asset_task_status.attempts END,generation=CASE WHEN sqlc.arg(force)::boolean THEN fork_asset_task_status.generation+1 ELSE fork_asset_task_status.generation END,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt" WHERE sqlc.arg(force)::boolean OR fork_asset_task_status.status IN('failed','skipped') RETURNING "assetId";

-- 原单资产快照显式任务不排除软删；用户内连接与首个侧车顺序沿数据库；faces沿原withFaces仅选未删除/可见脸。
-- name: WorkerMetadataAsset :one
SELECT a.id,a."ownerId",u."clusterGroupId",a.type,a."originalPath",a."originalFileName",a."fileCreatedAt",a."localDateTime",a."fileModifiedAt",a.width,a.height,a."isEdited",a."isExternal",a.is_raw AS "isRaw",a."libraryId",a."livePhotoVideoId",a."backupChecksum",a."backupMetadata",
 encode(coalesce(a."backupChecksum",a."contentChecksum",a.checksum),'hex')::text AS wb_source, fork_capture_revision(a)::text AS capture_revision,
 coalesce((SELECT jsonb_agg(jsonb_build_object('type',f.type,'path',f.path,'isEdited',f."isEdited"))FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar'),'[]'::jsonb)AS files,coalesce((SELECT jsonb_agg(jsonb_build_object('id',f.id,'sourceType',f."sourceType"))FROM asset_face f WHERE f."assetId"=a.id AND f."deletedAt" IS NULL AND f."isVisible"=true),'[]'::jsonb)AS faces FROM asset a JOIN "user" u ON u.id=a."ownerId" WHERE a.id=sqlc.arg(id)::uuid;

-- 原getForOriginal优先可信快照，并拒绝离线引用资产，不能回退到后来变化的NAS文件。
-- name: WorkerMetadataOriginal :one
SELECT coalesce((SELECT path FROM fork_iphone_source_snapshot WHERE "sourceId"=coalesce(a."backupSourceId",a.id)AND checksum=a."contentChecksum"),a."originalPath") AS path,a."backupMetadata" FROM asset a WHERE id=sqlc.arg(id)::uuid AND(a."backupChecksum" IS NULL OR NOT a."isOffline");

-- 显式编辑日期优先；仅补位时保留时间线原有拍摄时刻和当地时间。
-- name: WorkerMetadataSavedDate :one
SELECT "dateTimeOriginal","timeZone",
 ('fork.geo-fill'=ANY("lockedProperties") AND NOT 'dateTimeOriginal'=ANY("lockedProperties"))::boolean AS geo_fill
FROM asset_exif WHERE "assetId"=sqlc.arg(id)::uuid AND "lockedProperties" && ARRAY['dateTimeOriginal','fork.geo-fill']::varchar[];

-- 原资产写入单独提交。重新核对当前 EXIF 锁和拍摄时间快照，避免解析期间的编辑或等待行锁期间提交的编辑被旧任务覆盖。
-- name: SaveWorkerMetadataAsset :exec
WITH capture AS (
 SELECT sqlc.arg(keep_capture)::boolean OR EXISTS(
   SELECT 1 FROM asset_exif e WHERE e."assetId"=sqlc.arg(id)::uuid AND (
     ('fork.geo-fill'=ANY(e."lockedProperties") AND NOT 'dateTimeOriginal'=ANY(e."lockedProperties"))
     OR ('dateTimeOriginal'=ANY(e."lockedProperties") AND
       (e."dateTimeOriginal" IS DISTINCT FROM sqlc.arg(original_date)::timestamptz OR e."timeZone" IS DISTINCT FROM sqlc.narg(zone)::varchar))
   )
 ) OR EXISTS (
   SELECT 1 FROM asset_metadata m JOIN fork_asset_task_status t ON t."assetId"=m."assetId"
   JOIN asset_exif e ON e."assetId"=m."assetId"
   WHERE m."assetId"=sqlc.arg(id)::uuid AND m.key='fork.timeline-date-freeze'
     AND m.value->>'version'='1' AND m.value->>'phase'='locked' AND NOT (m.value ? 'plan')
     AND t."taskName"='timeline-date-freeze' AND t.status='completed'
     AND t."errorMessage" IN ('TIMELINE_DATABASE_DATE','TIMELINE_DISPLAY_DATE/TIMELINE_EXIF_PROTECTED')
     AND 'dateTimeOriginal'=ANY(e."lockedProperties")
 ) AS keep
)
UPDATE asset SET duration=sqlc.narg(duration)::float8,
 "localDateTime"=CASE WHEN capture.keep OR ("fileCreatedAt","localDateTime") IS DISTINCT FROM (sqlc.arg(previous_created)::timestamptz,sqlc.arg(previous_local)::timestamptz)
   THEN "localDateTime" ELSE sqlc.arg(local_date)::timestamptz END,
 "fileCreatedAt"=CASE WHEN capture.keep OR ("fileCreatedAt","localDateTime") IS DISTINCT FROM (sqlc.arg(previous_created)::timestamptz,sqlc.arg(previous_local)::timestamptz)
   THEN "fileCreatedAt" ELSE sqlc.arg(original_date)::timestamptz END,
 "fileModifiedAt"=sqlc.arg(modified)::timestamptz,width=CASE WHEN sqlc.arg(set_width)::boolean THEN sqlc.narg(width)::float8 ELSE width END,height=CASE WHEN sqlc.arg(set_height)::boolean THEN sqlc.narg(height)::float8 ELSE height END
FROM capture WHERE id=sqlc.arg(id)::uuid;

-- 原EXIF与可选流/关键帧单条CTE，冲突时逐列保留被锁旧值；不改lockedProperties。
-- name: SaveWorkerMetadataExif :exec
WITH wb_input AS (
 SELECT a.id,sqlc.arg(exif)::jsonb->'whiteBalance' AS info FROM asset a
 WHERE a.id=(sqlc.arg(exif)::jsonb->>'assetId')::uuid AND a.type='IMAGE'
 AND sqlc.arg(exif)::jsonb ? 'whiteBalance'
 AND encode(coalesce(a."backupChecksum",a."contentChecksum",a.checksum),'hex')=sqlc.arg(exif)::jsonb->>'wbSource'
), wb_clear AS (
 DELETE FROM asset_metadata m USING wb_input w WHERE m."assetId"=w.id AND m.key='fork.white-balance'
 AND w.info='null'::jsonb
), wb_write AS (
 INSERT INTO asset_metadata("assetId",key,value)
 SELECT id,'fork.white-balance',info FROM wb_input WHERE jsonb_typeof(info)='object'
 ON CONFLICT("assetId",key) DO UPDATE SET value=excluded.value WHERE asset_metadata.value IS DISTINCT FROM excluded.value
), audio AS(INSERT INTO asset_audio("assetId","bitrate","index","profile","codecName") SELECT r."assetId",r."bitrate",r."index",r."profile",r."codecName" FROM jsonb_populate_record(NULL::asset_audio,sqlc.narg(audio)::jsonb)r WHERE sqlc.narg(audio)::jsonb IS NOT NULL ON CONFLICT("assetId")DO UPDATE SET "bitrate"=excluded."bitrate","index"=excluded."index","profile"=excluded."profile","codecName"=excluded."codecName"),
video AS(INSERT INTO asset_video("assetId","bitrate","frameCount","timeBase","index","profile","level","colorPrimaries","colorTransfer","colorMatrix","dvProfile","dvLevel","dvBlSignalCompatibilityId","codecName","formatName","formatLongName","pixelFormat") SELECT r."assetId",r."bitrate",r."frameCount",r."timeBase",r."index",r."profile",r."level",r."colorPrimaries",r."colorTransfer",r."colorMatrix",r."dvProfile",r."dvLevel",r."dvBlSignalCompatibilityId",r."codecName",r."formatName",r."formatLongName",r."pixelFormat" FROM jsonb_populate_record(NULL::asset_video,sqlc.narg(video)::jsonb)r WHERE sqlc.narg(video)::jsonb IS NOT NULL ON CONFLICT("assetId")DO UPDATE SET "bitrate"=excluded."bitrate","frameCount"=excluded."frameCount","timeBase"=excluded."timeBase","index"=excluded."index","profile"=excluded."profile","level"=excluded."level","colorPrimaries"=excluded."colorPrimaries","colorTransfer"=excluded."colorTransfer","colorMatrix"=excluded."colorMatrix","dvProfile"=excluded."dvProfile","dvLevel"=excluded."dvLevel","dvBlSignalCompatibilityId"=excluded."dvBlSignalCompatibilityId","codecName"=excluded."codecName","formatName"=excluded."formatName","formatLongName"=excluded."formatLongName","pixelFormat"=excluded."pixelFormat"),
keyframes AS(INSERT INTO asset_keyframe("assetId","pts","accDuration","ownDuration","totalDuration","packetCount","outputFrames") SELECT r."assetId",r."pts",r."accDuration",r."ownDuration",r."totalDuration",r."packetCount",r."outputFrames" FROM jsonb_populate_record(NULL::asset_keyframe,sqlc.narg(keyframes)::jsonb)r WHERE sqlc.narg(keyframes)::jsonb IS NOT NULL ON CONFLICT("assetId")DO UPDATE SET "pts"=excluded."pts","accDuration"=excluded."accDuration","ownDuration"=excluded."ownDuration","totalDuration"=excluded."totalDuration","packetCount"=excluded."packetCount","outputFrames"=excluded."outputFrames")
INSERT INTO asset_exif("assetId","dateTimeOriginal","modifyDate","timeZone","latitude","longitude","country","state","city","fileSizeInByte","exifImageHeight","exifImageWidth","orientation","projectionType","bitsPerSample","colorspace","make","model","fps","iso","exposureTime","lensModel","fNumber","focalLength","description","profileDescription","rating","livePhotoCID","autoStackId","tags") SELECT r."assetId",r."dateTimeOriginal",r."modifyDate",r."timeZone",r."latitude",r."longitude",r."country",r."state",r."city",r."fileSizeInByte",r."exifImageHeight",r."exifImageWidth",r."orientation",r."projectionType",r."bitsPerSample",r."colorspace",r."make",r."model",r."fps",r."iso",r."exposureTime",r."lensModel",r."fNumber",r."focalLength",r."description",r."profileDescription",r."rating",r."livePhotoCID",r."autoStackId",r."tags" FROM jsonb_populate_record(NULL::asset_exif,sqlc.arg(exif)::jsonb)r ON CONFLICT("assetId")DO UPDATE SET "dateTimeOriginal"=CASE WHEN 'dateTimeOriginal'=ANY(asset_exif."lockedProperties") OR 'fork.geo-fill'=ANY(asset_exif."lockedProperties")THEN asset_exif."dateTimeOriginal" ELSE excluded."dateTimeOriginal" END,"modifyDate"=CASE WHEN 'modifyDate'=ANY(asset_exif."lockedProperties")THEN asset_exif."modifyDate" ELSE excluded."modifyDate" END,"timeZone"=CASE WHEN 'timeZone'=ANY(asset_exif."lockedProperties") OR 'fork.geo-fill'=ANY(asset_exif."lockedProperties")THEN asset_exif."timeZone" ELSE excluded."timeZone" END,"latitude"=CASE WHEN 'latitude'=ANY(asset_exif."lockedProperties") OR 'fork.geo-fill'=ANY(asset_exif."lockedProperties")THEN asset_exif."latitude" ELSE excluded."latitude" END,"longitude"=CASE WHEN 'longitude'=ANY(asset_exif."lockedProperties") OR 'fork.geo-fill'=ANY(asset_exif."lockedProperties")THEN asset_exif."longitude" ELSE excluded."longitude" END,"country"=CASE WHEN 'country'=ANY(asset_exif."lockedProperties") OR 'fork.geo-fill'=ANY(asset_exif."lockedProperties")THEN asset_exif."country" ELSE excluded."country" END,"state"=CASE WHEN 'state'=ANY(asset_exif."lockedProperties") OR 'fork.geo-fill'=ANY(asset_exif."lockedProperties")THEN asset_exif."state" ELSE excluded."state" END,"city"=CASE WHEN 'city'=ANY(asset_exif."lockedProperties") OR 'fork.geo-fill'=ANY(asset_exif."lockedProperties")THEN asset_exif."city" ELSE excluded."city" END,"fileSizeInByte"=CASE WHEN 'fileSizeInByte'=ANY(asset_exif."lockedProperties")THEN asset_exif."fileSizeInByte" ELSE excluded."fileSizeInByte" END,"exifImageHeight"=CASE WHEN 'exifImageHeight'=ANY(asset_exif."lockedProperties")THEN asset_exif."exifImageHeight" ELSE excluded."exifImageHeight" END,"exifImageWidth"=CASE WHEN 'exifImageWidth'=ANY(asset_exif."lockedProperties")THEN asset_exif."exifImageWidth" ELSE excluded."exifImageWidth" END,"orientation"=CASE WHEN 'orientation'=ANY(asset_exif."lockedProperties")THEN asset_exif."orientation" ELSE excluded."orientation" END,"projectionType"=CASE WHEN 'projectionType'=ANY(asset_exif."lockedProperties")THEN asset_exif."projectionType" ELSE excluded."projectionType" END,"bitsPerSample"=CASE WHEN 'bitsPerSample'=ANY(asset_exif."lockedProperties")THEN asset_exif."bitsPerSample" ELSE excluded."bitsPerSample" END,"colorspace"=CASE WHEN 'colorspace'=ANY(asset_exif."lockedProperties")THEN asset_exif."colorspace" ELSE excluded."colorspace" END,"make"=CASE WHEN 'make'=ANY(asset_exif."lockedProperties")THEN asset_exif."make" ELSE excluded."make" END,"model"=CASE WHEN 'model'=ANY(asset_exif."lockedProperties")THEN asset_exif."model" ELSE excluded."model" END,"fps"=CASE WHEN 'fps'=ANY(asset_exif."lockedProperties")THEN asset_exif."fps" ELSE excluded."fps" END,"iso"=CASE WHEN 'iso'=ANY(asset_exif."lockedProperties")THEN asset_exif."iso" ELSE excluded."iso" END,"exposureTime"=CASE WHEN 'exposureTime'=ANY(asset_exif."lockedProperties")THEN asset_exif."exposureTime" ELSE excluded."exposureTime" END,"lensModel"=CASE WHEN 'lensModel'=ANY(asset_exif."lockedProperties")THEN asset_exif."lensModel" ELSE excluded."lensModel" END,"fNumber"=CASE WHEN 'fNumber'=ANY(asset_exif."lockedProperties")THEN asset_exif."fNumber" ELSE excluded."fNumber" END,"focalLength"=CASE WHEN 'focalLength'=ANY(asset_exif."lockedProperties")THEN asset_exif."focalLength" ELSE excluded."focalLength" END,"description"=CASE WHEN 'description'=ANY(asset_exif."lockedProperties")THEN asset_exif."description" ELSE excluded."description" END,"profileDescription"=CASE WHEN 'profileDescription'=ANY(asset_exif."lockedProperties")THEN asset_exif."profileDescription" ELSE excluded."profileDescription" END,"rating"=CASE WHEN 'rating'=ANY(asset_exif."lockedProperties")THEN asset_exif."rating" ELSE excluded."rating" END,"livePhotoCID"=CASE WHEN 'livePhotoCID'=ANY(asset_exif."lockedProperties")THEN asset_exif."livePhotoCID" ELSE excluded."livePhotoCID" END,"autoStackId"=CASE WHEN 'autoStackId'=ANY(asset_exif."lockedProperties")THEN asset_exif."autoStackId" ELSE excluded."autoStackId" END,"tags"=CASE WHEN 'tags'=ANY(asset_exif."lockedProperties")THEN asset_exif."tags" ELSE excluded."tags" END;

-- 原标签应用重读持久化EXIF而非提取中的tags，保持标签属性锁。
-- name: WorkerMetadataTagList :one
SELECT tags FROM asset_exif WHERE "assetId"=sqlc.arg(id)::uuid;

-- 替换原关联在调用方事务内执行，两条语句之间失败应回滚旧关联。
-- name: DeleteWorkerMetadataTags :exec
DELETE FROM tag_asset WHERE "assetId"=sqlc.arg(id)::uuid;
-- name: InsertWorkerMetadataTags :exec
INSERT INTO tag_asset("assetId","tagId")SELECT sqlc.arg(id)::uuid,unnest(sqlc.arg(tags)::uuid[])ON CONFLICT DO NOTHING;

-- INSV跳过不创建原本不存在的阶段账本。
-- name: SkipWorkerMetadataTask :exec
UPDATE fork_asset_task_status SET status='skipped',"completedAt"=sqlc.arg(now)::timestamptz,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=sqlc.arg(now)::timestamptz WHERE "assetId"=sqlc.arg(id)::uuid AND "taskName"='metadata-extraction';

-- 旧状态先独立落库，后续阶段/事件失败不能假定这次提交被撤销。
-- name: SaveWorkerMetadataLegacyCompletion :exec
INSERT INTO asset_job_status("assetId","metadataExtractedAt")VALUES(sqlc.arg(id)::uuid,sqlc.arg(now)::timestamptz)ON CONFLICT("assetId")DO UPDATE SET "metadataExtractedAt"=excluded."metadataExtractedAt";
-- name: CompleteWorkerMetadataTask :exec
UPDATE fork_asset_task_status SET status='completed',"completedAt"=sqlc.arg(now)::timestamptz,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=sqlc.arg(now)::timestamptz WHERE "assetId"=sqlc.arg(id)::uuid AND "taskName"='metadata-extraction';

-- 原CID匹配只按owner/library/反类型/不同ID筛选，显式任务不额外排除软删或归档。
-- name: FindWorkerMetadataLive :one
SELECT a.id,a."ownerId",a."originalPath",a.visibility::text AS visibility FROM asset a JOIN asset_exif e ON e."assetId"=a.id WHERE a.id<>sqlc.arg(id)::uuid AND a."ownerId"=sqlc.arg(owner_id)::uuid AND a."libraryId" IS NOT DISTINCT FROM sqlc.narg(library_id)::uuid AND a.type=sqlc.arg(type)::text AND e."livePhotoCID"=sqlc.arg(cid)::text LIMIT 1;

-- 原同owner/library checksum复用包含隐藏/已删除行，不改为全局判重。
-- name: FindWorkerMetadataMotion :one
SELECT id,"ownerId","originalPath",visibility::text AS visibility FROM asset WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND "libraryId" IS NOT DISTINCT FROM sqlc.narg(library_id)::uuid AND checksum=sqlc.arg(checksum)::bytea LIMIT 1;
-- name: WorkerMetadataMotionByID :one
SELECT id,"ownerId","originalPath",visibility::text AS visibility FROM asset WHERE id=sqlc.arg(id)::uuid;

-- 原派生VIDEO采用隐藏/sha1及默认isExternal=false；数据库触发器和默认时间保持原样。
-- name: CreateWorkerMetadataMotion :one
INSERT INTO asset(id,"ownerId","libraryId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility)VALUES(sqlc.arg(id)::uuid,sqlc.arg(owner_id)::uuid,sqlc.narg(library_id)::uuid,'VIDEO',sqlc.arg(path)::text,sqlc.arg(filename)::text,sqlc.arg(original_date)::timestamptz,sqlc.arg(modified)::timestamptz,sqlc.arg(local_date)::timestamptz,sqlc.arg(checksum)::bytea,'sha1','hidden')RETURNING id,"ownerId","originalPath",visibility::text AS visibility;

-- 新motion仅在父照片不是外部资产时增加原quota；软删用户沿原不更新。
-- name: AddWorkerMetadataMotionUsage :exec
UPDATE "user" SET "quotaUsageInBytes"="quotaUsageInBytes"+sqlc.arg(size)::bigint,"updatedAt"=sqlc.arg(now)::timestamptz WHERE id=sqlc.arg(id)::uuid AND "deletedAt" IS NULL;
-- name: HideWorkerMetadataMotion :exec
UPDATE asset SET visibility='hidden' WHERE id=sqlc.arg(id)::uuid;
-- name: LinkWorkerMetadataMotion :exec
UPDATE asset SET "livePhotoVideoId"=sqlc.arg(motion_id)::uuid WHERE id=sqlc.arg(id)::uuid;
-- name: RemoveWorkerMetadataMotionAlbums :exec
DELETE FROM album_asset WHERE "assetId"=sqlc.arg(id)::uuid;

-- 原编码入队先更新普通任务代次，不重置attempts；后续生产失败写failed。
-- name: QueueWorkerMetadataEncodeTask :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt")VALUES(sqlc.arg(id)::uuid,'video-encoding','queued',sqlc.arg(now)::timestamptz)ON CONFLICT("assetId","taskName")DO UPDATE SET status='queued',generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";
-- name: FailWorkerMetadataEncodeTask :exec
UPDATE fork_asset_task_status SET status='failed',"failedAt"=sqlc.arg(now)::timestamptz,"updatedAt"=sqlc.arg(now)::timestamptz,"errorMessage"=sqlc.arg(message)::text WHERE "assetId"=sqlc.arg(id)::uuid AND "taskName"='video-encoding';
