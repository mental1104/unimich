#!/bin/sh
# 在内置 SSD 的项目缓存中运行命令；参数与退出码沿用子命令。
set -eu
[ "$(uname -s)" = Darwin ] || { echo 'Mac development host required.' >&2; exit 1; }
unimich_repo=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
export UNIMICH_BUILD_ROOT="${UNIMICH_BUILD_ROOT:-$unimich_repo/.cache/${UNIMICH_BUILD_COMPONENT:-server}}"
unimich_go_cache="$unimich_repo/.cache/server"
if [ "${UNIMICH_BUILD_COMPONENT:-}" = editor-bridge ]; then unimich_go_cache="$UNIMICH_BUILD_ROOT"; fi
export GOCACHE="$unimich_go_cache/go-build"
export GOMODCACHE="$unimich_go_cache/go-mod"
export GOPATH="$unimich_go_cache/go"
export XDG_CACHE_HOME="$UNIMICH_BUILD_ROOT/cache/xdg"
export npm_config_cache="$unimich_repo/.cache/web/npm"
export npm_config_store_dir="$unimich_repo/.cache/web/pnpm"
export PNPM_HOME="$HOME/.local/share/pnpm"
export TMPDIR="$UNIMICH_BUILD_ROOT/tmp"
export CLANG_MODULE_CACHE_PATH="$unimich_repo/.cache/ios/shared/ModuleCache.noindex"
export SWIFTPM_MODULECACHE_OVERRIDE="$unimich_repo/.cache/ios/shared/SwiftPMModuleCache"
export PATH="$HOME/.local/bin:$PNPM_HOME:/usr/local/bin:/opt/homebrew/bin:$PATH"
mkdir -p "$XDG_CACHE_HOME" "$TMPDIR"
[ "$#" -gt 0 ] || { echo 'Usage: build-env.sh command [arguments...]' >&2; exit 2; }
# 仅发送本地信号，构建不等回收完成。后台服务未安装或磁盘已满时仍执行原命令。
request="$HOME/.local/lib/unimich/build.request"
if [ -f "$request" ] && [ ! -L "$request" ]; then printf "1" 2>/dev/null >"$request" || :; fi
exec "$@"
