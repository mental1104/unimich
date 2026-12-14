#!/bin/bash
# 一次性的历史补算。服务端持有唯一写锁，断线后交还 NAS 循环。
set -euo pipefail
umask 077
cd "$(dirname "$0")"
export VECLIB_MAXIMUM_THREADS=1 OPENBLAS_NUM_THREADS=1 OMP_NUM_THREADS=1
for ((i=0; i<40; i++)); do
    if [[ -e stop-assist ]]; then break; fi
    if [[ -f assist.log ]]; then mv assist.log assist.previous.log; fi
    ./venv/bin/python -IB photo.py --helper --models models >assist.log 2>&1
    grep -q '^index ready$' assist.log
    pending=$(sed -n 's/^queue=\([0-9][0-9]*\)$/\1/p' assist.log)
    [[ "$pending" =~ ^[0-9]+$ ]]
    printf '%s batch=%d pending_before=%s\n' "$(date -u +%FT%TZ)" "$((i+1))" "$pending"
    if ((pending <= 1400)); then break; fi
done
