#!/bin/sh
# 由选片器安装器传入最终使用的桥接路径，沿用旧任务名。
set -eu
umask 077
label=local.unimich.resolve-mount
domain=gui/$(id -u)
plist="$HOME/Library/LaunchAgents/$label.plist"
bin=$1
test -x "$bin"
codesign --verify --strict "$bin"
mkdir -p "$HOME/Library/LaunchAgents"
if [ -e "$plist" ]; then
  old=$(plutil -extract ProgramArguments.0 raw "$plist")
  case "$old" in
    "$bin"|"$HOME/Library/Application Support/Unimich/ResolveMount/resolve-mount") ;;
    *) echo "Resolve mount label in use" >&2; exit 1 ;;
  esac
fi
tmp=$(mktemp -d "$HOME/Library/LaunchAgents/.unimich.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
plutil -create xml1 "$tmp/agent.plist"
plutil -insert Label -string "$label" "$tmp/agent.plist"
plutil -insert ProgramArguments -array "$tmp/agent.plist"
plutil -insert ProgramArguments.0 -string "$bin" "$tmp/agent.plist"
plutil -insert ProgramArguments.1 -string -resolve-mount "$tmp/agent.plist"
plutil -insert RunAtLoad -bool true "$tmp/agent.plist"
plutil -insert StartInterval -integer 60 "$tmp/agent.plist"
plutil -lint "$tmp/agent.plist"
if cmp -s "$tmp/agent.plist" "$plist" && launchctl print "$domain/$label" >/dev/null 2>&1; then
  exit 0
fi
if [ -e "$plist" ]; then cp "$plist" "$tmp/previous"; fi
if launchctl print "$domain/$label" >/dev/null 2>&1; then
  launchctl bootout "$domain/$label"
fi
mv "$tmp/agent.plist" "$plist"
if ! launchctl bootstrap "$domain" "$plist"; then
  if [ -e "$tmp/previous" ]; then
    mv "$tmp/previous" "$plist"
    launchctl bootstrap "$domain" "$plist"
  fi
  exit 1
fi
