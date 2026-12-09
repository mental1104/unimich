-- 原后台读取包含软删除用户；只提取删除路径和等待窗口需要的字段，不读入凭据。
-- 非有限 deletedAt 在原 JS Date/Luxon 中无效，不能据此通过等待窗口；force 仍可绕过。
-- name: WorkerDeletingUser :one
SELECT id,"storageLabel", COALESCE("deletedAt"::text,'') AS deleted_text FROM public."user" WHERE id=$1;

-- 原相册所有权通过 album_user.role=owner 决定，不删除仅共享给用户的相册。
-- name: DeleteWorkerUserAlbums :exec
DELETE FROM public.album WHERE EXISTS(SELECT 1 FROM public.album_user au WHERE au."albumId"=album.id AND au."userId"=$1 AND au.role='owner');

-- 独立提交，原用户表级联由已发布迁移管理，不在此重建或改写触发器。
-- name: DeleteWorkerUser :exec
DELETE FROM public."user" WHERE id=$1;
