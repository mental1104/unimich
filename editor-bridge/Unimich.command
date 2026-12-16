#!/bin/zsh -f
set -eu
cd "${0:A:h}"
bridge=./editor-bridge
if [[ ! -x "$bridge" ]]; then
  bridge=../.cache/editor-bridge/build/editor-bridge
fi
if [[ ! -x "$bridge" || -d "$bridge" ]]; then
  print '请先在仓库根目录运行 ./unimich editor-bridge build'
  exit 1
fi
read -r 'app?选择应用 [1] DaVinci Resolve  [2] Affinity （默认 1） › '
case "$app" in
  1|'') app=resolve ;;
  2) app=affinity ;;
  *) exit 1 ;;
esac
read -r 'server?Unimich 地址（https://域名，不带 /api） › '
read -rs 'secret?只读 API Key（输入隐藏，不保存） › '
print
print '关闭素材中心请回到这里按 Ctrl+C。下载期间请勿关闭。'
# 通过子进程的标准输入传递密钥，父进程由桌面工具替换。
exec "$bridge" -browse -app "$app" -server "$server" -dir "$HOME/Unimich Media" < <(print -r -- "$secret")
