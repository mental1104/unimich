# 移动端高码率视频的 HLS 首片与原画封装

## 已部署的超时处理

移动端 720p 和 1080p HEVC 每批最多八片。API 等待分片的上限为 15 秒，Worker 每批共用 13 秒，包括等待编码槽位。2026-12-18 的 NAS 日志中，全硬件 QSV 偶发在槽位等待为零时仍耗尽 13 秒，没有发布首片，后一次请求可在约 0.6 秒产出首片。现有证据无法区分硬件初始化、解码或源文件读取阻塞。

仅这两个移动档的全硬件 QSV 进程启动后，若约 3 秒仍未发布本批第一片，就终止并回收该进程，清理独立临时目录，在同一槽位和同一截止时间内重试一次。正常编码和重试共用原有原子发布逻辑，任何已发布的批次都不走此重试。若系统调用本身阻塞或重试仍慢，首片仍可能超时。会话关闭导致的任务取消应与首片超时分开统计。

排查时对照 Worker 的 `HLS retry before first segment`、`HLS encode batch` 和 `HLS first segment ready`，分别看分片序号、槽位排队、首片耗时和是否已有输出。首批的 first_ms 包括重试耗时，request_ms 还包括队列等待。后续批次成功时不一定有汇总日志。

## 4K 原画封装实验（未接入生产清单）

三条仅云端 HEVC 3840×2160、60000/1001 fps、AAC 样本约每 30 帧一个关键帧。隔离测试使用与 NAS Worker 相同的 FFmpeg 镜像，原片只读，关闭网络，每条从第 0、8、16 至 64 个逻辑分片分别启动进程。以下命令在每批独立空目录执行，SOURCE 是已授权的测试文件绝对路径，START 是逻辑分片序号乘以 1.001 的秒数，首批省略 -ss。

```sh
ffmpeg -nostdin -loglevel error -ss "$START" -i "$SOURCE" \
  -map 0:v:0 -map 0:a:0 -map_metadata -1 -c copy -tag:v hvc1 \
  -copyts -frames:v 480 -avoid_negative_ts disabled -f hls \
  -hls_time 0.5 -hls_list_size 0 -hls_segment_type fmp4 \
  -hls_fmp4_init_filename init.mp4 -hls_segment_options movflags=+frag_discont \
  -hls_segment_filename 'seg_%d.m4s' -start_number 0 list.m3u8
```

直接设为 1.001 秒时，第二批产生 10 片，无法按现有清单的 8 片寻址。改用 0.5 秒后，27 批各得到 16 个 0.5005 秒的片段。每条片内各批 init 文件相同，按序拼接媒体片段，使用首批 init 和 ffprobe 读取每轨 DTS。三条各 4320 个视频包和 3378 个音频包，最大间隔分别为 16.684 ms 和 21.334 ms，未见重复或倒退。

本实验只验证这些样本的包时间线。若要新增原画档，需逐文件检查可独立解码的关键帧间距、音轨、旋转和色彩信息，并验证两片共用一个逻辑地址时的序号、末批、随机跳播、鉴权、带宽不足时的回落和 AVPlayer 音画同步。原画传输仍需承受原片峰值码率。现有档位、索引及清单保持不变。
