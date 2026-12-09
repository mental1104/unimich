# 回收站删除任务生成迁移（2026-12-08）

AssetDeleteCheck、AssetEmptyTrash 已实现 Go 业务与真实批量任务生成。两者只筛选候选并投递 AssetDelete，不在当前处理器中删除资产、原片或引用。

AssetDeleteCheck 每次读取现有完整配置合并结果，开启回收站时按日历减 trash.days，关闭时使用当前时间。保留原 `deletedAt <= cutoff` 筛选，不额外添加 status、owner 或 isOffline 条件。AssetEmptyTrash 不读取策略或时钟，只选 status=deleted，包含 deletedAt 为 NULL 的记录。不能将这两个条件合并为一个“回收站资产”过滤器。

## 实测结果

冻结 r318 的真实 AssetService/TrashService、仓库、JobRepository 和 BullMQ 6.4.0 生成参照。Go 使用实际 ServerInfo 配置合并、pgx 流式查询和 BullMQ AddBulk；每个场景结束后由独立 Node 客户端回读真实队列。14 组场景、28 次执行和全部 14 次独立回读通过，参见[机器记录](trash-generation-20261208.json)。

| 检查 | 结果 |
| --- | --- |
| 筛选包含边界 | cutoff 微秒两侧、相等、未来、NULL、不同 status/owner/isOffline 与原版一致 |
| 策略读取 | 默认、启停、0 日策略以及第二次执行时的配置变更一致；EmptyTrash 不读取配置 |
| 日历与精度 | UTC、纽约春/秋窗口；JavaScript 毫秒时间和 Go 本地日历减天一致 |
| 分批 | 1000、1001、2001 条候选按原 1000 分批，尾批与原版相同，空结果不入队 |
| 真实任务 | AssetDelete 名称、id/deleteOnDisk:true、单次尝试、完成删除/失败保留策略与原版一致 |
| 重入 | 不擅自按资产 ID 去重；两次触发产生独立自动编号任务，队列顺序一致 |
| 第二批失败 | 显式生产者端口错误时第一批任务保留，停止后续批次；再次触发终态一致 |
| 资产与资源 | 每步资产表摘要不变，数据库流迭代提前退出后无占用连接泄漏 |

原版流式查询使用 postgres.js/Kysely 方言，参照客户端使用冻结镜像中的相同驱动。Go 查询使用 pgx rows，并在迭代结束、取消或入队失败时关闭；未将 sqlc 的收集型 :many 用于整库读取。SQL 是适配器内的固定语句，时间值通过绑定参数传入，没有运行时表名或查询文本输入。应用内存只保留当前 1000 条 ID 批次。

未知任务、提前取消、配置错误、读流半批失败、第二批入队失败及入队后取消的编排检查通过。已完成批次保留，读取中断时未满批不再投递，迭代资源始终关闭。第二批错误为明确端口注入，未宣称已验证 Redis 传输故障中所有可能的部分入队状态；Redis 批处理不提供数据库式回滚保证。

## 复现与限制

入口：`node server/test/compatibility/run-worker-trash.mjs`，通过 `GO` 指定工具链。依赖本地 PostgreSQL 16、Valkey 9 和冻结 r318 镜像；原版完整参考可再生成于 `build/worker-trash-original.json`。测试在带随机所有权标签的专属容器内创建 tmpfs 库，network=none，客户端共享私有 loopback。清空队列只针对这一专属 Valkey，未启动 AssetDelete 消费者、映射宿主端口或挂载媒体；结束后容器及匿名卷清理已核验。

Go vet/test/build、脚本语法、任务清单和 130 项既有迁移保留检查通过。API/数据库结构/安装身份不变，没有生产数据库或媒体操作，也没有部署。

本批验证的是任务生成和原协议互操作，不代表永久删除执行链路已迁移。AssetDelete、FileDelete、完整队列生命周期/cron、生产审计触发器、并发配置变更和真实图库容量仍需后续验证。backgroundTask 17 个处理器中已有 10 个业务实现，全部装饰器处理器累计 11/68；完整替换与三个自定义队列仍未完成，继续保留 TypeScript 和现有 server/ 结构。

回退本批用例、端口、流式查询、批量生产方法及测试即可，不涉及生产数据迁移或存储重排。
