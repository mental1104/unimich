# 元数据迁移：QueueAll 与原生工具基础

本批完成 `AssetExtractMetadataQueueAll` 的候选、账本和真实 BullMQ 投递主体，以及单资产提取所需的 ffprobe、原始 ExifTool 和精确 geo-tz 基础。**`AssetExtractMetadata` 单资产主体尚未完成，不能据此停用原 TypeScript 元数据消费者。** 当前没有修改运行入口、部署、CI 或生产数据。

代码基线为 `codex/feature-go-worker` / `697fd0e9c03117e46acecc98db00c0454b3728be`，沿用当前工作树已有迁移工作；本批没有合并上游。原实现来自冻结 `unimich-worker:lean-20261207-r318`，镜像 ID 为 `sha256:253a55c778013c7aaf16ad84415b6d4d4286cbef677679e7fc59bf2597ec2273`。

| 验证对象 | 场景与执行次数 | 实际证据 |
| --- | --- | --- |
| QueueAll | 18 场景；TS 每场景 2 次共 36 次，Go 同样 36 次，合计 72 次 | PG 完整阶段账本、实际 BullMQ 作业、每场景独立 Node 回读 |
| ffprobe | 20 场景；TS/Go 各 20 次，合计 40 次 | 实际 ffmpeg 生成媒体，原 MediaRepository 对照；媒体 hash 不变 |
| 原始 ExifTool | 6 场景；TS/Go 各 6 次，合计 12 次 | 实际 ExifTool 参数、原始 JSON、stderr、退出码；媒体 hash 不变 |
| 精确 geo-tz | 3,470 个坐标；Node/Go 各一次，合计 6,940 次查询 | 原冻结索引及 geobuf、多边形顶点及微扰、独立 Node 回读与数据 hash |

QueueAll 覆盖默认与 force 真值、legacy 完成、failed/skipped/completed/queued/running 状态、隐藏/锁定资产、已删除和大小写 INSV 排除、旧 waiting/failed/completed 作业、写账本错误、单作业投递错误，以及 1000/1001/2001 分批和第二批失败。真实作业保留稳定资产 ID、新 IMAGE/VIDEO 优先级与旧失败作业选项。失败时保留已提交作业，并对接受的整批账本尽力标记失败。Go 启动整批独立投递且等待它们全部结束；原 Promise.all 首次拒绝便进入失败记账，其他投递可能仍进行，因此未声称失败瞬间的时序或吞吐量一致。

ffprobe 保留原文本输出解析、流排序、封面流和未知音频排除、纵横比、旋转、AAC profile、色彩/DOVI、包时间线与 CFR 计算。20 场景来自 10 份输入各自 `countFrames=false/true`：CFR、VFR、SAR、多视频默认流、音视频、纯音频、GIF、旋转、损坏和不存在文件。

原始 ExifTool 使用原 ReadTask 参数，包括 UTF-8 Filter、MWG、numeric tags 和视频 `-ee` 参数覆盖。比较原始标签而非 exiftool-vendored 日期/GPS/时区类转换；仅归一读取造成的 FileAccessDate/FileInodeChangeDate 文件系统事实。PNG、JPEG、XMP、视频、损坏和不存在文件均实际运行。当前每次启动一个 ExifTool 进程，未做吞吐量或进程池验收。

geo-tz 按原四叉树、geobuf Polygon/MultiPolygon、外环/孔洞边界和海洋回退顺序原生查询，未用城市表或粗略地图。测试包含全球固定随机坐标、新疆重叠时区、海洋边界、极点、日期变更线、真实多边形顶点及微扰、非法坐标。数据只读并按叶节点缓存；本批不把数据复制进源码，不修改稳定工具层。

数据许可与 JS 软件许可不同：geo-tz 为 MIT，geobuf 为 ISC；底层 timezone-boundary-builder / OpenStreetMap 数据为 [ODbL 1.0](https://opendatacommons.org/licenses/odbl/1-0/)。来源、许可 URI、原软件许可证和数据 hash 见 `server/go-api/runtime/notices/worker-metadata-geotz/`。原 npm 包没有另列其 timezone-boundary-builder 发布号，不推测数据版本。后续退出 TS 镜像时，需在稳定工具层保留这两个原数据文件及来源/许可说明。

验证脚本位于 `server/test/compatibility/run-worker-metadata-{queue,probe,exif,geotz}.mjs`，报告伴随 JSON 保存源码 hash 和日志位置。测试采用无出口的专属容器；PG/Valkey 无端口映射、没有图库挂载。每次核对容器所有权再清理并验证不存在。没有读取或修改真实原片、真实备份、用户位置或生产队列。

后续仍需实现并验证：readTags 日期/GPS/时区归一化与 sidecar 合并；带属性锁的 EXIF、流、音频、关键帧和标签写入；逆地理查询；人物导入；LivePhoto、motion photo、旧 motion 删除保护；iPhone 引用原片恢复与清理；完成账本、工作流和其他事件监听者。完整运行接管与性能对比均未验证。回退本批只需不注册新处理器并保留现有 TS 消费链；测试不更改生产 schema 或数据。
