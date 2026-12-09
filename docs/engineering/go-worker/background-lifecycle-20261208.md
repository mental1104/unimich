# 后台任务路由与事件链（2026-12-08）

backgroundTask 的 17 个业务处理器现已具备静态组合入口，并接入该队列可达的 JobStart、JobSuccess、JobError、JobComplete 语义。冻结 r318 的实际 JobService、EventRepository、NotificationService、TelemetryService 和 iPhone 协调器监听器与 Go 完成 112 个差分场景；另有冻结 Node 入队、Go 消费、独立 Node 回读的 6 个真实 BullMQ 任务通过。原始场景与源码摘要见 [background-lifecycle-20261208.json](background-lifecycle-20261208.json)。

业务实现仍为 18/68，本批没有新增业务处理器，也没有将完整队列替换验收计数增加。运行入口仍仅允许 RAW 队列；backgroundTask 的启动、配置、cron 和完整业务链路验证继续推进。

## 行为

BackgroundWorkerHandlers 组合六项维护、两项删除任务生成和其余九项用例，不使用动态任务注册表。构造要求全部分组、指标与管理员端口都已提供，路由保持原队列和任务名，将原 payload、执行次数和返回状态交给各用例。

17 项后台任务都没有原 onDone 的下游分支，也不满足 iPhone 协调器只关注 SmartSearch/AssetGenerateThumbnails 成功的条件。因此此范围内不额外安排照片任务或 iPhone 任务；相关用例自身的删除任务、文件任务和通知继续由用例负责。完整照片流水线的事件监听器仍需单独迁移。

普通后台处理器异常按原 JobService 行为执行错误事件后吞掉，队列记录为 completed，失败指标仍增加。显式 failed 返回值也保留原后台完成语义。管理员读取或错误监听器异常则继续向队列抛出，finally 始终运行；finally 自身的错误覆盖先前错误。指标停用时不创建时间序列。

错误事件使用专属 WorkerJobAdmins 适配器，执行原管理员全字段及 metadata 查询后判断是否存在，不复用 API 的快速 EXISTS，避免吞掉关联查询错误。API 的管理员检查保持原状。日志继续使用共享 slog，测试只比较日志出现顺序，不比较 Node/Go 的堆栈和格式。

未知任务在普通后台吞错层外返回不可重试错误，保留 failed 记录。这是明确的防丢保护：原通用 JobService 的吞错行为不适合用来确认 Go 尚不认识的任务。DatabaseBackup 属于其他队列，投到 backgroundTask 时同样拒绝；不因此声称备份任务或其失败通知已实现。提前取消也不进入用例、存储或指标。

## 验证

| 范围 | 证据 |
| --- | --- |
| 17 项任务路由 | 每项分别对照 void、success、skipped、failed、其他字符串及普通异常，共 102 场景；核验实际选择的分组和事件顺序 |
| 管理员与异常 | 无管理员、已软删、多个管理员、metadata 查询失败；开始/成功/失败/完成监听器异常，以及 finally 覆盖管理员错误 |
| 指标 | 原 TelemetryService 仓储调用与真实 Go Prometheus 输出比较名称和值；含 void、不认识的返回状态和停用组 |
| 后续派发 | 原完整事件分发器运行实际 iPhone hook 和 JobService onDone，17 项没有额外队列派发或资产阶段账本调用 |
| 真实队列 | 4 个已知任务分别返回 success、failed、void、普通异常，均 completed；2 个未知/投错队列任务为 failed，attemptsMade 均为 1，负载保持 |

112 个场景中的业务处理器是明确的端口记录器，管理员读取使用真实 PostgreSQL，指标使用真实 Go 输出。6 个传输场景也使用业务边界结果，保留任务供独立 Node 检查；没有把它们算作 17 项真实业务完整接管通过。此前各业务处理器的数据库/文件差分记录继续单独保留。

测试仅使用随机专属 PostgreSQL/Valkey、私有 loopback 和 tmpfs，无宿主端口、生产队列或媒体挂载。容器和匿名卷清理已核验。sqlc、Go vet/test、worker build、三份脚本语法、清单及 130 条迁移保留检查通过。复现入口为根目录 `node server/test/compatibility/run-worker-background.mjs`，可用 `GO` 指定工具链；原始参考写入已忽略的 build/worker-background-original.json。

## 剩余范围与回退

下一步是装配真实全部用例、配置订阅及缓存失效、开关变更、启动恢复和定时调度，再验证同一真实队列中的数据库、文件、通知和后续任务终态。完整生产 schema、并发取消/断线恢复、容量与客户端仍未验收；3 个自定义队列和其他队列继续迁移。

沿用 dev 697fd0e9c 与官方 v3.4.2，无上游同步、HTTP/API 契约、生产 schema、安装身份或存储路径变化。未操作生产图库、部署、删除 TS、提升 server/、修改 CI、提交或推送。撤回本批新增路由、管理员查询及测试即可，无生产数据迁移；原 TypeScript 与当前 server/ 保留至[退出条件](README.md#typescript-worker-退出条件)满足。
