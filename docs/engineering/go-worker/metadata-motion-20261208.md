# 元数据 motion 与 LivePhoto 分支验证

原生 motion 提取与 LivePhoto CID 链接已实现，43 个隔离场景全部通过。每场景分别对 TypeScript 和 Go 连续执行两次，**每端 86 次主分支调用，合计 172 次**；递归 VIDEO 分类在原生单资产入口中实际执行。这是重分支证据，**不代表完整 `AssetExtractMetadata` 已完成或已接管运行角色**。

最终回放使用当前 TypeScript 元数据服务及其静态依赖闭包，逐文件 SHA-256 保存在伴随 JSON；冻结镜像只提供 Node、依赖包和 ExifTool。测试使用原 130 条迁移建立的专属 PostgreSQL 17 库、独立 Valkey 和合成的 1970 年媒体。Node 对每次 Go 调用独立回读资产、用量、阶段账本、相册关系、实际 BullMQ 作业、文件 SHA-256 和隐藏通知。迁移账本与合成原媒体 hash 不变，容器所有权及清理检查通过；没有访问生产图库、真实备份、账号或外部网络。

| 分支 | 已验证行为 |
| --- | --- |
| 提取来源 | Google XMP 目录与尾部视频范围、MicroVideoOffset 优先级、正 padding、零/负/越界范围；Samsung SEFT 内嵌视频；AVIF `mpvd` atom 的实际 MotionPhotoVideo 二进制读取及优先级 |
| 查重与身份 | SHA-1 按 owner/library 复用，隐藏/归档/软删行保留原规则；另一真实 PG 连接在查重后提交竞争资产，触发原唯一键并重新查重 |
| 新资产与用量 | 原 Android motion 嵌套路径、隐藏 VIDEO、sha1、日期和文件名；外部照片不增加用量，内部照片按实际视频字节增加；点文件和带目录名称按原 Node parse 命名 |
| 链接与原片保护 | 仅已有 timeline motion 被隐藏；旧用户原片的删除任务明确 `deleteOnDisk=false`，符合原编码目录字符串前缀规则时为 true；这里只投递删除任务，不消费或物理删除旧文件 |
| 文件与后续链 | 缺失派生视频真实写入；递归调用原生 AssetExtractMetadata，使 VIDEO 按原规则 force 分类投递；原默认停用 videoConversion 时同时跳过编码队列和阶段记账 |
| 显式编码启用 | 仅测试改变原静态停用策略；真实编码任务投递与生产失败账本核对，生产装配默认保持停用 |
| LivePhoto | 双向类型、owner/library/CID、无匹配、软删匹配；并发独立提交照片链接、视频隐藏和相册移除，全部完成后才发隐藏事件 |
| 失败与重入 | 实际创建/用量/链接 SQL 故障、目录创建失败、元数据/编码/旧视频删除入队失败、隐藏事件失败；比较每次调用后的部分提交及第二次恢复结果 |

motion 原有宽 catch 保持：创建、用量、链接、文件、递归或入队失败会记录错误，其他元数据处理仍可继续。没有将其改成全任务事务，也没有在失败时删除已创建资产或刚写的文件。LivePhoto 的三项更新同样没有伪造整体回滚；任一步失败会阻止之后的隐藏通知。

实际差分发现并修正了一处 Go 行为差异：原 `DISABLED_JOB_QUEUES` 包含 videoConversion，原 JobRepository 在阶段记账之前就过滤作业。Go 因此在调用编码阶段前检查角色策略，生产者也保留该停用边界。没有借迁移重新启用视频转码。

主验证入口是 `server/test/compatibility/run-worker-metadata-motion.mjs`，原服务参照与独立回读在 `worker-metadata-motion-fixture.cjs`。实际媒体构造由 `worker-metadata-motion-media.cjs` 完成；没有业务替身替代提取、查询、入队或事件处理。故障场景只在明确的生产或事件边界注入同一错误，SQL 故障使用专属库中的真实触发器。固定 UUID 只用于比较随机源消耗。

测试比较 queued/failed 时间的存在性，保留 attempts、generation、错误文字和全部业务状态；原媒体日期仍精确比较。队列默认选项、优先级、稳定 ID 与 payload 直接回读。隐藏事件经原 EventRepository/NotificationService 和本轮 loopback HTTP 边界接收器对照；现有正式 Socket.IO 传输由相邻事件报告验证，本报告不据此声称真实客户端验收。

本批未修改运行入口、共享配置、CI、Dockerfile 或容器拆分方式。完整单资产组合、iPhone 恢复 finally、EXIF 锁/标签锁以及完成事件组合另由主线验证；ExifTool 单进程启动方式的吞吐量、CPU/RSS/I/O 对比尚未执行。回退保持现有消费者，不涉及生产数据恢复。工具镜像、当前 TypeScript 源码清单、实际日志、场景清单和本路源码摘要见伴随 JSON。
