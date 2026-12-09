# OCR 消费链与完整迁移基线

沿用 `codex/feature-go-worker`、`dev` 基线 `697fd0e9c03117e46acecc98db00c0454b3728be` 和官方 v3.4.2，未同步上游。本轮补充 OCR 的真实消费者组合，以及执行当前完整迁移的隔离入口；没有开放新的生产运行角色。

## OCR 真实消费

`WorkerOCRTasks` 精确接收 `ocr` 中的 `OcrQueueAll`、`Ocr`，复用公共执行器、阶段账本、管理员错误查询和指标。业务内部保留工作流批量事件；原 `JobService.onDone` 对 OCR 没有额外派发。私有组合根借用共享配置、数据库、模型和指标，仅拥有两个队列的生产连接，不启动模型健康检查。

Node 投递三个初始任务：批量发现、缺少预览的单资产、正常单资产。批量任务产生两个实际作业，总计执行六次。真实 PostgreSQL 序列/触发器仅在首次状态写入时失败，前序 OCR 行已提交，消费者重试后完成。缺预览的 failed 结果即使配置三次尝试，也只执行一次。

Go 检查真实执行次数、指标、关闭排空、重复关闭、借用数据库和模型仍可用。Node 独立回读 OCR 行、搜索、检测时间、保留的元数据时间、账本与队列：尝试次数为 `3/1/1`，状态为 `completed/completed/failed`；初始重试任务 `attemptsMade=2`，永久失败任务为 1。成功业务产生六个工作流作业，包含原 disabled 候选；没有执行插件。四次真实 multipart 请求的参数和合成文件字节均核验，文件保持不变。隔离 Redis 的全部队列键均限定在 OCR 和工作流前缀，避免只查 meta 漏掉跳过元数据更新的生产者。

复现：`node server/test/compatibility/run-worker-ocr-composition.mjs`，通过 `GO` 指定工具链。模型端点只返回固定合成识别结果；未验证实际模型效果。

## 当前完整迁移基线

固定参考镜像 `unimich-worker:lean-20261207-r318` 只带 123 条迁移，当前仓库为 130 条；差异为七条 Fork AI 数据表迁移。本轮没有修改历史迁移、生产镜像或生产数据库。

`run-worker-schema-bootstrap.mjs` 在构建目录用本地 TypeScript 编译器编译当前全部迁移，保留源文件原名与 SHA-256，只解析既有 `src/` 导入别名。在本轮测试容器中覆盖编译后的迁移，并逐项核对目录名单与当前源码清单，再由原 `DatabaseRepository.runMigrations` 执行。

专属 PostgreSQL 17/vector/VectorChord 的空库实际执行 130 条迁移成功，第二次执行为 0，逐行迁移账本保持不变。原资产、任务、人脸、OCR、工作流及 Fork 表存在。复现：`node server/test/compatibility/run-worker-schema-bootstrap.mjs`。该入口不依赖生产配置、图库挂载或外部网络。

迁移成功证明完整测试 schema 可以从当前源码重建，不等于所有 Go 查询、原审计触发器、已有版本升级路径和全部 worker 业务已验收。OCR 消费组合仍使用专属最小表；在完整迁移 schema 上运行同等业务与故障场景是后续工作，不能把两项独立验证合称为完整 schema 下的 OCR 验收。

## 边界与回退

完整配置订阅、其他服务启动/关闭、全部队列接管、生产 schema 业务对照及容量仍待完成。运行入口继续仅 RAW，TypeScript worker 与原目录保留。没有生产访问、部署、API/安装身份变更、CI 修改或 Git 提交。撤回本轮新增组合、验证脚本和报告即可，不需要恢复生产数据。机器回执与源码摘要见 [ocr-pipeline-20261208.json](ocr-pipeline-20261208.json)。
