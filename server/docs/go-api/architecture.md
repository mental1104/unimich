# Go API 模块边界与实施顺序

本分支为 `codex/feature-go-api-foundation`，从 `dev` 的 `dae0ca73b0a2d6310fa7005c53cac697ff73d7d0` 创建，官方基线仍为 v3.4.2。只搭建 Go API 的包边界并记录生产资源样本，不替换正在运行的服务。

## 分层及责任

| 目录 | 职责 | 边界 |
| --- | --- | --- |
| `server/go-api/cmd/api` | 进程入口 | 预留目录，无可启动程序 |
| `internal/app` | 显式依赖装配、启动关闭、模式选择 | 唯一连接业务与具体适配器的组合入口 |
| `internal/config` | 环境变量解析、校验 | 无导入期连接或副作用，秘密不进入日志 |
| `internal/domain` | 业务模型和不变量 | 不依赖 HTTP、数据库、Redis 或文件系统 |
| `internal/application` | 用例、权限、事务编排与补偿 | 使用 domain 与 ports，不使用具体数据库类型 |
| `internal/ports` | 用例需要的外部能力接口 | 逐用例定义；不用通用 CRUD 接口覆盖所有业务 |
| `internal/transport/httpapi` | HTTP DTO、路由、中间件、错误与文件流 | 请求身份提取不能替代用例内资源权限检查 |
| `internal/transport/socketio` | 客户端握手、房间、撤权与重连 | 与跨进程事件适配分开验证 |
| `internal/adapters/postgres` | pgx 连接、事务、错误和领域映射 | sqlc 类型止于此层；不自动执行迁移 |
| `internal/adapters/postgres/sqlcgen` | 生成查询与数据库类型 | 当前仅预留，之后由 sqlc 生成，不手写生成产物 |
| `internal/adapters/valkey` | 缓存、临时状态及连接 | 不私自操作 BullMQ 内部键 |
| `internal/adapters/jobqueue` | BullMQ 投递与队列管理 | 兼容原 TypeScript worker 的真实任务协议 |
| `internal/adapters/events` | Redis adapter、进程间事件和确认、HLS 关联 | 匹配消息编码、顺序、超时与资源释放 |
| `internal/adapters/storage` | 文件发布、原片读取和临时资源回收 | 数据库与文件的一致性由用例协调 |
| `internal/adapters/backup` | FUTO、restic 与外部备份协议 | API/维护模块原有责任不能转嫁给普通 worker |
| `internal/observability` | 日志、指标和追踪 | 不记录凭据、私人路径或媒体内容 |
| `db/queries`、`db/schema` | sqlc 的手写 SQL 和离线编译输入 | 不建立第二套迁移历史 |

[模块 README](../../go-api/README.md) 提供依赖图。当前创建 15 个只有文档注释的 Go 包，未接入第三方依赖。后续按实际用例分别拆分领域与应用业务包，避免先生成大量无行为的控制器。

## 业务归属

| 业务模块 | 应用层责任 | 主要适配器与兼容要求 |
| --- | --- | --- |
| identity | 登录、会话、API Key、用户、权限与偏好 | PostgreSQL；保留 opaque token/hash、bcrypt、Cookie 和撤销规则 |
| assets | 上传、去重、metadata、配额、软删恢复、下载、ZIP、HLS | PostgreSQL、storage、jobqueue、events；保留原片、Range 和异步终态 |
| albums / organization | 相册、标签、叠放、关系与排序 | PostgreSQL；跨账号隔离、重复写入及批量部分失败 |
| sharing | 分享链接、密码、权限、访问范围 | PostgreSQL 与 storage；下载和媒体权限不能由 URL 存在性决定 |
| search / timeline | 过滤、时间线、分页和搜索 | PostgreSQL；先保留 SQL 语义与稳定排序 |
| sync | JSONL、checkpoint、ack、删除与重连 | PostgreSQL 与事件；账号隔离、断流和并发一致性 |
| admin / maintenance | 系统配置、任务、模式切换及数据库操作 | 所有适配器；全局写入只在隔离栈验收 |
| backup | FUTO HTTP、第二个 Socket.IO 入口和恢复 | backup 与 events；必须证明可还原，不只检查状态码 |
| fork | 既有非 AI 扩展 | 逐条映射原行为；新增 AI 接口先排除，排除清单仍待审定 |

以上为迁移责任划分，不表示已实现这些业务。此前矩阵中的 420 个方法/路径/模式合同包含尚未完成评审的分支，不能将触达全部接口写成场景验收完成。本分支不把此前其他工作区中未提交的矩阵、HLS 修复混入新提交；接入首个真实用例前须先整合经审查的测试基线和 HLS 修复。

## 技术选择与未决项

数据库确定采用 pgx + sqlc；HTTP 采用 net/http + chi 的方向。客户端协议、数据库表结构和既有迁移不变，worker 保留 TypeScript。普通会话不改成 JWT。

BullMQ 原生 Go 实现、Socket.IO Go 实现及 Redis adapter 都须先验证与当前锁定版本的互操作，再固定依赖。禁止用普通 Redis 列表或裸 WebSocket 代替现有协议，也不以 TypeScript API 代理兜底作为 Go 接口验收通过的证据。

OpenAPI 类型生成只覆盖 DTO 起点，不能代替完整的校验、默认值、序列化和错误兼容。Web 静态资源、根路径回退、分享页 OpenGraph、维护进程切换及 FUTO 都属于 API 容器替换范围。

## 实施顺序和验收

1. 整合测试基线并审定 AI 排除清单；冻结 TypeScript 镜像、worker、schema 和合成夹具。补差分比较器，保留缺失/null、数组顺序与关联关系。
2. 先验证 Go 投递一条真实任务，原 worker 完成并产生文件和事件；同时验证跨进程确认、重试和 HLS 生命周期。
3. 接入认证和只读查询，再完成上传、权限、文件及写入闭环；所有写入使用独立测试库、Valkey 和 1970 年合成媒体。
4. 完成同步、Socket.IO、视频、管理、维护和备份恢复，最终验证 Web 托管、进程退出、故障恢复及实际客户端。
5. 使用相同硬件、数据、镜像边界、并发、缓存冷热和场景分别执行 TypeScript 与 Go；记录延迟分位数、吞吐、错误、API/worker 分项 CPU 与内存、数据库/队列开销。

生产运行样本不等同于受控性能基准。生产镜像与源码提交不同，历史负载、缓存和采集中断未受控；只能用于容量观察和后续比较方法设计。上线和生产图库操作另行授权。
