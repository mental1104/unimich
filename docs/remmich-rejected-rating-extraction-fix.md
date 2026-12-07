# 评分拒绝态重提取核查与最小修复（2026-11-25）

修复前的当前源码仍会把官方合法的 `rating=-1` 拒绝态在元数据重提取时变为 null。本次只修这一类问题；清除评分仍用 null，经 sidecar `Rating=0` 往返后保持 null。没有改 API、DTO、数据库迁移、官方 mobile/SDK、GPS/时区或当前客户端 CI，也没有执行新 HTTP 验收。

## 当前父dev集成复验（2026-11-25 09:34）

从父 `dev120c93a6a266aab8344bf905b199d27251b88ca8` 新建独立 `codex/integrate-rejected-rating-extraction`，工作树为 `immich-remmich-rating-integration`，仅择入原修复 `604418015d602ea3ed21169023574ef30cc5949f`。父dev相对原177基线仅多5份文档、39行；两个服务端文件与原修复逐字节一致。唯一冲突是 `change.log` 顶部条目，本轮保留双方完整历史，并增加本轮集成记录；没有合入父dev、推送、启动CI或访问生产。

原实现轮次的 `/tmp` 日志已清理，以下是本轮重新执行的证据，不能将原结果或旧c15 HTTP代替本轮运行。本轮证据根目录：`/volume2/codex-home/mental1104/tmp/remmich-rating-integration-20261125.dIChRv/`，只保存合成测试与源码检查，不含凭据或私人媒体。

| 关口（各25%） | 本轮结果 | 证据文件 |
| --- | --- | --- |
| 实现 | 精确保留数值-1；小数/清除行为与11项新增断言不变 | `integration-audit.json`、`source.patch` |
| 静态 | 全量server tsc exit0、日志0字节；两份TS Prettier与整个spec ESLint exit0 | `typecheck.log/.exit`、`prettier.log/.exit`、`eslint-spec.log/.exit` |
| 运行 | 三文件242项全部通过，15.28秒；不是HTTP/XMP/数据库验收 | `unit.log/.exit` |
| 集成 | 固定120基线、保护原日志、限制5文件差异；仅独立集成分支交付 | `integration-audit.json`、`git-final.txt` |

生产文件完整ESLint仍exit1：固定120基线的真实文件与本轮真实文件，在相同冻结依赖/原规则下均只有第260行 `unicorn/no-asterisk-prefix-in-documentation-comments`，完整messages相同；没有新诊断，没有禁规则或修改无关注释。见 `eslint-baseline-source.json`、`eslint-integrated-source.json` 和各自`.exit`。初次尝试同filePath连续 `lintText` 时type-aware解析与虚拟文本位置不一致，产生工具RangeError，失败日志保留为 `eslint-source-comparison.log`，不能算作成功；随后改用固定基线的临时只读worktree分别运行真实文件再比较，记录在 `integration-audit.json`。

本轮复用Node24.22.1与冻结安装依赖，`pnpm-lock.yaml`逐字节相同；仅本工作树临时依赖链接、本任务缓存，结束后移除链接及只读lint基线worktree。旧c15 HTTP的423/396/27原始计数保持不变。新镜像/公开HTTP异步队列/真实XMP与DB、客户端与真机仍未验，评分历史恢复不在本次范围。

## 原实现来源与合同

- 独立工作树 `immich-remmich-rating-reextract`，分支 `codex/fix-rejected-rating-extraction`；从本地父 `dev` 的 `17768283f56ba2a0a5b6ead134235f1d5f0520a1` 开始。开始时工作树按 `core.filemode=false` 检查干净；本地 `origin/dev` 引用是 `57a1f1005159bb9d43b010dcf3ad2914e9a77a3d`，没有 fetch/push/合并。没有同步新官方版本；既有官方基线 v3.4.2 对应 `b6b4b80df113656bfa4872cab31c7319e89438a9`。
- 官方历史 [5c3837380 — allow -1 rating again](https://github.com/immich-app/immich/commit/5c38373808ce6f45d83e2315eac0f398087cf3fb) 恢复 `-1=rejected`、`null=unrated`，禁止 API 输入0，并加入 PUT -1 E2E；旧负评分转null迁移也被该官方提交停用。本次仅读这些历史，不改旧迁移。v3.4.2 与当前 DTO 仍明确相同含义，Web `StarRating` 类型也包含-1。
- 该提交没有更新元数据提取：v3.4.2 和当前 `MetadataService` 都使用 `Rating===0 ? null : validateRange(Rating,1,5)`，因此丢掉-1。sidecar 写入的 `rating ?? 0` 本身保留-1，问题位于重新读取后的规范化。
- 客户端实际使用范围：旧 HTTP 报告绑定的 Remmich `36a8500` 中，`AssetMetadata.swift` 允许 `.set(-1)`，`AssetMetadataView` 保留已读-1；旧隔离服务 PUT 的即时-1也已记录。问题会让等待派生后重新读取的客户端看到拒绝态消失，不只是理论上的未使用字段。

## 修复与未扩范围

生产改动仅精确保留数值 `Rating===-1`，其余继续调用原 `validateRange(Rating,1,5)`。不能简单把范围放宽为[-1,5]：该 helper 最后会 `Math.round`，这样-0.5/0.1/0.5等原本拒绝的小数会新变成0或1。现有0→null、1–5范围/舍入、越界及非有限值规范化保持原行为，不改全局 helper。

新增11个参数化用例实际调用 `MetadataService`：直接-1提取、8个负数/小于一星小数/NaN/±Infinity/缺失边界，以及-1/null的 sidecar-write→metadata-extraction任务往返。往返消费 `writeTags` 实际收到的标签并检查 unlock 与最终 upsert；仓库端口是 mock，不能称为真实 XMP/数据库或服务 HTTP 验收。既有0、5、6及其他元数据/资产/控制器测试继续执行。

GPS0/0还有官方明确的 Null Island 丢弃测试，当前行为与之相同，本次没有为了旧报告期望而删除该保护。日期偏移/坐标推断时区需要另一独立语义调查。旧 HTTP 的423断言、396通过、27失败及镜像 `c15f4ca` 观察均保留，不改写为本补丁已经修复全部失败。

## 原实现轮次验证（历史，临时日志已清理）

复用此前冻结安装的 `remmich-parallel-server-build` 依赖，使用项目锁定的 Node24.22.1、Vitest5.0.5。仅在本任务工作树建立临时依赖链接，验证后移除且不提交；配置复用原单测配置，将缓存路径放本任务tmp，SWC缓存位于本任务 `/dev/shm/immich-rating-reextract-swc-1026`。没有安装依赖、运行中间层数据库配置、启动服务或访问生产环境。

| 检查 | 实际结果与证据 |
| --- | --- |
| 修复前当前源码回归 | rating选中15项：2失败、13通过，140未选中；失败正是直接-1与-1任务往返最终变null。`/tmp/immich-rating-reextract-before.log` |
| 修复后三文件单测 | `metadata.service.spec.ts`、`asset.service.spec.ts`、`asset.controller.spec.ts`：242项通过。`/tmp/immich-rating-reextract-after.log` |
| 服务端全量类型检查 | 项目 `.bin/tsc --project server/tsconfig.json --noEmit --pretty false --incremental false`，Node24 PATH；exit0、无诊断。`/tmp/immich-rating-reextract-typecheck.log` |
| Prettier | 两个修改的TS文件check通过，无cache/无无关格式化 |
| ESLint | 新增测试所在spec完整检查通过。生产文件仍有既有第260行文档星号规则错误；相同filePath分别lint固定基线与当前文本，各只有这一条完全相同诊断，无新错误、未关闭规则。`/tmp/immich-rating-reextract-eslint-comparison.log` |
| Git | `diff --check`通过；待提交仅服务/测试/本文/旧报告补充/change.log，无schema/锁文件/客户端/CI改动 |

初版组合单测缺少其另一个describe原有的 `storage.stat` 夹具，产生两条birthtimeMs错误；补齐与现有提取测试相同的stat边界后才取得上述2条真正产品失败。初次失败日志单独保留为 `/tmp/immich-rating-reextract-initial-fixture-error.log`，不把夹具问题归因于服务端。类型检查先前误指向不适用于当前依赖别名的typescript路径，随后用项目原shim获得上述exit0；没有改包或锁文件。

未验：新源码镜像、公开HTTP的异步 sidecar/提取队列、真实 XMP序列化、真实数据库持久化、官方与Remmich客户端共存、Swift/真机。当前测试不能替代这些验收；没有伪称重跑旧已回收环境。回退为撤销本提交的源/测试/记录；不需要迁移，也不会自动修复已被旧提取变null的历史数据。若以后要从仍保留的真实XMP恢复，需要另行安排和授权，不能在生产批量重扫。
