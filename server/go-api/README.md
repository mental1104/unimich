# Immich Go API 分层起点

本模块用于逐步替换 TypeScript API，当前只建立包边界和目录，没有可启动的 API，也没有完成任何业务接口。数据库访问选用 pgx + sqlc，HTTP 计划采用 net/http + chi；第三方依赖在首次接入真实用例时固定版本。

模块说明见 [架构与迁移边界](../docs/go-api/architecture.md)，生产资源样本见 [2026-12-03 资源基线](../docs/go-api/resource-baseline-20261203.md)。当前模块不接入根目录构建、生产 Compose 或 CI。

## 依赖方向

```mermaid
flowchart TD
  Entry[cmd/api 进程入口] --> App[internal/app 依赖装配与生命周期]
  App --> Transport[transport HTTP / Socket.IO]
  App --> Adapters[adapters PostgreSQL / Valkey / 文件 / 队列 / 事件 / 备份]
  Transport --> Application[application 应用用例]
  Application --> Domain[domain 领域模型与不变量]
  Application --> Ports[ports 外部能力接口]
  Ports --> Domain
  Adapters --> Ports
  Adapters --> Domain
  Postgres[adapters/postgres] --> Generated[postgres/sqlcgen 生成查询]
```

箭头表示允许的源码依赖。具体适配器经构造参数注入；application 不反向导入 adapters。config 与 observability 提供进程配置和观测能力，不作为业务共享状态容器。

## 当前验证的含义

`go test ./...` 与 `go vet ./...` 只能证明现有包声明能通过检查。所有包目前只有职责注释，不代表 API、数据库查询、队列互操作或性能已通过验证。Go 最低版本声明为 1.26.0，本轮使用机器已有的 Go 1.27.4 工具链离线检查，未修改其他项目的工具链。
