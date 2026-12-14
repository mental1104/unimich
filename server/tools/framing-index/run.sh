#!/bin/bash
set -euo pipefail
umask 077
cd "$(dirname "$0")"
if [[ -f latest.log ]]; then mv latest.log previous.log; fi
exec > latest.log 2>&1
date -u
# NAS 重启后的补启动，推理与调度在 NAS 独立运行。
exec /usr/bin/ssh -T -oBatchMode=yes -oConnectTimeout=10 nas 'cd ~/.unimich-photography && ./run.sh start'
