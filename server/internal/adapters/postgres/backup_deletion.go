package postgres

import "context"

// 与删除状态同事务写入账号元数据。仅保存查重标识，不依赖资产外键、回收站期限或审计保留期。
// 路径摘要不能证明文件内容，外部库只取已有的内容/备份指纹。
const rememberBackupDeletion = `
WITH selected AS (
 SELECT * FROM asset WHERE "ownerId"=$1::uuid AND id=ANY($2::uuid[])
), tokens AS (
 SELECT 'c:'||encode(sha256(convert_to(NULLIF(CASE WHEN m.key IN ('mobile-app','remmich-icloud-match')
 THEN m.value->>'iCloudId' ELSE m.value->'metadata'->>'iCloudId' END,''),'UTF8')),'hex') AS token
 FROM selected a JOIN asset_metadata m ON m."assetId"=a.id
 WHERE m.key IN ('mobile-app','remmich-icloud-match') OR m.key LIKE 'remmich-backup-icloud-%' OR m.key LIKE 'remmich-download-origin-%'
 UNION
 SELECT 'f:'||encode(digest,'base64') FROM selected a CROSS JOIN LATERAL unnest(ARRAY[
 CASE WHEN a."libraryId" IS NULL THEN a.checksum END,a."contentChecksum",a."backupChecksum",a."clientChecksum"]) digest
 WHERE octet_length(digest)=20
)
INSERT INTO user_metadata("userId",key,value)
SELECT $1::uuid,'fork-backup-deleted-v1:'||token,'true'::jsonb FROM tokens WHERE token IS NOT NULL ORDER BY token
ON CONFLICT ("userId",key) DO NOTHING`

func (s *MediaStore) BackupDeletions(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT substr(key,length('fork-backup-deleted-v1:')+1) FROM user_metadata WHERE "userId"=$1 AND key LIKE 'fork-backup-deleted-v1:%' ORDER BY key`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tokens := []string{}
	for rows.Next() {
		var token string
		if err = rows.Scan(&token); err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
	}
	return tokens, rows.Err()
}
