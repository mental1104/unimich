#!/bin/sh
# 复用现有回收服务。无需更改 Codex Hook 配置或信任状态。
set -eu
umask 077
domain="gui/$(id -u)"
label=xyz.unimich.disk-pressure
dir="$HOME/.local/lib/unimich"
events="$HOME/.local/share/codex-hindsight/events"
plist="$HOME/Library/LaunchAgents/$label.plist"
launchctl print "$domain/xyz.unimich.reclaim-images" >/dev/null
mkdir -p "$dir" "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
install -m 700 "$(dirname "$0")/disk-pressure.sh" "$dir/disk-pressure.sh"
touch "$dir/build.request"
tmp=$(mktemp "$plist.XXXXXX")
trap 'unlink "$tmp" 2>/dev/null || :' EXIT
plutil -create xml1 "$tmp"
add() { plutil -insert "$@" "$tmp"; }
add Label -string "$label"
add ProgramArguments -array
add ProgramArguments.0 -string /bin/sh
add ProgramArguments.1 -string "$dir/disk-pressure.sh"
add ProcessType -string Background
add ThrottleInterval -integer 30
add WatchPaths -array
add WatchPaths.0 -string "$dir/build.request"
if [ -d "$events" ]; then add WatchPaths.1 -string "$events"; fi
add StandardOutPath -string "$HOME/Library/Logs/$label.log"
add StandardErrorPath -string "$HOME/Library/Logs/$label.log"
plutil -lint "$tmp"
if launchctl print "$domain/$label" >/dev/null 2>&1; then launchctl bootout "$domain/$label"; fi
mv "$tmp" "$plist"
launchctl bootstrap "$domain" "$plist"
