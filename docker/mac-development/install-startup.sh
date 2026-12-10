#!/bin/sh
# 安装系统启动项；唯一参数为实际运行编辑器的本地用户名，需管理员身份执行。
set -eu
[ "$(id -u)" -eq 0 ] || { echo 'Administrator authentication required.' >&2; exit 1; }
[ "$#" -eq 1 ] || { echo 'Usage: install-startup.sh local-user' >&2; exit 2; }
editor_user=$1
editor_uid=$(id -u "$editor_user")
editor_home=$(dscl . -read "/Users/$editor_user" NFSHomeDirectory | cut -d ' ' -f 2-)
[ "$editor_uid" -ne 0 ] && [ -d "$editor_home/Developer/unimich" ] || exit 1
source_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
system_dir='/Library/Application Support/Unimich'
install -d -o root -g wheel -m 755 "$system_dir"
install -o root -g wheel -m 644 "$source_dir/https-relay.rb" "$system_dir/https-relay.rb"
# 编辑器进程以普通用户运行；只有固定目的地的 TLS 字节转发器拥有低端口权限。
for label in xyz.unimich.code-server xyz.unimich.editor-gateway; do
  source_plist="$editor_home/Library/LaunchAgents/$label.plist"
  target_plist="/Library/LaunchDaemons/$label.plist"
  [ -f "$source_plist" ] || source_plist="$source_plist.migrated-to-system"
  [ -f "$source_plist" ] || { echo 'Missing prepared editor launch agent.' >&2; exit 1; }
  install -o root -g wheel -m 644 "$source_plist" "$target_plist"
  /usr/libexec/PlistBuddy -c "Add :UserName string $editor_user" "$target_plist"
  plutil -lint "$target_plist"
  launchctl bootout "gui/$editor_uid/$label" 2>/dev/null || true
  launchctl bootout "system/$label" 2>/dev/null || true
  case "$source_plist" in *.migrated-to-system) ;; *) mv "$source_plist" "$source_plist.migrated-to-system" ;; esac
  launchctl bootstrap system "$target_plist"
done
relay_plist=/Library/LaunchDaemons/xyz.unimich.https-relay.plist
cat > "$relay_plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>xyz.unimich.https-relay</string>
<key>ProgramArguments</key><array><string>/usr/bin/ruby</string><string>/Library/Application Support/Unimich/https-relay.rb</string></array>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>10</integer>
<key>StandardErrorPath</key><string>/var/log/unimich-https-relay.log</string>
</dict></plist>
PLIST
chown root:wheel "$relay_plist"
chmod 644 "$relay_plist"
plutil -lint "$relay_plist"
launchctl bootout system/xyz.unimich.https-relay 2>/dev/null || true
launchctl bootstrap system "$relay_plist"
echo 'System startup services installed.'
