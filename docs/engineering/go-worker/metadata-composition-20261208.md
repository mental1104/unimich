# 完整单资产元数据主体差分

2026-12-08，分支 `codex/feature-go-worker`，基线 `697fd0e9c03117e46acecc98db00c0454b3728be`，沿用官方 v3.4.2，无上游同步。

完整 `AssetExtractMetadata` 主体的27场景通过，TypeScript与Go各执行54次，共108次调用。每场景恢复相同初态，两端各连续执行两次，再独立比较SQL、文件、队列和Redis通知。此结果计入一个标准业务主体；完整worker消费、配置与生命周期仍未验收。

## 参考基线与实际依赖

参考容器覆盖当前MetadataService、完整服务注册表及其350份静态依赖源码，逐文件保存SHA256；冻结镜像只提供Node、第三方依赖和媒体工具。数据库完整执行当前130条原迁移，二次执行零新增，保留93表的原约束、外键、审计和更新触发器。

两端使用真实ExifTool、ffprobe、原geo-tz索引和边界数据、PostgreSQL、Valkey及BullMQ生产端。Go绑定实际人物导入、Motion、Live Photo、恢复文件、标签、地理编码及六路事件实现，没有用空回调代替重分支。

元数据事件顺序为TimelineDate、iPhone引用准入、Notification、Stack、StorageTemplate、Workflow。事件名单和顺序由当前完整注册表反查，避免人工白名单遗漏。日期发现异步收束后再回读；sidecar-write保留资产更新通知及原短路，模板队列默认停用仍产生缩略图任务。独立事件测试另外40场景、80次调用也已在当前源码基线上通过。

## 27场景覆盖

| 场景组 | 本轮实际验证 |
| --- | --- |
| 基础13项 | JPEG、空标签PNG、VIDEO、未分类VIDEO重投、INSV、缺失资产、编辑后尺寸、锁定日期、sidecar日期、编辑sidecar排除、sidecar-write、亚毫秒mtime、非方形像素视频尺寸。 |
| 人物2项 | 原生区域标签导入、配置关闭；旧隐藏EXIF脸、软删除EXIF脸与机器学习脸保留，实际导入人物及缩略图派发。 |
| Motion与Live 2项 | 真实带尾部MP4的Motion JPEG派生及递归提取；实际XMP ContentIdentifier、视频关联/隐藏和on_asset_hidden消息。 |
| 备份恢复4项 | 真实恢复配方重建手机PNG、非NULL空checksum仍恢复、空配方失败、损坏配方失败；方向标签断言确认恢复确实执行。 |
| 地理编码1项 | 真实geodata_places候选、距离查询及国家名称文件，独立断言城市。 |
| SQL故障5项 | 实际触发器分别使asset UPDATE、asset_exif INSERT、tag_asset INSERT、asset_job_status INSERT、fork_asset_task_status UPDATE失败；比较SQLSTATE、原错误及失败后的部分提交。 |

原参考方法在Promise.all失败后可能仍有在途查询，fixture通过关闭数据库连接池等待其收束，再独立回读最终状态；不将此等待解释为原方法同步提交。自动生成的创建/更新时间只验证有效性并归一，拍摄日期、EXIF、锁定日期、文件mtime与所有业务字段保留比较。初始资产的ID、owner、原路径、checksum、createdAt另行检查，原片和旁车hash不变；新增Motion文件允许创建但必须与原实现一致。

## 装配与未完成范围

`internal/app/worker_metadata.go`新增正式装配层，组合批量和单资产主体、真实工具和六路事件，借用角色共享配置、TimelineDates和iPhone引用生命周期。构造失败逆序回收自有资源；停止新调用后等待日期发现，再关闭自有文件句柄和生产者。该文件已通过app包编译检查；本报告的108次调用使用独立差分装配，正式角色的混合消费、全局钩子和退出行为仍需后续验证。

本轮未运行真实模型推理、官方客户端或生产资源对比，不证明ExifTool进程模型的性能。视频转码和模板迁移保持原默认停用，三个自定义队列消费者仍在迁移。尚不移除TypeScript或提升server目录。

## 复现和安全边界

仓库根运行 `node server/test/compatibility/run-worker-metadata-composition.mjs`。需要本机冻结参考镜像、Go工具链及共享模块缓存；runner编译测试程序、创建和引导专属容器，最后核验按所有权标签清理。命令参数可筛选场景；筛选运行的回执标记`fullCaseSet=false`，不能作为全矩阵通过的证据。

本轮完整日志位于 `/volume2/workflow/code/scratch/unimich-worker-metadata-composition-final.log`，最终退出0；[JSON报告](metadata-composition-20261208.json)保留场景回执、来源和日志摘要。PG使用network=none，其余容器仅共享测试loopback，无主机端口、图库挂载、生产账号或真实资源；全部文件和日期均为合成数据。容器及匿名卷清理核验通过，没有提交、推送或部署。
