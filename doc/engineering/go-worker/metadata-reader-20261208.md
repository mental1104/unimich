# 元数据读取与日期归一化阶段验证

原生读取链已完成工具读取、业务日期/GPS归一化和 `getExifTags` 合并。**这份报告不代表 `AssetExtractMetadata` 单资产任务完成或运行接管。** 数据库写回、人物、motion、LivePhoto、引用恢复及完成事件的组合验证另行记录。

参照是本地冻结 `unimich-worker:lean-20261207-r318`，镜像 ID `sha256:253a55c778013c7aaf16ad84415b6d4d4286cbef677679e7fc59bf2597ec2273`，ExifTool 13.59.3、exiftool-vendored 39.0.1、geo-tz 8.1.10。没有调用 TypeScript 业务代理，没有添加 Go 模块依赖；原工具和地理数据仍由现有 worker 镜像提供。

| 验证 | 范围 | 实际次数 |
| --- | --- | --- |
| 原始 ExifTool 协议 | 原 ReadTask 参数、原始 JSON、stderr、退出码；PNG/JPEG/XMP/MP4/损坏/缺失文件 | 6 场景，TS/Go 各 6 次 |
| 业务日期/GPS投影 | 5 个真实 ExifTool 输入，加 49 个原 ReadTask 解析边界 | 54 场景，Node/Go 各 54 次 |
| 三路读取合并 | 原片、首个未编辑侧车、ffprobe；真实原 `getExifTags` 方法 | 15 场景，TS/Go 各 15 次 |
| ffprobe | CFR/VFR、SAR、主流选择、音频、GIF、旋转、损坏/缺失、包与关键帧 | 20 场景，TS/Go 各 20 次 |
| 精确 geo-tz | 全球点、重叠时区、海洋/极点、真实多边形顶点和微扰、非法输入 | 3,470 个坐标，Node/Go 各查询一次 |

日期/GPS 对照覆盖显式时区优先级、Nikon 夏令时调整、视频默认 UTC 后转换到地理时区、忽略零坐标、范围与引用校验、符号修复、UTC/TimeStamp 偏差推断、时区重叠、英文日期、缺失秒、微秒截为毫秒，以及 DST 不存在和重复的本地时刻、BOM 空白和错误星期。Go 使用与原 Luxon 相同的偏移校验步骤，避免直接依赖 `time.Date` 的不同选区结果。还核对了原 UTF-8 信封修复、无效字节树、嵌套 nullish 标签和 BinaryField 的业务投影。

合并对照覆盖侧车拍摄日期清除原片日期及推断时区、无日期侧车、编辑侧车排除、多个侧车优先级、缺失/损坏侧车、HEIF 缺失 Rotation 时丢弃 Orientation、视频/GIF 探测、损坏/缺失图像及视频。ExifTool 真正读取异常沿原仓库降为空标签；有效 JSON 中的 Error/Warning 保留。ffprobe 错误继续向上返回，错误和警告数组也纳入实际合并对照。只对业务实际使用的完整拍摄日期和标签投影作一致性结论，没有声称所有非业务标签的 exiftool-vendored 类表示均已复刻。

每个入口均在无出口、无图库挂载的专属容器里运行，Node 再独立回读 Go 输出。合成媒体与地理数据的 SHA-256 在运行前后相同，容器清理核验通过。原始工具协议仅去掉读取引起的 FileAccessDate/FileInodeChangeDate 变化，业务字段不据此忽略差异。

geo-tz 保留原数据、四叉树、geobuf、多边形外环/孔洞边界和海洋回退，未替换成近似城市表。26,540,583 字节边界数据 SHA-256 为 `f9a59c9aec9c2470f4e72a1625298bfe347115c3637daca00d8e3bf47e6fb3f7`，886,116 字节索引为 `9ef48a399c4b0d1394e6c90065673d697a1ee7b91288373b68acae488e7149da`。数据未复制进源码，构造函数接收两个原数据路径；后续稳定工具层打包需保留它们。geo-tz 软件许可为 MIT、geobuf 为 ISC，地理数据独立采用 [ODbL 1.0](https://opendatacommons.org/licenses/odbl/1-0/)，来源和原许可证见 `server/go-api/runtime/notices/worker-metadata-geotz/`。

入口为 `server/test/compatibility/run-worker-metadata-{exif,dates,reader,probe,geotz}.mjs`。伴随 JSON 保存本阶段相关源码 SHA-256 和日志路径。当前 ExifTool 每次读取启动一个进程，geo-tz 按叶节点缓存；吞吐量、CPU、RSS 和 I/O 的同条件性能对比尚未执行，因此没有性能兼容结论。主任务未接入运行入口，回退本阶段只需继续使用既有消费者，不涉及生产数据库或原片恢复。
