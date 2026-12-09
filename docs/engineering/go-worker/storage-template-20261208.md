# 存储模板迁移：两个主体差分记录

2026-12-08，`codex/feature-go-worker` 在 `697fd0e9c03117e46acecc98db00c0454b3728be` 工作树中完成两个原生 Go 主体：`StorageTemplateMigration`、`StorageTemplateMigrationSingle`。上游基线为 v3.4.2，本次没有同步上游。

100 个场景逐步匹配：99 个作业场景、1 个 `AssetDelete` 清理事件场景，每个场景两次重入。TypeScript 与 Go 各调用 200 次，其中作业主体各 198 次、清理事件各 2 次；合计 400 次。独立回读比较返回值、错误、原片路径与 checksum、sidecar、恢复日志、实际文件内容、权限和 mtime。此结果只确认本报告列出的业务边界，不代表 worker 角色、队列消费、配置广播和上线验收已经完成。

## 实现与原行为

| 范围 | 保留的行为 |
| --- | --- |
| 候选 | INNER EXIF，排除软删除；普通候选排除 hidden，Live Photo 视频读取允许 hidden。批量保留流式读取，先清理孤儿 original 日志，再读取用户和候选。 |
| 模板 | 冻结原 MIT Handlebars 4.7.10 浏览器库，由已有 goja 执行；严格变量、内置 helper、HTML 转义与对象插入顺序保留。Go 原生负责全部日期、路径、SQL、文件与恢复业务，没有执行原 TypeScript 服务或 Luxon。 |
| 日期与相簿 | 保留 19 个 token、服务器时区、用户 storageLabel、最新可访问相簿、按需相簿日期查询。Live Photo 视频使用静态照片的日期与相簿。 |
| 路径 | 原 sanitize-filename 规则、UTF-8 截断、扩展名别名、目录末尾分隔符、非法相对路径回退、冲突编号及已迁移 `+数字` 后缀。 |
| 移动 | 每个资产持有原 420 PG 会话锁；原片和未编辑 sidecar 分别处理。日志创建、路径保存、日志删除各自提交，不包装成单个事务。 |
| 跨文件系统 | 真实 EXDEV 后复制，按预期大小和配置中的 SHA1 开关校验，恢复原时间，再尝试删除旧源。普通 rename 沿原行为不额外校验 checksum。 |
| 错误边界 | 原片移动异常由 moveAsset 吞掉并记录；锁错误传播。模板路径异常回原路径，此时 sidecar 仍可迁移。日志仅新路径存在时仍先 stat 旧路径，失败后保留日志。 |
| 默认开关 | `storageTemplateMigration` 默认禁用不变。fixture 先检查原默认元数据事件生成缩略图任务、不会生成模板任务，再显式移除隔离进程中的禁用标志检查模板任务分派并调用主体，最后恢复标志；未宣称真实队列消费通过。 |

配置重复初始化和更新通过原事件与 Go 编译入口对照。另有 8 种配置验证模板逐项对照，保留 `Invalid storage template` 错误，使用临时编译器验证，避免改动正在使用的模板缓存。`CleanupWorkerStorageTemplateAsset` 只清当前资产的 original 恢复记录，不删除媒体，也不清 sidecar 日志。运行时需在现有配置初始化/变更/验证及 `AssetDelete` 事件链中接入这些入口。

`NewWorkerStorageTemplateStore` 至少需要三个 PG 连接，供单次批量候选流、420 会话锁及独立业务查询同时使用；完整角色应结合并发配置分配连接池，不能以两个连接运行批量主体。

## 实际验证

测试使用固定本地参考镜像 `unimich-worker:lean-20261207-r318`（镜像 ID 见 JSON），独立 PG 17 + vector 实例完整执行当前 130 个迁移，再执行一次确认零新增迁移。原外键、审计和更新触发器保留，未以投影表代替生产 schema。

| 场景组 | 已验证边界 |
| --- | --- |
| 普通与筛选 | 配置关闭、缺失 EXIF、hidden、软删除、外部原片、Android motion 字符串前缀、空或零大小、空文件名、标签与已删除用户。 |
| 模板与日期 | 全部 21 个原预设、全部 19 日期 token，UTC、Asia/Shanghai、America/New_York，年界与 ISO 周；相簿最新项、空相簿名、日期 token 缺失、Live Photo 相簿联动。 |
| 文件名与路径 | Unicode、非法字符、Windows 保留名、255 字节截断、dotfile、无扩展名、九种扩展名输入、HTML 转义、三重 mustache、helper、对象遍历、严格未知变量、语法错误、未初始化、目录穿越、重复斜线与冲突后缀。 |
| 文件与恢复 | sidecar 编辑版保留、静态/视频联动、缺失 linked EXIF、旧源缺失/目录、父路径为文件；日志旧路径、新路径、两者、两者皆无及相同路径；实际 `/dev/shm` 到 `/tmp` EXDEV。 |
| 故障与提交 | 预期大小错误、checksum 错误、同长度损坏副本、关闭 hash 校验、旧源删除失败；真实 SQL 触发器注入日志 INSERT/UPDATE/DELETE、原片 UPDATE、sidecar upsert、批量清理失败。 |
| 锁生命周期 | 实际 420 外部竞争后取消、本地并发串行且等待者不占数据库连接、专属锁后端终止后释放失败、连接回收与下一次锁恢复。 |

每个合成场景都建立独立初态，在两端各执行两次；Go 两次执行使用新进程，验证数据库日志和文件足以支持重入。脚本额外检查实际成功移动、原 checksum 身份、sidecar 编辑版、哨兵内容及失败日志，避免仅凭两端返回相等判断通过。fixture 中的复制损坏和旧源删除故障是明确注入的边界，其余文件和数据库操作调用实际适配器。

容器随机命名并带本轮标签；PG 使用 `network=none`，其他测试容器仅共享其 loopback，没有图库挂载或映射端口。`finally` 按标签精确删除并核验。只读写专属 `/tmp`、`/dev/shm` 合成文件和随机命名测试库，未访问生产账号、数据库、队列或真实资产。

## 复现与证据

从仓库根运行 `node server/test/compatibility/run-worker-storage-template.mjs`，需要本机已有参考镜像以及 Go 工具链；当前环境使用 `GOMAXPROCS=2`、`CGO_ENABLED=0`、共享模块缓存和根目录 `build/go-worker-tmp`。runner 编译 Go 测试程序并自行创建、引导和清理隔离容器，不启动原 TS worker。

- [机器可读结果与来源摘要](storage-template-20261208.json)
- runner：`server/test/compatibility/run-worker-storage-template.mjs`
- 原服务 fixture：`server/test/compatibility/worker-storage-template-fixture.cjs`
- Go fixture：`server/go-api/internal/adapters/postgres/worker_storage_template_differential_test.go`
- 本机完整日志：`/volume2/workflow/code/scratch/unimich-worker-storage-template-differential.log`
- 冻结库来源与 MIT 许可：`server/go-api/runtime/notices/worker-storage-template/`

最终完整差分退出码为 0；Go 格式、Node 语法及 `git diff --check` 通过。没有修改历史迁移、CI、原 TS 主体或角色默认开关，没有提交、合并、发布或部署。正式运行时装配、队列消费/重试/取消组合、配置广播、其他事件监听器、真实客户端及生产资源对比均由主线后续验证；本报告不据此提升 server 目录或移除 TypeScript。
