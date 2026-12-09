# 缩略图四个业务处理器（2026-12-08）

四个原处理器已有 Go 业务主体、pgx/sqlc 存储、真实 BullMQ 生产和原生媒体工具。63 个场景分别运行一次冻结 TypeScript 原方法和一次 Go 方法，每端 63 次、合计 126 次，独立 Node 回读结果全部相符。完整消费者、角色启动与生产接管仍未启用。

| 原业务主体 | 对照场景 | 两端业务调用合计 |
| --- | ---: | ---: |
| AssetGenerateThumbnailsQueueAll | 11 | 22 |
| PersonGenerateThumbnail | 16 | 32 |
| AssetGenerateThumbnails | 26 | 52 |
| AssetEditThumbnailGeneration | 10 | 20 |
| 合计 | 63 | 126 |

机器记录与源码摘要见 [thumbnails-20261208.json](thumbnails-20261208.json)。复现入口为 `server/test/compatibility/run-worker-thumbnails-queue.mjs`、`run-worker-thumbnails-person.mjs`、`run-worker-thumbnails-asset.mjs` 和 `run-worker-thumbnails-native.mjs`，均用 Node 执行，可通过 `GO` 指定工具链。

## 保留的行为

批量流保留 force 真值、缺文件/hash/fullsize 筛选、普通与编辑分流、人物补脸及 1000 项批次。只有普通缩略图写入原阶段账本；默认单次尝试、人物 priority=1、生产失败的部分提交均保留。

人物处理保留视频使用未编辑 preview、RAW 内嵌图尺寸门槛、EXIF 方向、原裁剪外扩及边缘限制，最终输出固定 250 像素 JPEG。人物路径写入与文件生成分开，不改人脸框。

普通和编辑处理保留原 inner EXIF、hidden 检查差异、照片/视频/GIF 分流、P3/sRGB 选择、透明与渐进标志、JPEG/WebP/JXL 编码、ThumbHash、编辑裁剪/旋转/镜像及全尺寸决策。NEF 接受较小内嵌 JPEG，其他 RAW 遵守提取开关和尺寸门槛；全景复制 GPano。已有备份先选逻辑版本 snapshot，再按配方恢复到任务专属临时文件，原片保持只读。

编辑先完成实际图像，再分别提交人脸可见性和 OCR 可见性/搜索词。文件同步按 type/isEdited 匹配，独立 upsert、删除登记、生产 FileDelete，最后独立更新 hash 和编辑后宽高。无裁剪恢复原可见性；缺失 ocr_search 仍只 UPDATE，不新增搜索行。取消或故障不回滚原本已提交的前一步。

媒体工具扩展现有 `profile-image` 原生程序，复用 libvips 颜色与编码实现，不通过 Node 代理业务。解码像素使用任务专属 raw 文件共享给各输出；ExifTool 保留四标签提取顺序。视频使用原 ThumbnailConfig 的挑帧、缩放、像素格式、tonemap 选项及 niceness=10，JXL 在视频缩略图分支回退 WebP。ThumbHash 的 MIT 许可证保存在 `server/go-api/runtime/notices/worker-thumbnails/THUMBHASH-LICENSE`。

## 实际证据

- 资产/编辑的 36 个场景在当前全部 130 条原迁移初始化的 93 表上运行，二次迁移为 0，账本不变；未停用外键、原审计或其他触发器。QueueAll 和 Person 使用各自的专属投影 schema，不能据此声称它们的完整迁移消费链已验收。
- 普通、透明 PNG、P3、方向、渐进 JPEG、JXL、全尺寸、全景、真实视频/GIF、NEF 内嵌 JPEG、编辑增删、hidden、缺资产/EXIF/视频元数据均有对照。独立客户端比较实际编码字节、解码像素、ICC、尺寸、渐进标志、SQL 关系、hash 和 FileDelete 的完整 payload/选项。
- 合成 TIFF/NEF 有实际 IFD/SubIFD/JpgFromRaw 字节，真实 ExifTool 提取后渲染并写入 fullsize；另有无内嵌图回退。它们是合成格式夹具，不是实际相机 RAW 压缩显影验收。
- 备份配方恢复真实 eXIf 方向差异；snapshot 场景把 NAS 主体替换为不同像素，只允许旧 snapshot 恢复。原片、snapshot 与旧派生文件都回读校验，FileDelete 只排队，不执行媒体删除。
- 原 OCR 搜索写入、文件 upsert、hash 和宽高四类实际 SQL 故障保留原部分提交。非法媒体与坏恢复配方实际失败，任务像素与恢复目录在成功、失败路径均清理。
- 另有 47 组原生像素/ICC/编码、Go 渲染桥接与 ThumbHash 对照，原头像入口 36 组输出字节回归通过。8 组原 ThumbnailConfig 参数精确相符，覆盖 MPEG-TS、奇数尺寸、旋转、reserved、HDR 与像素格式；HDR 只对照命令，未实际验收 HDR 成片。

容器按随机所有权标签创建并回收。PG 使用 network=none，Node/Valkey 只共用其 loopback，无宿主端口、生产凭据或图库挂载。所有媒体、用户、人脸与 OCR 均为合成数据。Go 测试程序编译、相关脚本语法与格式检查通过；统一 worker check/build 由主线另行记录。

## 剩余条件与回退

完整队列消费/事件、角色配置和启动恢复、实际相机 RAW/HEIC/Live Photo 客户端行为、真实 HDR、生产规模性能尚未验收。当前扩展等待所有并行图像进程结束后才释放共享像素，与原 Promise.all 首次拒绝时刻不同；错误是否发生与 PG message 有对照，原生工具的错误包装文本不宣称与 Sharp 相同。

基线 dev `697fd0e9c`、官方 v3.4.2，无上游同步。未修改 HTTP/API、历史迁移、安装身份、CI 或生产角色，未部署、提交或推送。撤回本批新增缩略图文件、生成查询及 `profile-image/main.cpp` 的小段入口扩展即可；TypeScript 主体与现有目录保留，不涉及真实数据回退。
