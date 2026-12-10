# iPhone ReferenceService 实现交接

原 `server/src/services/iphone-backup-reference.service.ts` 的评估、发布、清理和恢复主体已迁移到 Go，并提供独立 PostgreSQL 与安全文件适配。按用户“先改完代码、验收后置”的要求，本批完成源码实现与必要编译，没有启动新的完整差分回放。

## 已实现

- `Assess` / `AssessAsset`：每次读取实际库归属与 canonical 根；只评估历史暂存或具有可信 upload_origin 的常规上传。候选依次使用真实编码指纹索引、±2 秒/64 条时间候选、已有 CLIP/12 条只读回退；命中后停止后续查询。保留 stack、Sidecar、未支持格式和真实读取错误的原分类。
- `Prepare`：严格图像与元数据证据在发布锁外读取；851 事务内先锁物理源 B，再锁逻辑版本 A，复核归属/状态/路径并按纳秒签名和完整 SHA1 有界重读。验证恢复配方可以逐字节重建上传版本，先保护独立 pin，再建立 stack 和切换引用。保留原逻辑 ID、客户端 checksum、LivePhoto 关联及重入保护。
- `Cleanup`：必须有同用户且未重置的手机会话，AssetV2 与 SyncCompleteV1 均达到版本更新时间，并确认同步 UUID。重新从精确 pin 完整恢复手机版本、比较仍存在的 stage、检查任何路径使用者，再清理精确 stage；冗余自有 pin 还需可信上传证明及全部恢复使用者检查。没有目录扫描清理或 NAS 原片删除入口。
- `Restore`：从 pin（旧引用无 pin 时才回退原登记源）完整恢复上传字节，以独占临时文件和无覆盖链接发布；已有目标必须字节相同。重新固定版本 A 自有 pin 后才撤销引用并更新已有 Exif 文件大小，不覆盖 NAS 源。
- 纯 snapshot Create/Read：私有 canonical 根、0700 子目录、0600 文件、完整 checksum 和严格身份路径；先验证已有 pin，NAS 源后来消失也可复用。新副本尝试 COW、失败退回独立复制，禁止以 NAS 原片硬链接充当备份。

所有 bytea 存在性判断保留 NULL 与空 Buffer 的区别。手机确认时间及时间候选沿用原 JS Date 毫秒精度。实际 fs/close 错误继续阻止提交；单文件删除使用严格 unlink，不使用可删除空目录的 `os.Remove` 行为。

## 接口与文件

入口为 `application.NewWorkerIphoneReferenceService(store, files, reader, configProvider)`，返回服务与构造错误。配置提供者必须保留既有备份环境校验，返回 LibraryID、Root、HistoricalRoot、SnapshotRoot。

- PostgreSQL：`postgres.NewWorkerIphoneReferenceServiceStore(pool)`，25 条独占 sqlc 查询。事务回调只使用当前连接，851 锁、B→A 行锁、pin 记录与引用切换在同一事务内。
- 文件：`storage.WorkerIphoneReferenceServiceFiles{}`，无自有长期资源，不需 Close；snapshot 能力供 SourceRefresh 共用。
- Reader：复用 OCR 路提供的 `ports.WorkerIphoneReferenceImageReader` 与双源恢复配方，未另造简化图像匹配器。
- 叶子资产投影命名为 `WorkerIphoneReferenceServiceAsset`，与协调器的最小 `WorkerIphoneReferenceAsset` 分开，公开 Plan/Assessment/Identity 和服务方法保持约定。

本批独占文件及摘要见相邻 JSON。没有改共享 runtime、go.mod、CI、历史迁移、README 或 change.log，没有生产访问或部署。

## 已验证与后置事项

本路 Go 已 gofmt；root 已统一完成 sqlc generate；最终 application、storage、postgres 三包执行 `go test -run '^$'` 通过，仅证明当前源码可编译。

真实 PostgreSQL/ExifTool/文件差分、手机确认后的清理重入、文件替换与权限/I/O 故障、并发发布、删除或 fsync 后数据库回滚、JPEG/PNG/HEIC 全格式恢复、完整队列消费与重启组合均后置。现阶段不宣称这些业务验收通过，也不将编译通过算作生产接管完成。
