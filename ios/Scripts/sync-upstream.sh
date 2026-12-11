#!/usr/bin/env bash
set -euo pipefail
# 在干净的单仓工作区创建本地集成分支，普通subtree合并保留上游历史；冲突原样保留。
# 不接受参数，不推送远程，也不改写后端main；完成后由维护者验证并汇入dev。
cd "$(git rev-parse --show-toplevel)"
# NAS的最小Git可能不包含subtree；必须在任何分支操作前失败并提示安装。
if ! git help -a | grep -Eq '^[[:space:]]+subtree[[:space:]]'; then
    echo 'Install git-subtree or run this helper on a Mac with git-subtree available' >&2
    exit 1
fi
test -d ios/Unimich.xcodeproj || { echo 'Run in the Immich monorepo containing ios/' >&2; exit 1; }
test -z "$(git status --porcelain)" || { echo 'Working tree must be clean' >&2; exit 1; }
git fetch origin dev
git fetch https://github.com/Ender-Wang/Remmich.git main
target=$(git rev-parse FETCH_HEAD)
sync_id=$(date -u +%Y%m%d%H%M%S)-$$
git switch --create "codex/ios-upstream-sync-$sync_id" origin/dev
git subtree merge --prefix=ios --message="Merge Remmich upstream into ios/" "$target"
echo 'Validate ios/ build/tests before merging and pushing dev; backend main was not changed.'
