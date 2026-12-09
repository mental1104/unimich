# Storage 与 Library 启动生命周期交接

已实现独立 Go 入口，未修改共享 app/RunWorker/config、默认队列开关或生产部署。按用户要求，本批只做必要编译，完整业务验收后置。

## Storage AppBootstrap

装配 `application.NewWorkerStorageBootstrap(postgres.NewWorkerStorageBootstrapStore(pool), storage.WorkerStorageBootstrapFiles{}, application.WorkerStorageBootstrapEnvironment(), clock)`，调用 `Bootstrap(ctx)` 得到实际媒体根。应在构造其它媒体路径组件前执行，并使用返回根；不能用共享 Config 的默认 `/data` 代替原始环境是否显式设置的信息。

保留 `/data` 与 `/usr/src/app/upload` 唯一命中检测及旧回退、300 会话锁、六类文件夹的 `.immich` 标记、`system-flags.mountChecks`、wx 初建/EEXIST 重入、r+ 不截断覆盖、忽略挂载错误开关。标记名不随品牌更名。拒绝 marker 自身的符号链接和非普通文件，避免异常标记把检测写入引向真实资产。

700 会话锁中保留原 `MediaLocation` 和 asset_file 无排序前三条样本协议。只有存在样本、推定旧根与当前根不同，且首样本以旧根开头时，才执行自动路径迁移；不一致直接阻止启动。未保存旧根但显式设置媒体环境时，旧根采用当前根；否则按样本 `upload/` 前缀选择旧根。

迁移在单一事务无 WHERE 更新 asset.originalPath、asset_file.path、person.thumbnailPath、user.profileImagePath，保留原全行触发器/updateId 副作用；只改数据库路径，不移动或删除磁盘文件。迁移提交之后才单独保存 MediaLocation，仍处于700锁保护下。忽略挂载错误不忽略路径迁移错误。

## Library 配置生命周期

装配 `application.NewWorkerLibraryLifecycle(body, postgres.NewWorkerLibraryLifecycleStore(pool), storage.WorkerLibraryWatchFiles{Matcher: matcher}, schedule.NewWorkerLibraryLifecycleCron(clock), libraryJobs, application.WorkerLibraryLifecycleEnvironment())`。

接口为 Initialize(ctx,snapshot)、Update(ctx,snapshot)、Refresh(ctx)、Close()，snapshot 使用当前完整系统配置。Initialize 对应 ConfigInit，一次 try 1337 领导锁；只有领导者创建 LibraryScan cron 与监听，跟随者不轮询抢锁。Update 先更新 cron，只在有效普通 watch 开关变化时重建监听；没有新加 LibraryCreate/Update/Delete 事件行为。

保留 manual 模式停用普通 watch/定时扫描、目录 roots 的 all/JSON/legacy 配置、去重与去嵌套、唯一所属库校验、SHA256 journal 命名、非 manual 根启动核对，以及普通模式下保留此前目录根以消费旧任务的语义。复用已有真实 inode watcher 与 Library 生产者。

生命周期拥有 cron、watch 句柄与1337会话，Close 先取消自有后台上下文，再排空定时器/监听并释放领导锁；不关闭借用的 body、jobs、matcher 或 pool。配置与重建串行，关闭后不会接受新配置注册。

## 验证边界

本批 Go 已 gofmt；root 统一 sqlc 生成成功；application、storage、postgres、schedule 四包 `go test -run '^$'` 通过。没有执行真实挂载、四表迁移或完整 Library 角色差分；历史6项 watcher 原语对照不能替代本批领导锁/cron/配置关闭组合验收。相关故障与多实例验证后置。
