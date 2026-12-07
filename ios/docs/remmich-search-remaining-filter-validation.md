# 剩余搜索筛选：HTTP 与真实 SQL 验收

2026-11-24，基线父仓库 `dev 4b0dce170`（官方基线 v3.4.2），分支 `codex/test-search-remaining-filters`。本轮只新增测试与验证记录，不修改业务、API、数据库定义或客户端代码。

## 映射与范围

依据 `web/src/lib/managers/search-manager.svelte.ts` 的实际结构化条件映射，以及 `web/src/lib/utils/media-categories.ts` 的类别和分辨率定义，验证以下组合。Remmich 保存条件已经定义相应字段，但本轮不据此宣称其 Swift 查询映射或 UI 已接入。

| 用户条件          | HTTP 请求中的结构化条件                            | 夹具与决定性反例                                                      |
| ----------------- | -------------------------------------------------- | --------------------------------------------------------------------- |
| 手机视频＋1080p   | `isPhoneVideo.eq=true`、`resolution.eq=1080p`      | Apple 1920×1080 与竖向1080×1920；排除其他设备来源及4K                 |
| 手机截图          | `isScreenshot.eq=true`                             | 1179×2556 IMAGE；排除反向尺寸和同尺寸 VIDEO                           |
| Delta 截图        | `isDeltaScreenshot.eq=true`                        | 1680×1120；排除反向和高度差一像素                                     |
| Steam 截图＋2K    | `isSteamScreenshot.eq=true`、`resolution.eq=2k`    | 2560×1440；排除反向和高度差一像素                                     |
| Switch 截图＋720p | `isSwitchScreenshot.eq=true`、`resolution.eq=720p` | Nintendo 1280×720；排除其他来源和符合Switch但不符合720p的1920×1080    |
| 3DS 截图          | `isNintendo3dsScreenshot.eq=true`                  | 400×240；排除反向和高度差一像素                                       |
| 全景              | `isPanorama.eq=true`                               | INSP、等距柱状投影、X5既定JPG导出EXIF三种证据；排除仅2:1比例与FISHEYE |
| 4K                | `resolution.eq=4k`                                 | 3840×2160照片、2160×3840竖图、4096×2160视频；排除尺寸差一像素         |
| 未标记＋多型号    | `hasTags.eq=false`、`model.in=[A,B]`               | 返回无标签资产，排除有祖先/兄弟标签、错误型号及错误账号               |

前八组均叠加 `model.in` 与 `tagIds.any`，沿用 Web 的 `deviceModels → model.in`、标签选择 `→ tagIds.any`。标签夹具由真实 `TagRepository.create` 建立闭包，选择“Child 或 Alternative”：匹配孙标签、Child 与孙标签同时关联、Alternative 三条资产；仅关联父标签或兄弟标签的资产必须排除。该设计同时检查后代方向、OR语义及多标签关联不能重复结果。每组还有另一账号与错误型号反例；未标记组独立证明没有标签条件帮助时也不能跨账号返回。

## 协议与分页证据

测试文件：`server/test/medium/specs/repositories/remaining-search-filter.repository.spec.ts`。

九个业务组合分别通过 `POST /search/metadata` 与 `POST /fork/search/smart`，共新增18项 HTTP 验收。测试应用沿用仓库 `controllerSetup`，实际经过 HTTP、DTO、SearchService 与 PostgreSQL 查询；认证身份为合成替身，ML文本编码为固定512维向量替身。

- 每个组合独立写入三条正确记录，预期ID取自夹具插入结果，不从查询结果反推。
- 请求 `size=2`，首屏必须返回两条及非空 `nextCursor`；续屏只使用该令牌与原完整条件，必须返回最后一条，且 `nextPage/nextCursor` 均为空。
- 两页合并必须恰好三个唯一预期ID。反例的元数据时间更新、向量距离更近；先截断再过滤会破坏首屏长度或完整集合。
- Fork smart 的同分正确资产必须按ID稳定排序；每个组合使用不同英文查询，续页复用服务既有向量缓存，编码器只调用一次。metadata 不调用ML。
- 这里只证明静态合成数据的分页结果；不宣称并发图库变化下快照一致性、大库吞吐、真实ML、完整应用部署或真机验收。

## 实际执行

复用 [隔离服务端构建环境](remmich-server-build-validation.md)：Node24.22.1、pnpm12.15.0对应冻结依赖、Vitest5.0.5、SWC安全缓存及原测试配置。工作目录为独立worktree的 `server/`。

```sh
# 输入为合成夹具；原globalSetup新建测试Postgres并仅迁移该测试库。
# 输出为HTTP/SQL断言结果；不连接生产，不读取真实照片。
export PATH=/volume2/code/worktrees/immich-nas-dev/remmich-server-build-deps/node-v24.22.1-linux-x64/bin:$PATH
export SWC_NATIVE_BINDING_CACHE=/dev/shm/remmich-server-build-swc-1026
./node_modules/.bin/vitest run --config test/vitest.config.medium.mjs \
  test/medium/specs/repositories/remaining-search-filter.repository.spec.ts \
  test/medium/specs/repositories/fork-smart-search.repository.spec.ts \
  test/medium/specs/repositories/native-search-filter.repository.spec.ts \
  test/medium/specs/repositories/search-preset.repository.spec.ts
```

最终结果：4文件41项通过（新增18项＋既有23项），日志 `/tmp/remmich-remaining-filters-medium.log`。全量服务端 `tsc --noEmit --pretty false --incremental false` 通过，日志 `/tmp/remmich-remaining-filters-typecheck.log`；新增文件严格ESLint、Prettier与Git差异空白检查通过，ESLint日志 `/tmp/remmich-remaining-filters-lint.log`。

首轮18项中的9个metadata用例通过、9个Fork用例仅在“ML每页都应重新编码”的错误测试假设处失败，所有HTTP结果与两页集合断言均已通过。按既有LRU缓存行为修正为每组合独立query、编码一次后，连同原23项重新通过；未放宽业务结果断言或修改服务实现。

没有接触生产、私人媒体、CI或共享依赖，无API/数据库迁移变更。回退仅撤销本测试文件、本文档与对应 `change.log` 条目，不需要媒体恢复。临时日志位于 `/tmp`，不承诺跨重启留存。
