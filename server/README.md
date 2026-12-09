# Unimich 后端

`server/` 是 API 和 Go worker 共用的 Go Module，模块路径为 `github.com/mental1104/immich/server`。两个程序共用领域模型、数据库访问和基础设施实现。

| 目录或文件 | 职责 |
| --- | --- |
| `cmd/api/`、`cmd/worker/` | 两个独立程序入口 |
| `internal/` | 应用装配、业务、端口、适配器、传输、配置和日志 |
| `db/`、`sqlc.yaml` | SQL 源定义与数据库访问代码生成 |
| `runtime/` | 运行资源、冻结规则及第三方来源说明 |
| `tools/` | 构建、打包、代码生成及兼容性工具 |
| `test/compatibility/` | 跨实现兼容性检查和参照夹具 |
| `docs/` | 后端设计、迁移记录和历史验收证据 |
| `Dockerfile.api` | Go API 镜像，使用已准备的工具上下文 |
| `Dockerfile.worker` | 当前 worker 镜像，使用不可变的原运行镜像作为来源 |

TypeScript 后端的 `src/`、`bin/`、`package.json`、配置和测试暂时保留在原位置。当前 worker 镜像及历史迁移工具仍依赖它们；目录提升不代表 Go worker 已完成接管。上游 `Dockerfile`、`Dockerfile.dev` 和现有 CI 路径也保留。本轮不移除 TS 后端或改动 workflow。

## 构建入口

在仓库根目录执行：

```sh
./unimich api build
./unimich worker build
./unimich api check
```

需要满足 `go.mod` 的 Go 版本；可以用 `GO` 指定工具链。二进制输出到仓库根目录 `build/unimich-api` 和 `build/unimich-worker`。`check` 执行 vet 和测试；它不部署、启动生产任务或执行数据库迁移。

镜像构建也从根入口执行：

```sh
./unimich api image unimich-api:TAG /absolute/prepared-api-context
./unimich worker image sha256:SOURCE unimich-worker:TAG /absolute/new-worker-context
```

API 上下文须在仓库外，包含目标版本的 `binary`、Web 和各个运行工具目录。构建器会检查这些输入，使用本仓库的 `Dockerfile.api`，不修改来源上下文。worker 构建器要求完整的来源镜像 ID，并创建全新的仓库外上下文；它保留当前 worker 实现，不会自动改用 Go 二进制。

稳定的工具和依赖层排在前面；公开资源随后；Web、业务程序和二进制排在最后。构建不以提交号或当前时间修改工具层。推送和部署均不属于这些命令的行为。

## 迁移与兼容边界

原 `server/go-api/` 内容已提升到 `server/`，不保留旧目录入口。历史报告仍使用生成时的路径和摘要；查阅其中的 Go 文件时，将 `server/go-api/` 映射为 `server/`。此次路径变化不构成重新验收的证据。

HTTP 协议、数据库名、历史迁移名称和内容、存储路径、安装身份及上游版权不因目录整理而改变。实现和历史验证记录见 [Go 后端实现记录](docs/go-backend.md)。
