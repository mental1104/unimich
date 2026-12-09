# 资产删除业务迁移（2026-12-08）

AssetDelete 已实现 Go 删除快照、叠放处理、数据库删除、用量更新、原两个事件监听器的副作用、Live Photo 后续任务和 FileDelete 任务生成。物理文件删除仍由 FileDelete 负责，本批没有运行该消费者或访问真实图库。

执行顺序保持原实现：读取单语句快照；按剩余成员解散叠放或换封面；删除资产；对非外部库的有效用户扣减用量；发送用户房间通知；清理 original 移动历史；无其他资产引用动图时投递动图删除；最后投递文件列表。每条数据库语句独立提交，不通过新增整体事务改变失败和重试语义。

## 差分证据

冻结 r318 的实际 AssetService、AssetJobRepository、AssetRepository、StackRepository、UserRepository、JobRepository、NotificationService、StorageTemplateService 和 EventRepository 执行参照。30 组场景、60 次原版/Go 差分通过；每个场景两次执行，独立回读资产、叠放、用量、EXIF、文件记录及移动历史，并比较后续任务和用户房间通知边界。完整结果及源码摘要见 [asset-deletion-20261208.json](asset-deletion-20261208.json)。

| 场景 | 核验内容 |
| --- | --- |
| 资产缺失与重复执行 | 缺失返回原 failed；成功删除后再次执行不补发任务或通知 |
| 删除策略 | true、false、有效省略值及离线资产的原片/sidecar 选择一致 |
| 版本记录 | 非空及空 bytea 的 backupChecksum 都保留共用原片；没有将空 Buffer 误判为未备份 |
| 用量 | 外部库不扣、软删除用户不更新、缺失 EXIF 按零处理；大于 JS 安全整数范围的大小按原 JSON→Number 算术更新，配额以十进制字符串核验 |
| 文件映射 | 7 类派生图顺序一致；每种 type/isEdited 只取首条，重复类型不会被最后一条覆盖；忽略编辑版 sidecar/encoded-video |
| Live Photo | 无引用时生成动图删除；其他用户的已删除资产仍算引用；省略的 deleteOnDisk 保持省略，离线父资产向动图传 false |
| 叠放 | 双成员解散、删除封面时提升首个剩余成员、删除非封面保留封面；成员筛选保持 timeline、status!=deleted 条件 |
| 删除事件 | 原监听器顺序保持通知在前、original 移动历史清理在后，encoded_video 历史不误删 |
| 部分失败 | 叠放删除/提升、资产删除、用量更新、历史清理及同步通知/任务端口故障后的数据库和边界调用与原版一致 |
| 零行更新 | 触发器跳过封面 UPDATE 时保留原 no result 错误，不继续删除资产；该场景不是并发压测 |

30 组差分中的后续队列和 websocket 位于记录器边界；数据库和两个原事件监听器实际执行。另有一组真实组件核验：Go 删除用例使用 pgx/sqlc、实际 BullMQ 生产者及 Redis MsgPack 发布器，独立 Node 客户端提前确认订阅，再核验数据库终态、动图 AssetDelete、FileDelete 的 payload/默认策略及唯一一条原 owner 房间 on_asset_delete(id)。这一组通过，未将所有差分场景描述为真实网络验证。

## 关键兼容边界

资产删除提交后发生故障，原实现的重试可能因资产已缺失直接返回 failed，未产生的后续清理任务不会因此自动补派；本批保持该行为。没有用“最终任务失败”掩盖先前已提交的数据库变化，也没有顺手加入新的补偿流程。

用户通知沿用同步 emit 边界；Go 桥接的发布错误记录诊断并继续，正常交付已测，断线/重连及原框架未处理异步拒绝的进程行为尚未验收。移动历史清理失败仍阻止后续任务。真正的 FileDelete 执行、完整 worker 生命周期、真实媒体和官方客户端均未验收。

## 复现

先运行 `node server/test/compatibility/run-worker-asset-delete.mjs` 生成原版参考，再运行 `node server/test/compatibility/run-worker-asset-delete-transport.mjs` 验证真实组件；均可用 `GO` 指定工具链。仅用本地 PostgreSQL 16、Valkey 9 和冻结 r318 镜像，专属 tmpfs 库、私有 loopback，无宿主端口、生产队列或媒体挂载。两端等待明确就绪标志，不靠固定 sleep 猜测订阅时机；所有容器和匿名卷清理已核验。

Go vet/test/build、sqlc 生成、脚本语法、清单及 130 项既有迁移保留检查通过。分析用 move_history schema 不执行 DDL；最小关系夹具不覆盖完整生产审计/插件触发器或并发删除恢复。API、安装身份、数据库迁移账本和线上容器不变。

本批结束时业务实现累计 12/68，backgroundTask 为 11/17；完整替换及三个自定义队列仍未完成。继续保留 TypeScript 和现有 server/，满足 [退出条件](README.md#typescript-worker-退出条件)后再提升目录。撤回本批用例、查询、适配器和测试无需生产数据迁移。
