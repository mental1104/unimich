# sqlc 编译用 schema

identity.sql 是从专用测试库 pg_dump --schema-only 结果提取的五张身份表声明，供 sqlc 类型分析，不是第二套生产迁移目录，也不包含行数据。

user_resources.sql 继续提取同一迁移结果中的 asset、asset_exif、album、album_user 和所需枚举，供真实用户统计、日历及相册软删/恢复使用；它们仍只作为编译输入。

albums.sql 从同一导出提取 album_asset、shared_link、tag、album_tag 和 partner，仅用于相册 SQL 编译，不执行建表或迁移。

首次导出来自镜像 immich-contract-api:dae0ca73 的隔离迁移结果，镜像 ID 为 sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754，源码基线 dae0ca73b；数据库镜像为 PostgreSQL 17.11，带 vchord 0.4.3 / vector 0.8.1。完整 pg_dump 保留在仓库外的本轮证据目录。

后续新增表时继续从固定迁移的独立测试库导出并核对来源，不导出真实行、角色口令或私人对象。原有 server/src/schema 与迁移历史仍是事实源；Go 启动不自动建表或修改迁移账本。

media.sql 继续从同一固定导出提取 asset_file、asset_metadata 和 fork_asset_task_status，用于普通上传事务和原 worker 任务账本的编译分析，不执行迁移。

asset_read.sql 从同一固定导出提取 sourcetype、asset_face、person、stack、tag_asset 和 fork_iphone_source_snapshot，供详情关系与原片定位查询编译。未创建新生产表或修改既有迁移。

sync.sql 补 session_sync_checkpoint、asset_audit 和 user_audit 的同源表声明，仅供 sqlc 分析；运行时使用原迁移和审计触发器，不建立另一套同步历史。

tags.sql 从同一冻结参照 schema 提取 tag_closure，仅供 sqlc 分析。Go 不创建表、外键或迁移；标签树仍使用原 schema。

shared_links.sql 从同一冻结参照 schema 提取 shared_link_asset，仅供 sqlc 分析；不由 Go 执行 DDL。

queue_progress.sql 从同一隔离迁移核对 asset_job_status 列声明，并仅声明查询需要的 smart_search.assetId 主键投影。向量列及扩展仍归原数据库/worker 所有，这些声明只供 sqlc 编译，不是完整生产表替代或迁移。
