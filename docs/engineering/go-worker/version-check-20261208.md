# 版本检查业务迁移（2026-12-08）

VersionCheck 已实现 Go 配置缓存、HTTP 发布读取、元数据保存、版本判断及全客户端通知。冻结 r318 的实际 VersionService、ServerInfoRepository、SystemMetadataRepository 和配置缓存工具与 Go 完成 47 场景、94 次真实 HTTP/PostgreSQL 对照；另有真实 HTTP→PostgreSQL→Redis→独立 Node 接收端组件通过。业务实现为 17/68，backgroundTask 为 16/17；完整 worker 尚未验收。原始结果及源码摘要见 [version-check-20261208.json](version-check-20261208.json)。

## 行为与证据

仅 production 且开关启用时执行。读取 withCache=true 的共享配置，距 checkedAt 严格小于 50 秒时跳过，未来时间也跳过。获取发布后才读取当前 UTC 毫秒时刻，先覆盖保存 version-check-state，再判断可用性和发送 on_new_release。业务异常保留原 failed 返回值，已写入的元数据不会因版本解析或通知失败而回滚；真正任务取消传播 ctx 错误。

| 场景 | 实测内容 |
| --- | --- |
| 执行条件 | 非生产、停用、正常生产、重复执行；关闭时不读版本状态或发 HTTP |
| 50 秒节流 | 49.999 秒、恰 50 秒、未来、非法时间；锁定毫秒精度 |
| 日期形式 | 显式偏移、无时区、周日期、ordinal、基本 ISO、纯时间、IANA、24 点进位，以及原 JSON 数字/数组转换 |
| 发布渠道 | stable、releaseCandidate、正式/候选/低版本、major/minor/patch、build 元数据和同补丁候选版本 |
| 原版本规则 | 保留 npm-semver intersects；低版本范围成功但不通知，未来范围或通配符在后续严格 DTO 阶段失败，元数据写入仍保持 |
| HTTP | 实际 GET 与 stable/rc 查询、重定向、非 2xx、非法 JSON、模拟请求期间时钟推进 |
| 响应形态 | 缺失/null/数字/非法 version，以及 null、数组、字符串和布尔整体响应；null 整体在写入前失败，其他可解构基本值先写 checkedAt 再失败 |
| 数据库与通知失败 | 真实读失败 view/函数、真实写失败触发器、同步通知边界抛错；比较读取/写入尝试顺序与实际持久化终态 |
| 缓存 | 存储变化而缓存保留、显式失效后重读、其他 withCache=false 读取刷新同一角色快照 |

每个场景执行两次并回读实际 HTTP 请求、系统元数据、完整通知 DTO，以及配置/状态读取和写入尝试。47 组通知为同步边界记录器；另一组真实 Redis 组件由 Node 先确认订阅，再放行 Go，独立验证默认 namespace、无 owner 房间限制、JSON 字段名、checkedAt 字符串、版本 DTO 和数据库终态。没有将全部差分场景称为 Redis 网络故障验证。

## 原生运行与共享缓存

版本可用性复用现有纯 Go ECMAScript 引擎执行冻结 semver 7.8.5 的 18 个纯规则模块，与现有 UA/路径匹配规则做法一致。模块来自明确冻结镜像，保留原字节、ISC 许可与来源摘要；不装入自有 TypeScript 业务，不运行 Node，不向规则暴露文件、网络或外部 require。版本 JSON 仅作为数据传入。固定 VM 的隔离和取消后继续调用测试通过。DTO 与 diff 字段复用现有 Go 版本通知实现。

ServerInfo 增加角色内 worker 配置快照，withCache=false 同时更新它，失效方法与加载串行且等待可取消；API Configuration 入口仍每次读取。回收站和用户删除策略改走同一 worker 快照入口，仍显式 withCache=false，相关原差分及用户删除真实组件已复测。原报告分别追加 cacheRevalidation，没有将新测试数量并入旧矩阵。

取消测试覆盖配置、状态读取、HTTP、状态保存、规则和广播六个边界，停止后续阶段；已完成写入或发送的副作用保持，不伪造补偿。没有把 worker Abort 变成 failed 后确认任务。

## 复现与剩余范围

先在根目录运行 `node server/test/compatibility/run-worker-version-check.mjs`，再运行 `node server/test/compatibility/run-worker-version-check-transport.mjs`，可通过 `GO` 指定工具链。固定规则由 `node server/go-api/tools/package-version-rules.mjs` 从本地冻结镜像提取；许可和来源同步到 `server/go-api/runtime/notices/semver/`。没有构建或发布正式镜像。

测试仅使用专属 PostgreSQL tmpfs、临时 Valkey、私有 loopback 发布服务；无宿主端口、生产队列、媒体挂载或真实发布服务请求。所有容器和匿名卷清理已核验。sqlc、Go vet/test/build、脚本语法、任务清单及 130 迁移保留检查通过。

沿用 dev 697fd0e9c 与官方 v3.4.2，无上游同步、API/安装身份/生产 schema 变更、生产数据操作、部署、CI 修改或推送。原 version-check-state 键与发布地址、通知协议保持。

完整 worker 的 ConfigUpdate 缓存失效接线、false→true 入队、版本检查单例锁/随机分钟 cron、版本历史与旧版本记忆补建钩子尚未迁移；本批没有用处理器测试代替这些职责。真实外部 TLS/断网恢复、完整生产 schema、容量及客户端未验收。backgroundTask 仍不接管，记忆生成及其他队列/钩子继续迁移。

回退新增版本检查与 worker 缓存路径，并将用户/回收站配置调用还原即可，无生产数据迁移。TypeScript 与当前 server/ 继续保留，满足 [退出条件](README.md#typescript-worker-退出条件)后再整理目录。

后续版本启动、单例锁、历史及每小时调度见[版本启动报告](version-bootstrap-20261208.md)。扩展历史规则后，本报告的 47 场景/94 次差分和真实 HTTP/Redis 组件已复测，机器记录追加 historyRulesRevalidation；配置生命周期和完整 worker 仍待完成。
