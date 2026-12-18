#!/bin/sh
# launchd 合并会话事件。这里只检查本机余量，不读事件、不遍历缓存、不直接删除文件。
set -eu
umask 077

check_pressure() {
  free=$1 now=$2 state=$3
  level=0
  if [ "$free" -lt 20000000000 ]; then level=3
  elif [ "$free" -lt 40000000000 ]; then level=2
  elif [ "$free" -lt 80000000000 ]; then level=1
  fi
  if [ "$level" = 0 ]; then
    if [ -s "$state" ]; then : > "$state"; fi
    return 0
  fi
  if [ -s "$state" ] && read -r last previous baseline < "$state" 2>/dev/null; then
    case "$last:$previous:$baseline" in
      *[!0-9:]*|:*|*::*|*:) return 0 ;;
    esac
    # 两次额外唤醒至少间隔两分钟。水位没恶化时只保留原来的十分钟巡检。
    if [ "$now" -ge "$last" ] && [ $((now-last)) -lt 120 ]; then return 0; fi
    if [ "$level" -le "$previous" ] && [ $((baseline-free)) -lt 2000000000 ]; then return 0; fi
  fi
  # 不用 -k，避免中断正在执行的回收。
  launchctl kickstart "gui/$(id -u)/xyz.unimich.reclaim-images"
  printf '%s %s %s\n' "$now" "$level" "$free" > "$state"
  printf 'disk pressure level=%s free_bytes=%s requested_at=%s\n' "$level" "$free" "$now"
}

if [ "$0" = "$HOME/.local/lib/unimich/disk-pressure.sh" ]; then
  available=$(LC_ALL=C /bin/df -kP "$HOME/Developer" | /usr/bin/awk 'NR==2 {print $4}')
  case "$available" in ''|*[!0-9]*) exit 0 ;; esac
  check_pressure "$((available*1024))" "$(/bin/date +%s)" "$HOME/.local/lib/unimich/disk-pressure.state"
fi
