-- 原维护状态独立键更新；不覆盖 system-config 或版本历史。
-- name: SaveMaintenance :exec
INSERT INTO system_metadata(key,value) VALUES('maintenance-mode',$1)
ON CONFLICT(key) DO UPDATE SET value=excluded.value;
