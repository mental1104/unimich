# 拍摄分析旁路

`metadata-extraction` 成功提交后，`capture-analysis` 使用合并旁车前的原片白名单快照。元数据完成和入队通常在同一事务，入队使用保存点和短锁超时。派发失败由周期对账修复。主流程不等待分析、预览和直方图。历史任务用只读 ExifTool 读取当前原片，手机引用与内容版本先通过现有校验和恢复逻辑。无可信标签时记录一次已完成的空结果，读取错误单独退避重试。

`thumbnail-generation` 生成未编辑预览时复用缩小前已转换色彩空间的像素，在派生成果保存后向 `capture-histogram` 交接计数。历史回填只读已有未编辑预览。统计区分原图、内嵌图与预览。亮度和三个颜色通道均为 256 个整型计数。运维重跑直方图会按历史预览口径计算，通常用 missing 或 failed 即可。

每次领取在 PostgreSQL 内使用 SKIP LOCKED 和三分钟租约。任务状态同步到 `fork_asset_task_status`，每张照片每个节点一行。普通失败最多执行三次，退避 30 秒和 5 分钟。任务终态释放二进制快照。写回先锁当前原片，核对摘要、外部路径、修改时间、代次和本次租约，再在同一事务内更新任务和结果。换片后详情查询也会排除旧版本。所有拍摄结果存入专用列，区域表按用途和序号存多行，直方图使用固定长度校验和总和校验。业务筛选须复用已有的资产与 EXIF 读权限。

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
```

要回退，先运行 `psql -X -f db/maintenance/capture-analysis-rollback.sql`，等待在途结束后回切原 worker 和 API。保留派生表、任务账本及已有白平衡记录，旧版本可以继续使用原先的接口。无需删除照片、清空队列或重建索引。
