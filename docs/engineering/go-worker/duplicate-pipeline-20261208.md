# 重复检测真实消费链

沿用 `codex/feature-go-worker` 的 `697fd0e9c03117e46acecc98db00c0454b3728be`、官方 v3.4.2，未同步上游。两个业务主体已有 42 场景差分，本轮补充实际消费者、阶段账本和公共事件组合，不增加已完成业务处理器数量。

`WorkerDuplicateTasks` 精确接收 `duplicateDetection` 中的两个原任务，组合真实业务、`WorkerExecution`、阶段账本、管理员错误查询及指标。原 `JobService.onDone` 对这两个任务没有后续分支，保留终端行为。私有组合根借用共享配置、连接池和索引 probes 回调，仅拥有队列生产者；运行入口仍只开放 RAW。

隔离验证从三个 Node/BullMQ 初始任务开始：强制生成、缺失向量、单资产处理。生成两个真实作业，总共执行六次。真实 PostgreSQL 触发器只在首次检测状态写入时失败，触发有界重试；缺失向量在配置三次尝试时只执行一次。Go 检查指标归零、成功/失败次数、重复关闭和借用连接池存活，Node 独立核验分组、检测时间、阶段状态、实际尝试次数与队列终态。

结果：单资产重试任务 `attemptsMade=2`，缺失向量任务 `attemptsMade=1`；三个资产账本尝试次数为 `3/1/1`，状态为 `completed/completed/failed`。额外生成作业成功后移除，没有创建其他队列，1000 锁已释放。专属 PG17/vector/VectorChord、Valkey、冻结 Node 镜像均无宿主端口或生产挂载，容器及匿名卷已清理核验。机器记录见 [duplicate-pipeline-20261208.json](duplicate-pipeline-20261208.json)。

完整角色配置、向量索引启动/维数更新、全部启动关闭钩子、生产 schema 和容量仍待完成；本轮没有验证完整 worker 接管、生产 ANN 计划或客户端。没有生产图库操作、部署、API/安装身份变更、删除 TS 或提升 `server/`。回退只需撤回本轮组合与测试文件，无数据变更需要恢复。

复现入口：`node server/test/compatibility/run-worker-duplicate-composition.mjs`，用 `GO` 指定本机工具链。该脚本只使用已安装的固定镜像 ID 和本轮专属合成数据。
