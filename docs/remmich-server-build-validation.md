# Remmich 协同开发：隔离服务端构建验证

2026-11-24，在 `dc7c0d41a`（包含服务端高级智能搜索 `aa9aa667f`，官方基线仍为 v3.4.2）验证：按当前锁文件独立安装依赖后，全量服务端类型检查和 Nest 构建通过。原共享依赖环境的 49 条类型诊断未再出现，无须修改服务端源码、包声明或锁文件。

## 环境与隔离边界

- 独立分支：`codex/fix-remmich-server-build`。
- 独立工作区：`/volume2/code/worktrees/immich-nas-dev/remmich-parallel-server-build`。
- 工具与私有 store：`/volume2/code/worktrees/immich-nas-dev/remmich-server-build-deps`；安装产生的 `node_modules` 只属于本工作区，未替换主工作区的共享依赖。
- 使用 `mise.toml`/`mise.lock` 指定的 Node 24.22.1、pnpm 12.15.0。宿主机原 Node 22.22.3 和旧依赖不作为本轮构建依据。
- Node 官方归档：`https://nodejs.org/dist/v24.22.1/node-v24.22.1-linux-x64.tar.gz`，SHA256 `eb6728e77c576a35162c122c45ccadf224d89ff00abc8dae46cc2897c6002d7c`，与 `mise.lock` 一致。
- 冻结安装使用当前多文档 `pnpm-lock.yaml` 的完整 workspace 定义；未另行解析、裁剪或重写锁文件。安装供应链校验 2746 项通过，实际安装 1256 包。

## 已执行的安装与构建

下面命令在本工作区根目录执行。`REMMICH_BUILD_TOOLS` 是本任务专用目录；`REMMICH_BUILD_PNPM` 指向通过 `npm exec --yes --package=pnpm@12.15.0 -- pnpm --version` 安装的准确版本。该缓存路径为本机位置，新环境应重新获得同版本工具。

```sh
# 输入为本工作区锁文件；仅写入本工作区依赖、私有store与被忽略的构建产物。
# 任一步失败立即停止，输出为工具检查日志；不启动服务或连接生产数据库。
set -e
REMMICH_BUILD_TOOLS=/volume2/code/worktrees/immich-nas-dev/remmich-server-build-deps
REMMICH_BUILD_PNPM=/var/services/homes/mental1104/.npm/_npx/bcfc56e7126ead17/node_modules/.bin/pnpm
export PATH="$REMMICH_BUILD_TOOLS/node-v24.22.1-linux-x64/bin:$PATH"

"$REMMICH_BUILD_PNPM" --filter immich... install --frozen-lockfile --ignore-scripts \
  --store-dir "$REMMICH_BUILD_TOOLS/pnpm-store"

# 已完成冻结安装后，避免脚本运行器再自动安装；不关闭安装时供应链校验。
"$REMMICH_BUILD_PNPM" --config.verify-deps-before-run=false --filter @immich/sdk build
"$REMMICH_BUILD_PNPM" --config.verify-deps-before-run=false --filter @immich/plugin-sdk build
./server/node_modules/.bin/tsc --project server/tsconfig.json --noEmit --pretty false --incremental false
"$REMMICH_BUILD_PNPM" --config.verify-deps-before-run=false --filter immich build
```

`--ignore-scripts` 用于阻止依赖安装阶段的生命周期脚本；本轮没有运行额外依赖重建。上述源码编译及下述测试均实际成功，不能据此推断所有未调用的原生工具或完整生产启动均可用。

| 检查                                | 实际结果                                                                 | 本机证据日志                                 |
| ----------------------------------- | ------------------------------------------------------------------------ | -------------------------------------------- |
| 冻结依赖安装                        | 退出 0，锁文件保持原样                                                   | `/tmp/remmich-isolated-server-install.log`   |
| `@immich/sdk` 构建                  | 退出 0                                                                   | `/tmp/remmich-isolated-sdk-build.log`        |
| `@immich/plugin-sdk` 构建           | 退出 0                                                                   | `/tmp/remmich-isolated-plugin-sdk-build.log` |
| `server/tsconfig.json` 全量类型检查 | 退出 0，日志 0 字节；包含 `src` 与 `test`                                | `/tmp/remmich-isolated-server-typecheck.log` |
| Nest 服务端构建                     | 退出 0，生成 `server/dist/main.js` 与 `server/dist/bin/sync-open-api.js` | `/tmp/remmich-isolated-server-build.log`     |

当前锁文件中 `typescript` 模块版本为 6.0.2，`.bin/tsc --version` 为 7.0.2（来自当前工具依赖）；以上命令记录实际调用的编译器，未手工替换二进制或 TypeScript 版本。

## 新依赖环境的搜索回归

NAS 的默认用户缓存路径含符号链接，且 `/tmp` 挂载为 `noexec`，首轮 Vitest 因 SWC native cache 初始化失败而没有执行用例。仅为本任务新建权限 700 的 `/dev/shm/remmich-server-build-swc-1026` 并设置 `SWC_NATIVE_BINDING_CACHE` 后，仓库原始测试配置可以直接运行；没有替换 SWC 或映射旧依赖。

以下命令在 `server/` 执行，沿用上面的 Node PATH。缓存目录已存在时应先确认其归属和权限；不修改其他目录权限。

```sh
# 本任务独占目录用于加载SWC原生绑定；不包含照片或账户数据。
export SWC_NATIVE_BINDING_CACHE=/dev/shm/remmich-server-build-swc-1026

./node_modules/.bin/vitest run --config test/vitest.config.mjs \
  src/controllers/fork-search.controller.spec.ts \
  src/dtos/fork-smart-search.dto.spec.ts \
  src/utils/fork-smart-search-cursor.spec.ts \
  src/services/fork-smart-search.service.spec.ts \
  src/services/search.service.spec.ts \
  src/controllers/search.controller.spec.ts \
  src/dtos/search.dto.spec.ts \
  src/dtos/search-preset.dto.spec.ts \
  src/utils/search-filter.spec.ts \
  src/utils/search-cursor.spec.ts

# 原globalSetup自动创建隔离Postgres容器并迁移测试库；不使用生产地址。
./node_modules/.bin/vitest run --config test/vitest.config.medium.mjs \
  test/medium/specs/repositories/fork-smart-search.repository.spec.ts \
  test/medium/specs/repositories/native-search-filter.repository.spec.ts \
  test/medium/specs/repositories/search-preset.repository.spec.ts
```

- Vitest 5.0.5：10 文件、131 项单元/契约用例通过，日志 `/tmp/remmich-isolated-search-unit.log`。
- 3 文件、23 项 HTTP/真实 PostgreSQL 用例通过，日志 `/tmp/remmich-isolated-search-medium.log`。测试镜像为原配置的 `ghcr.io/immich-app/postgres:14-vectorchord0.4.3`，测试库迁移执行成功；不代表生产迁移已执行或获准执行。
- 账号、媒体和向量均为现有合成夹具；不涉及私人照片，不等于真实 ML、完整业务回归、大库性能、Swift/macOS 编译或真机验收。

## 结论与复用限制

旧错误包括缺失的依赖包、旧 BullMQ/SQLTools/archiver 类型和旧 plugin-sdk 构建输出。当前源码已有 `WorkflowTrigger.AssetOcrExtraction`，先构建正确版本的 workspace SDK 后相应诊断消失。应将该批 49 条诊断记录为旧环境阻塞已解除，不能通过删除导入、修改业务或放宽类型检查处理。

本轮仅补充验证证据，不改 HTTP/API/OpenAPI/数据库定义、官方移动端、Remmich Swift 或 CI workflow；未启动生产服务、部署、发布镜像、改生产配置或迁移生产库。隔离环境留存供后续验证使用，不将其依赖目录复制回共享工作区。新提交或依赖变化须在对应源码版本重新检查，不能把本结果移用到其他提交。

回退只需撤销本验证文档及对应 `change.log` 记录，无业务数据恢复步骤。日志位于 `/tmp`，可能随重启丢失；仓库保存本轮版本、命令和结果，不承诺临时日志长期可用。
