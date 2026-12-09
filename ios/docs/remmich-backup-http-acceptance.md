# Remmich 备份公开 HTTP 隔离验收（2026-11-24 19:16–19:24 Asia/Shanghai）

本轮通过公开 HTTP 实际上传、读取和下载合成媒体，保存 31 次请求响应。普通 PNG、有效 MP4、MOV 动态资源及 PNG 静态资源上传成功，四份原片下载与源文件逐字节和 SHA256 完全一致。重复判定及回收站标记符合当前客户端契约。同时实际复现“静态照片仍可关联已在回收站的动态资源”，证明完成前独立读取 motion 的必要性。

**这不是 Swift 客户端、PhotoKit、真机 Live Photo 或官方客户端共存验收，也不是原子配对证明。** 没有运行任何 Swift、Xcode、iPhone 或 iPad。没有把服务端中等粒度测试或单元测试当作上传通过。

## 执行边界

- 全新 Docker project：`remmich-http-20261124-4almsb`。全新 PostgreSQL、Valkey、媒体及数据库目录，均位于 `/volume2/codex-home/mental1104/tmp/remmich-http-20261124-4alMsb/`；未读取生产 env、凭据或照片，未复用生产卷/队列/容器/网络。
- 网络为新建 `internal: true` 的 `10.245.24.32/28`，仅三个本轮容器加入，标签 `remmich.test.scope=synthetic-backup-http`。合成媒体工具容器使用 `--network none`。
- Compose 声明了宿主 `127.0.0.1:24985:2283`，但 Docker 24 的 internal 网络并未实际发布端口，宿主请求失败 `000`。未改成可出网网络。实际 curl 在**本轮新建 server 容器内**通过 `http://localhost:2283/api` 访问 API 的容器 loopback；API 在 testing 环境监听 `[::1]:2283`。这是完整网络 HTTP/multipart 链路，没有直接调用服务方法。
- 仅首次启动的新库运行迁移；没有执行 e2e `resetDatabase`、清生产队列或改生产容器。测试 ML 与 reverse geocoding 通过本轮配置关闭，没有更改生产设置。
- 没有下载镜像或构建新服务；复用受信缓存镜像字节。不是用当前本地 aa9/71540 等源码构建出的镜像，不能把本轮结果直接归因于本地源码头。

| 角色 | 实际镜像 SHA |
| --- | --- |
| Server / 合成媒体工具 | `sha256:7310097df26f44abf163771913abd5cbfd5d6b93018a8adb66d2238b723ca223` |
| PostgreSQL | `sha256:178719aeb38df6f0ce8edc1d8320008379fcf04eb3444e76419cc98d9861e331` |
| Valkey | `sha256:726dea3590a895d94203fe918b97ae2af8f609f04675590be0070cf64797ba88` |

Server 镜像 revision 标签为 `c15f4ca09a26ae1dc905e351dedc79579f63960a`，启动日志版本为 `v3.4.2`。未启用 Fork 的 iPhone 外部库目标环境变量，**本轮未覆盖 Fork 自定义落盘根目录和外部库关联**。

## 实际结果

| 场景 | 实际公开 HTTP 结果与断言 |
| --- | --- |
| 新库账户与鉴权 | 首位 admin 注册 201、登录 201；未带 token 读静态资源 401。账户完全为本轮合成账号，未测试换号生命周期。 |
| 上传前判重 | 4 个 SHA1 的 `POST /assets/bulk-upload-check` 为 200，每项 `action=accept`。 |
| 普通原片 | PNG 与 MP4 的 `POST /assets` 均 201、`status=created`；回读同 UUID、同 owner、正确 IMAGE/VIDEO、非回收站。 |
| 逻辑配对 | 先 MOV `visibility=hidden`，再 PNG 携 `livePhotoVideoId`，均 201；静态 GET 链接相同 motion UUID，motion GET 为同 owner 的非 trash VIDEO/hidden。 |
| 原片下载 | 4 个 `GET /assets/:id/original` 均 200，逐字节相同，SHA256 相同。重复 PNG 上传后再次下载仍相同。 |
| 重复上传 | 4 项 precheck 均 reject/duplicate、同 assetId、`isTrashed=false`；再次 multipart 上传 PNG 返回 200/duplicate/同 UUID。 |
| 回收站重复 | `DELETE /assets`、`force=false` 为 204；GET `isTrashed=true`；precheck reject/duplicate/同 UUID/`isTrashed=true`。再次 multipart 上传已 trash PNG 仍 200 duplicate，且 GET 仍 trash，不会恢复。 |
| 动态资源独立被移入回收站 | motion 软删除 204，GET 仍同 UUID/owner/VIDEO，但 `isTrashed=true`；原静态资源仍非 trash，且 `livePhotoVideoId` 没有清除。 |
| 新静态资源关联已 trash 动态资源 | 新合成 PNG 携该 motion UUID 上传仍 201，GET 保留链接且静态非 trash；motion precheck 明确 `isTrashed=true`。这是实际复现的服务端边界，不能仅凭静态链接判定备份完成。 |

合成源文件为 64×48 PNG、1 秒 64×48 MPEG-4 MP4、1 秒 64×48 MPEG-4 MOV，以及不同颜色 PNG。MP4/MOV 用真实 FFmpeg 生成并经 ffprobe 检查 video stream、容器和 duration，非把文本/PNG 重命名成视频。没有 Apple Live Photo content identifier、HEIC/HEVC、HDR、拍摄元数据或真实相册照片，故不代表 PhotoKit 配对兼容性。

| 原片 | 字节 | 源与下载 SHA256（相同） |
| --- | ---: | --- |
| original.png | 170 | `4c3a7f528150b57f765cdd2f8567adc6d5b7354fb8bbb24c9c3e22f2bd068ed9` |
| original.mp4 | 2639 | `cdfdf7f010272daf2762f98749ed69382fe7703ad441ad28890a34aad2bccce0` |
| motion.mov | 953 | `a58158307e05aaa43577f95f75e1ca4365f9b91b3e68f10e61795ae2ec2d6e10` |
| still.png | 170 | `bfc8233a2de27c6eb16506a58094d3bd17d2642f62a6920ae77e93cb6f9a5a22` |

## 与冻结候选的关系

对照已交 motion 修复 `2c13d912c75e4627b32d61f9c5e8c0084c887479`（root 已纳入 `d21356d`），`PhotoBackupWorker.swift:91–112` 在 verifying 阶段先验证静态 UUID/owner/非 trash 与 motion link，再 fresh GET motion，验证相同 UUID/owner、VIDEO、非 trash，之后才 `confirmVerifiedReceipt`。本轮实际观察到的坏状态会被该谓词拒绝；**Swift worker 本身未运行**。没有 CAS，读后并发改动仍有窗口。

`LibraryMutationClient.swift:425–467` 的 SHA1 bulk precheck、`trashedDuplicate`、hidden motion、livePhotoVideoId 与 x-immich-checksum 字段均与本轮实际协议相符。这里只是源码与 HTTP 对照，不代表实际客户端取消/账号隔离/超时重试/SQLite checkpoint 已获端到端证明。

## 证据与回收

任务根目录：`/volume2/codex-home/mental1104/tmp/remmich-http-20261124-4alMsb/`。

- `evidence/http-results.json`：31 次 method/route/status。对应 `.body` / `.headers` 保存原始 HTTP 证据；登录响应只曾存私有临时文件，未纳入证据。
- `evidence/summary.json`、`original-identity.json`：正常流程和四份下载 SHA256。
- `evidence/motion-boundary.json`：真实 motion 回收站边界；`still-after-motion-trash.body`、`motion-after-trash.body`、`upload-still-with-trashed-motion.body` 为原始响应。
- `evidence/source.sha1`、`source.sha256`、`mp4-probe.json`、`mov-probe.json`：独立源摘要与有效视频检查。
- `evidence/boundary.txt`、`final-boundary.txt`、`network.txt`、`image.txt`：实际挂载、网络、端口与镜像边界。`service.log` 为仅本轮日志；启动迁移前有一次 `system_metadata` 不存在查询日志，之后 API/微服务成功启动，本轮请求均完成。
- `validate-http.cjs`、`check-motion-boundary.cjs`、`finalize-evidence.cjs`：真实 curl 执行与断言脚本，`node --check` 均通过。脚本绑定固定测试容器以避免误打生产，不能不改 project 常量就用于其他项目。
- `evidence/cleanup.json`：19:24 已完成 project-scoped Compose down。再次检查本轮容器、network、媒体工具容器均为 0；临时账号密码/数据库密码/登录 token 文件已删除，证据逐文件检查无临时秘密字节。合成 DB/媒体快照只保留在任务私有目录。

重跑必须建立另一个全新临时目录与唯一 project/subnet，不重启旧容器或复用本轮 DB：复制当前 Compose/合成 fixtures/runner 后改固定测试项目名，重新生成随机 DB/账号密码并只写 0600 临时文件，确保绑定挂载仅指向新目录，再 `up --pull never`；在 loopback 执行两个 runner，保存证据，最后仅对该新项目 `down`。现有凭据已回收，不可直接启动当前快照或将现有目录改成生产 env。

未执行：Apple PhotoKit/iCloud/后台上传、Swift URLSession 实际调用、丢包/断连/冷恢复、跨账号真实进程切换、HEIC/HEVC/大视频、Fork 自定义外部库落盘、官方 iOS 客户端共存及真机显示。这些仍是后续验收项。本轮没有改客户端、触发 CI、修改仓库或部署生产。
