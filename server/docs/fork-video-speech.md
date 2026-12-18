# 视频语音与字幕

管理后台的全库流程图从元数据引出独立分支。它按数据库中的时长发现视频，不阻塞缩略图、转码或时间线。管理接口 `GET /api/admin/fork/video-speech` 要求管理员和 queue.read，只读取汇总计数，超过五分钟没有心跳时界面标为不可用。单项视图不把全库结果当作该文件的任务记录。

## 数据与分析

- 只处理时间线中在线、未删除且已有正时长的视频，不包含隐藏的 Live Photo 配对视频。按当前版本内容对象、匹配校验值的 iPhone 快照、原路径依次读取。所有图库挂载只读。
- 只解码第一条音轨，转成单声道 16 kHz PCM。Silero VAD v6.2 先检测人声，Whisper large-v3-turbo Q5_0 在完整音轨上自动辨识语言。语音段按厘秒换算成毫秒，避免裁剪静音后字幕提前。候选需含文字、平均非特殊 token 概率至少 0.5、与人声重叠至少 100 毫秒。歌声、背景电视和方言可能误判，分数不代表经过校准的准确率。
- PostgreSQL 是字幕的持久化来源。fork_video_transcript 用 UUID 主键，按资产 UUID、内容摘要 bytea、音轨 smallint、流程版本 text 去重。状态 text 取 subtitles、noAudio、noSpeech、uncertain 或 failed，另存设备、模型、语言和写入时间 timestamptz。未识别、无音轨和失败分开计数。
- fork_video_transcript_cue 用转写 UUID 和从 1 开始的 integer 序号作为主键，起止时间为 integer 毫秒，原文 text，置信分 real。仅 subtitles 生成分段和 fork_video_transcript_search 中按资产 UUID 唯一的换行拼接正文。写事务重查资产、替换分段和发布正文，失败整体回滚。历史分段保留，删除资产时级联删除。fork_video_transcript_current 核对版本、摘要、在线及删除状态，读取时另按账号与资产权限过滤。
- 不修改视频、EXIF、描述和官方字幕协议。私有 state 仅保留重试计数，progress 是管理端汇总。旧的 JSON 和 SRT 不再作为完成标记。

## 部署与恢复

先备份数据库结构并确认已安装统一搜索短词函数和 pg_trgm。由库所有者在独立库验证 server/db/maintenance/video-speech.sql 后，获授权时一次性执行该脚本，再启动转写和 API。API 启动时检测视图，未安装时跳过字幕。Mac 在 server 目录分别以 GOOS=linux 和 windows、GOARCH=amd64、CGO_ENABLED=0 构建 ./cmd/video-speech。NAS 专用私有目录存放 speech、speech.exe、models/vad.bin、models/turbo.bin 及 docker/video-speech 下的脚本。API 将其中 progress 目录只读挂载至 /video-speech。模型 SHA-256 如下。

```
2aa269b785eeb53a82983a20501ddf7c1d9c48e33ab63a41391ac6c9f7fb6987  models/vad.bin
394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2  models/turbo.bin
```

1. 在专用目录运行 `SPEECH_SINCE=2026-12-18T00:00:00+08:00 bash start.sh`。重建保持分界不变。按入库时间分工。NAS 单实例串行，两个逻辑核、低优先级、4 GiB 内存和 512 MiB 临时目录，空闲两分钟轮询。按键去重，单项限时四小时，失败间隔十五分钟重试两次。停容器取消，重启复用已完成项。失败记录不会自动重跑。修复后应停对应任务，核对资产、摘要和版本，备份并经授权仅移除目标 failed 记录后再恢复。
2. NAS 的 `bash windows-package.sh <Whisper-CUDA压缩包> <cuBLAS压缩包>` 生成 Windows 私用离线包。校验 SHA-256，解压至已授权 SSH 用户主目录下的 UnimichSpeech，避免覆盖已有安装。Windows 需要 NVIDIA 驱动及 cmd 默认 SSH shell。NAS 配置 SPEECH_WINDOWS 指向已验证的 SSH 目标，SPEECH_KEY 只传入专用密钥文件路径。先执行 `bash bulk.sh 1` 检查端到端结果，再以批次数量启动。避开其他 GPU 转写作业。
3. bulk.sh 用 flock 互斥。NAS 仅提取音轨，通过 SSH 逐条传输 WAV，Windows 执行 VAD 和 ASR，并回传 JSON。检查 4070 Ti 和 Whisper CUDA 后端。Windows 离线、SSH 失败或推理错误会停批，保留未完成项等待重新启动，历史任务不会转入 NAS 增量。按 Ctrl+C 停批，确认 docker exec 已退出再恢复。无需向 Windows 提供图库数据库凭据。
4. 停用时停止批次和 immich_video_speech，保留 state 和模型，恢复此前 API 配置及 Web 入口。保留新增三表、索引和视图以供恢复。切回旧镜像不会撤销数据库变更。
