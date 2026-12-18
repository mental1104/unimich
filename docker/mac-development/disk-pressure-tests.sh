#!/bin/sh
set -eu
. "$(dirname "$0")/disk-pressure.sh"
tmp=$(mktemp -d)
state="$tmp/state"
trap 'if [ -f "$state" ]; then unlink "$state"; fi; rmdir "$tmp"' EXIT
calls=0
launchctl() {
  [ "$1" = kickstart ] && [ "$#" = 2 ] && [ "$2" = "gui/$(id -u)/xyz.unimich.reclaim-images" ] || exit 1
  calls=$((calls+1))
}
check() {
  check_pressure "$(($1*1000000000))" "$2" "$state"
  [ "$calls" = "$3" ] || exit 1
}
check 80 1000 0
check 41 1001 1
check 39 1010 1
check 39 1121 2
check 38 1800 2
check 37 1801 3
check 19 2000 4
check 19 9000 4
check 90 9010 4
check 79 9300 5
echo 'disk pressure checks passed'
