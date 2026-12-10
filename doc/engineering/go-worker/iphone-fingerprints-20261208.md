# iPhone 指纹准备队列的 Go 迁移与真实对照

`fork-iphone-fingerprints` 已有独立 Go 消费者、批次业务、接续恢复和启停装配。26 个场景在完整迁移库中各执行一次原 TypeScript 流程和一次 Go 流程，全部对照通过。默认运行角色尚未接入这个装配入口，生产队列和真实图库没有改动。

26 场景包含 16 个直接批次场景、10 个角色/控制/消费生命周期场景，共 52 次场景流程。持续模式会在一次场景内执行多个批次，52 不代表 `runBatch` 的总调用次数。

## 行为与兼容性

- 复用现有 `IphonePreparation` 控制面：原 852 控制锁、固定 library jobId、`prepare` 名称、continuation 哈希和显式 start/continue/pause/resume/retry 语义。已完成任务才能替换，失败批次保留并等待显式 retry。
- 候选保留原外部/在线/未删除资产及未删库条件，按 type/path/id 排序；非 NULL 指纹原样保留，不新增状态或备份版本过滤。读文件时不持数据库锁，写入时验证完整 UUID updateId、原路径、目标库、在线/未删除状态和空指纹，拒绝覆盖过期结果。
- 实际 stat、流式 SHA1、再次 stat 比较 size/毫秒 mtime/inode。文件只读；默认单文件波次，配置只能为 1 或 2。两个文件并行时等待全部结果，保留成功同伴和真实字节数，再报告失败。
- 保留原 8 GiB 共享预算。首个超大文件独占一批，避免永远挡住后续资产；没有缩小常量来替代测试。
- 原安全错误白名单、对象进度、逐波次 currentAssetId、部分成功和终止原因均保留。新增 null payload 回归确认：原属性访问异常归为 `PREPARATION_FAILED`，不能改成 `INVALID_BATCH`。
- 仅 microservices 消费；全局及本地作业并发为 1，maxStalledCount 为 1。API 角色只建控制句柄；未配库不建消费者。显式空字符串并发仍非法，未设置才默认 1。
- completed 立即请求接续，重叠请求合并且保留处理中到达的新信号；原 5 秒计时器只作恢复补偿。暂停和失败不自动恢复，全部就绪后关闭当前持续意图。
- 关闭先标记 stopping、停止新协调，再等待当前波次完成，最后关闭消费者、队列与自有 Redis 连接；不清空任务、控制记录或数据库结果。

## 实际验证

当前 130 条原迁移建立 93 张表；二次迁移 0 条，账本不变。使用 PostgreSQL 17.11/pgvector 0.8.1/VectorChord 0.4.3、Valkey 9 和冻结 r318 工具镜像。当前服务、仓库、配置辅助的 5 份 owning TS 只覆盖到专属容器，源码摘要保存在相邻 JSON；不把旧镜像当作当前 Fork 实现。

直接批次验证完整/有界处理、并发 2、同波次部分成功、真实 SQL 失败的安全码、缺文件、非普通文件、暂停、停止、已删库、已有指纹、离线/内部资产排除、非法 limit、null payload，以及实际读取 `8 GiB + 1 字节` 稀疏合成文件后按 budget 结束。

实际消费者验证单批 start、连续模式、启动恢复、暂停意图保留、5 秒补偿恢复、失败后显式 retry、关闭中完成当前 256 MiB 文件、API 角色不消费、未配库停用、非法并发在启动前拒绝。由独立 Node 客户端读取 SQL、原生任务进度/返回值/错误/attempts、接续哈希、全局并发和活跃数；关闭后要求没有消费者连接残留。

日志：`/volume2/workflow/code/scratch/unimich-worker-iphone-fingerprints.log`。相邻 JSON 另记录首次 null 对照失败日志与最终通过日志的摘要，保留该修复的实际证据。

重跑入口：`server/test/compatibility/run-worker-iphone-fingerprints.mjs`。容器无宿主端口、无 NAS 挂载、无网络出口；只用合成账号、库和文件，逐个核验所有权并清理。最终 app、application、jobqueue、postgres、storage 五包编译检查通过，本批 Go 已 gofmt，三个 JS 入口通过语法检查。

## 接线与未验证项

集成入口是 `app.NewWorkerIphoneFingerprintsRuntime`；传入现有配置、借用的数据库池、实际角色以及可区分“未设置/显式空值”的并发参数。调用方须在角色关闭时调用 Close。现有控制 API 与该消费者使用同一原队列协议，HTTP 契约没有改变。

没有修改共享 runtime/config、CI、历史迁移或默认队列启用配置。多实例同时抢占、强杀后的 stalled 恢复、真实权限/I/O 故障、处理期间实际替换 inode/原片及真实图库均未验收；相关原条件和保护已保留，不能把单实例隔离对照视为这些环境的完整验收。本轮结果用于兼容性判断，不提供资源或吞吐性能结论。
