-- name: ReadAssetMetadata :many
SELECT key,value,"updatedAt" FROM asset_metadata WHERE "assetId"=sqlc.arg(id) AND (NOT sqlc.arg(by_key)::boolean OR key=sqlc.arg(key));

-- name: UpsertAssetMetadata :many
INSERT INTO asset_metadata ("assetId",key,value)
SELECT (item->>'assetId')::uuid,item->>'key',item->'value'
FROM jsonb_array_elements(sqlc.arg(payload)::jsonb) AS item
ON CONFLICT ("assetId",key) DO UPDATE SET key=EXCLUDED.key,value=EXCLUDED.value
RETURNING "assetId",key,value,"updatedAt";

-- name: DeleteAssetMetadata :exec
DELETE FROM asset_metadata WHERE "assetId"=sqlc.arg(id) AND key=sqlc.arg(key);
