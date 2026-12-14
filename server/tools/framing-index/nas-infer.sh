#!/bin/sh
# 模型进程只读挂载脚本与权重，通过管道收发预览和坐标。
set -eu
cd "$(dirname "$0")"
export PATH=/usr/local/bin:/usr/bin:/bin
image=$(cat runtime-image)
case "$image" in sha256:*) ;; *) exit 2 ;; esac
exec docker run --rm --name unimich_photography_inference --pull never -i \
  --network none --read-only --user 65534:65534 --cap-drop ALL \
  --security-opt no-new-privileges --cpuset-cpus=7 --memory=512m --memory-swap=512m \
  -e OMP_NUM_THREADS=1 -e OPENBLAS_NUM_THREADS=1 -e OPENCV_IO_MAX_IMAGE_PIXELS=6000000 \
  --mount "type=bind,src=$PWD/models,dst=/models,readonly" \
  --entrypoint /opt/venv/bin/python "$image" -IB /models/photo.py
