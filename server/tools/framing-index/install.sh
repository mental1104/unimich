#!/bin/bash
# 安装当前登录用户的增量任务。运行目录与源码、临时 worktree 分开。
set -euo pipefail
umask 077
cd "$(dirname "$0")"
dir="${1:?absolute path of the private index directory}"
label=local.unimich.framing
plist="$HOME/Library/LaunchAgents/$label.plist"
domain=gui/$(id -u)
[[ "$dir" == /* && -d "$dir" && -O "$dir" && ! -L "$dir" ]]
[[ -s "$dir/owner" && -x "$dir/framing-index" && -x "$dir/framing-vision" ]]
[[ $(stat -f %Lp "$dir") == 700 ]]
launchctl print "$domain" >/dev/null
if launchctl print "$domain/$label" >/dev/null 2>&1; then
  echo "Job already installed. Stop the previous job before reinstalling." >&2
  exit 1
fi
mkdir -p "$HOME/Library/LaunchAgents"
install -m 700 run.sh "$dir/run.sh"
temp=$(mktemp "$plist.XXXXXX")
trap 'rm -f "$temp"' EXIT
plutil -create xml1 "$temp"
plutil -insert Label -string "$label" "$temp"
plutil -insert ProgramArguments -array "$temp"
plutil -insert ProgramArguments.0 -string /bin/bash "$temp"
plutil -insert ProgramArguments.1 -string "$dir/run.sh" "$temp"
plutil -insert WorkingDirectory -string "$dir" "$temp"
plutil -insert StartInterval -integer 1200 "$temp"
plutil -insert ProcessType -string Background "$temp"
plutil -insert RunAtLoad -bool true "$temp"
plutil -lint "$temp"
mv "$temp" "$plist"
launchctl bootstrap "$domain" "$plist"
