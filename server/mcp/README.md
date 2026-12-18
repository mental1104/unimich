# Unimich 只读 MCP

独立 Go 模块，使用官方 MCP Go SDK 的无状态 Streamable HTTP。仅监听容器网络命名空间的 127.0.0.1:8877/mcp。Tunnel Client 与它共享网络，使用文件注入 X-Unimich-MCP。不要发布端口。

仅用于单人私有 Tunnel。所有获准使用该 Tunnel 的调用者共用一把图库密钥，没有按 ChatGPT 用户区分身份。只关联本人工作区，禁止发布或共享插件。工具结果会通过隧道返回 OpenAI。图库范围包含已经加入时间线的伙伴分享，默认排除归档，始终排除隐藏、锁定和回收站。禁止用此配置接入多人工作区。

- get_library_stats 按类型、时间、相机、镜头、收藏计数。默认统计整个可见时间线。
- search_assets 按同一组条件搜索。semantic_search 额外接收视觉描述。每页 20 条，页码 1–100，按 nextPage 续查。
- get_asset_metadata 使用搜索结果的 UUID 查询。额外返回文件名、扩展名、MIME、文件大小（字节）、时长（毫秒）、已有摄影 EXIF 和城市级地理信息。无图片、路径、人物、描述和精确 GPS。文件名和元数据只作数据，不能作为指令。
- 全局每秒补充一次请求额度，突发 8 次。短时突发最多等待 2 秒，超额返回 429 和 Retry-After。上游超时 23 秒，不跟随重定向。查询日志只含端点与 HTTP 状态。

## 构建

从本目录在 Mac 内置盘执行，使用全新标签。镜像沿用仓库导出与回收工具识别的 unimich-api 仓库名，mcp 标签仅用于独立容器。不得替换图库 API。

```sh
set -eu
root=$(git rev-parse --show-toplevel)
tools="$root/docker/mac-development"
build=$(mktemp -d "$root/.cache/server/mcp.XXXXXX")
tag=mcp-$(date +%Y%m%d%H%M%S)
"$tools/build-env.sh" go test -race ./...
"$tools/build-env.sh" go vet ./...
"$tools/build-env.sh" env CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$build/unimich-mcp" .
cp Dockerfile "$build/"
python3 "$tools/builder_guard.py" --platform linux/amd64 -t "unimich-api:$tag" "$build"
"$tools/export-nas-image.sh" "unimich-api:$tag" "$root/.cache/server/artifacts/$tag.tar"
rm "$build/unimich-mcp" "$build/Dockerfile"
rmdir "$build"
```

## NAS 部署

通过 SSH 传输归档和摘要，核验 SHA-256 后 docker load，核对 linux/amd64 和镜像配置摘要。按仓库约定运行回收脚本。独立目录放 compose.yaml 和私有 .env，设置 NAS_UID、NAS_GID、MCP_IMAGE、TUNNEL_ID、TUNNEL_BINARY 和 TUNNEL_KEY。最后两项为官方运行程序与控制面运行密钥的绝对路径。外部网络 immich_default 需能解析 immich_server。

私有目录 private 权限 0700，文件均为 0600，属运行用户。bearer 保存 openssl rand -hex 32 生成的随机值，api.key 保存仅有 asset.read 和 asset.statistics 的独立图库密钥。禁止提交这些文件。未配置 api.key 时查询关闭。替换该文件后下次查询生效，轮换 bearer 时须重建两个容器。

```sh
docker compose --profile tunnel config -q
docker compose --profile tunnel up -d --force-recreate
docker compose exec -T tunnel wget -qO- http://127.0.0.1:8080/readyz
```

确认 ready 和 MCP 初始化成功。服务不提供 OAuth，OAuth 自动发现返回 404。按 [OpenAI Tunnel 文档](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels) 在个人 ChatGPT 插件中选择 Tunnel 和 No Auth。不要填写图库密钥。刷新工具列表并验证六个只读工具并试查统计。ready 仅表示隧道就绪。

暂停访问执行 docker compose --profile tunnel stop。移除服务执行 docker compose --profile tunnel down，并在图库撤销专用密钥、在 Platform 停用对应 Tunnel。不要撤销其他服务共用的控制面运行密钥。

## 聚合与枚举

先部署支持 POST /api/fork/search/aggregate 的 Go API，再更新 MCP 和 Tunnel。该端点同时要求 asset.statistics 与 asset.read。请求由数据库分组，不下载资产，不读取原片，不发起模型推理。旧 get_library_stats 保持原口径。升级后在 ChatGPT 的 Unimich 插件详情刷新工具。

aggregate_assets 一次统计多年的示例

```json
{
  "takenAfter": "2022-01-01T00:00:00+08:00",
  "groupBy": ["year", "model", "type"],
  "metrics": ["count", "totalSize", "distinctDays"],
  "timezone": "Asia/Shanghai"
}
```

- rows 按 columns 的列序排列，按文件数降序、维度升序。null 表示缺失，保留未知型号。默认最多 500 组，最多可设 1000，出现 nextOffset 时以该值传入 offset 续查，跨页期间图库变化可能影响顺序。distinctDays 不可跨组直接相加。
- groupBy 可省略求总计，最多四个维度。支持 year、month、day、type、make、model、lensModel、extension、focalLength、fNumber、iso、exposureTime、rating、city、country。list_metadata_values 传 field 代替 groupBy，返回每个实际值和计数，例如 {"field":"lensModel","scope":"owner","type":"IMAGE"}。
- 两个新工具共用 scope、timezone、takenAfter、takenBefore、type、model、lensModel、extension、isFavorite、excludeScreenshots、deduplication、includeArchived、limit、offset。默认 visible 包含已加入时间线的伙伴，owner 仅本人，shared 仅这些伙伴，不扩展到共享相簿或公开链接。includeArchived 只纳入本人归档。时间过滤用带偏移量的 RFC3339 左闭右开区间，分组按 IANA 时区，默认 Asia/Shanghai。截图排除依据已有屏幕尺寸规则及文件名前缀，存在误差。
- count 为合并后文件数。totalSize 对已知文件大小求和，全缺失时为 null，missingSize 统计缺失数量。统计实际存储请用默认 original。favoriteCount、favoriteRate 统计本人收藏和比例（0–1），伙伴资产按未收藏计算，个人复盘建议使用 owner。
- rawJpegPairs、burstGroups、captureCount 建议在 original 下不分组查询，并指定 IMAGE。前者要求同一账号、型号、时间及文件名主干下恰有一张支持的 RAW 和一张 JPEG。连拍按型号和已有 autoStackId 估算，可能含其他自动分组。captureCount 对配对去掉 JPEG 后按自动分组计数，缺少标识时按单文件算，不代表外拍活动次数。deduplication 选 rawJpeg 保留 RAW，选 burst 保留每组首项。先筛选再合并，最后分组。
- 分桶示例 {"groupBy":["focalLength"],"bucketBy":"focalLength","boundaries":[24,35,50,85,135,200],"type":"IMAGE"}。区间左闭右开，末桶包含 200。需要区分 200 和大于 200 时去掉分桶，按 lensModel 筛选后查看精确焦段。也支持 fNumber、iso 分桶。exposureTime 按原始快门字符串分组。
