#!/bin/sh
# 参数为准备好的 API 构建上下文和同版 libvips.so.42，产物随现有图片工具层进入镜像。
set -eu
context=${1:?missing API build context}
lib=${2:?missing linux amd64 libvips.so.42}
test -d "$context/photo-edit-image-runtime"
test -f "$lib"
out="$context/photo-edit-image-runtime/usr/local/bin"
mkdir -p "$out"
"${ZIG:-zig}" cc -target x86_64-linux-gnu.2.31 -O2 -Wall -Werror \
  "$(dirname "$0")/main.c" "$lib" -Wl,--allow-shlib-undefined -o "$out/unimich-reframe"
