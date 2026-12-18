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

## Windows 历史批次并发

NAS 和 Windows 同步更新可执行文件，确认增量空闲再重启挂载 /speech 的专用容器并检查二进制摘要。先跑 `SPEECH_PARALLEL=4 bash bulk.sh 48`，核对入库后按剩余数量继续。此参数取 1–6，不设置时使用旧串行协议。沿用同一把 bulk.lock，禁止与旧任务并跑。管理页的 running 仅表示 NAS 增量是否在推理，历史进度看 GPU 待处理量和批次日志。

- NAS 每页查询 32 条，按当前内容摘要排除在途版本。最多 6 条音频在途，Windows 通过一条 SSH 数据连接接收小端 uint32 序号、uint32 字节数和 WAV，按指定并发度为每条音频单独运行 VAD 和 Whisper。模型仍按需加载，各文件独立检测语言。无音轨和解码失败不占用协议序号。NAS 增量识别参数不变。
- 每条响应按序号回填原任务，允许乱序。未知、重复、无效及非 CUDA 回应终止批次。发布仍在事务中检查资产和版本。SSH 中断时停止并确认原进程退出，重新运行同一命令即可领取未完成项。音频失败仍按原重试间隔处理，冷却中的项需要后续批次再领取。
- 吞吐用墙钟时间和入库数计算。单条 elapsed 含排队、传输和等待入库的时间。调整并发时以同组只读样本的整体耗时和结果一致性为准。要回退时先停批，取消 SPEECH_PARALLEL 即可使用串行模式，无需撤销已有转写。

### 2026-12-18 对照

源自 dev d0aa77901 的本次补丁。Mac 交叉构建，NAS i7-1165G7 固定两个逻辑核、4 GiB，原图库只读、临时音频在 tmpfs，局域网 Windows RTX 4070 Ti。暂停旧批次后，从历史在线素材按入库时间、ID 排序，时长 3–180 秒跳过前 1000 条取 24 条，另取 60–120 秒前 12 条。测试程序固定同一组输入，数据库只读，发布替换为逐条校验内容摘要与完整 JSON 的组合哈希。按组排序比较，所有模式一致。未清文件缓存，首轮缓存状态未知，后续为重复读取。每种组合各跑一次，未计生产数据库写入。

| 样本 | 模式 | 总秒数 | 条/分钟 | 单项 P50/P95 秒 | NAS 容器 CPU 秒 |
|---|---|---:|---:|---:|---:|
| 24 条 | 旧串行首轮 | 28.366 | 50.8 | 1.059 / 2.739 | 2.92 |
| 24 条 | 流式 1 路 | 14.475 | 99.5 | 3.462 / 5.023 | 2.25 |
| 24 条 | 流式 2 路 | 8.604 | 167.4 | 1.739 / 2.839 | 2.22 |
| 24 条 | 流式 4 路 | 6.478 | 222.3 | 1.313 / 2.500 | 2.23 |
| 24 条 | 流式 3 路 | 6.992 | 206.0 | 1.207 / 2.433 | 2.23 |
| 12 条 | 旧串行首轮 | 24.703 | 29.1 | 1.760 / 3.828 | 3.15 |
| 12 条 | 流式 4 路 | 4.211 | 171.0 | 1.107 / 3.293 | 1.69 |
| 12 条 | 流式 6 路 | 4.410 | 163.3 | 0.883 / 3.389 | 1.72 |
| 12 条 | 旧串行复测 | 13.383 | 53.8 | 0.657 / 2.316 | 1.86 |

NAS 容器各轮前后 RSS 约 17–18 MB，未测轮内峰值。两组按有音轨素材时长估算单轮 PCM 传输约 15.8 MB 和 26.1 MB。长片组采样整卡显存最高 4195 MiB，未隔离桌面占用。生产 4 路在首个 48 条验收后继续运行，后续进程约 65 秒时 RSS 15276 KiB，Linux /proc 记录 read_bytes 约 1.17 GB，write_bytes 0，不含数据库服务写入。未测独立物理盘及 Windows 主机全进程 I/O。样本不代表全库，尤其是长对白和冷读。
