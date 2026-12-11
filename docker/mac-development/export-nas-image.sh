#!/bin/sh
# 将 Apple Container 的 amd64 镜像导出为旧版 NAS Docker 可载入的归档；参数为产品标签和内置盘输出路径。
# 不连接 NAS、不运行镜像、不发布或部署；依赖原生 regctl，失败时保留已有目标文件。
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
[ "$#" -eq 2 ] || { echo 'Usage: export-nas-image.sh image:tag /path/to/repo/.cache/server/artifacts/output.tar' >&2; exit 2; }
if [ -z "${UNIMICH_BUILD_ROOT:-}" ]; then exec "$script_dir/build-env.sh" "$0" "$@"; fi
image=$1
output=$2
case "$image" in unimich-api:*|unimich-worker:*|unimich-content-index:*|unimich-build-smoke:*) ;; *) echo 'Unimich image tag required.' >&2; exit 2;; esac
case "$output" in "$UNIMICH_BUILD_ROOT"/artifacts/*.tar) ;; *) echo 'Project artifact output path required.' >&2; exit 2;; esac
command -v regctl >/dev/null || { echo 'Native regctl required for NAS Docker archive compatibility.' >&2; exit 1; }
[ ! -e "$output" ] || { echo 'Output archive already exists.' >&2; exit 1; }
mkdir -p "$(dirname -- "$output")"
work=$(mktemp -d "$UNIMICH_BUILD_ROOT/tmp/image-export.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM
container image save --platform linux/amd64 -o "$work/image.oci.tar" "$image"
# 使用维护中的标准转换工具，避免自行实现 OCI/Docker 归档格式或在 NAS 维护额外镜像工具。
regctl image import "ocidir://$work/layout:export" "$work/image.oci.tar"
regctl image export --platform linux/amd64 --name "$image" "ocidir://$work/layout:export" "$work/image.docker.tar"
mv "$work/image.docker.tar" "$output"
cd "$(dirname -- "$output")"
shasum -a 256 "$(basename -- "$output")" > "$output.sha256"
cat "$output.sha256"
