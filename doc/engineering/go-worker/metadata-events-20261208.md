# 元数据完成事件

六路 `AssetMetadataExtracted` 监听已有原生 Go 组合。在当前全部 130 条迁移生成的专属数据库中，40 个场景、原服务与 Go 各 40 次调用通过。参考端从全部已注册服务反查此事件，强断言监听者名单与顺序，再由原 EventRepository 注册执行。独立 Node 客户端回读所有相关队列、阶段账本、资产身份和实际 Redis 通知。

顺序按原服务注册及稳定 priority 排序保留：TimelineDate、iPhone 引用协调、Notification、Stack、StorageTemplate、WorkflowExecution。日期发现合并为异步任务；iPhone 准入错误沿原监听器自行记录、由巡检恢复；其余错误会中断后续监听者。原模板队列默认停用时，仍投递普通缩略图。sidecar-write 跳过 Stack 和工作流，同时查询原完整通知关系并发送资产更新，不跳过日期、引用与缩略图。

一个实测发现的区别已保留：执行端 JobService 管理 RAW 阶段，但生产端 JobRepository 的阶段映射不含 RAW，因此事件入队不能额外登记 raw-pairing queued。RAW 按原资产稳定键恢复旧失败任务，已完成版本及其 payload 保持不变。

| 验证范围 | 实际覆盖 |
| --- | --- |
| 日期发现 | 启用/停用、暂停、100 项预算、元数据就绪、异步任务排空 |
| 引用准入 | 指定外部库、非删除/离线、内容指纹、未编辑预览及hash就绪、历史根或原上传凭据；普通上传缺凭据不接收 |
| 引用队列 | 60 秒 token 锁、忙锁保留、400 项预算、time/clip 版本、共享代次、completed 未命中/冲突的索引升级重放、格式能力升级、同代次/当前格式/旧 failed 保留 |
| 资产更新通知 | 原 WebsocketRepository 与实际 Socket.IO Redis adapter 对照 Go 发布端；EXIF、标签、可见未删除脸的人物版本和去重、隐藏人物、视频、空 Buffer、客户端/离线指纹优先级、通知先于后续阶段SQL失败 |
| 其他监听 | RAW及失败稳定键恢复、模板默认停用转缩略图/隔离激活、disabled工作流仍按原候选派发、source缺失/null/sidecar-write、缩略图阶段真实SQL故障 |

旧队列终态由真实 BullMQ Worker 准备，不手改 Redis 状态。引用事件只验证准入和派发，没有执行实际引用匹配/清理、媒体写入或巡检；可信上传夹具只创建准入所读的持久记录，不宣称上传恢复配方已验收。共享代次测试使用原正常数值，不涵盖人为损坏 Redis 数据后的全部 JS 类型转换。

Notification 使用单条原语义 SQL 快照，保留嵌套关系的数据库日期文本；不附加原查询未加载的 owner、stack 或任务。独立订阅者比较原 `on_asset_update` 的房间、事件与完整公开字段；Socket.IO 只绑定本轮未监听的 HTTP 对象，不开放端口。传输失败仍沿原 clientSend 的异步诊断语义，不把已提交的元数据改为失败。

原迁移账本与资产 owner、updateId、路径、校验和、日期不变。容器无出口、无宿主端口、无图库挂载，仅使用合成账号与路径；容器及匿名卷清理核验通过。复现为 `node server/test/compatibility/run-worker-metadata-events.mjs`，可用 `GO` 指定工具链；逐项回执、固定镜像和源码摘要见 [metadata-events-20261208.json](metadata-events-20261208.json)。

此项不增加 JobName 完成数，不代表单资产元数据、三个自定义队列或完整角色已通过。尚需跨进程竞争/断连恢复、监听者关闭时序、引用消费者和完整单资产组合验证。基线 dev `697fd0e9c`、官方 v3.4.2，无上游同步；未部署、改API/安装身份/历史迁移/CI、提交或推送Git、删除TypeScript或提升目录。撤回新增 `worker_metadata_events`、`worker_metadata_notification` 源码、查询、生成及验证即可，无生产数据回退。

当前源码复测：参考容器覆盖当前元数据入口、完整服务注册表及其350份静态依赖源码，镜像只提供第三方依赖和工具。40场景、80次调用再次通过，六监听者名单与顺序从当前注册表反查；共享fixture提取及发布端变更后的36份直接来源摘要已更新，当前参考闭包与新日志摘要另存JSON。此复测仍不代表完整worker或日期冻结消费者验收。
