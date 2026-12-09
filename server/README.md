# Unimich 后端

`server/` 是 Go API 与 Go worker 共用的 Go Module。产品运行不再启动 Nest 或 TypeScript 后台。

| 目录 | 职责 |
| --- | --- |
| `cmd/api/`、`cmd/worker/` | 独立的 Go 程序入口 |
| `internal/` | 应用装配、业务、端口、适配器、传输、配置及日志 |
| `db/queries/`、`db/schema/` | SQL 源定义 |
| `db/history/` | 不可变历史迁移、schema 兼容声明及一次性维护资料 |
| `runtime/`、`resources/` | 公开运行资源、来源与许可证 |
| `tools/` | 构建、打包、生成及兼容性工具 |
| `test/compatibility/` | 独立客户端和冻结版本对照夹具 |

从仓库根目录执行 `./unimich api build`、`./unimich worker build` 或 `./unimich api check`，可用 `GO` 指定工具链；二进制输出到 `build/`。worker 默认接管完整角色，原来停用的三个队列继续停用；`UNIMICH_WORKER_QUEUES=nikonPairing` 仅用于 RAW 隔离验证。

镜像使用仓库外的公开工具上下文：`./unimich api image unimich-api:TAG /absolute/api-context` 和 `./unimich worker image unimich-worker:TAG /absolute/worker-context`。worker 上下文通过 `server/tools/prepare-go-worker.mjs` 准备，输入为冻结来源镜像、已验证工具上下文、原生像素工具、ICU 排序工具及全新外部输出目录。媒体工具、PG 工具和库排在前面，公开地理/时区/插件资源其次，业务二进制最后。构建与部署分开执行。

本次运行入口用于接管已经初始化的安装：保持 API、队列、数据库身份与媒体路径，不自动升级扩展、执行历史迁移或重建向量索引。媒体位置不一致直接拒绝启动。历史迁移/恢复仍由独立维护工具保留兼容语义，见 `db/history/README.md`；不把它视为运行中的 TypeScript 后端。

`test/compatibility/reference/` 中的旧监督器仅供冻结镜像的隔离对照；不会进入 Go worker 镜像。历史报告使用当时路径和实现，不代表当前验收结论。现有 GitHub workflow 的发布门禁另行维护，本次没有改动 workflow。
