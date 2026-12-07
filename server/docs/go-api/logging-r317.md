# Go API 日志（r317b，2026-12-07）

正式 API 已更新日志版本，默认普通文本、INFO，JSON 按需启用。原后台 worker 未重启，现有协议、数据库、队列负载、品牌和 AI 停用范围保持不变。

## 输出与配置

普通文本使用竖线分隔：时间和时区、等级、PID、日志调用文件行号、函数、消息及必要上下文。例如：

    2026-12-07 18:50:15.951 +08:00 | INFO | pid=1 | http.go:213 | observability.HTTP.func1.1 | HTTP request completed | request_id=production-text-proof-1970 | method=GET | route=/api/users/me | status=401 | duration_ms=0 | bytes=37

文件与函数指向日志调用点；HTTP 路由模板、数据库查询名、任务编号用于进一步定位业务。PID 是进程标识，不生成或冒充 Go 协程编号。

| 配置 | 默认 | 行为 |
|---|---|---|
| UNIMICH_LOG_FORMAT | text | text 为普通文本，json 为逐行 JSON；改变后重建 API |
| UNIMICH_LOG_COLOR | auto | auto 仅在终端着色；always 强制颜色，never 禁用；JSON 不插入 ANSI |
| IMMICH_LOG_LEVEL | 未指定 | 沿用现有管理配置；原 log 等级显示 INFO，debug/verbose 显示 DEBUG |
| 管理设置 logging | enabled=true，level=log | 保存后更新当前 API 的日志阈值；环境指定等级时沿用原优先级和管理限制 |

日志写到容器标准错误，由现有 Docker 日志策略收集；没有另建日志文件或修改全局保留策略。现有 TypeScript worker 与外部工具保留自己的输出方式，不将它们声称为统一格式。

## 记录范围

- 普通 API 访问 INFO，静态 Web 资源 DEBUG；记录请求编号、方法、匹配的路由模板、状态、耗时和响应字节数。
- X-Request-ID 接受最多 64 个安全字符，否则生成随机编号；响应返回同一编号。健康 ping 成功静默，失败仍可记录。
- 普通请求超过一秒 WARN，5xx ERROR；WebSocket、Engine.IO 长轮询、SSE 和同步流不按连接持续时间误判慢请求。
- pgx 查询记录逻辑查询名与耗时；正常 DEBUG、慢查询 WARN、失败记录诊断。保留 PG SQLSTATE 等根因，与 HTTP 错误使用同一请求编号。正常判重的唯一键冲突放在 DEBUG，最终 HTTP 500 仍有错误记录。
- 18 处 BullMQ 投递通过同一透明包装，记录实际 queue/job/job_id 与请求编号。没有增加任务负载字段、重试或去重行为。投递成功不等同于 worker 执行成功；可用任务编号关联原 worker 的原有记录。
- HLS 会话交接记录请求编号和会话编号，分片交接放在 DEBUG。HTTP 包装保留 Flush、Hijack、ReaderFrom、Push 和 Unwrap，panic 记录后交给原 net/http 恢复流程。
- 不主动采集请求正文、认证头、Cookie 或 SQL 参数；错误消息可能包含原系统路径。此次不引入完整分布式追踪或新的日志平台。

## 实际验证

| 检查 | 结果 |
|---|---|
| Go 测试、vet 与构建 | 通过 |
| 文本/JSON/DEBUG 容器模式 | 默认 INFO、请求编号关联、JSON 可解析、探针静默和配置还原通过 |
| 真实任务交接 | 隔离账号上传 1970 SVG，日志包含实际任务编号，原 worker 完成元数据，夹具清理 |
| 真实 DB 拒写 | asset / asset_exif 两种权限拒绝均捕获 SQLSTATE 42501，与原 HTTP 500 使用同一请求编号；事务、计费和文件回滚通过 |
| Socket.IO | 56 次 HTTP 及所选实时连接流程通过 |
| HLS | 64 次所选请求及四类实际分片解码通过 |
| 基础 HTTP | 范围内 809/809；原始 819 次中的 10 项为既定暂缓 AI 检查 |
| 正式主账号 | 登录、读取、图片页面、原片 Range、HLS 主/子列表、init 和首片正常；本次会话退出，临时播放租约释放，资产统计一致 |

只验证以上范围，没有扩展完整场景矩阵或真机验收。早期自有检查脚本的等级前置条件及 SQL 引号错误已经修正，失败不算产品故障；后续成功记录另存，夹具与遗留会话/空组已回收。

## 版本与回退

镜像 unimich-api:request-logs-20261207-r317b，ID 为 sha256:77767025a502df731906d4311a21b86f5fc3951a5c1063ba69dc76b064df1541。相对 r316 仅第 16 层 API 二进制变化，媒体工具和 Web 层复用；没有因此重新复制约 580 MB 的媒体依赖。

证据目录：/volume2/workflow/code/scratch/immich-go-api-execution-20261203/logging-r317/。final-proof.json、mode-proof.json、production-proof/summary.json 和 production-final.log 保存对应范围。最终基础运行 contract1970-1796640426521-b9fbd6；HLS 运行 hls1970-1796640415636-28db8f；Socket.IO 运行 socket1970-1796639992309-2c7024；拒写运行 dbwrite1970-1796640342182-749ecb。

回退可恢复该目录 api-override-before.yml，再只重建 immich-server，恢复 r316；不重建 worker，不恢复或覆盖数据库。原 42 项挂载、后台容器身份/启动时间、数据库及现有客户端身份保持不变。未提交、推送、合并或修改 CI；原 TS HLS 未提交差异保留。
