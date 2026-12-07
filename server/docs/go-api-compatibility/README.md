# Immich API 容器迁移到 Go 的验收矩阵

这份矩阵为 API 容器替换定义黑盒验收范围。冻结的 TypeScript 基线是 `dae0ca73b0a2d6310fa7005c53cac697ff73d7d0`，官方版本基线仍为 v3.4.2。Go 实现必须通过相同业务场景，保持现有 Web、官方移动端和 Remmich 依赖的协议行为。

矩阵声明完整验收范围，可执行场景正在逐批补齐，尚未开始 Go 实现。执行结果见 [实测记录](execution.md) 和 [逐合同执行状态](execution-progress.json)。已有 20 个 Hoppscotch 请求和 48 条通过断言，只涉及 14 个不同操作的部分路径，不计为完整合同验收。

## 实际范围

| 来源 | 控制器 | 方法与路径 | 说明 |
| --- | ---: | ---: | --- |
| 核心控制器注册表与现有完整 OpenAPI | 59 | 356 | 包含已隐藏的个人 Fork 控制器 |
| 锁定的 FUTO 备份依赖 | 11 | 53 | 由 `OrchestrationApiModule` 引入，未进入原来的完整 OpenAPI |
| 正常模式合计 | 70 | 409 | 每个操作恰好归属一个业务场景 |
| 维护进程的替代控制器 | 1 | 11 | 与正常模式复用路径，但实现、鉴权和部分状态码不同 |

因此需要验收 **420 个“方法＋路径＋运行模式”合同**，而不只是原文档里的 356 个操作。它们被组织到 **81 个业务场景**，当前列出 **2,469 个待实现的验收分支组**。分支组不是已执行的测试数量；例如 `invalid-input` 仍须按该操作的 DTO 展开为各个 required、枚举和数值边界输入。

另外列出 9 个跨场景门禁，包括两个 Socket.IO 入口、进程生命周期、保留 worker 的队列/数据库合同、媒体文件安全与真实客户端验收。HTTP 操作全有归属，并不能代替这些门禁。

- [按业务场景阅读全部操作](matrix.md)
- [机器可读矩阵及逐操作分支](matrix.json)
- [场景定义源](../../test/compatibility/scenarios.mjs)
- [锁定依赖的路由来源清单](../../test/compatibility/supplemental-routes.json)

## 运行当前可执行场景

隔离栈入口是 [isolated-stack.mjs](../../test/compatibility/isolated-stack.mjs)，HTTP 客户端是 [run-baseline.mjs](../../test/compatibility/run-baseline.mjs)。客户端运行在宿主的 Node 进程，通过测试容器的公开 HTTP 协议访问服务；不导入 Nest 服务或仓库生成 SDK。每个请求按矩阵路由关联到场景，保存精确状态、脱敏正文与响应头。源文件下载另外逐字节核对。

首次创建栈时必须显式指定 `CONTRACT_API_IMAGE`。工具立即解析成不可变镜像 ID；`CONTRACT_WORKER_IMAGE` 可单独指定保留的 TypeScript worker。数据库和 Valkey 默认使用 NAS 已有的镜像，也可分别通过 `CONTRACT_DB_IMAGE`、`CONTRACT_REDIS_IMAGE` 指定。`CONTRACT_SUBNET` 默认 `10.245.25.0/28`，新建第二套栈时须选择另一个未占用网段。

工具接受 `up|status|logs|down` 和仓库外的绝对私有状态目录。`up` 不发布宿主端口，不挂载任何宿主媒体目录；数据库、Valkey 和媒体文件只在该项目内部网络和专用卷中使用。`down` 保留专用卷及证据。运行器从本项目容器发现内部地址，并检查镜像 ID、项目归属、私有网络和 API 挂载，避免配置漂移后误访问生产服务。

容器就绪后，运行器接受同一个状态目录。它在空库首次注册测试管理员，之后每轮生成两个普通账号和 1970 年合成 SVG。全部业务写入经公开 API 完成；后台元数据需实际落库，下载需匹配原始内容，清理需独立确认本轮数据库行和原片都消失。任一断言或清理失败均非零退出。私有管理员凭据保存在状态目录中，不复制到仓库或 Hoppscotch。

每轮证据在状态目录的 `runs/<runId>/`，包括 `http.json`、`ledger.json`、`summary.json`、`cleanup-database.json` 和 `cleanup-files.json`。使用 [report-execution.mjs](../../test/compatibility/report-execution.mjs) 的“证据目录、输出 JSON 路径”两个参数更新执行投影。投影只会给出未执行、部分通过或部分失败，不会将部分分支升级为完整合同通过。候选实现的响应比较器仍待实现，当前不能凭同一份测试均为绿色就宣布两种实现完全等价。

当前执行器还验证 JSONL、二进制 Range/ZIP、真实视频和 HLS 解码、Socket.IO 及维护模式往返。媒体工具使用冻结 TypeScript worker 镜像的独立无网络容器，文件清理也从共享卷的 worker 侧审计，不要求 Go API 镜像安装 Node 或 FFmpeg；宿主需要 Docker 与 unzip。Socket.IO 客户端从仓库 e2e 安装依赖解析，实际工具版本写入证据。维护测试只暂停本测试项目的 worker，finally 退出维护模式并启动它；上传的 SQL 仅用于文件传输验证，不执行还原。任何内容、协议或清理断言失败都使整轮非零退出，HTTP 200 不会覆盖内容失败。

源码 HTTP 基线使用仓库标准 `server/Dockerfile` 的 `server` 构建阶段，再通过 [Dockerfile.baseline](../../test/compatibility/Dockerfile.baseline) 将完整服务端产物置入明确指定的运行时底座。这个测试镜像没有重建 Web 或插件；相关客户端和插件门禁仍需单独验证。

原文档有 28 个动态成功响应缺少静态 Schema。新增盘点的 53 个依赖操作也没有进入这份 OpenAPI，需要从锁定依赖 DTO 和实际响应补齐合同。这 81 项都不能靠“有路由”或“返回 2xx”放行。

## 如何按场景理解矩阵

每个场景包含前置夹具、顺序步骤、成功后的独立验收依据、失败边界和执行配置。矩阵中的操作表提供准确的 method/path、操作 ID、声明成功码、必测分支及控制器源码位置。`matrix.json` 还保留了请求参数、请求体引用、声明的认证方式、源码鉴权选项和响应头。

典型闭环是：

> 新建测试媒体 → 等待元数据处理 → 创建相簿 → 加入媒体 → 按相簿搜索 → 修改并回读 → 下载核对完整内容 → 移出相簿 → 删除本轮资源 → 核对数据库、文件及客户端事件。

权限、失败及并发分支插入相应步骤。例如相簿移出之后必须证明原片仍然存在；异步作业提交成功后，必须继续观察真实终态和文件产物。查询接口则使用固定正例与反例验证过滤，不断言真实图库的总数量。

| 分支组 | 展开为用例时必须核对的内容 |
| --- | --- |
| `success` | 精确状态码、字段存在性与类型、响应头、独立回读或业务产物 |
| `unauthenticated` | 缺失、无效、过期、已撤销凭据；按基线固定实际错误码和封套 |
| `authorization` | 允许角色与不允许角色；管理员、成员角色、Key 权限、锁定会话分别验证 |
| `auth-scheme-parity` | 实际支持的 Cookie、Bearer、API Key、分享身份及其配置边界 |
| `scope-isolation` | 本人、其他用户、合法分享、撤权、未知 ID；共享成功和越权拒绝均需覆盖 |
| `invalid-input` | DTO 的 required、类型、枚举、格式、上下界和批次数量；非法输入不能造成半写入 |
| `empty-bounds-pagination` | 空、单项、多页、首尾边界、游标与排序；集合无重复、无遗漏 |
| `repetition-and-readback` | 幂等或明确非幂等行为、并发、部分成功、失败后重试及持久化结果 |
| `stream-or-file` | 原片字节、派生文件解码、Range、逐帧事件、断流重连和资源释放 |
| `legacy-contract` | 旧入口、PUT/PATCH、新旧 DTO、弃用行为各自的实际合同 |

上表是通用测试维度。每个操作只分配与其输入、鉴权和返回形式相关的分支；场景中的特殊边界仍须单独实现，不能只生成一份统一的状态码断言。

## 基线与 Go 如何比较

```mermaid
flowchart LR
  F[相同种子数据与配置] --> B[TypeScript 基线的独立测试栈]
  F --> G[Go 候选的独立测试栈]
  S[同一场景客户端] --> B
  S --> G
  B --> E[状态、响应、事件与产物证据]
  G --> E
  E --> C[有限字段规范化后比较合同]
```

两套测试栈使用相同种子数据和未改动的依赖版本，但数据库、Valkey、账号和可写文件卷分别隔离。不能让两个实现先后写同一份状态再比较响应。只有在后续专门的滚动替换场景中，才验证共享既有数据库/worker 的交接行为。

正常模式默认使用 `/api` 前缀；`/.well-known/*` 和 `/custom.css` 等例外以 `server/src/app.common.ts` 的实际路由为准。运行器必须把这个规则显式编码，不能给所有路径机械地增加 `/api`。

先在当前 TypeScript 实现上捕获每个具体分支的成功与失败合同，再用完全相同的场景驱动 Go 实现。响应 Schema 只是其中一层，不能代替权限、状态迁移、事件、任务终态和文件检查。

允许规范化的字段必须逐字段登记：

- 不同数据库生成的 ID，按夹具的逻辑身份建立对应关系，再比较关系与引用；不能统一删除所有 `id` 字段。
- 上传/执行时刻等动态时间可比较合法性、先后关系和持久化结果。1970 年拍摄日期、用户设置的时间及跨日分桶必须精确保留。
- 随机搜索比较允许集合、去重、数量和权限；普通确定性搜索仍比较约定顺序。
- 原片、旁车及无变换下载核对字节/散列。重新编码的音视频比较实际解码、时间线、尺寸和容器合同，不能一律要求编码字节完全相同。
- 临时签名与一次性凭据比较有效期、使用范围、重放和撤销结果，不将秘密写入报告。

缺失字段与 null、空数组与未返回、错误状态码、Cookie 属性、SSE 与 JSONL 媒体类型等差异，不能被通用清洗规则抹掉。

## 执行环境与夹具

所有场景的默认执行目标都是隔离测试栈。现有 20 请求 smoke 的生产测试许可，不扩展为清空队列、全局配置修改、备份恢复或模块重置的生产执行许可。

| 配置 | 所需能力 |
| --- | --- |
| `isolated`、`isolated-admin` | 专属 PostgreSQL、Valkey、媒体卷及账号；管理员只管理该栈 |
| `fresh-install` | 零用户的可销毁数据库，分别捕获首次初始化与重复初始化 |
| `isolated-workers`、`isolated-queues` | 真实、未修改的 worker；可控成功/失败作业、队列及终态 |
| `isolated-library` | 专属外部库、历史根、只读输入原件、可写派生目录及持久指纹 |
| `isolated-media`、`isolated-insta360` | 小型有许可的音视频/INSV 夹具、实际解码与所需 SDK |
| `isolated-stream` | JSONL/SSE 协议客户端、慢消费者、断流与恢复工具 |
| `isolated-model`、`isolated-model-stream` | 栈外的确定性模型提供方；只固定第三方结果，不替代 API 业务逻辑 |
| `isolated-oidc`、`isolated-browser` | 正常签名与错误签名的 OIDC 提供方、真实 WebAuthn 虚拟认证器 |
| `isolated-smtp`、`isolated-external` | 本地接收端与可控外部依赖，禁止向真实收件人发送测试邮件 |
| `isolated-license` | 合法测试许可证及无效/过期反例；缺少合法许可证即阻塞该成功路径 |
| `isolated-review` | 合成审阅快照、固定 revision、Web 会话与 API Key 两种身份 |
| `isolated-maintenance`、`disposable-restore` | 完全可销毁的 API/DB/文件卷，真实维护与恢复流程 |
| `isolated-futo`、`isolated-futo-external`、`disposable-futo-debug` | 独立备份状态、restic 仓库、后端和外部接收替身；生产模式与开发模式分开 |

账号夹具至少包含匿名、owner U1、非共享用户 U2、editor、viewer、partner、管理员、受限 API Key、过期分享链接、锁定会话和维护身份。角色之间不能共用同一会话或 Key。

媒体使用合成或有许可的小样本，拍摄时间统一归置 1970 年，并保存原始 SHA-256。每次运行记录资源清单：创建响应的 ID、归属、批次、文件名、初始散列和所在测试栈。若上传返回 duplicate，该 ID 不得交给后续修改/删除。

清理按资源依赖倒序执行，并回读确认关系、资产、文件、后台终态及凭据已清理。身份、归属或文件标记不符时停止清理并保留证据。禁止按年份或广泛名称模式删除资源。备份恢复和开发重置场景直接回收整个专属测试栈，不能修改真实备份或宿主服务。

## 什么结果才允许 Go 替换通过

每个具体用例记录 `scenarioId`、`operationId`、`mode`、`variant`、实现版本、配置/夹具指纹、请求及脱敏响应、独立产物证据和运行结果。结果状态为 `planned`、`implemented`、`baseline_passed`、`candidate_passed`、`failed`、`blocked` 或 `not_applicable`，并保留原因。

替换门禁必须同时满足：

1. 409 个正常模式操作、11 个维护合同变体均有场景、可执行用例和基线证据；新增路由不能缺失归属。
2. 每个必测分支及场景特有边界均已实现。Go 在相同配置上通过比较；没有未解释的差异、失败、阻塞或跳过。
3. 功能关闭时的正确拒绝与功能开启后的成功路径分别通过。模型、SDK、许可证或恢复夹具缺失，结果是 blocked，不能算兼容。
4. 9 个跨场景门禁完成，特别是未修改 worker 的协作、Socket.IO、文件安全、进程生命周期和固定版本真实客户端。
5. 只按预先登记的字段规则规范化差异；需要改变公开合同或移除某模块时，先形成明确范围变更，再更新矩阵。当前范围排除项为空。

这意味着“所有请求都发了一次”或“全部返回 2xx”不满足门禁。当前 `fullyImplementedOperations`、`fullyBaselinedOperations` 和 `goVerifiedOperations` 均为 0，保留这一状态直到相应证据真实产生。

## 静态覆盖检查与维护

在仓库根目录运行：

```sh
# 检查场景定义、核心源码、维护源码、依赖清单和已保存矩阵是否一致；不连接服务。
node server/test/compatibility/api-matrix.mjs
# 审查过合同变化后，重新生成设计产物；这不会生成或执行功能测试。
node server/test/compatibility/api-matrix.mjs --write
```

检查器读取 TypeScript AST，包括 `@Sse`、枚举路径和真正的控制器注册数组。未知动态路径、重复路由、未分类操作、空场景、旧矩阵或依赖版本/完整性变化均使检查失败。它不启动 Nest、不连接数据库、不运行后台任务。

FUTO 路由清单来自 `@futo-org/backups-orchestrator-api@1.18.1` 的发布包，已核对归档 SHA-512 与 `pnpm-lock.yaml` 的 SRI。`extract-backup-module.mjs` 可用“解包目录＋原始 npm 归档”重新提取清单；归档不匹配锁文件时拒绝写入。这里只保存路径、DTO 名称和来源散列，不拷贝第三方实现。

本轮还对保存矩阵故意移除和重复操作，验证静态检查确实拒绝不一致产物。该检查只证明覆盖设计与来源一致，不证明任何运行时合同通过。没有部署服务、修改 API/数据库/SDK/客户端，未加入 CI 或定时任务。
