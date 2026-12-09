-- name: SmartSearchEmbedding :one
SELECT embedding::text FROM smart_search WHERE "assetId"=$1;
