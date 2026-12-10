# Go worker 消费协议验证（2026-12-08）

本批建立原生 BullMQ 消费适配器，并在隔离栈接入已实现的会话清理用例。Node 生产者及回读客户端使用冻结原 worker 镜像内的 BullMQ **6.4.0**；本机旧依赖为 5.81.5，未用它替代原版基线。

## 实际结果

| 检查 | 独立依据 | 结果 |
| --- | --- | --- |
| 原前缀、任务名与 payload | Node 创建 `immich_bull:backgroundTask` 的 `SessionCleanup`，Go 消费 | 通过 |
| 全局暂停 | Go 消费者启动后暂停期间处理器计数为零，再恢复 | 通过 |
| 重复任务 ID | Node 两次添加同一 ID，Go 只执行一次 | 通过 |
| 优先级 | 预先暂停后创建全部优先级任务，恢复后先执行 1，再执行 3，其他任务为 10 | 通过 |
| 延迟 | Node 回读 processedOn 不早于 timestamp + 500ms | 通过 |
| 可重试错误 | 独立测试处理器注入一次失败后成功，Node 回读 attemptsMade=2 | 通过 |
| 最终失败 | 持续错误耗尽两次尝试，Node 回读 failed 及真实错误文本 | 通过 |
| 不可恢复错误 | 声明 3 次尝试，领域不可恢复错误仅执行 1 次；错误文本中的格式字符保持原值 | 通过 |
| 返回值与元数据 | Node 回读成功任务 returnvalue=null；队列 version 未被 Go 覆盖 | 通过 |
| 实际业务 SQL | Go 执行 SessionCleanup，删除过期合成会话，保留活跃合成会话；重复任务无额外删除 | 通过 |
| 正常退出 | 在任务已经运行时取消进程上下文，宽限内任务上下文仍有效，释放后完成 | 通过 |
| 超时退出 | 宽限耗尽后任务上下文取消，任务保留 active，attemptsMade=0 | 通过 |
| 立即取消 | Abort 可重入、立即取消处理器，Run 等待清理；任务保留 active、attemptsMade=0 | 通过 |
| 跨语言恢复 | Node worker 等待真实锁失效，通过 stalled 恢复并执行一次，终态 completed/attemptsMade=1 | 通过 |

主测试队列最终为 **5 completed、1 failed**，active/waiting/delayed 均为零；failed 为明确注入错误的预期结果。两个退出测试使用额外专属队列，正常退出 completed，强制退出遗留任务被 Node 真正恢复完成。完整回读与不可变镜像 ID、源码摘要见[机器证据](consumer-protocol-20261208.json)。

恢复测试保留默认 30 秒任务锁 TTL；Node stalled 检查在隔离环境设为 100ms，未修改 Redis 锁或伪造任务状态。该测试证明此状态下 Go → Node 的恢复互操作，不代表生产恢复耗时、所有断线/失锁/重试路径已经验收。

## 实现与边界

[Consumer](../../../server/go-api/internal/adapters/jobqueue/consumer.go) 持有单队列消费者及 Redis 连接；只读任务信封与库句柄分离。正常退出先停止取新任务并保留在途任务及续锁；宽限超时才取消处理器。处理器必须配合 ctx 取消；不能在消费者自己的处理器内部同步 Close。

本批适配器将处理器错误交给 BullMQ；原 `JobService.onJobRun` 对流水线和非流水线错误存在不同策略，尚未迁移。测试中的注入重试验证消费协议，不能作为 SessionCleanup 原异常策略已完全一致的证据。原 JobStart/Success/Error/Complete、状态账本、iPhone reconciliation、onDone 派发和生产完整 schema/触发器仍需补齐。

`backgroundTask` 当前有 17 个处理器，不能把仅实现 SessionCleanup 的消费者接入原生产混合队列。完整 worker 替换验收保持 **0/68**，API/worker 正式角色、现有安装身份及数据库/媒体路径不变；未部署或删除 TypeScript 后端。

## 复现与清理

从仓库根目录运行 `node server/test/compatibility/run-worker-protocol.mjs`；可通过 `GO` 指定工具链。需要已有的 PostgreSQL 16、Valkey 9 和 r318 worker 本地镜像，脚本固定其不可变 ID。

测试 PostgreSQL 使用 `network=none`；Valkey 与 Node 客户端仅共享它的私有 loopback。无宿主端口、真实图库挂载或应用凭据。Go 测试程序复制进容器，数据库在 tmpfs；退出时按本轮随机名称和所有权标签逆序删除三个容器及匿名卷，并核验不存在。

Go vet/test 和清单一致性检查通过。普通 Go 测试不带显式隔离环境时跳过这些集成测试，因此普通单测通过不能替代此脚本的真实结果。
