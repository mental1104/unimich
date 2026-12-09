# 历史数据库兼容资料

这里仅保留已发布迁移、schema 声明及一次性数据库维护所需的最小源码，不包含 HTTP 服务、后台消费者或 Nest 应用。133 份历史迁移的名称和字节保持不变；归档前来源与摘要见 `SOURCE.json`。

Go API 与 Go worker 是产品运行入口。历史数据库维护工具需要显式打包并执行，不能作为旧 TypeScript 后端启动。它仍使用 Node 和原 SQL 工具，目的是保留历史迁移与恢复语义；本次接管现有数据库不调用它，也不自动执行 DDL。

在仓库根目录运行 `node server/tools/package-worker-database-migrations.mjs server /absolute/new-output` 打包；运行 `node docker/verify-fork-migrations.mjs <baseline>` 对照归档前后的迁移内容。不要重写已发布迁移。
