# 数据库备份业务与调度生命周期（2026-12-08）

`DatabaseBackup` 已实现 Go 业务、原 pg_dump/压缩流水线、保留清理、42 领导权和本地 cron 生产。15 个业务场景，TypeScript 与 Go 各执行 30 次，合计 60 次通过；成功发布的备份真实解压并用 psql 恢复到本轮随机临时库，再回读表与 Unicode 合成数据。28 组版本/连接参数、12 组压缩选择、18 组 UTC/DST cron 规则，以及两端各 4 次真实定时入队通过。记录见 [database-backup-20261208.json](database-backup-20261208.json)。这批没有接管完整备份消费队列。

## 创建与保留

任务先读实际 SHOW server_version，按原 semver coerce 与 `>=14 <19` 选择 `/usr/lib/postgresql/<major>/bin/pg_dump`。版本不支持返回原 failed，其他错误传播；任务本身不因为 cron enabled=false 而跳过。测试对照了版本后缀、缺省段、前导零、过长数字与 URL/散连接参数。

URL 模式保留原连接入口及其 SSL/查询参数，只按原规则删除 uselibpqcompat；URL.password 保留原百分号编码，不擅自修复原行为。散参数模式使用原 username/host/port/database，密码仅传子进程环境。现有 Go FUTO/恢复适配会规范化散参数、强制 PGSSLMODE=disable，且日常导出只调用 pigz，本批没有把这些差异直接复用为 worker 行为，也没有修改既有 API。

优先使用当前 PATH 的 pigz，带 `--rsyncable --processes floor(0.75*availableParallelism)`，进程数限制 1..32；缺少 pigz 时使用原 gzip `--rsyncable`。Linux 每次读进程 affinity，非 Linux 文件使用独立 fallback，避免 Linux 专用系统调用进入其他平台编译。现有仓库另外的 storage 时间字段和 Statfs 字段仍阻塞 Darwin 交叉构建；本批只验证 Linux，没有声称 macOS 构建通过。

文件名保留原 `immich-db-backup-本地时间-v3.4.2-pg版本.sql.gz`，使用同目录精确 `.tmp`，0666/umask 与原覆盖语义不变。PG 与压缩器经 OS 管道连接；任一失败或取消时终止并等待两端，关闭输出时 fsync，完整成功后 rename 发布。失败只回收本次临时文件；取消使用独立有限清理 context，已发布文件不因后续清理失败撤回。

清理强制刷新配置，按原新旧 routine 名称、JS UTF-16 倒序和 Array.slice 保留数量选择，再顺序附加失败 `.tmp`。上传、恢复点和无关文件保留；unlink 的 ENOENT 沿原幂等忽略，目录拒绝且不递归。出现其他错误立即停止，保留已删除前缀。本批新增 worker 文件适配处理原有 FUTO 清理 ENOENT 行为的差异，没有改动 FUTO/API 实现。

## 领导权与定时

42 锁只在 ConfigInit 尝试并长期持有，决定哪一个角色创建 cron；原每次任务没有备份锁，本批没有增添每任务互斥。未获锁角色不创建计划、也不验证后续无效 cron。领导者即使初始禁用也保留计划和锁，ConfigUpdate 支持启用/暂停/恢复；更新不取消已经开始的入队。调度等待实际下一次日期，没有固定周期空转。

真实 PostgreSQL 上用独立池争抢 42，验证领导者与跟随者、禁用起步、两次 tick 后暂停、删除首个作业再恢复两次 tick、关闭释放和跟随者接替。BullMQ 使用原无 TTL `DatabaseBackup` deduplication 键；两次 tick 只保留一个实际等待作业，移除后可重新生产。独立 Node 回读原任务名、空 payload、重试/清理选项和去重配置，并确认关闭后 42 可重新取得。媒体根与数据库池仍归外层拥有。

## 实际验证与边界

| 范围 | 证据 |
| --- | --- |
| 真实导出/恢复 | pigz 与 gzip 回退、disabled 仍手动执行、0666/既有临时文件模式、成功 gzip 解压后实际 psql 恢复并回读合成表 |
| 保留策略 | 0/默认/大数/负数/小数 slice、配置刷新、上传/恢复点/无关文件保留、清理目录错误的部分提交 |
| 真实失败与取消 | 目录缺失、客户端目标库不存在、压缩器缺失、rename 目标目录、真实表锁使 pg_dump 等待后取消；临时文件与 pg_dump 后端回收 |
| 固定规则 | 28 组原启动参数、12 组压缩器/进程数边界、14 个 UTC 与 4 个 DST 触发日期 |
| 生命周期 | 原/Go 各 4 次真实 cron tick、42 单例锁、停用/恢复、去重及任务移除后的重新生产、关闭/接替与借用池仍可用 |
| 隔离与清理 | 专属 PG network=none，Node/Valkey 共享 loopback，无宿主端口或真实备份挂载；恢复目标只允许随机 `unimich_worker_restore_` 前缀，专属容器与匿名卷最终清理已核验 |

取消用例分别验证原 createDatabaseBackup 的 AbortSignal 与 Go runner 的 context；没有把它说成原队列作业已支持相同取消入口。不同语言的系统/进程错误包装不要求逐字一致；版本规则的原错误正文、成功/失败终态、文件/模式、删除顺序、恢复结果和任务配置均有实际比较。

还未验证完整 JobService 备份失败通知、实际消费/停机恢复、所有 cron 表达式与时区、TLS/复杂 URL 部署、生产规模耗时/磁盘空间、生产 schema 或正式恢复 API 的迁移/健康检查流程。当前 staged worker 仍拒绝 DB_URL，原 API 与 worker 两容器和工具稳定层方案保持；没有另拆 PG 工具服务。完整角色还需统一长期锁连接预算及失联联动，不能直接沿用本批隔离池大小。

复现入口：`node server/test/compatibility/run-worker-database-backup.mjs`，GO 可指定工具链。基线 dev `697fd0e9c`、官方 v3.4.2，无上游同步、生产数据库/备份/图库操作、部署、迁移变更、TypeScript 删除或目录提升。回退为撤回本批 worker_database_backup 新文件、查询与生成文件；没有生产数据回退事项。
