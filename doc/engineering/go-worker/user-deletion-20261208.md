# 用户永久删除业务迁移（2026-12-08）

UserDelete 的 Go 应用、SQL、目录删除和通知发布器已实现。24 场景、48 次原版/Go 数据库与合成文件对照通过；目录层另有 13 场景、26 次非 root 真实文件/权限对照及 12 组重试边界对照通过。一组真实配置、数据库、目录和 Redis 广播组件复测通过。业务实现累计 15/68，backgroundTask 为 14/17；完整替换仍未验收。证据及源码摘要见 [user-deletion-20261208.json](user-deletion-20261208.json)。

## 已实现与实测

保留原服务的顺序：读取当前未缓存配置、读取含软删除用户的快照、检查等待窗口、依次删除 library/upload/profile/thumbs/encoded-video、硬删除拥有的相册、硬删除用户，最后广播 on_user_delete(id)。没有新增整体事务或失败补偿；后段失败不会恢复前面已删除的文件和相册。

library 优先使用非空 storageLabel，其余四类按用户 ID。只处理这五类目录；合成外部库、其他用户和共享相册哨兵均保留。没有接入生产队列或扫描生产存储。

| 场景 | 本次核验 |
| --- | --- |
| 保护窗口 | 缺失、未软删、近期、恰等于阈值、微秒/毫秒前后边界；原 Date 毫秒精度与 void 返回保持；正负 infinity 不通过常规窗口，force 可绕过 |
| force | 显式 true 绕过等待窗口，不扩大目录类别或跳过数据库顺序 |
| 目录 | 普通用户、旧 storageLabel、空标签、缺失目录、library 叶子软链接；两端实际删除合成文件并比较摘要 |
| 目录阶段失败 | 五个位置分别注入同一端口错误，检查前序已删、后序保持和第二次执行终态；这五组不是实际权限错误测试 |
| 数据库失败 | 相册和用户的 BEFORE DELETE 触发器真实抛错，已提交的先前删除保持，级联与轨迹一致 |
| 通知失败 | 原真实 EventRepository/NotificationService 在同步广播边界抛错；用户已删后再次执行不补发通知 |
| 取消 | 五个目录、相册、用户阶段完成后取消，应用停止后续操作；错误任务名、队列和提前取消守卫通过 |

真实 Redis 组件测试使用完整 ServerInfo 默认配置、pgx/sqlc、真实目录适配器及 ConfigBus；独立 Node 在确认订阅后放行 Go，核验 on_user_delete 为默认 namespace 的全客户端广播、没有 owner 房间限制，回读数据库；Go 独立核验文件摘要与哨兵。没有把通知边界记录器当作真实 Redis 交付，也没有声称该组件测试已覆盖全部故障场景或完整 BullMQ 消费者。

## 目录错误、重试与取消

目录层按冻结 Node 24.22.1 的 internal/fs/rimraf Unix 实现改写，替换原先 Go RemoveAll 包装。保留初始 lstat 验证、逐节点重试、unlink 的 EISDIR/EPERM 回退、rmdir 的非空/EEXIST/EPERM 清理分支、ENOTDIR 的原错误回传，以及 ENOENT 忽略。Linux 不执行 Windows 专用的 chmod 修复。

两端以 uid 65534、network=none 在 tmpfs 实测 13 场景、26 次：普通/缺失/文件型目标、叶子/断链、父目录无权限、目录不可读、子目录锁定、仅写执行父目录、不可读文件、父路径非目录、超长标签、链接循环。错误的 errno、操作名、路径及文本逐字一致，独立文件摘要与哨兵一致。

12 组故障对照执行真实 Node fs.rm 算法，在明确 syscall 和 timer 边界注入 EBUSY/EMFILE/ENFILE/ENOTEMPTY/EPERM/EISDIR，核对各层原语次数、错误、退避参数及合成文件终态。覆盖耗尽、暂时失败、初始 lstat 不重试、scandir 错误，以及嵌套重试中子项 36 次执行。测试时钟只记录原 delay 并压缩等待，不将它描述为真实内核故障或墙钟计时验收。

上下文在每次原语和重试前检查；同层子项保留并发处理，系统调用最多四个并发。取消模型让四个已进入的 unlink 阻塞，确认方法尚未退出，释放后只删除这四个合成文件，其余 96 个保留；退避等待取消后不开始第二次尝试。无法中断已进入内核的单个调用，方法必须等其返回。

与原 Node 的首错提前回调不同，Go 在错误返回前等待所有已启动子项结束，防止释放 worker 租约后仍有文件副作用；普通失败不取消其他已启动子项。此处保留最终副作用，但错误返回时点并非原异步回调时点。真实慢盘/挂载阻塞及完整 worker 失锁场景仍待验收。

改写来源及 Node/rimraf 版权许可保存在 `server/go-api/runtime/notices/node-rimraf/`；没有修改上游许可证。worker 最终镜像打包与通知文件随镜像分发尚未执行。

## 剩余验证范围

最小测试 schema 覆盖该路径需要的关系、所有权与级联，不能替代完整生产 schema/插件/审计触发器验收。并发文件变化、完整 worker 租约/失锁、Redis 断线、容量、Windows 和官方客户端未验收。没有接管生产 backgroundTask，当前 worker 入口仍只接入已验证的 RAW 专属队列。

不更改持久化路径、storageLabel 或安装身份。历史标签、目录链接和真实挂载配置切换前仍需只读核对；不据合成夹具声明所有历史用户物理路径已兼容。

## 复现与回退

先运行 `node server/test/compatibility/run-worker-user-delete.mjs`，再运行 `node server/test/compatibility/run-worker-user-delete-transport.mjs`。文件与重试入口分别为 `run-worker-user-directory.mjs`、`run-worker-directory-retry.mjs`，也位于 `server/test/compatibility/`。均可通过 `GO` 指定工具链。使用本地冻结 r318、PostgreSQL 16、Valkey 9 及原生静态工具镜像；专属 tmpfs 与私有 loopback，无宿主端口和媒体挂载，所有目录均在容器固定合成根创建。容器和匿名卷清理已核验。

沿用 dev 697fd0e9c 与官方 v3.4.2，无上游同步。Go vet/test/build、sqlc 生成、脚本语法、任务清单与 130 迁移检查通过。无 API、数据库迁移、生产文件操作、部署、CI 修改或推送。回退新增用例/端口/SQL/适配器和测试，无需生产数据迁移。

本批计入 UserDelete 后业务实现为 15/68，backgroundTask 为 14/17；HlsSessionCleanup、MemoryGenerate、VersionCheck 及三个自定义队列仍待迁移。继续保留 TypeScript 与 server/ 当前结构，按 [退出条件](README.md#typescript-worker-退出条件)推进。
