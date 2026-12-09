-- name: AssetCopyState :one
SELECT a.id,a.type,a."originalPath",a."stackId",a."isFavorite",f.path AS sidecar_path
FROM asset a LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='sidecar' AND NOT f."isEdited"
WHERE a.id=$1 LIMIT 1;

-- name: CopyAssetAlbums :exec
INSERT INTO album_asset("albumId","assetId") SELECT "albumId",sqlc.arg(target_id)::uuid FROM album_asset WHERE "assetId"=sqlc.arg(source_id)::uuid ON CONFLICT DO NOTHING;

-- name: CopyAssetShares :exec
INSERT INTO shared_link_asset("assetId","sharedLinkId") SELECT sqlc.arg(target_id)::uuid,"sharedLinkId" FROM shared_link_asset WHERE "assetId"=sqlc.arg(source_id)::uuid ON CONFLICT DO NOTHING;

-- 合并包括隐藏、锁定、软删除成员，与原 merge 一致；source=target 时仍由后续 delete 解散堆叠。
-- name: MergeCopiedStack :exec
UPDATE asset SET "stackId"=sqlc.arg(target_id)::uuid WHERE "stackId"=sqlc.arg(source_id)::uuid;

-- name: DeleteCopiedStack :exec
DELETE FROM stack WHERE id=$1;

-- name: AssignCopiedStack :exec
UPDATE asset SET "stackId"=sqlc.arg(stack_id)::uuid WHERE id=sqlc.arg(asset_id)::uuid;

-- name: CopyAssetFavorite :exec
UPDATE asset SET "isFavorite"=$2 WHERE id=$1;

-- 原 upsert 只更新 path，不重置已存在文件的标志位。
-- name: SaveCopiedSidecar :exec
INSERT INTO asset_file("assetId",path,type) VALUES($1,$2,'sidecar')
ON CONFLICT("assetId",type,"isEdited") DO UPDATE SET path=excluded.path;

-- 管理员解绑全部 OAuth 包括已软删用户，不撤销会话或改密码。
-- name: UnlinkAllOAuthAccounts :exec
UPDATE "user" SET "oauthId"=NULL;
