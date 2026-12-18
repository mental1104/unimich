#!/bin/sh
# 在 DSM 上用 sudo 从原挂载账号执行。仅安装受管单元，服务始终以原账号运行。
set -eu
test "$(id -u)" = 0
uidnum=${SUDO_UID:?}
user=${SUDO_USER:?}
test "$uidnum" -gt 0
test "$(id -u "$user")" = "$uidnum"
case "$user" in *[!a-zA-Z0-9_.-]*) exit 2;; esac
home=$(awk -F: -v name="$user" '$1==name {print $6}' /etc/passwd)
test "$home" = "/var/services/homes/$user"
test -d "$home/UnimichMedia"
base=/volume1/@unimich-nasfs
grep -q ' /volume1 ' /proc/mounts
test ! -L "$base"
if [ ! -d "$base" ]; then install -d -m 0711 "$base"; fi
test "$(stat -c '%u:%a' "$base")" = 0:711
dir="$base/$uidnum"
test ! -L "$dir"
if [ ! -d "$dir" ]; then install -d -m 0700 -o "$uidnum" -g "$(id -g "$user")" "$dir"; fi
test "$(stat -c '%u:%a' "$dir")" = "$uidnum:700"
unit=/etc/systemd/system/unimich-nasfs
for ext in service timer; do
  test ! -L "$unit.$ext"
  if [ -e "$unit.$ext" ]; then grep -Fxq "# Unimich UUID service uid=$uidnum" "$unit.$ext"; fi
done
tmp=$(mktemp -d /etc/systemd/system/.unimich-XXXXXX)
trap 'rm -rf "$tmp"' EXIT
# 先以服务账号原子安装与选片器配套的版本，避免首次触发找不到程序。
sudo -u "$user" -- /bin/sh -eu -c '
  cd "$1"
  tmp=$(mktemp .nasfs-XXXXXX)
  trap "rm -f $tmp" EXIT
  install -m 0700 "$2" "$tmp"
  mv -fT "$tmp" nasfs
' sh "$dir" "$home/.local/share/unimich-nasfs/nasfs"
cat > "$tmp/unimich-nasfs.service" <<UNIT
# Unimich UUID service uid=$uidnum
[Unit]
Description=Unimich read-only UUID media
After=local-fs.target network.target

[Service]
Type=simple
User=$user
Environment=HOME=$home
Environment=PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin
UMask=0077
LimitCORE=0
ExecStart=$dir/nasfs restore
UNIT
cat > "$tmp/unimich-nasfs.timer" <<UNIT
# Unimich UUID service uid=$uidnum
[Unit]
Description=Recover Unimich UUID media after startup or exit

[Timer]
OnBootSec=20s
OnUnitInactiveSec=45s
AccuracySec=3s

[Install]
WantedBy=timers.target
UNIT
for ext in service timer; do
  install -m 0644 "$tmp/unimich-nasfs.$ext" "$unit.$ext"
done
systemctl daemon-reload
systemctl enable unimich-nasfs.timer
systemctl start unimich-nasfs.timer
systemctl is-active unimich-nasfs.timer
