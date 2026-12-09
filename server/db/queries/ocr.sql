-- PostgreSQL JSON 保留 real 的原文本精度，再由 Go 按 float64 解码；直接把 pgx float32 扩展会与源 JS parseFloat 数值不同。
-- 原 getByAssetId 默认仅 visible，且没有 ORDER BY，不按文字/坐标重新排列。
-- name: AssetOCR :many
SELECT jsonb_build_object('id',id,'assetId',"assetId",'x1',x1,'y1',y1,'x2',x2,'y2',y2,'x3',x3,'y3',y3,'x4',x4,'y4',y4,'boxScore',"boxScore",'textScore',"textScore",'text',text,'isVisible',"isVisible",'updatedAt',"updatedAt",'updateId',"updateId")::jsonb AS box
 FROM asset_ocr WHERE "assetId"=$1 AND "isVisible";
