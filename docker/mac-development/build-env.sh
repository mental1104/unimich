#!/bin/sh
# 在已核验外置卷中运行命令；参数为命令及原样参数，退出码沿用子命令。
set -eu
[ "$(uname -s)" = Darwin ] || { echo 'Mac development host required.' >&2; exit 1; }
"$HOME/.local/bin/xcode-ssd-mount"
export UNIMICH_BUILD_ROOT=/Volumes/AppleBuild/Unimich
export GOCACHE="$UNIMICH_BUILD_ROOT/cache/go-build"
export GOMODCACHE="$UNIMICH_BUILD_ROOT/cache/go-mod"
export GOPATH="$UNIMICH_BUILD_ROOT/cache/go"
export XDG_CACHE_HOME="$UNIMICH_BUILD_ROOT/cache/xdg"
export npm_config_cache="$UNIMICH_BUILD_ROOT/cache/npm"
export npm_config_store_dir="$UNIMICH_BUILD_ROOT/cache/pnpm"
export PNPM_HOME="$HOME/.local/share/pnpm"
export TMPDIR="$UNIMICH_BUILD_ROOT/tmp"
export PATH="$HOME/.local/bin:$PNPM_HOME:/usr/local/bin:/opt/homebrew/bin:$PATH"
mkdir -p "$GOCACHE" "$GOMODCACHE" "$GOPATH" "$XDG_CACHE_HOME" "$npm_config_cache" "$npm_config_store_dir" "$TMPDIR"
[ "$#" -gt 0 ] || { echo 'Usage: build-env.sh command [arguments...]' >&2; exit 2; }
exec "$@"
