# Sidecar 候选生成与引用检查（2026-12-08）

`SidecarQueueAll` 和 `SidecarCheck` 已有原生 Go 业务实现。28 个场景、56 次执行通过真实 PostgreSQL、合成文件和 BullMQ 对照，独立 Node 客户端逐场景核验最终引用、任务及文件摘要。累计业务处理器为 20/68；`SidecarWrite`、成功后的元数据派发及完整 sidecar 队列接管尚未完成。

## 保留的行为

候选生成使用单次流式查询，不额外排除隐藏、软删除或尚无元数据的资产。未强制时，存在任意 sidecar 引用（包括编辑版）即排除；force 沿原 JS truthy 判断。每 1000 个候选批量生成 `SidecarCheck`，无额外去重，保留既有单次尝试和成功删除策略。入队失败停止读取，已投递批次保留，未满批次不提交。

检查读取原文件数组，先选首个未编辑侧车引用，然后依次探测已登记路径、`原文件名.xmp`、`去扩展名.xmp`。保留重复候选。按原 `fs.access(R_OK)` 跟随链接，目录可读也视作存在；文件系统错误为 false，Go 取消单独传播。候选与旧引用相同则 skipped；资产缺失无显式返回。新路径只 upsert 原始 sidecar 的 path，保留已有标志；旧路径失效且无新路径时删除全部 sidecar 引用，包括编辑版，不删除物理文件。

原 POSIX 路径处理另外捕获并比较七组实际输出：尾随斜杠、父目录、隐藏文件、多点文件、根、空路径和反斜杠。没有将 Go 的 `path.Ext` 对隐藏文件和父目录的行为直接当作 Node 行为。

## 验证证据

机器记录见 [sidecar-selection-20261208.json](sidecar-selection-20261208.json)。原版使用冻结 r318 的真实 MetadataService、AssetJobRepository、AssetRepository、StorageRepository 和 JobRepository；Go 使用 pgx/sqlc、实际 R_OK 和原生 BullMQ 生产者。每个场景执行两次，比较返回状态、错误、探测顺序、批次、持久化引用和任务 payload/默认选项。显式的第二批入队故障属于端口注入，SQL 写入/删除失败通过真实 PG 触发器制造。

覆盖候选优先级、失效回退、编辑版和空引用、隐藏/删除资产、目录/可用及断裂链接、真实 SQL 错误、force 形态、1000/1001/2001 批量及部分入队失败。全部合成文件摘要保持不变。每次执行后检查数据库连接已释放，独立 Node 再回读最终状态。

运行入口为 `node server/test/compatibility/run-worker-sidecar.mjs`，可用 GO 指定工具链。验证过程使用无外网、无宿主端口、无图库挂载的专属 PG/Valkey/Node 容器，最后核验所有权和清理。Node 验收客户端在一个进程内逐场景准备和回读，避免重复加载原服务；每个 Go 场景仍运行在新的测试进程中。

`sh ./unimich worker check`、`sh ./unimich worker build`、sqlc、脚本语法、任务清单及 130 条原迁移保留校验通过。普通 Go 检查会跳过隔离测试，不能替代真实差分入口。

## 边界与回退

本批只完成两个处理器的业务主体和实际任务生产。未证明完整生产 schema/触发器、消费者恢复、JobService 后续元数据派发、SidecarWrite 的 ExifTool 写入与编辑锁释放、元数据配置及关闭钩子或客户端验收。运行角色仍只允许 RAW；不把未完整实现的 sidecar 队列接入生产。

基线为 dev 697fd0e9c、官方 v3.4.2，无上游同步。本批无生产图库操作、部署、API/数据库迁移/安装身份变化、TypeScript 删除、目录提升、CI 修改、提交或推送。撤回新增 sidecar Go/SQL/测试路径即可，无生产数据回退。
