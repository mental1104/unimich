-- name: ReadFutoOnboardingConfig :one
SELECT value FROM futo_backups_config WHERE key=sqlc.arg(config_key)::public.futo_backups_configuration_key_enum;

-- name: WriteFutoOnboardingConfig :exec
INSERT INTO futo_backups_config(key,value)VALUES(sqlc.arg(config_key)::public.futo_backups_configuration_key_enum,sqlc.arg(config_value)::jsonb)
ON CONFLICT(key)DO UPDATE SET value=excluded.value;

-- name: DeleteFutoOnboardingConfig :exec
DELETE FROM futo_backups_config WHERE key=sqlc.arg(config_key)::public.futo_backups_configuration_key_enum;

-- name: HasFutoOnboardingConfig :one
-- 原 has 只判断行存在；JSON null、false、空对象均表示已经确认，不读取秘密内容。
SELECT EXISTS(SELECT 1 FROM futo_backups_config WHERE key=sqlc.arg(config_key)::public.futo_backups_configuration_key_enum);

-- name: ReadFutoOnboardingRestoreJob :one
-- 活动任务优先按 sequence 升序；无活动任务时只有等待继续标志存在才读取最新任务。
SELECT id,status FROM futo_backups_jobs WHERE name='repository-restore-from-point'
AND (status IN('queued','running') OR EXISTS(SELECT 1 FROM futo_backups_config WHERE key='restore-awaiting-continue'))
ORDER BY CASE WHEN status IN('queued','running') THEN 0 ELSE 1 END,
CASE WHEN status IN('queued','running') THEN sequence END ASC,"queuedAt" DESC,sequence DESC LIMIT 1;

-- name: LockFutoSupportSettings :one
-- 与原 consumeSupportModeRun 相同：在调用方事务内锁定现存配置行，然后读取并扣减。
SELECT value FROM futo_backups_config WHERE key='support-mode' FOR UPDATE;
