-- 原用户读取每次加载 metadata，显式 withDeleted=false；无有效用户时不读取配置。
-- name: WorkerNotificationUser :one
SELECT jsonb_build_object('Name',u.name,'Email',u.email,'Metadata',COALESCE((SELECT jsonb_agg(jsonb_build_object('Key',key,'Value',value)) FROM user_metadata WHERE "userId"=u.id),'[]'::jsonb))FROM "user" u WHERE id=$1 AND "deletedAt" IS NULL;

-- 原 getById 排除软删除，通知不再校验 owner/member；无关关系返回装配不参与此业务。
-- name: WorkerNotificationAlbum :one
SELECT jsonb_build_object('ID',id,'Name',"albumName",'ThumbnailAssetID',"albumThumbnailAssetId")FROM album WHERE id=$1 AND "deletedAt" IS NULL;

-- name: WorkerNotificationThumbnailPaths :many
SELECT path FROM asset_file WHERE "assetId"=$1 AND type='thumbnail';
