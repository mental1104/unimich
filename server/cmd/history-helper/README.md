# 一次性历史任务协助

NAS 的 Go worker 持有队列、候选查询、备份、提交和失败重试。Mac 通过已授权的 SSH 和容器内 Unix socket 提供配对判断、预览采样、日期读取和临时副本写入。仅在可信主机使用，Mac 会收到候选元数据和部分文件内容。原片日期核验仅传输快照内图片前 512 KiB，最多两路，无法确认时完整复核。日期读写使用 16 MiB 以内的 JPEG、PNG 副本并保留已有 XMP 拍摄日期。清单掩码 6 同时授权核验和日期处理，保持旧掩码 2 仅授权日期读写。NAS 仍检查原片签名、画面和写入结果。断线、超限或没有空闲连接时沿用原处理路径。

在 Mac 内置盘为每批建立独立的 0700 目录，使用与 worker 相同的源码版本。从 server 目录执行以下命令，D 指向该私有目录，HISTORY_HOST 默认使用 nas。需要本机 Perl 及已有的非交互式 SSH 访问权限。

```bash
set -eo pipefail
umask 077
go build -o "$D/helper" ./cmd/history-helper
cp cmd/history-helper/run.sh "$D/"
cp internal/adapters/storage/worker_timeline_date_exif_args.json "$D/args.json"
mkdir "$D/tools"
ssh "${HISTORY_HOST:-nas}" '/usr/local/bin/docker cp immich_worker:/usr/local/lib/unimich-exiftool/. -' | tar -xf - -C "$D/tools"
bash "$D/run.sh" capture
bash "$D/run.sh" trial
bash "$D/run.sh" run
```

只采集一次。initial 保存阶段和资产 ID 摘要，pending 每轮取交集。按资产和阶段过滤，同一轮内相同 ID 的重试仍可能命中。配对候选包括未建任务的照片，协助进程不会创建任务。每轮最多十分钟，清单耗尽或启动满 24 小时后不再发起下一轮。NAS 不可用时每分钟重试，恢复后仍只处理原清单交集。剩余量包含可能已失败或不再符合条件而移出的条目，计算次数不能代替数据库成功数。

同一目录一次只运行一个进程。可用一次性 launchd 作业运行 run，关闭作业时同时停止子进程。恢复使用原目录的 run，保留 initial 和 pending。异常断电后先确认无运行进程，再检查 scratch 下的临时副本。停止协助不撤销已提交的结果，恢复原片需要使用原日期固化备份流程。

## 兼容写入与观察

当 NAS 已确认只有 MicrosoftPhoto 命名空间警告时，助手在私有副本上再次独立检查。仅 PNG 的指定 IFD0 错误可在逐字节确认未改动后重试一次，并核对重试输出。任何不匹配均回退。旧助手不认识附加字段时也回退。原片和结果各自在 NAS 的签名校验范围内读取一次全量标签，标签比较和画面校验使用同一份读取结果。

评估速度时用相同时长统计 fork_asset_task_status 中两类任务的 completedAt，单独查看失败状态和 startedAt 到 completedAt 的分布。每次重连后的助手计数重新开始。date_stage 统计成功返回的临时副本，local_fallback 包含各类操作，均不能代替数据库提交数。配对的简单 ASCII 文件名前缀使用现有三元组索引预筛并保留 ILIKE 复核，其他名称沿用原查询。

## 可选的 Exiv2 日期核验

在私有目录中将可信的 Exiv2 命令行程序及依赖安装到可运行的状态，入口为 `tools/exiv2`，用 `"$D/tools/exiv2" -V` 验证。已测试 Darwin arm64 0.28.9。协助进程每轮启动时检测入口，未安装则直接使用 ExifTool。移走该入口后，下一轮恢复原逻辑。用 `UNIMICH_TEST_EXIV2="$D/tools/exiv2" UNIMICH_TEST_TOOL="$D/tools/exiftool" go test -count=1 ./cmd/history-helper` 验证。

仅 JPEG、PNG 的历史日期核验和写后临时副本复核使用 Exiv2，只接受唯一、合法的原始 EXIF 时间，副本另需时区与目标一致。缺值、重复、警告、异常或超时均回到 ExifTool。完整标签检查、写入和 NAS 最终验证不变。日志中的 exiv_audit 和 exiv_stage 分别统计两处命中次数，exiftool_fallback 包含不适用的输入，均不是资产完成数。

## 视频核验

视频使用单独的清单标记 8，仅接收指定资产电影头的前 4096 字节以内数据。助手检查 mvhd 创建时间，不能确认时由 worker 读取容器中的其他日期标签。没有助手时 worker 执行相同检查。视频不进入图片补写流程。

日期固化主进度排除隐藏资产，视频单列用户确认、原片实测、未检出和失败。用户确认是任务终态，不增加原片实测数。已排队的旧消息不会重新打开已确认的视频。显式重新排队前应先确认是否要撤销该状态。
