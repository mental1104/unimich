-- name: SceneAssets :many
SELECT id,"ownerId",type,visibility,"updatedAt","deletedAt","isOffline","stackId" FROM asset WHERE id=ANY($1::uuid[]);

-- name: SceneElevatedOwnerIDs :many
SELECT id FROM asset WHERE "ownerId"=$1 AND id=ANY($2::uuid[]);
