-- name: AlbumCategories :many
SELECT id,name FROM public.fork_album_category WHERE "userId"=$1 ORDER BY name;

-- 只返回当前用户有可见相簿或自建空分组的映射，不把别人的目录共享给当前用户。
-- name: AlbumCategoryGroups :many
SELECT m."groupName",m."categoryId" FROM public.fork_album_group_category m
JOIN public.fork_album_category c ON c.id=m."categoryId" WHERE m."userId"=$1 AND c."userId"=$1
AND (EXISTS(SELECT 1 FROM public.album a JOIN public.album_user au ON au."albumId"=a.id
WHERE au."userId"=$1 AND a."deletedAt" IS NULL AND trim(coalesce(a."customGroupName",''))=m."groupName")
OR EXISTS(SELECT 1 FROM public.fork_search_preset_folder f WHERE f."userId"=$1 AND trim(f.name)=m."groupName")
OR EXISTS(SELECT 1 FROM public.fork_search_preset p LEFT JOIN public.fork_search_preset_folder f ON f.id=p."folderId" AND f."userId"=p."userId"
WHERE p."userId"=$1 AND trim(coalesce(f.name,''))=m."groupName"));

-- name: CreateAlbumCategory :one
INSERT INTO public.fork_album_category(id,"userId",name) VALUES(gen_random_uuid(),$1,$2)
ON CONFLICT("userId",name) DO NOTHING RETURNING id,name;

-- name: RenameAlbumCategory :one
UPDATE public.fork_album_category SET name=$3 WHERE "userId"=$1 AND id=$2 RETURNING id,name;

-- name: DeleteAlbumCategory :execrows
DELETE FROM public.fork_album_category WHERE "userId"=$1 AND id=$2;

-- name: VisibleAlbumGroup :one
SELECT (EXISTS(SELECT 1 FROM public.album a JOIN public.album_user au ON au."albumId"=a.id
WHERE au."userId"=$1 AND a."deletedAt" IS NULL AND trim(coalesce(a."customGroupName",''))=$2)
OR EXISTS(SELECT 1 FROM public.fork_search_preset_folder f WHERE f."userId"=$1 AND trim(f.name)=$2)
OR EXISTS(SELECT 1 FROM public.fork_search_preset p LEFT JOIN public.fork_search_preset_folder f ON f.id=p."folderId" AND f."userId"=p."userId"
WHERE p."userId"=$1 AND trim(coalesce(f.name,''))=$2))::boolean;

-- name: LockAlbumCategory :one
SELECT id FROM public.fork_album_category WHERE "userId"=$1 AND id=$2 FOR UPDATE;

-- name: ClearAlbumCategoryGroup :exec
DELETE FROM public.fork_album_group_category WHERE "userId"=$1 AND "groupName"=$2;

-- name: AssignAlbumCategoryGroup :exec
INSERT INTO public.fork_album_group_category("userId","groupName","categoryId") VALUES($1,$2,$3)
ON CONFLICT("userId","groupName") DO UPDATE SET "categoryId"=EXCLUDED."categoryId";

-- 分组的原名继续作为跨相册与智能文件夹的关联键。同名时按个人文件夹 ID 读取显示名。
-- name: AlbumGroupDirectory :many
WITH names AS (
 SELECT trim(a."customGroupName") AS k FROM public.album a JOIN public.album_user au ON au."albumId"=a.id
 WHERE au."userId"=$1 AND a."deletedAt" IS NULL AND trim(coalesce(a."customGroupName",''))<>''
 UNION SELECT trim(name) FROM public.fork_search_preset_folder WHERE "userId"=$1
)
SELECT n.k::text AS storage_key, coalesce(f.id::text,'')::text AS folder_id,
 coalesce(m."categoryId"::text,'')::text AS category_id,
 coalesce(l.value->>'label',n.k)::text AS label
FROM names n
LEFT JOIN public.fork_search_preset_folder f ON f."userId"=$1 AND f.name=n.k
LEFT JOIN public.user_metadata l ON l."userId"=$1 AND l.key='fork-album-group-label:'||f.id::text AND l.value->>'name'=n.k
LEFT JOIN public.fork_album_group_category m ON m."userId"=$1 AND m."groupName"=n.k;
