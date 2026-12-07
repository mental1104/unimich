-- 单向关系存在性按调用方决定是否排除软删除用户：原 get 与 update-access 的规则不同。
-- name: PartnerExists :one
SELECT EXISTS(SELECT 1 FROM public.partner p JOIN public."user" a ON a.id=p."sharedById" JOIN public."user" b ON b.id=p."sharedWithId"
WHERE p."sharedById"=sqlc.arg(by_id)::uuid AND p."sharedWithId"=sqlc.arg(with_id)::uuid
AND (NOT sqlc.arg(active_only)::boolean OR (a."deletedAt" IS NULL AND b."deletedAt" IS NULL)))::boolean;

-- name: ActivePartnerUser :one
SELECT EXISTS(SELECT 1 FROM public."user" WHERE id=$1 AND "deletedAt" IS NULL)::boolean;

-- 不加排序，沿用原 repository 的关系遍历顺序；只有显式方向的对端资料进入响应。
-- name: ListPartners :many
SELECT sqlc.embed(p),sqlc.embed(u),(to_jsonb(u)->>'profileChangedAt')::text AS profile_changed_text
FROM public.partner p JOIN public."user" a ON a.id=p."sharedById" AND a."deletedAt" IS NULL
JOIN public."user" b ON b.id=p."sharedWithId" AND b."deletedAt" IS NULL
JOIN public."user" u ON u.id=CASE WHEN sqlc.arg(outgoing)::boolean THEN p."sharedWithId" ELSE p."sharedById" END
WHERE CASE WHEN sqlc.arg(outgoing)::boolean THEN p."sharedById"=sqlc.arg(user_id)::uuid ELSE p."sharedWithId"=sqlc.arg(user_id)::uuid END;

-- 创建/修改的返回投影不额外应用列表的软删除过滤。
-- name: PartnerView :one
SELECT sqlc.embed(p),sqlc.embed(u),(to_jsonb(u)->>'profileChangedAt')::text AS profile_changed_text
FROM public.partner p JOIN public."user" u ON u.id=CASE WHEN sqlc.arg(outgoing)::boolean THEN p."sharedWithId" ELSE p."sharedById" END
WHERE p."sharedById"=sqlc.arg(by_id)::uuid AND p."sharedWithId"=sqlc.arg(with_id)::uuid;

-- name: InsertPartner :exec
INSERT INTO public.partner ("sharedById","sharedWithId") VALUES($1,$2);

-- name: SetPartnerTimeline :exec
UPDATE public.partner SET "inTimeline"=$3 WHERE "sharedById"=$1 AND "sharedWithId"=$2;

-- name: DeletePartner :exec
DELETE FROM public.partner WHERE "sharedById"=$1 AND "sharedWithId"=$2;
