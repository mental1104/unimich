# Sidecar 写入与编辑锁（2026-12-08）

`SidecarWrite` 已有原生 Go 应用、pgx/sqlc 和 ExifTool 适配器。38 个原方法场景、76 次真实数据库与合成 XMP 执行通过，独立 Node 客户端逐场景回读。累计业务处理器为 21/68；sidecar 三个业务主体已实现，成功后的元数据派发、消费者事件链与完整队列接管尚未完成。

## 文件与数据库顺序

先读取带 EXIF 的资产快照，再独立读取当前编辑锁；缺少资产或 EXIF 返回 failed。只选择已锁定字段写入，空集合 skipped。原始侧车路径非空时沿用它，否则使用原片路径加 `.xmp`。只有写入方法返回 true 才继续登记引用和解锁；普通写入失败 skipped，取消和 SQL 错误传播。

保持原 `files.length === 0` 条件：文件数组已按 sidecar 类型过滤，仅有编辑版侧车也不会补登记原始版引用。写入后登记引用失败、文件名读取失败或解锁失败，不回滚已落盘文件，也不伪造锁已解除。

选择了 dateTimeOriginal 锁时，在写入和必要的引用登记后重新读取原文件名。六类原截图命名按相同日历及相机条件判断，命中时保留 dateTimeOriginal 和 timeZone 锁。普通相机文件不采用截图回退，Nintendo 例外保持；不猜测拍摄时区或文件时间。

日期按原 Luxon 语义合并已选中的时区，未选中的 timeZone 不参与转换，默认使用进程本地时区。固定 UTC 零偏移与 IANA/系统零偏移的 ISO 文本区别、微秒到毫秒截断和非法时区的 null 均保留。

## 工具兼容

原包装先给固定标签名加 `^`，再由 WriteTask 生成参数。Go 保留固定顺序、空值、列表分隔符、HTML 十进制编码、struct=1、largefilesupport、overwrite_original、ignoreMinorErrors 和 MWG。PG JSON 的非有限 GPS 数值字符串及标签数组内 NULL 不被类型转换丢弃。无需 Node 子进程；ExifTool 仍是外部工具。

原包装并不以 CLI exit=1 或文件存在作为唯一成功判据。实测空 GPS 值只产生 Warning 和 Nothing to do，原方法仍返回 true。Go 对照保留该行为，同时将工具启动失败、父 context 取消、两分钟任务超时、终止信号和实际 Error 分开处理。因此“写入方法 true”不能被描述为每种输入都创建了文件。

目前每个任务启动一个受取消及两分钟限制的 ExifTool 进程。原版使用长期进程池；两者性能、完整角色的工具打包、并发配置与关闭收束尚未验收。许可证与冻结来源保留在 [sidecar-write notices](../../../server/go-api/runtime/notices/sidecar-write/SOURCE.json)，不随本批修改生产镜像。

## 实际验证

机器证据见 [sidecar-write-20261208.json](sidecar-write-20261208.json)。隔离环境中调用冻结 r318 的实际 MetadataService、AssetJobRepository、AssetRepository、MetadataRepository 和 ExifTool；Go 使用实际 SQL 和同版本工具。

- 38 场景各执行两次：比较状态、错误、SQL/工具调用顺序、固定标签和解锁参数、每步数据库及实际 XMP 标签。独立 Node 再逐场景回读最终结果，原片哨兵保持。
- 覆盖缺少资产/EXIF、空锁/仅时区锁、空和 NULL 字段、非有限 GPS、数组 NULL、已有/编辑版/空路径、普通 false、实际父目录缺失导致的写入失败、真实 upsert/解锁触发器失败、本地及固定/IANA/非法时区、截图日期锁和普通相机排除。
- 13 组实际 WriteTask 参数、11 组实际 Luxon 日期及 45 组实际截图判断对照通过。五个取消阶段确认不继续保存或解锁；这是明确的端口边界测试，不是磁盘中断验收。
- 之前两个 sidecar 处理器的 28 场景/56 次真实 SQL/文件/BullMQ 检查已复测通过。Go vet/test/build、sqlc、脚本语法、任务清单与 130 条原迁移保留校验通过；所有专属容器及匿名卷清理核验通过。

测试使用无外网、无宿主端口和无图库挂载的专属 PG/Node 容器。入口为 `node server/test/compatibility/run-worker-sidecar-write.mjs`，可用 GO 指定工具链。没有验证非 root 只读权限、大型文件、真实慢盘、进程中断后的工具残留或完整生产 schema/客户端行为。

## 范围与回退

基线仍为 dev 697fd0e9c、官方 v3.4.2，无上游同步。完整 worker 替换验收仍未通过，运行入口继续只允许 RAW。无生产图库操作、部署、API/迁移/安装身份变化、删除 TypeScript、目录提升、CI 修改、提交或推送。

撤回本批 SidecarWrite Go/SQL/测试及 notices 路径即可，无生产数据回退。共享 sidecar SQL 中既有检查查询保持原样。
