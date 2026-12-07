-- 只投影公开用户字段，不携带密码或其他鉴权资料；嵌套时间保留原 PostgreSQL JSON 格式。
-- name: PersonShares :many
SELECT jsonb_build_object('personId',p."personGroupId",'sharedById',p."sharedById",'sharedWithId',p."sharedWithId",'role',p.role,
 'sharedBy',jsonb_build_object('id',a.id,'email',a.email,'name',a.name,'profileImagePath',a."profileImagePath",'avatarColor',a."avatarColor",'profileChangedAt',a."profileChangedAt"),
 'sharedWith',jsonb_build_object('id',b.id,'email',b.email,'name',b.name,'profileImagePath',b."profileImagePath",'avatarColor',b."avatarColor",'profileChangedAt',b."profileChangedAt"))::jsonb AS share
FROM person_user p JOIN "user" a ON a.id=p."sharedById" JOIN "user" b ON b.id=p."sharedWithId"
WHERE (sqlc.narg(person_id)::uuid IS NULL OR p."personGroupId"=sqlc.narg(person_id)::uuid)
 AND (sqlc.narg(shared_by)::uuid IS NULL OR p."sharedById"=sqlc.narg(shared_by)::uuid)
 AND (sqlc.narg(shared_with)::uuid IS NULL OR p."sharedWithId"=sqlc.narg(shared_with)::uuid)
 AND (sqlc.narg(role)::text IS NULL OR p.role::text=sqlc.narg(role)::text)
 AND ((sqlc.arg(direction)::text='' AND (p."sharedById"=sqlc.arg(viewer)::uuid OR p."sharedWithId"=sqlc.arg(viewer)::uuid))
 OR (sqlc.arg(direction)::text='shared-by' AND p."sharedById"=sqlc.arg(viewer)::uuid)
 OR (sqlc.arg(direction)::text='shared-with' AND p."sharedWithId"=sqlc.arg(viewer)::uuid));

-- 显式列表不从 person 筛掉失效 ID，由原 FK/触发器处理；同一语句让原 AFTER INSERT 触发器批量生成接收版本。
-- name: UpsertPersonShares :exec
INSERT INTO person_user("personGroupId","sharedById","sharedWithId",role)
 SELECT g.id,sqlc.arg(owner)::uuid,u.id,sqlc.arg(role)::person_user_role_enum
 FROM unnest(sqlc.arg(user_ids)::uuid[]) AS u(id) CROSS JOIN unnest(sqlc.arg(person_ids)::uuid[]) AS g(id)
 ON CONFLICT("personGroupId","sharedById","sharedWithId") DO UPDATE SET role=excluded.role;

-- name: ShareAllOwnedPeople :exec
INSERT INTO person_user("personGroupId","sharedById","sharedWithId",role)
 SELECT p."personGroupId",p."ownerId",u.id,sqlc.arg(role)::person_user_role_enum FROM person p
 CROSS JOIN unnest(sqlc.arg(user_ids)::uuid[]) AS u(id) WHERE p."ownerId"=sqlc.arg(owner)::uuid
 ON CONFLICT("personGroupId","sharedById","sharedWithId") DO UPDATE SET role=excluded.role;

-- 原删除只处理当前发送者；sharedById override 只用于应用层授权，不改变实际删除 owner。
-- name: DeletePersonShares :exec
DELETE FROM person_user p WHERE p."sharedById"=sqlc.arg(owner)::uuid AND EXISTS(
 SELECT 1 FROM (SELECT unnest(sqlc.arg(person_ids)::uuid[]) AS person_id,unnest(sqlc.arg(user_ids)::uuid[]) AS user_id) AS m
 WHERE m.person_id=p."personGroupId" AND m.user_id=p."sharedWithId");
