#!/bin/bash
# 批次之间释放 NAS 的锁。抢锁失败不消耗批次，其他错误交还 NAS。
set -euo pipefail
umask 077
cd "$(dirname "$0")"
export VECLIB_MAXIMUM_THREADS=1 OPENBLAS_NUM_THREADS=1 OMP_NUM_THREADS=1
workers=${PHOTO_WORKERS:-12}
busy=0
i=0
while ((i < 100)); do
    if [[ -e stop-assist ]]; then break; fi
    if [[ -f assist.log ]]; then mv assist.log assist.previous.log; fi
    if ./venv/bin/python -IB fast_helper.py "$workers" >assist.log 2>&1; then
        busy=0
    else
        status=$?
        if ((status != 75 || ++busy > 120)); then exit "$status"; fi
        sleep 5
        continue
    fi
    grep -q '^index ready$' assist.log
    pending=$(sed -n 's/^queue=\([0-9][0-9]*\)$/\1/p' assist.log)
    [[ "$pending" =~ ^[0-9]+$ ]]
    i=$((i+1))
    printf '%s batch=%d workers=%d pending_before=%s\n' "$(date -u +%FT%TZ)" "$i" "$workers" "$pending"
    if ((pending == 0)); then break; fi
done
