# 视频语音与字幕

管理后台的全库流程图从元数据引出独立分支。它按数据库中的时长发现视频，不阻塞缩略图、转码或时间线。管理接口 `GET /api/admin/fork/video-speech` 要求管理员和 queue.read，只读取汇总计数，超过五分钟没有心跳时界面标为不可用。单项视图不把全库结果当作该文件的任务记录。

## 数据与分析

- 只处理时间线中在线、未删除且已有正时长的视频，不包含隐藏的 Live Photo 配对视频。按当前版本内容对象、匹配校验值的 iPhone 快照、原路径依次读取。所有图库挂载只读。
- 只解码第一条音轨，转成单声道 16 kHz PCM。Silero VAD v6.2 先检测人声，Whisper large-v3-turbo Q5_0 在完整音轨上自动辨识语言。语音段按厘秒换算成毫秒，避免裁剪静音后字幕提前。候选需含文字、平均非特殊 token 概率至少 0.5、与人声重叠至少 100 毫秒。歌声、背景电视和方言可能误判，分数不代表经过校准的准确率。
- 私有 state 目录用账号 UUID、资产 UUID 和当前内容摘要组成键。先原子替换 SRT，再以同键的 `.<state>.json` 为完成标记。JSON 包含 state、device，有可用字幕时另含 language 和 cues，每条保存 startMs、endMs、text。后续分析按原片时间取片段，仅消费 subtitles。其余为 noAudio、noSpeech、uncertain、failed。不能把无人声和识别失败当成同一结果。
- 不改视频、EXIF、描述或官方字幕协议。旧版本和移出时间线的文件不再计数，私有派生文件保留，尚无自动清理。分析前必须重新核实当前账号权限、在线状态和版本，不能直接把目录开放给客户端。

## 部署与恢复

Mac 在 server 目录分别以 GOOS=linux 和 windows、GOARCH=amd64、CGO_ENABLED=0 构建 ./cmd/video-speech。NAS 专用私有目录存放 speech、speech.exe、models/vad.bin、models/turbo.bin 及 docker/video-speech 下的脚本。API 将其中 progress 目录只读挂载至 /video-speech。模型 SHA-256 如下。

```
2aa269b785eeb53a82983a20501ddf7c1d9c48e33ab63a41391ac6c9f7fb6987  models/vad.bin
394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2  models/turbo.bin
```

1. 在专用目录运行 `SPEECH_SINCE=2026-12-18T00:00:00+08:00 bash start.sh`。重建保持分界不变。按入库时间分工。NAS 单实例串行，两个逻辑核、低优先级、4 GiB 内存和 512 MiB 临时目录，空闲两分钟轮询。按键去重，单项限时四小时，失败间隔十五分钟重试两次。停容器取消，重启复用已完成项。修复故障后将相应 failed.json 移入私有备份目录即可重新发现。
2. NAS 的 `bash windows-package.sh <Whisper-CUDA压缩包> <cuBLAS压缩包>` 生成 Windows 私用离线包。校验 SHA-256，解压至已授权 SSH 用户主目录下的 UnimichSpeech，避免覆盖已有安装。Windows 需要 NVIDIA 驱动及 cmd 默认 SSH shell。NAS 配置 SPEECH_WINDOWS 指向已验证的 SSH 目标，SPEECH_KEY 只传入专用密钥文件路径。先执行 `bash bulk.sh 1` 检查端到端结果，再以批次数量启动。避开其他 GPU 转写作业。
3. bulk.sh 用 flock 互斥。NAS 仅提取音轨，通过 SSH 逐条传输 WAV，Windows 执行 VAD 和 ASR，并回传 JSON。检查 4070 Ti 和 Whisper CUDA 后端。Windows 离线、SSH 失败或推理错误会停批，保留未完成项等待重新启动，历史任务不会转入 NAS 增量。按 Ctrl+C 停批，确认 docker exec 已退出再恢复。无需向 Windows 提供图库数据库凭据。
4. 停用时停止批次和 immich_video_speech，保留 state 和模型，恢复此前 API 配置及 Web 入口。没有数据库迁移。
