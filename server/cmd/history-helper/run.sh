#!/bin/bash
# 在私有交付目录运行，快照只有阶段和资产 ID 摘要；不下载图库清单或数据库凭据。
set -euo pipefail
umask 077
cd "$(dirname "$0")"
export LC_ALL=C
peer=${HISTORY_HOST:-nas}
snapshot(){
  ssh -T -o BatchMode=yes -o ConnectTimeout=8 -o ServerAliveInterval=10 -o ServerAliveCountMax=2 "$peer" '/usr/local/bin/docker exec -i postgresql sh -c '\''psql -X -qAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d immich'\''' <<'SQL' |sort -u >current.new || { rm -f current.new; return 1; }
BEGIN READ ONLY;
SET LOCAL statement_timeout='30s';
SELECT 1,encode(sha256(convert_to(a.id::text,'UTF8')),'hex')
FROM asset a JOIN asset_exif ex ON ex."assetId"=a.id
LEFT JOIN fork_asset_task_status s ON s."assetId"=a.id AND s."taskName"='raw-pairing'
WHERE a."deletedAt" IS NULL AND NOT a."isOffline" AND a.type='IMAGE' AND a.visibility IN ('timeline','archive') AND a."stackId" IS NULL
AND NOT EXISTS(SELECT FROM fork_photo_edit_version v WHERE v.id=a.id AND v.kind='upload')
AND (s."assetId" IS NULL OR s.status IN ('queued','running'))
UNION ALL
SELECT 6,encode(sha256(convert_to(a.id::text,'UTF8')),'hex')
FROM fork_asset_task_status s JOIN asset a ON a.id=s."assetId"
WHERE s."taskName"='timeline-date-freeze' AND a."deletedAt" IS NULL AND NOT a."isOffline" AND a.type='IMAGE'
AND (s.status IN ('queued','running')
  OR (s.status='skipped' AND s."errorMessage" IS NULL)
  OR (s.status='completed' AND EXISTS (
    SELECT 1 FROM asset_metadata m WHERE m."assetId"=a.id AND m.key='fork.timeline-date-freeze'
    AND m.value->>'adopted'='true' AND m.value->'plan' IS NULL)));
ROLLBACK;
SQL
  mv current.new current
}
case "${1:-}" in
 capture) test ! -e initial; snapshot; cp current initial; cp initial pending; exit;;
 run|trial) test -s initial;;
 *) exit 2;;
esac
# 缩小剩余交集，不把后续增量或已完成的条目重新纳入。
# 按实际经过时间限制批次，NAS 不可用时每分钟重试不会提前耗尽十分钟的工作轮次。
deadline=$((SECONDS + 24*60*60))
while ((SECONDS < deadline)); do
  snapshot || { echo "snapshot unavailable" >&2; sleep 60; continue; }
  comm -12 pending current >pending.new
  mv pending.new pending
  date -u
  awk -F'|' '{n[$1]++}END{print "remaining_pair=" n[1]+0,"remaining_date=" n[6]+0}' pending
  if [[ ! -s pending ]]; then echo complete;exit 0;fi
  if [[ $1 == trial ]]; then exec ./helper -peer "$peer" -slots 2 -duration 35s;fi
  ./helper -peer "$peer" -slots 9 -duration 10m || sleep 60
done
echo 'batch time limit reached' >&2
exit 1
