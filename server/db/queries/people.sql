-- owner 的版本存在即可访问本人；他人版本必须有对应方向和角色的共享，管理员不绕过此检查。
-- name: PersonAccess :one
SELECT EXISTS(SELECT 1 FROM person WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND "personGroupId"=sqlc.arg(group_id)::uuid AND "ownerId"=sqlc.arg(viewer_id)::uuid)
 OR EXISTS(SELECT 1 FROM person_user WHERE "sharedById"=sqlc.arg(owner_id)::uuid AND "personGroupId"=sqlc.arg(group_id)::uuid AND "sharedWithId"=sqlc.arg(viewer_id)::uuid AND role::text=ANY(sqlc.arg(roles)::text[])) AS allowed;

-- name: CreatePersonGroup :one
INSERT INTO person_group ("clusterGroupId") SELECT u."clusterGroupId" FROM "user" u WHERE u.id=$1 RETURNING person_group.id;

-- name: CreatePersonVersion :exec
INSERT INTO person ("ownerId","personGroupId",name,"birthDate","isHidden","isFavorite",color)
VALUES(sqlc.arg(owner_id)::uuid,sqlc.arg(group_id)::uuid,coalesce(sqlc.narg(name)::text,''),sqlc.narg(birth_date)::text::date,coalesce(sqlc.narg(hidden)::boolean,false),coalesce(sqlc.narg(favorite)::boolean,false),sqlc.narg(color)::text);

-- 只投影公开用户字段，保留 PostgreSQL JSON 嵌套时间格式和用户名称排序。
-- name: ReadPersonVersion :one
SELECT (to_jsonb(p) || jsonb_build_object(
 'otherPeople',coalesce((SELECT jsonb_agg(jsonb_build_object('sharedById',o."ownerId",'role',pu.role,'name',o.name,'birthDate',o."birthDate")) FROM person o JOIN person_user pu ON pu."personGroupId"=o."personGroupId" AND pu."sharedById"=o."ownerId" AND pu."sharedWithId"=p."ownerId" WHERE o."personGroupId"=p."personGroupId"),'[]'::jsonb),
 'sharedBy',coalesce((SELECT jsonb_agg(jsonb_build_object('id',u.id,'email',u.email,'name',u.name,'profileImagePath',u."profileImagePath",'avatarColor',u."avatarColor",'profileChangedAt',u."profileChangedAt",'role',pu.role) ORDER BY u.name) FROM person_user pu JOIN "user" u ON u.id=pu."sharedById" AND u."deletedAt" IS NULL WHERE pu."personGroupId"=p."personGroupId" AND pu."sharedWithId"=p."ownerId"),'[]'::jsonb),
 'sharedWith',coalesce((SELECT jsonb_agg(jsonb_build_object('id',u.id,'email',u.email,'name',u.name,'profileImagePath',u."profileImagePath",'avatarColor',u."avatarColor",'profileChangedAt',u."profileChangedAt",'role',pu.role) ORDER BY u.name) FROM person_user pu JOIN "user" u ON u.id=pu."sharedWithId" AND u."deletedAt" IS NULL WHERE pu."personGroupId"=p."personGroupId" AND pu."sharedById"=p."ownerId"),'[]'::jsonb)
))::jsonb AS person FROM person p WHERE p."ownerId"=$1 AND p."personGroupId"=$2;

-- name: UpdatePersonVersion :execrows
UPDATE person SET name=coalesce(sqlc.narg(name)::text,name),"birthDate"=CASE WHEN sqlc.arg(set_birth_date)::boolean THEN sqlc.narg(birth_date)::text::date ELSE "birthDate" END,
 "isHidden"=coalesce(sqlc.narg(hidden)::boolean,"isHidden"),"isFavorite"=coalesce(sqlc.narg(favorite)::boolean,"isFavorite"),
 color=CASE WHEN sqlc.arg(set_color)::boolean THEN sqlc.narg(color)::text ELSE color END,"faceAssetId"=coalesce(sqlc.narg(face_id)::uuid,"faceAssetId")
WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND "personGroupId"=sqlc.arg(group_id)::uuid;

-- name: UpdateWritablePersonNames :exec
UPDATE person SET name=coalesce(sqlc.narg(name)::text,name),"birthDate"=CASE WHEN sqlc.arg(set_birth_date)::boolean THEN sqlc.narg(birth_date)::text::date ELSE "birthDate" END
WHERE "personGroupId"=sqlc.arg(group_id)::uuid AND "ownerId" IN (SELECT "sharedById" FROM person_user WHERE "personGroupId"=sqlc.arg(group_id)::uuid AND "sharedWithId"=sqlc.arg(viewer_id)::uuid AND role IN ('write','admin'));

-- name: PersonFeatureFace :one
SELECT f.id FROM asset_face f JOIN asset a ON a.id=f."assetId" AND NOT a."isOffline" WHERE f."personGroupId"=$1 AND f."assetId"=$2 AND f."deletedAt" IS NULL LIMIT 1;

-- name: PersonThumbnail :one
SELECT coalesce(nullif((SELECT p."thumbnailPath" FROM person p WHERE p."personGroupId"=g.id AND p."ownerId"=$1),''),(SELECT p."thumbnailPath" FROM person p JOIN person_user pu ON pu."personGroupId"=p."personGroupId" AND pu."sharedById"=p."ownerId" AND pu."sharedWithId"=$1 WHERE p."personGroupId"=g.id AND p."thumbnailPath"!='' LIMIT 1),'')::text FROM person_group g WHERE g.id=$2;

-- name: DeletePersonVersions :many
DELETE FROM person WHERE "ownerId"=$1 AND "personGroupId"=ANY($2::uuid[]) RETURNING "personGroupId","thumbnailPath";

-- 原实现会全局清理空组；API 仅清理本次已授权组，避免无关账号数据受请求影响。
-- name: DeleteEmptyPersonGroups :exec
DELETE FROM person_group g WHERE g.id=ANY($1::uuid[]) AND NOT EXISTS(SELECT 1 FROM person p WHERE p."personGroupId"=g.id);

-- 伙伴方向不要求 inTimeline；相册成员可看来自其他 owner 的可见面孔。
-- name: PersonStatistics :one
SELECT count(DISTINCT f."assetId")::bigint FROM asset_face f WHERE f."personGroupId"=sqlc.arg(group_id)::uuid
AND f."deletedAt" IS NULL AND f."isVisible" AND f."assetVisibility"='timeline' AND f."assetDeletedAt" IS NULL
AND (f."ownerId"=sqlc.arg(viewer_id)::uuid OR EXISTS(SELECT 1 FROM partner pa JOIN "user" a ON a.id=pa."sharedById" AND a."deletedAt" IS NULL JOIN "user" b ON b.id=pa."sharedWithId" AND b."deletedAt" IS NULL WHERE pa."sharedById"=f."ownerId" AND pa."sharedWithId"=sqlc.arg(viewer_id)::uuid)
OR EXISTS(SELECT 1 FROM album_asset aa JOIN album a ON a.id=aa."albumId" AND a."deletedAt" IS NULL JOIN album_user au ON au."albumId"=a.id AND au."userId"=sqlc.arg(viewer_id)::uuid WHERE aa."assetId"=f."assetId"));

-- 人物必须有可见面孔；命名只免除 minimumFaces 阈值，不免除面孔存在条件。
-- name: ListPersonIDs :one
WITH faces AS (
 SELECT f."personGroupId",count(*) AS face_count,
 max(media."fileCreatedAt") FILTER (WHERE sqlc.narg(ratings)::integer[] IS NULL OR COALESCE(e.rating,0)=ANY(sqlc.narg(ratings)::integer[])) AS last_seen
 FROM asset_face f
 LEFT JOIN asset media ON sqlc.arg(recent)::boolean AND media.id=f."assetId" AND media.type IN ('IMAGE','VIDEO')
 LEFT JOIN asset_exif e ON e."assetId"=f."assetId" AND sqlc.narg(ratings)::integer[] IS NOT NULL
 WHERE f."deletedAt" IS NULL AND f."isVisible" AND f."assetVisibility"='timeline' AND f."assetDeletedAt" IS NULL
 AND f."personGroupId" IN (SELECT "personGroupId" FROM person WHERE "ownerId"=sqlc.arg(viewer_id)::uuid)
 AND (f."ownerId"=sqlc.arg(viewer_id)::uuid OR EXISTS(SELECT 1 FROM partner pa JOIN "user" a ON a.id=pa."sharedById" AND a."deletedAt" IS NULL JOIN "user" b ON b.id=pa."sharedWithId" AND b."deletedAt" IS NULL WHERE pa."sharedById"=f."ownerId" AND pa."sharedWithId"=sqlc.arg(viewer_id)::uuid)
 OR EXISTS(SELECT 1 FROM album_asset aa JOIN album a ON a.id=aa."albumId" AND a."deletedAt" IS NULL JOIN album_user au ON au."albumId"=a.id AND au."userId"=sqlc.arg(viewer_id)::uuid WHERE aa."assetId"=f."assetId"))
 GROUP BY f."personGroupId"
 HAVING sqlc.narg(ratings)::integer[] IS NULL OR bool_or(COALESCE(e.rating,0)=ANY(sqlc.narg(ratings)::integer[]))
), people AS (
 SELECT p.*,f.face_count,f.last_seen FROM person p JOIN faces f ON f."personGroupId"=p."personGroupId"
 WHERE p."ownerId"=sqlc.arg(viewer_id)::uuid AND (sqlc.narg(ignored)::boolean IS NULL OR sqlc.narg(ignored)::boolean = (p."personGroupId" IN (
 SELECT pref.key::uuid FROM user_metadata m CROSS JOIN LATERAL jsonb_each_text(m.value) pref
 WHERE m."userId"=sqlc.arg(viewer_id)::uuid AND m.key='fork-browse:people-ignored' AND pref.value='true')))
 AND (sqlc.narg(ignored)::boolean IS TRUE OR p.name!='' OR f.face_count>=coalesce((SELECT (m.value->'people'->>'minimumFaces')::integer FROM user_metadata m WHERE m."userId"=sqlc.arg(viewer_id)::uuid AND m.key='preferences'),3))
 AND (sqlc.narg(hidden)::boolean IS NULL OR p."isHidden"=sqlc.narg(hidden)::boolean)
 AND (sqlc.narg(favorite)::boolean IS NULL OR p."isFavorite"=sqlc.narg(favorite)::boolean)
 AND (sqlc.narg(name)::text IS NULL OR f_unaccent(p.name) %> (SELECT f_unaccent(sqlc.narg(name)::text) WHERE set_config('pg_trgm.word_similarity_threshold','0.5',true) IS NOT NULL))
 AND ((sqlc.narg(shared_by)::uuid IS NULL AND sqlc.narg(shared_with)::uuid IS NULL) OR EXISTS(SELECT 1 FROM person_user pu WHERE pu."personGroupId"=p."personGroupId" AND (pu."sharedById"=p."ownerId" OR pu."sharedWithId"=p."ownerId") AND (sqlc.narg(shared_by)::uuid IS NULL OR pu."sharedById"=sqlc.narg(shared_by)::uuid) AND (sqlc.narg(shared_with)::uuid IS NULL OR pu."sharedWithId"=sqlc.narg(shared_with)::uuid)))
), page AS (
 SELECT p."personGroupId" FROM people p WHERE sqlc.arg(with_hidden)::boolean OR sqlc.narg(hidden)::boolean IS NOT NULL OR NOT p."isHidden"
 ORDER BY p."isHidden",p.last_seen DESC NULLS LAST,p."isFavorite" DESC,
 CASE WHEN sqlc.narg(closest_person)::uuid IS NOT NULL THEN (SELECT embedding FROM face_search WHERE "faceId"=p."faceAssetId") <=> (SELECT f.embedding FROM face_search f JOIN person cp ON cp."faceAssetId"=f."faceId" WHERE cp."ownerId"=sqlc.arg(viewer_id)::uuid AND cp."personGroupId"=sqlc.narg(closest_person)::uuid)
 WHEN sqlc.narg(closest_face)::uuid IS NOT NULL THEN (SELECT embedding FROM face_search WHERE "faceId"=p."faceAssetId") <=> (SELECT embedding FROM face_search WHERE "faceId"=sqlc.narg(closest_face)::uuid) END,
 (p.name=''),p.face_count DESC,p.name,p."createdAt",p."personGroupId"
 LIMIT sqlc.arg(take)::integer OFFSET sqlc.arg(skip)::bigint
)
SELECT (SELECT count(*) FROM people)::bigint AS total,(SELECT count(*) FROM people WHERE "isHidden")::bigint AS hidden_count,coalesce((SELECT array_agg("personGroupId") FROM page),ARRAY[]::uuid[])::uuid[] AS ids;

-- name: ReadPersonVersions :many
SELECT (to_jsonb(p) || jsonb_build_object(
 'otherPeople',coalesce((SELECT jsonb_agg(jsonb_build_object('sharedById',o."ownerId",'role',pu.role,'name',o.name,'birthDate',o."birthDate")) FROM person o JOIN person_user pu ON pu."personGroupId"=o."personGroupId" AND pu."sharedById"=o."ownerId" AND pu."sharedWithId"=p."ownerId" WHERE o."personGroupId"=p."personGroupId"),'[]'::jsonb),
 'sharedBy',coalesce((SELECT jsonb_agg(jsonb_build_object('id',u.id,'email',u.email,'name',u.name,'profileImagePath',u."profileImagePath",'avatarColor',u."avatarColor",'profileChangedAt',u."profileChangedAt",'role',pu.role) ORDER BY u.name) FROM person_user pu JOIN "user" u ON u.id=pu."sharedById" AND u."deletedAt" IS NULL WHERE pu."personGroupId"=p."personGroupId" AND pu."sharedWithId"=p."ownerId"),'[]'::jsonb),
 'sharedWith',coalesce((SELECT jsonb_agg(jsonb_build_object('id',u.id,'email',u.email,'name',u.name,'profileImagePath',u."profileImagePath",'avatarColor',u."avatarColor",'profileChangedAt',u."profileChangedAt",'role',pu.role) ORDER BY u.name) FROM person_user pu JOIN "user" u ON u.id=pu."sharedWithId" AND u."deletedAt" IS NULL WHERE pu."personGroupId"=p."personGroupId" AND pu."sharedById"=p."ownerId"),'[]'::jsonb)
))::jsonb AS person FROM person p WHERE p."ownerId"=$1 AND p."personGroupId"=ANY($2::uuid[]);
