# OCR 完整迁移 schema 消费验证

OCR 的六次真实消费已经在当前 130 条原始迁移生成的数据库上通过。原外键、默认值、校验和指纹触发器、OCR 删除审计均保留，没有用测试表替换原表，也没有禁用触发器。基线仍为 `dev` 的 `697fd0e9c03117e46acecc98db00c0454b3728be`、官方 v3.4.2，未同步上游。

## 实际链路

隔离入口编译当前完整迁移，交由原 `DatabaseRepository.runMigrations` 创建数据库；逐项核对 130 个名字及源码摘要，第二次执行 0 条，迁移账本保持不变。共用的迁移编译 helper 使用每次独立目录，避免多个隔离验证相互覆盖；提取后原 schema-bootstrap 入口已单独复测通过。

合成数据遵守真实 schema：先建 cluster_group 和用户，资产显式提供 checksumAlgorithm，不再使用上游已移除的 deviceId/deviceAssetId。所有资产日期均为 1970 年，原片路径仅为数据库中的合成标识，不创建或读取原片。

Node 创建三个初始任务，Go 使用真实组合根、消费者、数据库、生产者、共享模型协议和指标执行六次；批量任务生成两个作业。缺预览任务永久失败一次，真实 SQL 触发器造成的一过性状态写入故障重试后完成。阶段尝试为 `3/1/1`，终态为 `completed/completed/failed`；Go 核验排空、指标及借用资源，Node 独立回读全部 OCR/搜索/状态/队列、六项完整工作流派发集合和四次实际 multipart 请求。

删除后重插入的两次真实 OCR 替换产生两行原 `asset_ocr_audit`，均属于第一项合成资产。验收前确认原审计触发器启用、session_replication_role=origin，运行后检查审计行，不能仅以触发器存在推断已经执行。资产路径、名称、owner、校验算法与指纹、原日期字段和合成预览文件均保持不变。

## 复现与边界

运行 `node server/test/compatibility/run-worker-ocr-full-schema.mjs`，通过 `GO` 指定本机工具链。PG17/vector/VectorChord 为专属空库；Node/Valkey 仅共享其 loopback，无宿主端口、真实配置或图库挂载。原模型由本轮 HTTP 服务返回固定合成识别结果，未测试真实模型效果。容器和匿名卷已核验清理，回执和源码摘要见 [ocr-full-schema-20261208.json](ocr-full-schema-20261208.json)。

本轮补上 OCR 这一组合在完整 schema 中的实际消费证据，没有重新执行原先全部 32 个差分场景，也没有验证其余业务、已有生产库的升级历史、跨进程配置广播或完整 worker 角色。仅编译当前迁移文件，导入的公共辅助模块仍由固定 r318 参考镜像提供，不代表已独立构建整个 TypeScript 后端。TypeScript worker 和目录继续保留，生产入口仍仅 RAW。没有生产图库操作、部署、API/安装身份变更、CI 修改、Git 提交或推送；回退为撤回本轮验证入口和共用迁移编译 helper，不涉及生产数据恢复。
