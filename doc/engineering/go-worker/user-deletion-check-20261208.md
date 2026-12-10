# 用户删除到期检查迁移（2026-12-08）

UserDeleteCheck 已实现 Go 配置读取、pgx/sqlc 到期筛选和原 BullMQ 批量任务生成。冻结原 UserService、UserRepository、JobRepository 与 Go 在专属 PostgreSQL/Valkey 上的 12 场景、24 次执行通过，另有 12 次独立 Node 队列回读；用户表摘要保持不变。结果与源码摘要见 [user-deletion-check-20261208.json](user-deletion-check-20261208.json)。

它只生成 UserDelete(id)，不会删除用户、相册或文件，不增加 force。每次读取未缓存的完整配置，默认等待 7 个日历日；按 deletedAt 严格早于阈值筛选，不增加 status 或管理员过滤。原服务先收集全部用户再调用一次 queueAll，这里保留同样行为，不改成资产检查的 1000 分批，也不按用户 ID 去重。

## 实测场景

| 场景 | 核验 |
| --- | --- |
| 默认、1 天与 30 天 | 当前配置、严格小于、微秒前/等于/后、NULL、未来及正负 infinity |
| 状态与角色 | 仅以 deletedAt 筛选；status 为 active/NULL、管理员不会被额外排除 |
| 夏令时 | 纽约春秋普通日历跨度，以及目标落在缺失/重复小时的两个场景 |
| 空结果与大批 | 空集合不入队；1004 个到期用户由一次调用投递，重复执行生成新任务 |
| 配置变化 | 同一应用配置读取器两次执行使用不同等待天数，非缓存策略生效 |
| 查询失败 | 隔离库 view/函数真实抛 PostgreSQL 错误，保留原错误文本，不生成任务 |
| 入队失败 | queueAll 边界注入同一错误，停止流程，用户表不变；不称为 Redis 断线测试 |
| 协议 | 独立 Node 回读所有任务的名称、id-only payload、默认 attempts/移除策略及新分配 ID |

应用短路测试另验证配置/查询/入队错误的身份、取消后不入队、错误队列/名称与提前取消守卫。真实测试没有启动 UserDelete 消费者，未触碰宿主媒体或生产数据库。

## 日历计算修正

Go AddDate 与原 Luxon 在 DST 缺失/重复小时的选择可能不同。新增 worker 专用日历函数，保留源时区偏移，按原 fixOffset 的规则选择重复小时，缺失小时向前调整；时间截断到原 Date 的毫秒精度，超出 JS Date 范围时失败，不使用无效删除窗口。纽约两个实际原服务差分与固定回归测试通过。

会话、通知、记忆和回收站清理共用该函数；受影响的原有差分与队列协议在本轮重新运行，回执分别保存在原报告的 calendarRevalidation 字段。原报告的场景数仍指原测试矩阵，没有将新增的用户检查场景计入其他清理任务。

## 复现与剩余范围

根目录运行 `node server/test/compatibility/run-worker-user-check.mjs`，可通过 `GO` 指定工具链。使用本地冻结 r318、PostgreSQL 16、Valkey 9 镜像，专属 tmpfs 库及私有 loopback，无宿主端口或生产挂载；容器和匿名卷清理已核验。Go vet/test/build、sqlc 生成、脚本语法、任务清单及 130 项迁移保留检查通过。

业务实现累计 14/68，backgroundTask 为 13/17；UserDelete、HlsSessionCleanup、MemoryGenerate、VersionCheck 仍待实现，另三个自定义队列未迁移。检查任务通过不代表用户永久删除、完整 JobService/cron/配置钩子、真实 Redis 故障恢复、生产 schema、容量或客户端验收完成。最小用户夹具只证明本查询字段，不替代完整生产 schema 验证。

沿用 dev 697fd0e9c 和官方 v3.4.2，无上游同步、API/安装身份/生产迁移变更、生产部署、CI 修改或推送。继续保留 TypeScript 和 server/ 当前结构，满足 [退出条件](README.md#typescript-worker-退出条件)后再提升目录。回退新增用户检查路径和本批日历调用替换即可，无生产数据迁移。
