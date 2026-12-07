# 六色 Unimich 标志与 Go API 上线（r316，2026-12-07）

用户同意暂时停用照片 AI 评审和 Photo Copilot 后，正式 API 已切换到原生 Go。按后续视觉要求，将上一版 U 形标志改为六色相片光圈：红/青、绿/品红、蓝/黄互为补色，六张圆角相片卡围成中心光圈。Web、favicon、Apple Touch 与 PWA 图标同步替换；原资源路径和安装身份保持不变。

## 当前运行

| 角色 | 镜像 | 状态 |
|---|---|---|
| API / Web | unimich-api:go-spectrum-20261207-r316 | healthy，原生 Go，原端口 2283 |
| 原版后台 worker | unimich-worker:production-baseline-20261207-r315 | healthy，无对外端口 |

API 镜像 ID：sha256:37b515f216c8b860d42e843d217222fb5480c2723eccf62935f033337cbcdff5。worker 镜像 ID：sha256:4a621eccb9995c7518c4f37dd5a2904780d7686bf8b33896bf0b71dfaf6b3a0e。

先优雅停止原合并角色，再启动独立原版 worker，核验其真实 bootstrap，最后启动 Go API；没有让新旧后台同时消费队列。两个角色均保留原 42 项挂载、网络和业务环境，仅设置各自角色与经用户同意的 Photo Copilot 停用开关。数据库名、存储路径、域名、端口、登录身份和上游许可证保留。

## 验证

- 新 Web 构建通过，公网 SVG 与源文件 SHA-256 相同；照片页、搜索页标题均为 Unimich，实际图片加载，未见脚本异常或失败响应。
- 主账号登录、时间线、搜索、人物、标签、保存的搜索条件、资产详情、缩略图和原片分段读取正常；检查前后账号资产统计一致，本次登录已退出。
- 正式环境真实视频返回 HLS 主列表与正确相对路径；子列表、init 文件和首个媒体分片均为 200，包含实际 MP4 文件结构。只释放本次创建的播放租约，返回 204；未删除或修改资产。
- API 和 worker 均健康、重启次数为 0；核心迁移仍为 123 项，FUTO 迁移仍为 4 项，资产和账号总量与切换前一致。
- Go 二进制与已通过范围内 809/809 基础回归、两端各 64 次 HLS 定向检查的 r315b 相同；r316 只改变第 14 层 Web 静态资源。完整源头与范围见 r315 记录。本轮没有冒充新的真机或全场景验收。

停用范围为此前约定暂缓、但线上已有的 8 个 AI 评审/Copilot 路由。原有机器学习、人脸识别、OCR 和智能搜索配置没有关闭；未向这些系统发起批处理或重建任务。8 个路由仍待后续移植，本次不使用 TS API 代理。用户接受这项暂时功能缺失，不代表这些接口已经迁移完成。

## 配置、证据与回退

正式根 Compose 已加入服务目录中的 unimich-go.override.yml 和私有 runtime/unimich-worker.compose.json。私有文件权限 0600，已加入 Git 忽略；凭据没有写入产品仓库、文档或公开日志。使用独立 Compose 2.40.3 执行，仅重建 Immich 两个角色，没有升级全局 Docker/Compose 或重启数据库、缓存及其他服务。

证据位于 /volume2/workflow/code/scratch/immich-go-api-execution-20261203/deploy-unimich-20261207/：live-final-proof.json、cutover-result.json、production-proof/summary.json、backup-receipt.json。生产数据一致性备份已保留并完成过完整隔离恢复；隔离副本、临时数据与账号均已清理。

回退先停止 Go API 和独立 worker，恢复 root-compose-before.yaml，再用原镜像 sha256:c3812a3c3f288313b684ca371234c89e2d4dc3335afd3a72227ea8115349ee90 恢复合并角色。无迁移时不恢复数据库以覆盖正常业务数据，避免双后台运行。原镜像和备份均保留。未提交、推送、合并或修改 CI；既有 TS HLS 未提交差异保留。
