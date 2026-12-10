# 日期固化自定义队列迁移记录

`fork-timeline-date-freeze` 已有原生 Go 处理器、实际消费者、周期发现器和完整文件恢复状态机，保留原 API、Redis 控制键和数据库协议。报告日期为 2026-12-09，来源为 `697fd0e9c03117e46acecc98db00c0454b3728be` 工作树中的原 `TimelineDateService`；官方基线为 v3.4.2，本次没有同步上游。

本路只新增 `worker_timeline_date*` 实现、独立测试工具和来源说明，没有修改共享 RunWorker、CI、历史迁移、Go 依赖、真实图库或生产服务。共享角色中的装配、整机长期运行和正式上线验收由主线负责。

## 已实现的边界

- 复用原控制/发现逻辑、固定资产 jobId、100 项待执行预算、启用时间 HSETNX、暂停与回填状态。启用后立即发现并每 5 秒合并发现，停用不创建消费者或周期计时器。
- 使用原本地并发 4、全局并发 4、三次指数退避（5 秒、10 秒）、`maxStalledCount=1`、失败保留及完成保留选项。自定义队列没有套普通 OnJob 后续事件链；处理器自行维护原 `timeline-date-freeze` 账本。
- 实现 `locked → prepared → embedded`、人工/历史/截图/已嵌入日期选择、已有有效日期和旁车跳过、手机恢复配方读取、原片身份和共享引用保护。bytea 使用 NULL 与非 NULL 语义，空 Buffer 不绕过保护。
- 保留原先保存日期、再准备文件的提交顺序。只写同目录暂存副本，保留完整备份，核验图像编码、颜色信息、非日期元数据、缩略图、日期读回和原文件签名，再在原 851 事务锁内复核资产/日期/引用并原子替换、同步目录。
- 保留原准备阶段在 rename 后、事务提交前中断时的恢复路径，以及独立恢复写入的部分提交边界。正常停机等待在途原子写入完成；立即故障停止通过 `Abort` 取消，未确认任务留待原 stalled 机制恢复。

ExifTool 读取使用冻结的 `exiftool-vendored 39.0.1 ReadRawTask.for` 参数，包括原 UTF-8 保护。写入对齐原 WriteTask 的 unit separator、HTML 编码和 struct 参数；Go 负责业务和文件协议，没有运行 TypeScript 业务代理。MIT 来源说明与既有许可路径保留在 `server/go-api/runtime/notices/worker-timeline-date-exif/`。

## 已完成的隔离验证

最终自然回放退出码为 0，没有为缩短测试改写原重试、lease 或 stalled 时间。使用当前完整 130 个迁移及原约束/触发器，PG 为 `network=none`，测试容器仅共用其 loopback；没有图库挂载、端口映射或生产连接。随机标签资源在 finally 中精确清理，结束后已核验无残留。

| 类别 | 实际证据 |
| --- | --- |
| 49 个主体场景 | TS/Go 各两次，合计 196 次直接处理器调用；独立读取数据库、真实 ExifTool 标签、图像像素、备份、checksum 和恢复记录。 |
| 日期与标签 | JPEG、PNG、ICC、人工日期、截图日期、时区/DST、已有拍摄日期、旁车、已嵌入来源、旧 Identifier 的原拒绝行为。 |
| 身份与恢复 | 可信上传来源、共享原片、手机恢复身份、指纹更新、prepared 前后、rename 后 SQL 失败及下一次恢复、备份损坏和协议拒绝。 |
| SQL 与安全失败 | 缺失 EXIF、原片缺失/无效/不支持格式、符号链接/硬链接、日期/记录/任务账本故障，保留原错误分类和部分提交。 |
| 10 个实际消费场景 | 去重、暂停启动、瞬态重试、三次上限、永久错误、851 锁中的正常停机、暂停保留在途写入、双副本全局 4、SIGKILL 后恢复、二次 stalled 超限后的终态账本修复。 |
| 并发与停机 | 两个四并发进程最多同时 active 4；8 项作业停机时先完成在途 4 项，余下 4 项由下一代进程消费。 |

输出图片中的来源标记按解码后的 JSON 比较；随机 stage、inode 与各端生成文件的摘要不机械要求相同。每个摘要仍独立核验对应端的实际原片、备份或暂存文件，图像及业务标签继续比较。这样保留恢复协议约束，也不把 JSON 键序或随机文件身份当作数据损坏。

原实现的拒绝行为一并保留：DST 重叠时某些已写日期在下一次读取会触发 `EMBEDDED_TIMELINE_DATE_CONFLICT`；已有标量 XMP Identifier 的写入可能触发 `TIMELINE_CONTENT_CHANGED`。本路没有顺便修复这些上游行为，也没有把拒绝分支当成成功。

Go 包编译、格式、Node 语法检查已通过。完整日志为 `/volume2/workflow/code/scratch/unimich-worker-timeline-date-differential.log`，场景清单、镜像及来源摘要见 [JSON 记录](timeline-date-20261209.json)。用户随后明确要求优先完成代码、验收后置，本路不再扩大场景或重复回放。

## 主线装配入口

存储使用 `postgres.NewWorkerTimelineStore(pool)`；文件使用 `storage.NewWorkerTimelineFiles(mediaFiles, absoluteExifToolBinary)`；处理器使用 `application.NewWorkerTimelineDate(store, files, timelineQueue, backupRoot)`。空 backupRoot 沿原默认 `/data/backups/timeline-date-freeze`。

生产端沿用 `jobqueue.NewTimelineDates`。消费端为 `jobqueue.NewWorkerTimelineConsumer`，回调直接调用处理器，不能再次套普通任务账本/事件执行器。发现器沿用 `application.NewTimelineDates`，父上下文应保留正常停机时已经开始的发现；调用 `RunWorkerTimelineDiscovery(stopCtx)` 启动周期发现。已有元数据监听器可继续使用同一发现实例。

关闭顺序为：停止并等待发现器，停止并等待消费者，再关闭发现实例、队列、借用 Redis 和数据库。消费者正常停止保留原无限等待在途写入的行为；故障租约丢失时使用 `Abort`，并等待 Run 返回后再释放依赖。API 角色不创建此消费者。

尚未验证共享角色装配、其他自定义队列组合、真实客户端、生产数据升级、长期性能与整机资源占用。本记录不能作为移除 TypeScript 或部署真实图库的授权。
