# 拍摄分析旁路

`metadata-extraction` 成功提交后，`capture-analysis` 使用合并旁车前的原片白名单快照。元数据完成和入队通常在同一事务，入队使用保存点和短锁超时。派发失败由周期对账修复。主流程不等待分析、预览和直方图。历史任务用只读 ExifTool 读取当前原片，手机引用与内容版本先通过现有校验和恢复逻辑。无可信标签时记录一次已完成的空结果，读取错误单独退避重试。

`thumbnail-generation` 生成未编辑预览时复用缩小前已转换色彩空间的像素，在派生成果保存后向 `capture-histogram` 交接计数。历史回填只读已有未编辑预览。统计区分原图、内嵌图与预览。亮度和三个颜色通道均为 256 个整型计数。运维重跑直方图会按历史预览口径计算，通常用 missing 或 failed 即可。

每次领取在 PostgreSQL 内使用 SKIP LOCKED 和三分钟租约。任务状态同步到 `fork_asset_task_status`，每张照片每个节点一行。普通失败最多执行三次，退避 30 秒和 5 分钟。任务终态释放二进制快照。写回先锁当前原片，核对摘要、外部路径、修改时间、代次和本次租约，再在同一事务内更新任务和结果。换片后详情查询也会排除旧版本。所有拍摄结果存入专用列，区域表按用途和序号存多行，直方图使用固定长度校验和总和校验。业务筛选须复用已有的资产与 EXIF 读权限。

## 通用字段与手机、无人机和运动相机

未登记机型同样执行标准字段提取。按实际标签选择厂商规则，型号名不代表该文件保留了拍摄信息。直方图属于独立的图像任务。即使电邮、聊天或编辑软件导出的图片只留下型号，也可以计算直方图。

- 按 [ExifTool 的 EXIF 定义](https://github.com/exiftool/exiftool/blob/master/lib/Image/ExifTool/Exif.pm) 优先读 `SubjectArea`。缺失或无效时，`SubjectLocation` 仅接受两项坐标且必须落在原始 EXIF 画幅内。两者都标记为 `subject`。不从导出文件尺寸、人脸框、拍摄距离或裁切后的预览猜测原始坐标。
- 厂商距离优先。有限、正值的标准 `SubjectDistance` 可回退到既有 `focus_distance_m` 列，Web 用中性的“距离”展示。标准字段描述拍摄主体距离，不能据此推断已经合焦。该列没有单独的来源列，做跨厂商分析时应视为相机报告的距离。粗略远近分类、0、无穷大和未知值均不换算为米。
- Apple 保留色温、稳定状态、置信度和距离范围。DJI 读取 `XMP-drone-dji:WhiteBalanceCCT`。Insta360 和其他设备按标准白平衡、测光、补偿等字段回退。没有明示单位的深度值、镜头档位、原始白平衡系数和未知编号均不折算成位置或色温。
- 无分组的 Auto / Manual 在没有厂商白平衡相关标签时按标准 EXIF 记录来源。短期快照只在白名单末尾追加字段，旧快照可继续读取。通用版本仍为 1。需对已有同版本资产补读新增标准字段时，先核对厂商、型号和范围，再使用定向 `all`。

## Nikon Z 原片

Z 6II（`NIKON Z 6_2`）和 Z 5（`NIKON Z 5`）登记为版本 3。两者使用 `AFInfo2Version=0301`，Z5 II 保持原有 0402 布局和版本。按 [Nikon AFInfo2 定义](https://github.com/exiftool/exiftool/blob/master/lib/Image/ExifTool/Nikon.pm) 和机型共同选择区域提取器。

- 有坐标时写入未旋转参考宽高、中心和矩形大小，Web 默认显示绿色框。0301 不依据矩形或点号判定合焦状态。自动区域的人物、动物模式分别记录为 `auto_people`、`auto_animal`。
- 明确无坐标时，0301 只接受 `FocusPointSchema=81-point` 的 A1 至 I9。0402 使用 A1 至 M23。点号按顺序存储，重复或越界即整组放弃。库内不写估算像素。
- Web 按 [Z 6II 与 Z 6 的机型映射](https://github.com/FocusPointsLrC/Focus-Points/blob/a7e3858023a98be05d77a34a2a73b176214ca152/focuspoints.lrplugin/NikonDuplicates.lua) 和 [机型标定表](https://github.com/FocusPointsLrC/Focus-Points/tree/a7e3858023a98be05d77a34a2a73b176214ca152/focuspoints.lrplugin/focus_points/nikon) 分别核验两组 81 个中心。Z 6II 在 6048 × 4024 画幅以 E5 为中心，横纵间隔为 536、356 像素。Z 5 在 6016 × 4016 画幅为 532、354 像素。只有匹配布局、自动区域模式和画幅时才叠加黄色估算点，方向只变换一次。裁切或来源不明时保留编号。

## Canon EOS 原片

Canon EOS 200D II 和 Canon EOS M6 Mark II 的机型版本为 2，EOS 7D Mark II 为 3。三款机型沿用同一组 Go 字段提取器和现有区域表。只对具备完整机型、有效索引与参考画幅的记录绘制矩形。7D Mark II 仅在 NumAFPoints、ValidAFPoints 均为 65 时启用合焦、矩形和镜头距离范围，避免在丢失 AFInfo 的转存版本上显示不可靠的距离。Single-point AF 复用单点模式。

- 读取 [Canon AFInfo 的坐标约定](https://github.com/exiftool/exiftool/blob/master/lib/Image/ExifTool/Canon.pm#L7243-L7249) 和 [区域数组及点位定义](https://github.com/exiftool/exiftool/blob/master/lib/Image/ExifTool/Canon.pm#L7346-L7394)。以 AFImageWidth、AFImageHeight 的中心为原点，横向加 X、纵向减 Y 得到未旋转画幅上的中心。裁切后的 JPEG 使用自身参考画幅，查看器只应用一次 EXIF 方向。
- NumAFPoints 表示四个坐标和尺寸数组的长度，ValidAFPoints 表示可用点数。AFPointsInFocus 使用从零开始的索引，数字 0 必须保留。AFPointsSelected 可能覆盖所有候选区域，不能据此推断合焦。缺失记录不推断失焦。
- 每个有效合焦框各写一条 `af_box`，按列表顺序分配从 1 开始的 ordinal。矩形须将 point_code 留空，这一列仅用于缺少坐标的 `af_point`。Web 默认同时显示所有合焦框，多框放大按整组范围计算。
- FocusDistanceLower、FocusDistanceUpper 独立记录有限、正数的近限和远限。远限为 inf 时只展示近限。保留 Live View 的对焦模式分类，兼容防抖开关和 Evaluative 测光写法。

同一文件的不同版本可能拥有不同的元数据。补提按资产版本执行，统计原文件覆盖率时须明确去重口径。切换 Worker 后按机型分别执行下方的 outdated 补提，先确认旧 Worker 已停止消费。只更新 `capture-analysis`，不需要重建图像和直方图。

## Sony 原片

通用提取版本保持为 1，SONY 的 ILCE-7M5 和 ILCE-7M4 单独登记为版本 2。增量任务的目标版本是下限，结果的 `extractor_version` 取该机型的实际版本。ILCE-7M5 已用 ARW 和同次拍摄的 JPEG 比对。ILCE-7M4 的区域解析使用相同字段约定，目前只有合成用例，缺少保留这些厂商标签的真机样片。

| 详情字段 | 来源与取值 |
| --- | --- |
| 对焦区域 | `FocusLocation` 依次给出参考宽高与中心坐标。主值不可用时尝试 `FocusLocation2`。按 [ExifTool 的 Sony 标签定义](https://github.com/exiftool/exiftool/blob/master/lib/Image/ExifTool/Sony.pm#L1698-L1707) 配合 `FocusFrameSize` 生成一个 `af_box`。手动对焦、缺少有效宽高或中心越界时不绘制。 |
| 对焦状态 | `FocusMode`、`AFAreaMode` 分别记录对焦和跟踪模式，后者缺失或不识别时读取 `AFAreaModeSetting`。框和眼部跟踪都不能证明合焦。正数 `Composite:FocusDistance2` 仅作估算距离。 |
| 白平衡 | 优先使用 Sony 模式，只有手动色温模式才读取 `ColorTemperature` 设置值。微调先读 `WBShiftAB_GM_Precise`，再尝试 `WBShiftAB_GM`，以 `sony_ab_gm` 保存两轴，保留零值和符号。 |
| 其他设置 | 自动 ISO 使用 `ISOSetting`，防抖取自 `ImageStabilization`，图像风格取自 `CreativeStyle`。 |

Sony ARW 的 `DefaultCropSize` 与 EXIF 成像宽高一致且未越出原始画幅时，元数据节点使用该裁幅。缩略图节点优先提取相机内嵌画面，复用现有全尺寸 JPEG 及预览生成逻辑。此时直方图来源为 `embedded`，仅反映画面渲染后的分布。补提拍摄参数不会重算资产尺寸，旧 ARW 如有尺寸或预览问题，需对相关文件刷新元数据和缩略图。

## 安装、运行与回退

在隔离库验证后备份库结构和在用镜像。以下命令在 server 目录执行，psql 使用现有目标库连接配置。先由数据库维护角色运行一次 DDL，再发布带新版图像工具的 worker 和 API。应用角色与建表角色不同时，脚本只给现有 asset 所有者授予新表必要权限。程序启动不自动改库。

```sh
psql -X -f db/maintenance/capture-analysis.sql
# 发布并核实镜像后，分别调整并发。0 表示暂停领取，在途任务可结束。
psql -X -v ON_ERROR_STOP=1 -c "UPDATE fork_capture_control SET concurrency=CASE stage WHEN 'capture-analysis' THEN 3 ELSE 2 END"
psql -X -v stage=capture-analysis -f db/maintenance/capture-backfill.sql
psql -X -v stage=capture-histogram -f db/maintenance/capture-backfill.sql
psql -X -v ON_ERROR_STOP=1 -c "UPDATE fork_capture_control SET reconcile=true"
```

按每进程每节点 0 至 4 路限流。历史每 2048 个资产一页，仅覆盖在线未删除且元数据已完成的 IMAGE，直方图还需未编辑预览。增量优先。周期对账每 10 秒至多推进 4096 个资产，避开最近 2 分钟更新和相同版本已失败的任务。缺少预览的照片等缩略图流程补齐。

```sql
SELECT stage,state,failure,count(*) FROM fork_capture_queue GROUP BY 1,2,3 ORDER BY 1,2,3;
SELECT kind,count(DISTINCT asset_id) FROM fork_asset_capture_region GROUP BY 1;
SELECT pixel_source,color_space,algorithm_version,count(*) FROM fork_asset_histogram GROUP BY 1,2,3;
```

补提支持 missing、failed、outdated、all，可选 maker 与 camera 精确匹配且忽略大小写。不抢占排队和在途任务。提取器在 `internal/capture` 逐字段实现泛型接口，按机型和布局、机型、厂商、通用规则查找。只给已登记的机型调高版本，测试兼容和真机样片后再定向执行，version 不得高于部署的对应提取器版本。

```sh
psql -X -v stage=capture-analysis -v scope=failed -f db/maintenance/capture-backfill.sql
psql -X -v stage=capture-analysis -v maker='NIKON CORPORATION' -v camera='NIKON Z5_2' -v scope=outdated -v version=1 -f db/maintenance/capture-backfill.sql
psql -X -v stage=capture-analysis -v maker='NIKON CORPORATION' -v camera='NIKON Z 6_2' -v scope=outdated -v version=3 -f db/maintenance/capture-backfill.sql
psql -X -v stage=capture-analysis -v maker='NIKON CORPORATION' -v camera='NIKON Z 5' -v scope=outdated -v version=3 -f db/maintenance/capture-backfill.sql
psql -X -v stage=capture-analysis -v maker=Canon -v camera='Canon EOS 7D Mark II' -v scope=outdated -v version=3 -f db/maintenance/capture-backfill.sql
psql -X -v stage=capture-analysis -v maker=SONY -v camera='ILCE-7M4' -v scope=outdated -v version=2 -f db/maintenance/capture-backfill.sql
psql -X -v stage=capture-analysis -v maker=Canon -v camera='Canon EOS 200D II' -v scope=outdated -v version=2 -f db/maintenance/capture-backfill.sql
psql -X -v stage=capture-analysis -v maker=Canon -v camera='Canon EOS M6 Mark II' -v scope=outdated -v version=2 -f db/maintenance/capture-backfill.sql
```

要回退，先运行 `psql -X -f db/maintenance/capture-analysis-rollback.sql`，等待在途结束后回切原 worker 和 API。保留派生表、任务账本及已有白平衡记录，旧版本可以继续使用原先的接口。无需删除照片、清空队列或重建索引。
