# 后台维护任务业务迁移（2026-12-08）

本批在 `BackgroundMaintenance` 应用处理器中接入已有 SessionCleanup，并新增 NotificationsCleanup、UserSyncUsage、AuthChallengeCleanup、TagCleanup、MemoryCleanup。数据库实现通过 pgx/sqlc，沿用原表、条件、返回结果和提交边界。当前仍拒绝独立 worker 接管整个 `backgroundTask`：该队列共有 17 个任务，资产删除、用户删除等尚未实现。

## 差分结果

实际调用冻结 r318 镜像内的原服务方法和仓库，再由独立 Go 客户端从同一初始数据执行并回读数据库终态。五个新增任务共 21 组场景、210 次执行通过：UTC、纽约春季夏令时切换、纽约秋季切换三个时间基准，分别覆盖正常和六种语句失败；每种任务重复执行两次。

| 任务 | 核验内容 |
| --- | --- |
| NotificationsCleanup | 软删除 3 日、近期已读 2 日与创建 15 日的严格边界；微秒两侧、未来时间、NULL、OR 分支；保留原超旧未读条件的实际行为 |
| UserSyncUsage | 有效用户更新、软删除用户不更新、无资产归零、NULL/缺失 EXIF、外部库排除；归档/已删除/离线的上传资产仍计入；超 JavaScript 安全整数范围的 bigint 及 updatedAt 一致 |
| AuthChallengeCleanup | expiresAt 小于、等于、大于当前时间；包含边界、重复执行及删除失败 |
| TagCleanup | 自身/祖先/后代闭包；保留有后代资产的祖先，删除整棵空子树；闭包外键级联及删除失败 |
| MemoryCleanup | 移除非 timeline 关联；30 日严格边界、已保存记忆保留、软删除记忆不额外过滤；关联级联、第一/第二条语句分别失败及部分提交状态 |

通知原仓库使用 `readAt = NULL`，该分支不会命中。Go SQL 刻意保留此行为，本批没有顺手修复未读通知保留策略。记忆清理沿用两次自动提交：第二条删除记忆失败时，第一条已删除的非时间线关联继续生效。差分测试使用真实自动提交，逐步回读后比较，不用整个任务事务或测试 savepoint 掩盖这一点。

原服务中无返回值的任务继续返回空业务结果；用量重算、挑战清理、空标签清理返回 success。错误保留 PG 原消息，交由已有 WorkerExecution 的流水线/非流水线规则处理。应用时钟按 JavaScript Date 截断到毫秒，日历减天保留调用进程时区。未知队列/任务及已取消任务不访问数据库，边界测试通过。

## 证据与复现

[机器记录](maintenance-20261208.json)保存冻结镜像 ID、原版参考摘要、每步状态摘要、各场景最终数据库状态及实现/测试源码摘要。测试入口为 `node server/test/compatibility/run-worker-maintenance.mjs`，可用 `GO` 指定工具链；需本地已有 PostgreSQL 16 和冻结 r318 镜像。完整原版参考保存在可再生成的 `build/worker-maintenance-original.json`。

测试创建随机所有权标签的专属数据库容器，network=none，Node 客户端共享其私有 loopback，PostgreSQL 数据在 tmpfs；无宿主端口和真实媒体挂载。失败触发器只作用于合成数据，最终清理已核验。Go vet/test、sqlc 生成、清单检查及 130 项既有迁移保留校验通过。

本批使用最小关系 schema，不能证明完整生产触发器或迁移兼容。新增 `db/schema/auth_challenge.sql` 仅用于 sqlc 静态分析，不是生产迁移；不在启动时执行 DDL。五个新增任务尚未通过完整 `backgroundTask` 消费、实际生命周期和 cron 验收，不增加完整队列替换数量。生产未部署，TS 与 `server/` 目录保持；撤回本批新增维护处理器及测试无需生产数据迁移。
