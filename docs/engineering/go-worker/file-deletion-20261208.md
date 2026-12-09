# 文件删除业务迁移（2026-12-08）

FileDelete 已有 Go 应用用例和 Unix 文件适配器。冻结 r318 原服务与 Go 的真实文件差分通过 25 个场景、50 次执行；另有原版 BullMQ 入队、Go 消费、独立 Node 核验的 3 个真实任务通过。业务实现累计 13/68，backgroundTask 为 12/17；该队列仍未补齐，不能投入生产消费。

## 行为与证据

保留原 StorageService 的逐项执行、空值跳过和普通文件错误后继续处理。缺失文件只诊断；权限错误、目录、非法路径及参数错误不使整个 FileDelete 失败。Go 上下文取消或截止超时会阻止后续删除。

| 场景 | 实际核验 |
| --- | --- |
| 常规与重复 | 绝对/相对路径、重复文件、缺失文件/父目录、两次执行及保留文件摘要 |
| 输入形态 | 空数组、falsy 项、truthy 非字符串、字符串迭代、Unicode 码点及缺失/null/对象字段 |
| 文件类型 | 空/非空目录拒删；叶子、断开的及父目录软链接；软链接后接 `..` 的内核解析 |
| 权限与错误 | 非 root 用户真实触发父目录权限拒绝、ENOTDIR、超长名、NUL；目录可写可执行但不可读、文件自身不可读仍可 unlink |
| 应用编排 | 文件错误后继续、取消/截止后停止、错误队列/任务名和提前取消守卫 |
| 实际队列 | 原 BullMQ 6.4 投递 3 次任务，Go 原生消费者执行；Node 核验 completed、attemptsMade=1、returnvalue=null、原 payload；Go 核验目标已删、哨兵与目录保留 |

两端文件差分均以 uid 65534 运行，使用容器 tmpfs，不挂载宿主媒体。冻结镜像部分编译目录为 root:0700，仅在本轮容器 COW 层调整读取权限，代码字节和镜像不变。NAS archive 接口不能回读此次 tmpfs，原版 JSON 改由存活容器显式读取后保存。结果及源码摘要见 [file-deletion-20261208.json](file-deletion-20261208.json)。

适配器使用精确 `unlink`，不扫描或递归删除目录，不用会删除空目录的 `os.Remove`。保留外部库、相对路径及软链接的原内核语义；只供可信内部任务使用，没有新增 HTTP 入口，生产权限仍依赖原挂载与容器用户。人物清理继续使用独立 owner 能力根限制，共用错误格式化移至文件帮助层后，16 场景、32 次人物差分复测通过。

## 复现与限制

在根目录运行 `node server/test/compatibility/run-worker-file-delete.mjs` 与 `node server/test/compatibility/run-worker-file-delete-queue.mjs`，可用 `GO` 指定工具链。前者使用无网络容器；后者使用无宿主端口的专属 loopback 栈及临时 Valkey。容器和匿名卷清理已核验。Go vet/test、worker build、脚本语法、任务清单与 130 项迁移保留检查通过。

真实队列测试没有装配完整 JobService 事件/账本、cron 或生产 backgroundTask，也没有将 AssetDelete 数据库删除、后续派发和 FileDelete 物理操作串为完整进程测试；这些组件证据不能合称端到端验收。真实挂载/权限、完整生产 schema、故障恢复容量、Windows 和官方客户端未验收。没有生产图库操作、部署、API/数据库迁移/安装身份变更、CI 修改或推送。

仍保留 TypeScript 及当前 server/ 结构，按 [退出条件](README.md#typescript-worker-退出条件)推进。回退本批应用、端口、Unix 文件适配器与测试，并把共用错误帮助代码放回人物适配器即可，不涉及生产数据迁移。
