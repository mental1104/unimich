# Sidecar 后续派发与真实消费链（2026-12-08）

sidecar 三个业务主体已接入共同执行器、指标、管理员错误查询和元数据后续派发。26 场景、52 次真实 PG/BullMQ 派发对照通过；另一个无业务替身的组合根从四个初始任务执行了八次，验证三个主体、实际 SQL 故障重试、不可重试 failed、真实 XMP 与编辑锁终态。机器记录见 [sidecar-pipeline-20261208.json](sidecar-pipeline-20261208.json)。

累计业务主体仍为 21/68。本批补齐现有主体之间的链路，不增加处理器计数。RunWorker 的生产入口继续只允许 RAW，不能据此宣称完整 worker 已可替换。

## 后续派发行为

原 JobService 只在 success/skipped 后进入 onDone。SidecarQueueAll 无后续分支；SidecarCheck 重新读取实际资产类型，继承原 data 后覆盖 assetType 和 force=true；SidecarWrite 仅发送 id、source=sidecar-write、实际类型及 force=true。无实际类型时省略 assetType，不沿用输入的旧类型。

原 JobRepository 在 Redis 生产前强制更新 metadata-extraction 账本。新行沿用原默认代次，旧行无论 queued/running/completed/failed/skipped 都重置尝试、递增代次并清除旧终态。Redis 按同一资产 id 去重，不能用“没有新建 Redis 作业”撤销已更新的账本。

已保留的 failed 元数据作业先 updateData，再原生 retry；保留其既有优先级、尝试次数、清理策略等选项。其他现存状态沿用原 add 去重，保留旧 payload 和选项。新作业 IMAGE 优先级 1、VIDEO 为 2，仍进入 metadataExtraction。Redis 派发失败后尽力写 failed，失败标记再出错也返回原派发错误；最初账本写入失败则不生产 Redis 作业。

既有 API 的 typed 元数据恢复包装委托同一原生恢复函数，其输入/输出结构不变。26 个场景中包含一次真实 typed 包装回归，没有仅凭编译通过推断共享函数兼容。

## 生命周期与组合根

静态路由要求三个业务主体及派发/事件依赖齐全。SidecarWrite 的 failed 转为不可重试错误；普通流水线错误交给 BullMQ 的有界重试。void 仍触发原成功事件，但不派发后续任务。finally 回收活动量，错误先查询原完整管理员边界，再执行失败指标。原 iPhone 和备份专有监听器对三个 sidecar 名称无额外分支。

未知任务或错误队列在执行器外返回不可重试错误，保留 failed；不调用业务或污染指标。这与已迁移后台路由采用相同的防丢边界，未将未知任务称为原方法逐字兼容。

组合根显式接收已安装的绝对 ExifTool 路径，并在构造时检查可执行性。它拥有 sidecar 和 metadata 两个生产者，借用数据库池与指标，不启动定时轮询或消费者。调用方必须先停止、等待任务，再关闭组合根；重复 Close 不关闭借用数据库池。未增加生产配置项或放开原运行角色。

## 实际证据

派发对照调用冻结 r318 的真实 JobService.onDone、AssetJobRepository、JobRepository 和 BullMQ。每场景执行两次，比较调用边界、账本状态/代次/尝试/空值、queuedAt 毫秒、任务 payload/状态/选项及 attemptsMade。其他时间列比较存在或清除，未声称不同执行时刻的绝对时间一致。Node 逐场景独立回读。

26 个场景包含 Check/Write、success/skipped/无后续、字段继承和覆盖、资产删除、真实 SQL 触发器失败、明确的 Redis 派发边界注入、失败标记再失败、五种旧账本状态、waiting/failed/completed/delayed 作业，以及 typed API 恢复包装。边界注入没有被描述为真实网络断连。

真实组合使用相同三个业务主体和原生消费者，并发明确设为 1，不替换文件/SQL/工具或生产者：

| 验证项 | 实际结果 |
| --- | --- |
| 初始任务与执行次数 | 四个初始任务，共八次；QueueAll 一次、Write 两次、Check 五次（包含一次重试） |
| SQL 故障 | PostgreSQL 序列制造一次真实派发错误，200ms 有界退避后任务 completed，attemptsMade=2 |
| 显式 failed | 无 EXIF 的 Write 即使配置 attempts=3，也只尝试一次并保留 failed |
| 下游 | QueueAll 生成三个 Check，最终存在三个真实 metadata 作业；不消费尚未迁移的元数据业务 |
| 文件与锁 | 实际 ExifTool 写成一个 XMP，引用登记、描述和编辑锁独立核验，原片哨兵保持 |
| 账本 | 三个资产均 queued，代次分别为 2/1/2，重复触发仍保留同一 Redis id |
| 指标与退出 | 活动量归零，成功/跳过/失败计数符合实际尝试，停止后数据库池无占用，重复关闭后借用池仍可用 |

Go vet/test/build、sqlc、四个新增脚本语法、任务清单和 130 条原迁移保留校验通过，专属容器与匿名卷清理已核验。普通检查会跳过隔离测试，不能替代真实脚本结果。

复现入口为 `node server/test/compatibility/run-worker-sidecar-followup.mjs` 和 `node server/test/compatibility/run-worker-sidecar-composition.mjs`，可用 GO 指定工具链。两者只使用无外网、无宿主端口和无图库挂载的专属 PG/Valkey/Node 容器。

## 尚未完成与回退

这些证据没有覆盖完整生产 schema/触发器、默认配置并发下的竞争、元数据业务处理器、完整配置/关闭/恢复钩子、生产工具镜像打包、长期容量或客户端验收。ExifTool 每任务进程与原长期池的性能差异仍待测量。不能以本批组合通过替代完整 worker 退出条件。

基线仍为 dev 697fd0e9c、官方 v3.4.2，无上游同步。本批未操作生产图库、部署、修改 API/迁移/安装身份、删除 TypeScript、提升 server/、更改 CI、提交或推送。撤回本批派发/静态路由/组合根/测试与新增 SQL，并恢复共享 typed 恢复函数的委托即可，无生产数据回退。
