# Go worker 执行控制层与账本（2026-12-08）

本批把原 `JobService.onJobRun` 的执行控制层移植到 Go，具体任务处理器、真实事件监听器和 onDone 下游仍分别装配。源码为 [WorkerExecution](../../../server/go-api/internal/application/worker_execution.go)，账本通过 pgx/sqlc 写入既有 `fork_asset_task_status`；没有新增生产迁移或替换 worker。

## 已验证的执行控制层

冻结原 worker 镜像内实际 `JobService.prototype.onJobRun` 与 Go 共用 **50 组夹具**，比较完整调用轨迹、最终错误文本和是否不可恢复。原方法摘要及每组轨迹见[机器证据](execution-20261208.json)。

覆盖成功、跳过、未显式返回、明确失败、暂时错误、耗尽尝试、处理器不可恢复错误、metadata 与其他资产阶段、id/assetId 的空值回退；覆盖所有流水线队列及非流水线错误策略。逐个注入 Start、账本、Success、后续、Error、Complete 边界错误，核对 finally 覆盖顺序与错误记录失败时的原错误保留。

本测试直接执行原方法，外部事件、数据库和后续派发以边界记录器隔离；原 onDone 被替换为调用记录器。因此它证明执行顺序与错误策略，没有证明真实监听器、缩略图后续任务、WebSocket 或 iPhone 协调器已迁移。

## 真实账本检查

独占 PostgreSQL 中执行实际 sqlc 查询，使用事务内最小表并独立 SELECT 回读：

- 开始任务插入 attempts=1，已有任务每次尝试累加；保留 generation 和 queuedAt，清除旧终态信息。
- 重试回到 queued，最终失败设为 failed；不重置累计次数或代次，不擅自清空原规则保留的时间列。
- completed/skipped 清除失败信息；metadata 失败按原规则直接记录 failed，不冒充其他阶段的 queued 重试。
- 错误按 JavaScript UTF-16 的 4000 单元截断，覆盖截断位置落在 emoji 代理对中间的情况。

会话清理及账本两项 PostgreSQL 集成检查通过。测试没有运行完整生产 schema、FK/触发器或任务调度，相关兼容性仍需后续补齐。

消费适配器同时验证领域不可恢复错误转换：声明 3 次尝试但只执行 1 次，Node BullMQ 6.4 回读 failed/attemptsMade=1，错误中的 `%` 等字符保持原值。其余真实队列协议及退出恢复回归见[协议验证](consumer-protocol-20261208.md)。

## 范围修正与退出条件

源码盘点另确认 `fork-iphone-fingerprints`、`fork-iphone-references`、`fork-timeline-date-freeze` 三个队列直接创建 Queue/Worker，不经过标准 OnJob 注册。已加入清单，不能把 68 个装饰器处理器当完整 worker 范围。服务事件钩子还须按角色与优先级核对，不能只数方法。

装饰器任务完整验收仍为 **0/68**，三个自定义队列也尚未迁移。下一步绑定真实监听器、下游派发与具体处理器，按隔离库/文件/事件终态验收后才推进 TypeScript 退出和 Go 目录提升。

## 复现入口

`node server/test/compatibility/run-worker-execution.mjs` 执行冻结原方法与 Go 的差分；`node server/test/compatibility/run-worker-session-cleanup.mjs` 执行专属 PostgreSQL 的会话清理及任务账本检查。可通过 `GO` 指定工具链。工具只使用现有本地镜像、随机本轮容器、无网络/无生产卷；退出时核验清理。普通 Go 测试缺少显式隔离环境时跳过这些集成项目，不能以普通单测绿色替代实际运行结果。
