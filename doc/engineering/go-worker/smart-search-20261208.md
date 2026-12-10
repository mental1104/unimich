# SmartSearch 两个业务处理器（2026-12-08）

`SmartSearchQueueAll`、`SmartSearch` 已有原生 Go 业务主体、pgx/sqlc、BullMQ 生产者及视觉 CLIP multipart 适配器。24 个场景分别执行一次冻结 TypeScript 原方法和一次 Go 方法，共 48 次业务调用；全部通过。独立 Node 客户端回读真实 SQL、向量、阶段账本、队列选项和 HTTP 表单内容。完整 worker 消费、配置广播和模型索引生命周期尚未接管。

机器记录见 [smart-search-20261208.json](smart-search-20261208.json)。复现入口为 `node server/test/compatibility/run-worker-smart-search.mjs`，可通过 `GO` 指定工具链。

## 已实现行为

批量任务读取刷新配置，ML 和 CLIP 均启用才继续。force 沿共享 JSON truthy 规则；启用时按冻结上游 58 项模型表确定维数，真实执行原先清向量/临时约束、再更换维数/索引的两个事务及独立 VACUUM。保留 vector 与 vchord 索引选择。第二事务失败不能恢复已在第一事务删除的向量，不把此流程改写成单个事务。

候选保留原 assetsWithPreviews 的状态内连接、未删除、非 hidden 和存在 preview 条件；locked 可以入队。非 force 排除已有 smart_search 行。每 1000 项先提交 smart-search 阶段账本再 addBulk，保留 attempts、递增旧 generation；每项三次尝试、5000ms 指数退避，不按资产 ID 新增去重。生产失败后对当前批次尽力逐项标记 failed，保留先前已提交批次。这里的顺序标记不保证与原 Promise.allSettled 瞬间时序一致。

单资产任务按原顺序选择首个编辑预览，否则选择首个预览；缺资产或预览为 failed，hidden 为 skipped，显式 soft-deleted/locked 不额外排除。视觉预测复用 TextEncoder 的端点状态、健康顺序和超时传输。文件只读取一次，表单保留 entries、image、blob 文件名与 application/octet-stream。预测后委托共享模型维数锁等待，再读取当前缓存配置；模型名称变化时跳过，其他情况执行原向量 upsert。

维数等待与 probes 重置使用注入的角色共享回调，不另建与原配置钩子脱节的锁。当前尚未把这些回调接入完整运行角色，生产入口仍仅允许 RAW。

## 实际验证

| 场景 | 证据 |
| --- | --- |
| 单资产与选择 | 默认、编辑预览、hidden、locked、archive、显式软删除、缺资产、缺预览 |
| 配置与模型 | ML/CLIP 停用；强制任务未知模型报错；带前缀模型按原 basename 清洗 |
| 真实边界错误 | 不存在的合成文件、HTTP 503、向量维数错误、实际 SQL upsert 触发器失败 |
| 强制重置 | 两事务完成后的维数 512、真实索引存在、临时约束移除、已有向量清除 |
| 批次与恢复资料 | 默认/false/true/object force、1000/1001 候选、第二批入队失败、旧阶段 attempts/generation 保留 |
| HTTP 负载 | 原服务及 Go 实际请求的 entries、图像字节、MIME 类型和文件名逐项相等 |

夹具使用冻结 r318 原服务/仓库，真实 PostgreSQL 17.11、vector 0.8.1、VectorChord 0.4.3 与 Valkey。模型服务由隔离 loopback HTTP 端点提供固定合成向量，仅模拟模型外部协议，不代替业务、数据库或队列。未运行实际 ML 模型推理，不提供真实图像质量和模型性能结论。

PG 为 network=none，Node/Valkey 共享其 loopback，无宿主端口、生产凭据或图库挂载。专属容器和匿名卷已核验清理。仅文件不存在错误统一 ENOENT 分类，PostgreSQL 错误 message 和其他已测错误按原值比较。

## 剩余条件与回退

尚未验收完整 ConfigInit/ConfigUpdate 的 512 锁、维数重建与 probes 状态协同，预测中配置失效/模型变化的跨进程广播、生产 schema、实际向量索引执行计划及规模性能、消费阶段事件/iPhone reconciliation/重复检测下游派发、重试退出和完整角色恢复。异常 ML JSON 字段形状仍需纳入协议验收；当前正常向量字符串和 HTTP 失败已对照。

基线 dev `697fd0e9c`、官方 v3.4.2，无上游同步。本批无生产访问、部署、API/迁移/安装身份变化、TypeScript 删除、目录提升、CI 修改或 Git 提交。撤回本批新增 SmartSearch 文件及生成查询即可，不涉及生产数据回退。
