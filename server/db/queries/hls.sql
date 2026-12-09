-- name: HLSStreamMetadata :one
SELECT coalesce(e."exifImageWidth",0)::integer AS width,coalesce(e."exifImageHeight",0)::integer AS height,
 CASE e.orientation WHEN '6' THEN -90 WHEN '8' THEN 90 WHEN '3' THEN 180 ELSE 0 END::integer AS rotation,
 v."timeBase",k."packetCount",k."totalDuration",k."outputFrames"
FROM asset a JOIN asset_exif e ON e."assetId"=a.id JOIN asset_video v ON v."assetId"=a.id
JOIN asset_keyframe k ON k."assetId"=a.id WHERE a.id=$1
AND (sqlc.narg(session_id)::uuid IS NULL OR EXISTS(SELECT 1 FROM video_stream_session s
 WHERE s.id=sqlc.narg(session_id)::uuid AND s."assetId"=a.id AND s."expiresAt">now()));

-- name: HLSActiveSession :one
SELECT id,"assetId","expiresAt" FROM video_stream_session WHERE id=$1 AND "expiresAt">now();
