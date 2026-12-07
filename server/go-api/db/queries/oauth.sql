-- 精确 subject 查找仅包含有效账号，和邮箱自动关联规则保持分离。
-- name: FindUserByOAuthSubject :one
SELECT * FROM "user" WHERE "oauthId"=$1 AND "deletedAt" IS NULL LIMIT 1;

-- name: SetUserOAuthSubject :one
UPDATE "user" SET "oauthId"=$2 WHERE id=$1 RETURNING *;

-- 原 createUser 先建立群组，再插用户；保留原分阶段提交，不把历史非原子流程改为隐含事务。
-- name: CreateOAuthCluster :one
INSERT INTO cluster_group DEFAULT VALUES RETURNING id;

-- name: CreateOAuthUser :one
INSERT INTO "user"(email,name,"oauthId","isAdmin","quotaSizeInBytes","storageLabel","clusterGroupId")
VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING *;

-- name: CreateOAuthSession :one
INSERT INTO session(token,"userId","deviceOS","deviceType","appVersion","oauthSid","oauthBearerToken")
VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING *;

-- name: SetSessionOAuth :exec
UPDATE session SET "oauthSid"=$2,"oauthBearerToken"=$3 WHERE id=$1;

-- 原 sub-only 会撤销账号全部会话，包括密码会话；sid+sub 使用 AND，禁止把空条件变成全库删除。
-- name: InvalidateOAuthSessions :many
DELETE FROM session s USING "user" u WHERE u.id=s."userId"
 AND (sqlc.arg(subject)::text<>'' OR sqlc.arg(sid)::text<>'')
 AND (sqlc.arg(subject)::text='' OR u."oauthId"=sqlc.arg(subject)::text)
 AND (sqlc.arg(sid)::text='' OR s."oauthSid"=sqlc.arg(sid)::text)
RETURNING s.id;

-- name: ReadOAuthSessionToken :one
SELECT "oauthBearerToken" FROM session WHERE id=$1;
