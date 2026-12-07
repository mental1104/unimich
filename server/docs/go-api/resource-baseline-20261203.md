# Immich 生产资源基线 · 2026-12-03

本记录来自已登录的 Grafana「192.168.31.7 · NAS综合监控」，UID 为 nas-overview、看板版本 22、Grafana 13.2.3。通过它现有的 Prometheus 数据源代理读取，没有调整看板、采集、容器或图库，也没有向生产服务施加测试负载。

生产 API/worker 容器当前 CPU 较低，但内存驻留和 Swap 变化明显。该样本用于记录重构前的运行状态，不能据此认定 TypeScript 是瓶颈，也不能直接计算 Go 重构收益。当前生产镜像与本分支 dev 基线不同。

## 时间、硬件与指标口径

- 1 小时窗口：2026-12-03 11:20:15 UTC+8 至 2026-12-03 12:20:15 UTC+8。
- 24 小时窗口：2026-12-02 12:20:15 UTC+8 至 2026-12-03 12:20:15 UTC+8。
- 查询步长 60 秒；CPU 使用 rate[5m]，是五分钟平滑速率，峰值不是瞬时峰值。cAdvisor 配置采集间隔为 30 秒。
- 本机 11th Gen Intel(R) Core(TM) i7-1165G7 @ 2.80GHz，8 个逻辑 CPU，内核 Linux 5.10.55+ x86_64 GNU/Linux；系统报告总内存约 23.09 GiB。
- 容器 CPU 的 100% 表示一个逻辑核，800% 才相当于本机全部逻辑 CPU；主机 CPU 与 I/O wait 使用全机归一化百分比。
- working set 是容器活跃内存；RSS、Swap 与容器 working set 不等价。MiB = 2^20 bytes。
- 统计均值和 P95 只计算实际返回的有限值；P95 使用最近秩法。查询网格覆盖率不等于原始 scrape 成功率，缺口不填 0。

## 最近一小时

CPU 列单位为单核百分比；活跃内存列单位为 MiB。每格依次为窗口末值 / 有效样本均值 / 网格峰值，不能把均值视为固定空闲开销。

| 容器 | CPU：末值 / 均值 / 峰值 (%) | 活跃内存：末值 / 均值 / 峰值 (MiB) | 内存有效网格 |
| --- | --- | --- | --- |
| immich_server | 0.33 / 0.45 / 1.76 | 239.46 / 910.01 / 1077.37 | 61/61 |
| immich_machine_learning | 1.87 / 1.38 / 2.00 | 34.16 / 119.17 / 184.68 | 61/61 |
| immich_redis | 0.58 / 0.51 / 0.60 | 58.86 / 167.40 / 190.20 | 61/61 |
| immich_scene_coordinator | 4.35 / 5.57 / 8.15 | 371.23 / 975.50 / 1457.73 | 61/61 |
| postgresql | 21.44 / 13.69 / 21.44 | 669.64 / 1153.89 / 1372.68 | 61/61 |

![Immich server 最近一小时 CPU 与活跃内存](resource-baseline-1h-20261203.svg)

immich_server 包含 API 和非 API worker；其总资源不能全部归因于待替换的 API。postgresql 是其他服务也使用的共享实例，表中是整个容器，未做 Immich 数据库归因。ML、Valkey 与 scene coordinator 单独记录，不纳入本次 Go API 实现范围。

## 最近二十四小时

窗口计划为 1441 个一分钟网格，但指标只有约 58%–59% 的有效网格。cAdvisor up 在返回的 1422 个网格中均值为 58.79%，可见采集不可用与空白区间。这不是连续完整的一天，也不能把缺失区间当作服务停止或低负载。

| 容器 | CPU：均值 / P95 / 峰值 (%) | 活跃内存：均值 / P95 / 峰值 (MiB) | CPU 网格覆盖 | 内存网格覆盖 |
| --- | --- | --- | --- | --- |
| immich_server | 2.47 / 6.38 / 115.15 | 1054.78 / 1469.64 / 2703.89 | 833/1441 (57.81%) | 841/1441 (58.36%) |
| immich_machine_learning | 2.63 / 1.91 / 241.98 | 275.58 / 825.27 / 1713.41 | 832/1441 (57.74%) | 842/1441 (58.43%) |
| immich_redis | 0.54 / 0.63 / 3.33 | 176.46 / 188.54 / 193.13 | 844/1441 (58.57%) | 853/1441 (59.20%) |
| immich_scene_coordinator | 5.97 / 7.91 / 22.59 | 1142.43 / 1766.41 / 2729.61 | 840/1441 (58.29%) | 851/1441 (59.06%) |
| postgresql | 14.89 / 17.36 / 104.49 | 1436.86 / 2083.52 / 2286.66 | 843/1441 (58.50%) | 852/1441 (59.13%) |

历史查询沿用看板按 name 聚合的口径，会跨同名容器的重建和镜像变化；当前镜像 ID 只标识采集时运行状态，不能为全部历史样本背书。原始 start_time_seconds 与 last_seen_seconds 曲线一并保存，便于对齐重启及判断样本新鲜度；低频网格仍可能漏掉短暂事件。

## API 进程与 Swap

进程快照时间：2026-12-03T04:21:25.986Z。只读取该容器的精确 PID 和 /proc/status 白名单字段，没有导出命令参数或环境变量。

| 进程 | PID | RSS (MiB) | VmSwap (MiB) |
| --- | --- | --- | --- |
| tini | 13115 | 0.02 | 0.07 |
| immich | 13239 | 97.22 | 317.86 |
| immich-api | 14116 | 83.67 | 496.95 |

源码 server/src/main.ts 中 API 通过 fork 启动，非 API worker 使用 new Worker；已只读核对当前镜像的 /usr/src/app/server/dist/main.js 同样存在这两种启动方式。因此 immich 主进程不能只按空壳 supervisor 处理。RSS 包含共享页，各进程 RSS 不宜直接求和作为物理内存；VmSwap 说明非驻留页，低 RSS 不能证明低内存需求。本次没有取得 API 独立的 CPU 时间序列、PSS 或请求级追踪。

Docker stats 只作旁证：其瞬时 CPU、内存和 Grafana 五分钟速率不是同一时间口径。当前环境返回的 Block I/O 为 0B、PIDs 为 0；实际进程存在，因此这些字段不作为真实零值结论。网络计数是自启动以来累计字节，也不能当作吞吐率。

## 主机背景负载

| 指标 | 一小时末值 | 有效样本均值 | 网格峰值 |
| --- | --- | --- | --- |
| host_cpu_percent | 51.72 | 16.45 | 51.72 |
| host_iowait_percent | 28.39 | 5.05 | 38.99 |
| host_load1 | 8.62 | 3.10 | 19.85 |
| host_memory_available_bytes (MiB) | 13603.98 | 9632.79 | 13947.49 |

主机快照的内存和 Swap 原始字段：

- MemTotal:       24209548 kB
- MemAvailable:   14049200 kB
- SwapTotal:      16625580 kB
- SwapFree:        8551340 kB

主机存在其他业务负载，I/O wait 与 Swap 的变化需要与独立基准对齐；目前没有证据将它们归因到 Immich API。主机磁盘速率按设备另存于原始数据，也没有拆分到具体服务。

## 部署身份

当前公开版本接口返回 3.4.2，不包含可证明当前服务源码提交的值。运行镜像 ID、标签和启动时间如下；原始 host JSON 保留 immich.fork.* 标签，它们仅为镜像声明，不当作完整的源码复现证明。

| 容器 | 镜像标签 | 镜像 ID | 当前容器启动 UTC |
| --- | --- | --- | --- |
| immich_server | immich-server:remove-photo-edit-nav-20261202 | `sha256:c3812a3c3f288313b684ca371234c89e2d4dc3335afd3a72227ea8115349ee90` | 2026-12-03T01:36:42.629022449Z |
| immich_machine_learning | ghcr.io/immich-app/immich-machine-learning:v3.4.2 | `sha256:e1abc3a59f856602b8e3dbe55158d66a5977646c67b721ae36d196e9f751506d` | 2026-12-03T01:36:32.167825109Z |
| immich_redis | docker.io/valkey/valkey:9@sha256:8e8d64b405ce18f41b8e5ee20aa4687a8ed0022d1298f2ce31cdcf3a76e09411 | `sha256:d49bf19b0eff47e3b6d9a264fdb5eff4ac55de54d343e7fa7244a0f3f16b668d` | 2026-12-03T01:36:33.112090883Z |
| immich_scene_coordinator | immich-scene-stacks:scene-v1.3 | `sha256:165bc1e25d29185dc53cb22e19a406a4fe1b92734e707f948ee5dc052bd6c8ef` | 2026-12-03T01:36:34.950104397Z |
| postgresql | homelab-postgres:17.11-vchord0.4.3-vector0.8.1-20261110 | `sha256:6bf7f76b99eb71486c1893e018d63335e77838f0476f5a198a0ae8d3f53f33e3` | 2026-12-03T01:36:31.737620587Z |

## 证据与缺口

- [Grafana 原始样本及全部 PromQL（gzip 压缩 JSON）](resource-baseline-grafana-20261203.json.gz)：只保留必要的 name/device、时间和值，没有登录 Cookie、Token 或账号密码。
- [统计结果](resource-baseline-summary-20261203.json)：均值、P95、峰值、末值及每项覆盖率，可逐项回算。
- [本机与部署快照](resource-baseline-host-20261203.json)：版本、镜像、限制、启动时间、进程 RSS/Swap 和 Docker stats 白名单字段。
- 容器 read/write bytes 与 network receive/transmit rate 在当前数据源均返回空序列，记为未测得，不能记作 0。
- 没有生产请求量、路由级 P50/P95/P99、队列积压/等待/执行分布、数据库慢查询与服务级磁盘归因。本次不新增遥测配置，不制造生产写入来补这些指标。

## 重构后的比较方式

1. 在隔离测试栈固定镜像 ID、数据库/schema、Valkey、worker 和同一批 1970 年合成媒体，TypeScript 与 Go 使用各自独立状态。
2. 把 API 与 worker 分容器；分别采集 CPU 核秒、RSS/working set、Swap、峰值和终态清理。数据库使用独立实例或可归因的统计，不与全机共享容器总量混算。
3. 按登录、查询、上传去重、同步、下载/Range、ZIP、视频与异步任务场景记录吞吐、延迟分位数、错误率、队列等待和执行时间，固定并发及冷/热缓存。
4. 同时记录硬件、主机 CPU、I/O wait、磁盘和采集成功率；先验证行为等价，再比较资源。保存原始数据、查询及失败，不能只保留最好的一次。

本次只建立目录分层和观测证据，不声称 Go API 已实现或性能已改善；未改数据库、迁移、官方客户端或生产部署。
