#!/bin/sh
# 仅在 NAS 宿主机运行。前台导入与后台刷库共享同一个排他锁。
set -eu
umask 077
cd "$(dirname "$0")"
export PATH=/usr/local/bin:/usr/bin:/bin GOMAXPROCS=1 GOMEMLIMIT=384MiB
case "${1:-}" in
  start)
    test ! -e paused || exit 0
    nohup setsid ./run.sh loop </dev/null >/dev/null 2>&1 &
    ;;
  loop)
    exec 9>scheduler.lock
    flock -n 9 || exit 0
    while test ! -e paused; do
      if flock -n cycle.lock true; then
        if test -f latest.log; then mv latest.log previous.log; fi
        if ./run.sh once >latest.log 2>&1; then
          if grep -q '^queue=[1-9][0-9][0-9][0-9]' latest.log; then sleep 10; continue; fi
        else
          echo "cycle failed" >>latest.log
        fi
      else
        sleep 30
        continue
      fi
      sleep 1200
    done
    ;;
  once|helper|verify)
    test ! -e paused
    exec 8>cycle.lock
    flock -n 8 || exit 75
    mode=$1
    export PHOTO_HELPER="${2:-cpu}"
    shift
    case "$mode" in
      once) set -- -limit 1050 -publish ;;
      helper) set -- -limit 1400 -publish -delegate ;;
      verify) set -- -limit 24 -export ;;
    esac
    date -u >&2
    exec nice -n 10 timeout 3500 ./framing-index -nas-local -photography -vision ./nas-infer.sh "$@"
    ;;
  *) exit 2 ;;
esac
