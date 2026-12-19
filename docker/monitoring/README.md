# Unimich API 性能

[打开看板](https://grafana.mental1104.xyz/d/unimich-api) · [查看相簿媒体筛选](https://grafana.mental1104.xyz/d/unimich-api?var-method=POST&var-route=%2Fapi%2Ffork%2Falbums%2Fmedia)

## 采集

API 容器只读挂载独立随机令牌文件（至少 32 字符），用 UNIMICH_METRICS_TOKEN_FILE 指向容器内路径。Prometheus 在自己的 secrets 目录挂载相同令牌，只给采集进程读取。令牌仅用于 GET /metrics，切勿复用账号令牌。未配置或文件无效时不启动采集处理器。轮换需更换两端文件并重建 API。当前使用受信局域网 HTTP，跨网络部署须先配置 TLS。

本目录为两份配置的源文件。Ubuntu Services 的 Visitor 项目 services/monitoring 下分别安装 unimich.yml 到 prometheus/scrape.d/、unimich-api.json 到 grafana/dashboards/。先用 promtool check config /etc/prometheus/prometheus.yml 检查，再向 Prometheus 发送 SIGHUP。确认 up{job="unimich_api"} 为 1，Grafana 的 prometheus 数据源与文件提供器会自动加载看板。移除两份安装文件、重载 Prometheus 并取消 API 令牌挂载与配置即可停用。

## 判读

- 默认查看常规 API。可按请求类型、方法及 Chi 模板多选。stream 包含升级连接、流式内容类型和同步流，按响应头和已知路径判断，部分下载仍可能计入 api。耗时包含响应写入，不含前端渲染。成功的健康探测、静态资源、指标采集本身不计入。
- 按所选时段查看流量、P95、平均值和慢请求排行。分位数是桶内估计，超过 120 秒的最高桶不提供精确最大值。用日志核对具体异常的时间和耗时。请求取消、请求体中断与 HTTP 状态类别分开统计。
- 每 15 秒采样。rate 与 increase 至少需要两个采样点，增量可能有小数，首次采样前的事件可查当前进程累计。没有匹配样本时排行为空。切换时间段不会还原安装前的旧日志。
- 数据库排队图覆盖整个 API 进程，包括后台预计算。排队均值仅包含等待后成功取得连接的操作，取消单列。时间重合不能单独证明某个请求在等待数据库。
