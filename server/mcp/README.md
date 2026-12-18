# Unimich 只读 MCP

独立 Go 模块，使用官方 MCP Go SDK 的无状态 Streamable HTTP。仅监听容器网络命名空间的 127.0.0.1:8877/mcp。Tunnel Client 与它共享网络，使用文件注入 X-Unimich-MCP。不要发布端口。

仅用于单人私有 Tunnel。所有获准使用该 Tunnel 的调用者共用一把图库密钥，没有按 ChatGPT 用户区分身份。只关联本人工作区，禁止发布或共享插件。工具结果会通过隧道返回 OpenAI。图库范围包含已经加入时间线的伙伴分享，排除归档、隐藏、锁定和回收站。禁止用此配置接入多人工作区。

- get_library_stats 按类型、时间、相机、镜头、收藏计数。默认统计整个可见时间线。
- search_assets 按同一组条件搜索。semantic_search 额外接收视觉描述。每页 20 条，页码 1–100，按 nextPage 续查。
- get_asset_metadata 使用搜索结果的 UUID 查询。只返回编号、媒体类型、拍摄时间、收藏状态及可用的宽高。无图片、路径、人物、描述和 GPS。
- 全局每秒补充一次请求额度，突发 8 次。上游超时 15 秒，不跟随重定向。查询日志只含端点与 HTTP 状态。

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

确认 ready 和 MCP 初始化成功。服务不提供 OAuth，OAuth 自动发现返回 404。按 [OpenAI Tunnel 文档](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels) 在个人 ChatGPT 插件中选择 Tunnel 和 No Auth。不要填写图库密钥。验证四个只读工具并试查统计。ready 仅表示隧道就绪。

暂停访问执行 docker compose --profile tunnel stop。移除服务执行 docker compose --profile tunnel down，并在图库撤销专用密钥、在 Platform 停用对应 Tunnel。不要撤销其他服务共用的控制面运行密钥。
