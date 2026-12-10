# 完整性检查十个业务处理器

原 `integrityCheck` 的十个处理器已有原生 Go 主体、pgx/sqlc、文件操作和 BullMQ 生产端。当前全部 130 条迁移初始化的独立数据库中，61 个场景、TypeScript 与 Go 各 122 次调用，共 244 次对照通过。每个场景各执行两次重入，独立 Node 客户端逐步回读报告、资产、派生行、checkpoint、真实文件与 Socket.IO Redis 消息；预期失败及其部分提交状态同样参与比较。

| 原 JobName | 对照场景 |
| --- | ---: |
| IntegrityUntrackedFilesQueueAll | 6 |
| IntegrityUntrackedFiles | 6 |
| IntegrityUntrackedRefresh | 3 |
| IntegrityMissingFilesQueueAll | 4 |
| IntegrityMissingFiles | 4 |
| IntegrityMissingFilesRefresh | 3 |
| IntegrityChecksumFiles | 19 |
| IntegrityChecksumFilesRefresh | 3 |
| IntegrityDeleteReportType | 8 |
| IntegrityDeleteReports | 5 |
| 合计 | 61 |

验证入口反查原服务全部 `OnJob` 装饰器，断言这十个名字、方法和队列均被覆盖；另从全部注册服务反查 `AssetTrashAll`，确认唯一监听者是 NotificationService。测试使用原 WebsocketRepository 和实际 Socket.IO Redis adapter，与 Go 发布端的空用户房间 `on_asset_trash` 消息逐项比较，不把它改成广播或省略。

未跟踪路径按原文、NFC、NFD 查询引用，最终以 NFC 比较、原文去重，人物缩略图也参与。批量未跟踪检查先安排旧报告刷新，再扫描 encoded-video、library、upload 和 thumbs；扫描只接受原支持的图像/视频后缀，排除隐藏、旁车及不跟随的子链接。所有支持后缀、大小写、Unicode、隐藏与链接都有实际文件对照。原空路径数组会生成 `IN ()` 并返回 PG 42601，本实现保留这一失败，未借 `ANY` 空数组把它改为成功。

缺失检查默认扫描未删除原片与全部派生行，只有 refreshOnly 才先扫描旧报告。原 stat 把目录视为存在、任意错误视为缺失；先删除已恢复报告，再独立 upsert 缺失报告，保持原先的失败提交边界。报告冲突仅替换 assetId/fileAssetId，保留原 id 和创建时间。

checksum 保留原 SHA-1，与资产存储的 checksumAlgorithm 无关；分母包含外部及软删除资产，候选只含内部未删资产。限时按毫秒、比例按严格 `>` 在完成一项后判断，checkpoint 读取为包含式 `>=`，全扫完成写 `{}`。原非 ENOENT 流错误仍使用部分 digest 的刷新规则、报告删除 SQL 失败转入校验报告的 catch 边界，以及 ENOENT 删除报告失败继续抛错，均有对照。部分读取后 EIO 是明确的边界注入，读取的前缀来自真实合成文件；目录 EISDIR、缺文件与其余 hash 均使用实际文件系统。

报告删除按资产、派生、无引用路径三组依次独立提交。双引用报告仍进入两组；资产仅进入回收站，通知后才删报告；派生分支只删数据库行，让原外键级联报告，物理文件保留。路径分支先重查全部引用，再 unlink 无引用路径，目录和缺文件删除错误沿原规则吞掉。测试核验了新引用路径和原片不被删、符号链接不影响目标、派生行删除不物理删文件及两次通知的完整内容。

四类报告生产各有 10001 行，实际目录扫描也有 10001 个媒体文件，独立断言 10000+1 分批、候选不漏不重、第二批派发失败后前批保留。另有十一处实际 SQL 触发器故障。比较器保留批次及重数，只规范单批 walk 路径顺序；原 fast-glob 没有定义跨目录完成的瞬时顺序，本轮不宣称该顺序或并发吞吐一致。新报告的数据库生成 UUID 按真实 path/type 对齐，唯一性、格式、引用和报告数量另行核验，固定夹具 ID 不归一化。

所有原片字节与哨兵保持不变，只有删除场景的合成无引用文件或链接被 unlink。PG 保持 origin 复制角色，原迁移、外键和业务触发器未关闭，二次迁移为零、迁移账本不变。容器使用随机所有权标签，PG 无网络出口，其余进程仅共用 loopback；无宿主端口或图库挂载。容器和匿名卷清理已核验。相关 Go 包编译、脚本语法及 diff 检查通过；统一 worker check/build 由主线记录。

复现：`node server/test/compatibility/run-worker-integrity.mjs`，可用 `GO` 指定工具链。固定镜像、逐场景回执及源码摘要见 [integrity-20261208.json](integrity-20261208.json)。基线 dev `697fd0e9c`、官方 v3.4.2，无上游同步。没有生产访问或部署、API/安装身份变化、历史迁移或 CI 修改、Git 提交或推送；TS 和 server 目录保留。

完整消费者、原 cron/本地扫描锁/配置生命周期、进程中断恢复、权限组合、真实客户端及生产规模 I/O 尚未验收。未据十个主体通过就开启完整 worker。回退为撤回新增 `worker_integrity` 源码、查询/生成、验证与报告，无生产数据恢复事项。
