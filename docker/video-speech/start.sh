#!/bin/bash
set -euo pipefail
# 在 NAS 私有工作目录运行。只挂载图库原路径和只读模型。
umask 077
: "${SPEECH_SINCE:?set a fixed ISO timestamp for incremental processing}"
mkdir -p state progress
mounts=()
while IFS='|' read -r src dest; do
 case "$dest" in
 /data|/data/iphone-backup-originals|/mnt/*) mounts+=(-v "$src:$dest:ro");;
 esac
done < <(docker inspect immich_worker --format '{{range .Mounts}}{{printf "%s|%s\n" .Source .Destination}}{{end}}')
test "${#mounts[@]}" -gt 0
docker inspect immich_worker --format '{{range .Config.Env}}{{println .}}{{end}}' |
 sed -n -e 's/^DB_USERNAME=/PGUSER=/p' -e 's/^DB_PASSWORD=/PGPASSWORD=/p' -e 's/^DB_HOSTNAME=/PGHOST=/p' -e 's/^DB_DATABASE_NAME=/PGDATABASE=/p' -e 's/^DB_PORT=/PGPORT=/p' |
 docker run -d --name immich_video_speech --network database_net --restart unless-stopped \
 --env-file /dev/stdin -e SPEECH_SINCE --read-only --cap-drop ALL --security-opt no-new-privileges \
 --cpuset-cpus 2,3 --cpu-shares 128 --memory 4g --tmpfs /tmp:size=512m,mode=1777 \
 --cap-add DAC_OVERRIDE "${mounts[@]}" -v "$PWD/speech:/speech:ro" -v "$PWD/models:/models:ro" \
 -v "$PWD/state:/state" -v "$PWD/progress:/progress" -w /state --entrypoint nice \
 sha256:a49ceea06273f1dafecd830866863ed3e521e3f259cf653c06ea3d690dd66eeb -n 12 /speech
