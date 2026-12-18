#!/bin/sh
set -eu
umask 077
label=local.unimich.resolve-mount
domain=gui/$(id -u)
plist="$HOME/Library/LaunchAgents/$label.plist"
dir="$HOME/Library/Application Support/Unimich/ResolveMount"
mkdir -p "$HOME/Library/LaunchAgents" "$dir"
cd "$(dirname "$0")"
bin="$PWD/resolve-mount"
test -x "$bin"
test -f "$HOME/.config/unimich/resolve.json"
if [ -e "$plist" ]; then
  test "$(plutil -extract ProgramArguments.0 raw "$plist")" = "$dir/resolve-mount"
fi
tmp=$(mktemp -d "$dir/.install.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
install -m 700 "$bin" "$tmp/resolve-mount"
plutil -create xml1 "$tmp/agent.plist"
plutil -insert Label -string "$label" "$tmp/agent.plist"
plutil -insert ProgramArguments -array "$tmp/agent.plist"
plutil -insert ProgramArguments.0 -string "$dir/resolve-mount" "$tmp/agent.plist"
plutil -insert RunAtLoad -bool true "$tmp/agent.plist"
plutil -insert StartInterval -integer 60 "$tmp/agent.plist"
plutil -lint "$tmp/agent.plist"
if launchctl print "$domain/$label" >/dev/null 2>&1; then
  launchctl bootout "$domain/$label"
fi
mv "$tmp/resolve-mount" "$dir/resolve-mount"
mv "$tmp/agent.plist" "$plist"
launchctl bootstrap "$domain" "$plist"
