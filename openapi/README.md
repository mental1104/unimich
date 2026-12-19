# 后端 OpenAPI 文档

核心控制器的完整文档为 [immich-full-openapi-specs.json](immich-full-openapi-specs.json)，可导入支持 OpenAPI 3.0 的接口工具。它由当前整合源码及核心控制器注册表生成，包含默认 Swagger 隐藏的 Fork 端点。

生成文件的服务器地址使用相对 `/api`，导入工具时为它设置目标 Immich 实例的域名。

当前收录 59 个核心控制器、244 个路径、356 个操作和 475 个 schema。生成后与这些控制器的已注册路由逐项核对，操作 ID 唯一，所有 schema 引用在本文件内可解析；结果见 [coverage.json](coverage.json)。HLS 主列表、SSE、HTML 快照及二进制文件使用对应媒体类型。

API 模块还通过锁定的 FUTO 备份依赖引入 11 个控制器、53 个操作，尚未收录到本文件；维护进程另有 11 个同路径的合同变体。不能把这份文档的覆盖率理解为整个 API 容器的验收覆盖率。完整盘点和重构验收范围见 [Go API 兼容性矩阵](../server/docs/go-api-compatibility/README.md)。

[immich-openapi-specs.json](immich-openapi-specs.json) 保留默认兼容范围，用于现有官方 SDK 生成；完整文档使用控制器限定的操作 ID，避免 Fork 方法同名冲突。默认线上 Swagger 可见范围不因完整离线生成而改变。

## 主要扩展能力

| 路径前缀 | 能力与边界 |
| --- | --- |
| `/fork/album-categories` | 原生相簿分类及组归属，仍遵守当前账号的相簿权限。 |
| `/fork/search-presets` | 已保存条件、目录与顺序管理。 |
| `/fork/search/smart` | 现有混合搜索；模型和缓存可用性受部署配置约束。 |
| `/fork/scene-stacks` | 按现有权限读取完整场景分组。 |
| `/fork/insta360-preview`、`/fork/video-playback` | 派生全景预览、按需 HLS、会话能力及释放；读取资产始终校验权限。 |
| `/fork/nikon/he-v1.wasm`、`/fork/nikon/recipes-v1.json` | GET / HEAD 仅供登录会话按需读取私有 NEF 高效率解码器和云端配方，未安装返回 404。禁止分享链接、API Key 和公共静态访问。 |
| `/fork/photo-copilot`、`/fork/photo-edit-advice` | 既有分析、对话、建议与版本管理；需相应服务和目录配置。移除网页导航不等于删除这些 API。 |
| `/fork/media-ai-review` | 当前账号的只读评审快照与目录；真实评审数据还需网页会话，API Key 等身份可能只取得不可用状态或 404。 |
| `GET /fork/active-files?node=metadataExtraction` | Go 管理员扩展，需 `queueJob.read`。按流水线节点读取执行中作业，返回 `files`（仅文件名及可选的 batch、sidecar 标记）、`unresolved` 和 `truncated`。最多 100 项，批次成员无法确定逐文件读写时刻。不进入官方 SDK。 |
| `/admin/fork/*` | 管理员流水线、时间线日期与备份策略；保留管理员及操作权限约束。 |

## 合同范围

这是整合后的**源码接口能力**，不是生产环境所有可选功能均已启用的声明。本次代码整理没有部署新合并后端、运行迁移或恢复暂停的分析/客户端草稿；线上仍使用独立验收过的既有镜像。功能开关、目录、权限和后端依赖可能使某些请求返回不可用状态。

28 个 Fork 成功响应尚未在现有代码中声明静态响应 DTO，已逐项标记 `x-immich-response-schema-incomplete` 并列在 coverage.json 中；没有虚构这些动态字段。其具体载荷以相应控制器、服务和已有功能合同为准。部分运行时校验的动态查询也需参照源码；例如评审目录的 `limit` 为 1–50，默认 24，跨页携带同一 `revision`，照片排序与视频筛选不能互换。此文档不把省略静态 schema 解释为必定没有响应正文。

## 重新生成与核对

使用项目锁定的依赖和 Node 24，在仓库内执行：

```sh
cd server
pnpm build
node dist/bin/sync-open-api.js
node dist/bin/sync-open-api.js --full
cd ..
node openapi/verify.mjs
```

生成命令使用 Nest preview 模式，不实例化业务服务，不监听端口，也不执行数据库迁移或任务队列。本轮在 `--network none` 的隔离容器中实际执行。`verify.mjs` 对照编译产物中的真实注册控制器检查路由覆盖、操作 ID 和本地引用，生成 coverage.json。

TypeScript SDK 沿用 mise.toml 的锁定 oazapfts 7.5.0 命令，以默认兼容文档生成，再独立构建；不以完整 Fork 操作 ID 替换既有客户端合同。

## 限定范围的随机时间线

已登录 Web 可用 `POST /api/fork/timeline/bucket?timeBucket=random`，通过原查询参数指定相簿、人物或地图范围。保留相同的权限和筛选。请求体是 JSON 对象，人物与地图可附原时间线排除条件，地图必须携带 `selectedIds`（单次请求 1 至 1000 个选中资产 UUID）。Web 将全部选中 ID 打乱，每次提交最多 60 个互不重叠的 ID，跳过筛选后的空页。返回跨月随机结果，每页最多 60 项，沿用时间线平行数组。相簿启用堆叠时额外返回与各行对应的 `members`，仅限相簿内可见成员。共享链接不可用。

已登录 Web 在上述随机时间线和 `POST /api/search/random`（请求体不含 `filter`）中可附加 `forkShuffle: {seed: uint32, after?: UUID}`。首请求只传种子，续页沿用相同筛选与种子，传入上一页最后一个资产 ID。服务端按带种子的 ID 哈希值及 ID 排序，从该位置之后继续。地图分段使用各自的 ID 集合，只传种子。共享链接不支持该扩展。省略 `forkShuffle` 时保留原有独立抽样行为。

## 智能相簿浏览筛选

`forkAlbumBrowse.order` 可取 `latest`、`oldest` 或 `random`。仅随机排序需同时提供无符号 32 位整数 `shuffleSeed`。元数据查询按拍摄时间或稳定种子分页。文字和语义检索非随机时沿用相关性游标，Web 对已加载结果按时间排序。

智能相簿随机浏览通过 `POST /api/fork/search/unified` 提交 `query` 或 `queryAssetId`（二选一）、原筛选、`forkAlbumBrowse.order=random` 与同一轮 `shuffleSeed`。服务端先返回 `phase=semantic`、`semanticStatus=pending` 和 `assets.nextCursor`，准备好后按固定顺序分页。Web 每页请求 60 项，续页沿用筛选与种子，使用 `unifiedCursor`。会话过期返回 409，需重新开始。普通规则使用原元数据接口。


Web 可在 `POST /api/search/metadata`、`POST /api/search/smart` 和 `POST /api/fork/search/unified` 的请求体顶层附加 `forkAlbumBrowse` 对象。可选字段包括 `media`（IMAGE 或 VIDEO）、`favorites`（true 仅查询当前用户拥有且已收藏的资产）、`ratings`（0 至 5 的不重复逗号分隔数字，0 表示未评级）。平铺及结构化搜索都在分页前与原条件取交集。省略时保留原语义。此 Fork 扩展不写入已保存规则，不改静态规范和 SDK。普通相簿继续使用原时间线参数，点赞接口保留。

## 探索专题与随机分页

`POST /api/fork/search/explore` 是 Web 使用的只读 Fork 扩展，要求 `asset.read`，不允许共享链接。仅查询当前账号拥有且在线、有效、未删除的时间线图片。个人相簿排除设置不影响探索。每次请求都校验可见范围，响应使用 `private, no-store`。不改官方静态规范、SDK 或原有集合接口。

三种请求都需要 `seed`（0 到 4294967295 的整数）。不接收相簿、用户、向量或自定义检索条件。

- `mode: "covers"` 返回 `{themes, themesUnavailable}`。主题名映射到 `{ids, total}`，每个非空主题最多 32 个轮播 ID，数量按完整匹配范围计算。智能搜索不可用时只给出全部照片，并设置 `themesUnavailable: true`。
- `mode: "page"` 需要 `theme`，允许 `all`、`night`、`portrait`、`mountains`、`snow`、`water`、`plants`、`animals`、`architecture`、`food`。按种子哈希和资产 ID 排序。可选 `anchor` 为首张封面 UUID，仅当前集合中的照片可置首。返回 `{items, total, hasNext, next?}`。每页最多 100 张，续页保留相同的 `theme`、`seed` 和 `anchor`，将 `next` 作为 `after` 传回。顺序固定，底层成员随图库变化。
- `mode: "ids"` 仅允许 `theme: "portrait"`，返回完整的 `{ids, total}`，供 Web 按需分批读取构图点位。智能搜索不可用时专题翻页和排序返回 503，`all` 仍可用。

## Go 扩展接口的待整理分页

`POST /api/fork/search/collection` 使用当前登录用户的权限。此扩展未收录在上述静态规范中。省略 `mode` 时沿用原响应，首页包含总数。指定 `albumIds` 时支持原模式、`themeCovers` 和 `coverIds`。

旧版探索页以 `page: 1` 和 `mode` 单独请求本人时间线最新入库的照片，按 `createdAt` 及 ID 降序，最多 200 张。 `latestCover` 只返回首张，`latestCovers` 最多返回前四张，`latestPhotos` 返回整批。三者的 `total` 都是截取后的总数，`hasNext` 为 false，不能与相册、待整理筛选或随机种子混用。

旧版探索页轮换用 `mode: "coverIds"` 和 `page: 1`，只返回 ID。传入 1 至 8 个 `albumIds` 时，按相簿 ID 返回各自最多 200 张可见照片的 ID 数组，校验相簿成员身份，排除已删除、归档和锁定照片。省略相簿时按 `latest` 返回最新入库的最多 200 张照片 ID。探索封面和详情均不应用个人相簿排除设置。浏览器自行打乱顺序，不修改相簿。

旧版探索页用 `mode: "themeCovers"`、`page: 1`、1 至 8 个 `albumIds` 和等长的目标宽高比数组 `coverRatios`（0.25 至 4）请求主题封面。按相册访问权限、照片可见性、评级、比例与分辨率选图，返回相册 ID 到资产 ID 的映射，无候选的相册省略。不会写回相册封面。

相册平铺可随 `albumIds` 传入可选的 `shuffleSeed`（0 至 4294967295 的整数）。同一轮分页复用同一个种子，重新随机时更换种子并从第一页开始。可改传 `oldest: true` 按拍摄时间从旧到新排列，与随机种子互斥。两者省略时默认从新到旧。待整理不接受这两个排序字段。

待整理可以用相同的 `rules` 和 `excludedIds` 分两次查询。传入 `mode: "page"` 和从 1 开始的 `page` 返回 `items` 和 `hasNext`，每页最多 100 条。传入 `mode: "count"` 和 `page: 1` 仅返回 `total`。两次查询之间若图库发生变化，统计反映计数时的匹配情况。

登录后的相册详情使用两个时间线接口的可选查询参数 `albumRatings`，平铺视图在上述集合请求中与 `albumIds` 一起传同名字符串。用英文逗号分隔不同星级，`0` 代表未评级。例如 `5,4,3,0` 包含 3–5 星及未评级。省略时不限制星级。匿名分享链接不支持此筛选。

### 待整理智能分组和单张文件修正

智能相簿创建与编辑请求可在顶层传布尔字段 `countsAsOrganized`。新建省略时默认开启，编辑省略时保留原值。目录及列表响应省略该字段表示开启。关闭仅改变本人的待整理排除范围，普通相簿成员关系仍然生效。Web 从来源组创建的草稿默认关闭，拍摄事件草稿默认开启。

- `POST /api/fork/search/collection` 在原待整理条件上使用 `mode: "suggestions"`，要求 `asset.read` 和 `album.read`。首页传 `page: 1`，续页递增页码并将上次的 `nextCursor` 原样放入 `cursor`。每页最多 5,000 项，按拍摄时间和 ID 倒序。响应含 `items`、`hasNext`、`albums`、`albumsTruncated`。首页附带本人私有普通相簿按 UTC 日期聚合的时间、位置参考，最多 10,000 组。Web 每批最多分析 50,000 项。续批会重新分组，跨批事件可能分开。
- `POST /api/fork/search/suggest-prefixes` 要求本人登录会话和 `asset.read`。传 `presetId` 和 1 至 200 个 `assetIds`。当同一目录有至少两组有效参考图时，返回候选图片的 `id`、`presetId`、余弦相似度 `score` 和领先第二名的差值 `margin`。多前缀合并为同一本相簿的参考图。分值仅供人工核对。
- `POST /api/fork/search-presets/{id}/correct-pending` 只接受拥有照片及外部图库的管理员登录会话，要求 `asset.update`。传单个 `assetId` 和 `action`。`directory` 保留原文件名并移至规则指定目录。`prefix` 仅在目录已经匹配且规则有唯一数字编号时，为时间戳截图补上编号。首次预览返回 `from`、`to`、`proof` 和 `applied: false`。逐张核对后将该次 `proof` 作为 `confirm` 再次发送，成功返回 `applied: true`。服务端从当前规则推导路径，不接受自定义目标路径。

写入仅支持 Linux 上同一导入根和挂载内、最多 64 MiB、有完整内容索引和已发布日期回执的独立外部图片。拒绝复合文件、旁车、版本和备份引用、关联相簿、自动共享命中、过期预览及目标已占用等情况。文件移动与数据库提交跨系统。遇到 409 或中断，先核对资产当前路径、文件和摘要。若有 `fork-pending-correction:<assetId>` 恢复记录，需由管理员核对原路径、目标路径、索引与日期回执后恢复一致性。禁止未经核对直接重试、反向移动或清除记录。回退程序不会撤销已经确认的文件变更。

### Web 分组内的小标题

`GET /api/fork/album-categories` 可返回 `headings`，由普通相簿 UUID 或 `smart:<UUID>` 对应当前用户的小标题。没有有效标题时省略该字段。只有选中具体分组时，Web 才在封面和列表中显示小标题。未设置的相簿直接排列在前面。没有额外的目录层级或默认标题。

用 `PUT /api/fork/album-categories/heading` 发送 `{"groupName":"<组存储名>","keys":["<相簿键>"],"heading":"<小标题>"}`，要求 `album.update` 权限。使用分组存储名，保留用户界面上的显示别名。一次提交 1 到 1,000 个不重复的键。标题去掉两端空白后最多 60 个 UTF-16 码元，显式空串表示清除。成功返回 204。任一成员已移出该组或不再可见时，整批返回 404，不写入更改。

此偏好只对本人可见。移出原组或改动组存储名后隐藏旧标题，回到原组且没有另设新标题时可再次显示。不会改动相簿名称、规则、照片、共享权限或分区归属。该扩展不改动官方 SDK。

小标题顺序按账号和分组独立保存。目录可返回 `headingOrders`，把分组存储名映射到该组已排序且仍可见的标题数组。调用 `PUT /api/fork/album-categories/heading-order`，请求体为 `{"groupName":"<组存储名>","headings":["<标题一>","<标题二>"]}`。要求 `album.update`，每次提交 2 到 1,000 个各不相同的有效标题。空标题、重复项或格式错误返回 400，标题已不可用或不属于该组返回 404，整批成功返回 204。仅调整个人目录顺序，不移动相簿。

未保存顺序时沿用首个相簿的出现顺序。已保存顺序时新标题接在后面，筛选时拖动保留已排序的隐藏项所在位置。整段改名沿用原位置，合并到已有标题时沿用目标位置。未标注的相簿始终在前，不能作为拖动的起点或终点。

### Web 相簿时间线排除

登录账号通过 `GET /api/fork/album-categories` 读取可选的 `timelineExclusions` 字符串数组。普通相簿键为 UUID，智能相簿键为 `smart:<UUID>`。用 `PUT /api/fork/album-categories/timeline-exclusion` 发送 `{"key":"<相簿键>","enabled":true}`，成功返回 204，取消时发送 false。开启时要求有普通相簿访问权或拥有智能规则，其他账号的偏好和相簿内容不变。

有排除项时，Web 将相同的月查询参数交给 `POST /api/fork/timeline/buckets` 和 `POST /api/fork/timeline/bucket`。JSON 请求体包含普通相簿 `albumIds`、集合筛选 `rules` 和动态排名命中的 `excludedIds`。随机浏览的平铺请求通过可选字段 `forkExclusions` 传入同一结构。探索页省略该字段。相簿内浏览、原有 GET 接口及官方 SDK 不变。这些 Web 扩展未纳入静态 SDK。排除仅为显示偏好，不能用作访问控制。

### 应用成片智能相簿

已保存搜索的 `conditions.mediaCategory` 可设为 `lightroom-result` 或 `affinity-result`。Web 在结构化 `filter` 中分别发送 `forkLightroomResult` 或 `forkAffinityResult`，值为 `{"eq":true}`。两者沿用现有搜索权限与可见性，仅匹配与成片同属一个用户、已提交的图片上传版本。按编辑器桥接工具的约定，`editor` 为 `other`，`note` 分别精确匹配 `Lightroom Classic` 或 `Affinity`。手工上传时填写相同标记也会命中。应用来源不从 EXIF 或文件名推断。

### Apple 截图智能相簿

已保存搜索的 `conditions.mediaCategory` 支持 `iphone-screenshot` 和 `ipad-screenshot`。Web 在结构化 `filter` 中分别发送 `forkIphoneScreenshot` 或 `forkIpadScreenshot`，值为 `{"eq":true}`。两者沿用现有搜索的权限与可见性，均为 Fork 扩展，不改变官方 SDK 和原有 `isScreenshot` 条件。

两类均只按图片像素尺寸识别，横竖屏均匹配，不要求目录、文件名、扩展名或 EXIF。iPhone 还接纳宽 360–1800 像素且高宽比 2.14–2.19 的历史竖图。iPad 仅匹配列出的屏幕尺寸，避免按比例收入全部 4:3 图片。相同尺寸的非截图也会命中，不写入资产元数据。

### 自定义像素尺寸

Web 搜索和智能相簿编辑器使用同一套宽高条件。已保存条件 `pixelSizes` 与结构化查询 `filter.forkPixelSize.in` 均为 1 至 32 个字符串。每组为 `宽x高`，两边均为 1 至 999999 的整数，例如 `1179x2556`。后缀 `:rotate` 同时匹配交换宽高。特殊项 `tall-portrait` 保留上述历史竖图范围。组内宽高一起匹配，多组取并集，和其他条件取交集。可用于照片或视频，不占用文件名规则的 or 分支。旧截图分类继续可查，在编辑器中展开为可修改的尺寸。此扩展沿用现有鉴权，无需修改官方 SDK。

### Web 地图补位置

以下接口在 `/api/fork/geo-fill` 下，供 Web 直接调用。只访问当前账号本人时间线中在线、未删除的照片。共享链接不可用，管理员不跨账号。读取需要 `asset.read`，修改另需 `asset.update`，写入照片还需 `asset.upload`。响应禁止缓存。官方 SDK 和原管理位置接口保持兼容。

| 方法与相对路径 | 输入 | 成功结果 |
| --- | --- | --- |
| GET 根路径 | `mode=missing` 或 `filled`，可选 `camera`、`year`、`albumId`、`cursor` | `items` 按拍摄时刻和 ID 降序，每页最多 200 张，非末页返回 `nextCursor` |
| GET 根路径 | `mode=references`、带时区的 RFC 3339 `from` 和 `until`，可选 `cursor` | 左闭右开，最多 76 小时，每页最多 1000 张。只取有有效位置、未经本功能补位的照片 |
| GET /options | 无 | 返回 `cameras` 与 `years` |
| GET /heat | 省略参数，或同时传 `west`、`south`、`east`、`north`（十进制度） | 无参数时返回 0.0004 度网格内照片最多的前 8 个地点。指定范围时返回视野内全部非空网格，最多 80 × 80 格 |
| POST /confirm | `ids`（1 至 200 个不同的 UUID）、`latitude`、`longitude` | 200，返回 `batch`。整批事务只填空值，不写原片或 XMP |
| POST /undo | `batch`、`ids` | 204。整批撤销或仅撤销同批的选中项。位置已改变或已写入文件则拒绝 |
| POST /embed | `batch`、`id` | 204。核验本人当前确认记录，为该资产发布含 GPS 的可恢复版本。逐张执行，同批同资产重复提交不产生新版本 |

热力图的 `items` 按照片数 `count` 降序排列，每格返回距格内平均坐标最近的一张照片的 `id`、`latitude`、`longitude`，无结果时返回空数组。统计涵盖本人时间线中所有日期的有定位照片，排除通过本功能补位的照片。经度在 [-180,180] 内，纬度在 [-90,90] 内，`west > east` 表示跨越 180 度经线。范围不完整、超界、宽高为零或南北颠倒返回 400。

照片列表每项包含 `id`、`takenAt`（UTC 瞬间）、`localDateTime`（原拍摄当地时间）、`camera` 与 `fileName`，可附带 `iso`、`fNumber`、`latitude`、`longitude`。已确认项另含 `batch` 与 `embedded`。待补照片必须有拍摄日期、至少一项曝光参数或焦距，且经纬度均为空。经纬度为双零不作为定位依据。Web 按照片自身时间偏移计算前一天至后一天，校时只影响本次匹配。前后均在 30 分钟内且相距不超过 100 米时建议采用较近一张。按相机名与同日相邻不超过 10 分钟、跨度不超过 30 分钟分组，用户可拆分。

写入仅支持内容存储可校验、至多 64 MiB 的静态 JPEG、PNG、HEIC/HEIF。原图已有定位、实况、文件变化或无法验证时拒绝，保留图库确认记录。写前后核对图像内容与文件身份，验证坐标及半球后才切换本人的原片版本，旧版本保留。400 表示输入或文件不支持，409 表示状态冲突需刷新核对。撤销不能回退已发布的文件。新增 `asset_metadata` 保留键和 `lockedProperties` 标记 `fork.geo-fill`，普通上传和元数据接口不得写入或删除该键。旧 worker 不识别标记，已有补位记录时须保留支持此标记的 worker。

### Web 相簿与人物浏览快照

`GET /api/fork/browse-preferences/{scope}?userId={当前账号 UUID}` 返回该账号在指定对象上保存的 JSON 对象，未保存时返回 `{}`。普通相簿使用 `album:<UUID>`，智能相簿使用 `album:smart:<UUID>`，人物使用 `person:<UUID>`。读取和修改分别需要 `userPreference.read` 和 `userPreference.update` 权限。服务端核对当前登录账号，快照不授予对象访问权。

Web 人物目录还使用两个账号级范围。

- `people` 的 `order` 是英文逗号分隔的唯一人物组 UUID 列表。一次 PATCH 替换整个顺序。仅 Web 人物目录在 `GET /api/people` 携带 `X-Unimich-People-Order: saved` 时按已保存的顺序排列有权限的匹配项，再分页。未排序的项沿用默认顺序，相似人脸查询不使用此顺序。
- `people-timeline` 以人物组 UUID 为字段名，字符串 `"true"` 表示在 Web 主时间线排除已识别到此人的照片和视频，`"false"` 表示恢复。Web 把这些 ID 组成已有时间线排除规则中的人物条件，不修改资产可见性或访问权限。

向同一地址发送 `PATCH`，例如 `{"sort":"random","ratings":"5,4,0"}`。成功返回 204。字段按对象合并，不影响其他字段或其他对象。仅在导入旧浏览器偏好时追加 `&initial=true`，已有快照保持不变。

| 字段 | 取值 | 适用范围 |
| --- | --- | --- |
| `sort` | `latest`、`oldest`、`random` | 相簿和人物，随机种子不持久化 |
| `ratings` | `all` 或英文逗号分隔的不重复 0–5，0 代表未评级 | 相簿和人物 |
| `media` | `IMAGE`、`VIDEO`、`all` | 普通和智能相簿 |
| `albumFilter` | `favorite`、`all` | 普通和智能相簿 |

Web 在打开对应页面时读取快照，未设置的选项沿用页面默认值。数据库沿用 `user_metadata`，以账号和 `fork-browse:<scope>` 为键、以 JSONB 存储选项。该扩展由 Web 直接访问，不改变官方偏好 DTO 或生成的 SDK。

### Travel filters (Fork Web)

Saved search conditions on `/fork/search-presets` accept `takenAfter` and `takenBefore` as legacy
`YYYY-MM-DD` or ISO timestamps with seconds and an explicit offset (for example,
`2026-01-01T09:00:00+08:00`). Web expands the selected final second through millisecond 999.
Date-only bounds retain their UTC day semantics. The optional preset `geo` tuple maps to
`filter.forkGeo.within` in structured searches. Its three numbers are latitude (−90 to 90),
longitude (−180 to 180) and radius in meters (positive, at most 20015115). The circle includes
its boundary, excludes missing coordinates and intersects other fields such as `takenAt`.
The extension uses the Fork client wrapper and leaves the generated upstream SDK unchanged.

### 智能相簿共享

登录用户以 `POST /api/fork/search-presets/{id}/share` 创建或刷新自己规则的共享相簿。仅普通登录会话可用，要求 `album.share`，不接受客户指定的目标相簿、用户或结果 ID。返回 `{"albumId":"<uuid>"}`，首次调用只建立私有相簿。目录 `GET /api/fork/search-presets/catalog` 的规则项可含 `sharedAlbumId`。成员、角色、撤权和链接沿用相簿 API，不修改官方 SDK。

共享按拥有者本人未删除的时间线内容计算，包括以后新增的匹配项。每分钟串行复核，单本限时 20 秒，失败保留上次完整成员关系并在下一轮重新计算。登录会话修改规则时同一事务更新结果。其他成员自己贡献的媒体保留，拥有者的照片以规则为准。排名搜索、归档及相簿归属条件拒绝自动共享。缺失定位不满足地理条件。成员或链接仍在时删除规则返回 409，取消全部共享后删除规则会保留独立的私有相簿。删除承载相簿后后台不自动重建。

### 智能相簿条件组

Fork 的 `/api/fork/search-presets` 保存条件可带 `anyOf`。根条件与组列表取交集，各组之间取并集，组内全部条件同时生效。文件名候选只在所在组内取并集。以下规则收录两次到访中各自符合时间、地点和目录限制的收藏项目。

```json
{
  "isFavorite": true,
  "anyOf": [
    {"takenAfter":"2026-01-01T09:00:00+08:00","takenBefore":"2026-01-01T11:00:00+08:00","geo":[30,118,500],"directory":{"path":"/a","recursive":false}},
    {"takenAfter":"2026-02-01","takenBefore":"2026-02-02","geo":[31,119,800],"directory":{"path":"/b","recursive":true}}
  ]
}
```

仅筛选多个时间段、圆或目录时，每组设置对应条件即可。条件组为 1 至 64 个非空对象，不允许嵌套。文字或图片排名、归档与相簿归属仅可作为公共条件，仍不能用于自动共享。查询时将同一数组放在结构化根筛选 `filter.forkGroups.any`，与原 `filter.or` 独立求交。权限检查、可见性、排序和分页仍在整条查询上执行。自动共享仅同步本人时间线。旧版单组规则无需迁移，旧版客户端不支持编辑新条件组。

### 照片详情中的白平衡

`GET /api/assets/{id}` 的 `exifInfo` 可附带 `whiteBalance` 对象，受现有资产读取和 EXIF 可见性限制。三个字段均可省略。没有可用的白平衡信息时省略整个对象。

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| `mode` | string | 相机模式，如 `Auto1`、`Natural Auto`、`Manual`。客户端可本地化显示。 |
| `temperature` | integer | 文件中记录的色温，单位 K。 |
| `fineTune` | string | 厂商白平衡微调，如 `+1 / -2` 或 `A-B -3 / G-M -4`。保留零值和厂商轴定义。 |

列表和同步响应无需包含该字段。Web 读取详情接口的可选扩展，保留官方 OpenAPI 和生成的 SDK。

### 单张照片的拍摄参数和直方图

`GET /api/assets/{id}` 的 `exifInfo` 还可以返回 `capture` 和 `histogram`。两者独立生成，遵循单张详情的 EXIF 权限。关闭元数据的分享、列表和同步不额外传输这些字段。未提取到的值省略，布尔值 false 和数值 0 都有含义。客户端应继续兼容先返回旧白平衡、稍后才有分析结果的情况。

| 对象 | 属性 | 语义 |
| --- | --- | --- |
| `capture` | `wbMode`, `wbVariant`, `temperatureK`, `wbShiftLayout`, `wbShift1`, `wbShift2`, `wbFineTuneRaw`, `wbSource` | 模式码、厂商细分模式、开尔文值、微调轴布局与值、显示文案及来源 |
| `capture` | `compensationEv`, `compensationSource`, `meteringMode`, `autoIso`, `stabilizationMode`, `pictureProfile` | 曝光补偿和来源、测光、自动感光度、防抖和照片风格 |
| `capture` | `focusMode`, `afAreaMode`, `focusAcquired`, `focusResultSource`, `afStable`, `afStableSource`, `afConfidence`, `focusDistanceM`, `focusNearM`, `focusFarM` | 合焦和自动对焦稳定性是两种独立信号，距离与范围单位为米 |
| `capture.regions[]` | `kind`, `ordinal`, `source`, `pointCode`, `referenceWidth`, `referenceHeight`, `centerX`, `centerY`, `width`, `height`, `diameter` | `af_box` 为参考画幅中的原始对焦框，`af_point` 只有点编号，`subject` 表示 EXIF 主体区域。显示前须处理方向和裁剪 |
| `histogram` | `pixelSource`, `colorSpace`, `algorithmVersion`, `width`, `height`, `pixelCount` | 取样来源为解码原图 original、机内嵌入图 embedded 或历史预览 preview。统计尺寸以本对象为准，完全透明的像素不计入分母 |
| `histogram` | `lumaBins`, `redBins`, `greenBins`, `blueBins`, `luma0Ratio`, `luma255Ratio` | 每个数组按 0 至 255 依次给出计数。亮度两端的比例为 0 至 1，比较时应使用相同来源、色彩空间和算法版本，不宜用于推断 RAW 传感器饱和度 |

可选扩展沿用白平衡的兼容方式，不改官方 SDK。运维与补提见[拍摄分析](../server/docs/fork-capture-analysis.md)。

### 摄影专题与构图纠错

`/api/fork/framing` 为 Go 服务端独立扩展，沿用账号鉴权，不改变官方 SDK。只针对本人在线、活动、未删除且同时具备有效光圈和快门的时间线照片。光圈值和曝光秒数必须为有限正数，曝光时间支持十进制或分数秒。共享链接无法使用。列表逐批核验 PostgreSQL 当前归属、状态、拍摄参数和图像版本，不应用个人时间线排除条件。所有响应禁止共享缓存。

| 请求 | 权限 | 语义 |
| --- | --- | --- |
| `GET /api/fork/framing?topic=snow&mode=featured&offset=0&limit=48` | `asset.read` | 必填 `topic` 为 `snow` 或 `portrait`。模式与分页默认值如左，偏移 0 至 1000000，每页 1 至 100 项。返回 `{items,nextOffset}`。 |
| `GET /api/fork/framing/{id}` | `asset.read` | 返回单张。未入索引或旧版分析已失效时分数为零，仍可纠错。无权或不存在统一返回 404。 |
| `POST /api/fork/framing/batch` | `asset.read` | 只读。传入 `{ids: string[]}`，含 1 至 200 个不重复的 UUID，忽略大小写。按请求顺序返回 `{items}`，每项与单张结构相同，不限精选分数。跳过无权、不存在或不符合拍摄条件的照片。未分析时仍可返回当前版本的手工点位。 |
| `PUT /api/fork/framing/{id}` | `asset.read` 和 `asset.update` | 请求须带 `topic`，至少提供 `label` 或 `manual` 之一。建议携带上次读取的 `version`，图像版本变化返回 409。成功返回单张。 |

`featured` 和 `all` 的模型分数下限分别为 0.65 和 0.35，包含边界。范例 `example` 和确认 `yes` 优先展示，不受分数限制。`no` 排除，`unsure` 保持模型排序，`reset` 清除当前专题标签。`review` 只收录当前专题未标注且分数在 [0.35, 0.65) 的照片，先显示最接近 0.65 的照片。模型项按分数和拍摄时间降序，再按 ID 升序。分页游标包含已跳过的过期候选，空页也须以 `nextOffset` 为准，值为 null 时停止。标注或发布新快照后可从头刷新。

单张和列表项均含 `id, version, snow, portrait`，可附 `snowLabel, portraitLabel, manual, analysis`。分析含 `width, height, points`，每个点含 `kind, x, y, confidence` 及可选的 `box {x,y,width,height}`。点与框采用显示预览中以左上角为原点的归一化坐标。`manual` 为两个专题共用的 `{x,y}`，取值均在 [0,1]，传 null 清除，省略则保持。纠错按用户、照片和图像版本保存，收藏与时间调整不影响已有标注。原片、EXIF、相簿、资产表和分析快照均不写入。

人像的 `analysis.points` 可能附带 `kind=silhouette`（可见人体轮廓的加权重心及外接框）、`shoulders`、`hips`、`knees`、`ankles`（左右同名关节中点）。与原有的 `person` 人体框中心、`face`、`eye` 和 `saliency` 分开使用。不会返回分割掩码。所有点都可缺失，客户端忽略不认识的 kind。

`IMMICH_FORK_FRAMING_DIR` 默认为 `/photo-edit-workbench/.framing`。目录由部署方预先创建。发布端以原子替换方式提供已关闭、不依赖 WAL 的 `current.sqlite`，API 按请求只读打开。独立的 `feedback.sqlite` 保存个人纠错，替换或回退快照须保留它。未首次发布时可读取符合条件的未分析单张和已确认项，存储不可用时返回 503。缺少有效光圈或快门时，列表跳过该项，单张读取和纠错返回 404，原反馈保留。

### 摄影富化进度

`GET /api/admin/fork/photography-progress` 为仅管理员可读的 Fork 扩展，要求 `queue.read`，禁止缓存。只统计具有预览和有效光圈、快门的本人时间线照片。返回 `total`、`completed`、`deferred`、`failed`，以及 `batchSize`、`batchDone`、`phase`、`device`、`generatedAt`。无有效快照时 `available=false`。不返回具体资产或账号信息，不改变官方 SDK。

### 主体与光影复盘

沿用摄影专题的本人时间线权限、光圈与快门要求、版本核验、缓存策略和分页范围。只返回当前版本已分析的照片。旧快照或未发布时列表为空，未分析、无权或详情缺失时单张返回 404。以下扩展不改官方 SDK。

| 请求 | 权限 | 语义 |
| --- | --- | --- |
| `GET /api/fork/framing/subjects?filter=all&offset=0&limit=36` | `asset.read` | 参数默认值如左。返回 `{items,nextOffset}`，空页也要继续使用非空的 `nextOffset`。 |
| `GET /api/fork/framing/subjects/{id}` | `asset.read` | 返回带热图和可用物体轮廓的单张详情。 |
| `PUT /api/fork/framing/subjects/{id}` | `asset.read` 和 `asset.update` | 必须提交 `{version,choice}`，明确传 `choice:null` 撤销。图像版本变化返回 409，成功返回更新后的单张详情。 |

列表按拍摄时间降序、ID 升序。每次选择一个 `filter`，可用 `all`、主体角色 `single/group/overall/uncertain`、光影 `bright/dark/balanced/layered` 或同场景 `scenes`。角色筛选优先采用人工选择。光影保持自动结果。同场景只取有分组的照片，先按 `scene` 降序再按上述顺序排列。分组可能跨页，客户端应合并相同标识的相邻项，只在至少两张不同照片仍可见时比较。修改角色或更新快照后从首页刷新。

单张和列表项均含 `id, version, review, choice` 和可选的同场景标识 `scene`。自动分析 `review` 包含以下数据，所有坐标均以显示预览的左上角为原点，范围为 [0,1]。

| 字段 | 说明 |
| --- | --- |
| `role, light, truncated` | 自动角色、光影分类和候选截断标记。 |
| `a50, vertical, bands` | 覆盖一半显著性能量的面积百分比（无能量时为 100）、8×8 网格中竖向边缘明显的格数、上中下三段的 L* 中位数。 |
| `spots, picks` | 最多五个热点 `{x,y,mass}`，`mass` 为能量百分比。自动主体对应 `objects` 的从零起算的下标，只有热点时下标可为空。 |
| `objects` | 最多八项。每项含 COCO 类别编号 `classId`、置信度 `score`、重心 `x,y`、面积百分比 `area`、相对全图的能量密度倍数 `density` 与相邻背景的 L* 差值 `delta`（可为 null）。详情可附最多 32 点的 `outline` 近似外轮廓。 |
| `heat` | 仅详情返回，64×64 灰度 PNG 的 Base64 字符串，无 data URL 前缀。 |

人工选择 `choice` 为 null 或 `{role,points}`。单体 `single` 标一个点，群体 `group` 标 2 至 8 个点，整体 `overall` 和待定 `uncertain` 传空数组。每个点为 `{x,y}`。选择独立保存在 `feedback.sqlite`，仅适用于同一用户、照片和图像版本，不覆盖自动结果或原有专题纠错。列表只读快照摘要。单张还读取同目录下 `reviews/<摘要前两位>/<SHA-256>.json`，校验摘要、30 KiB 上限和分析格式。替换或回退快照时须保留对应详情文件。

### 摄影研究

`/api/fork/photography/{fields,query,scenes/{id},preference}` 是账号隔离的 Fork 扩展，消费当前 PostgreSQL 拍摄信息和已发布摄影索引，不执行同步推理。字段、分桶、交叉统计、照片下钻和独立版本化盲选偏好的协议与边界见 [摄影研究](../server/docs/fork-photography-research.md)。既有官方端点和 SDK 结构不变。

## Go 扩展接口的移动端 HLS 画质

原生 iPhone、iPad 播放普通云视频时，可对 `GET /api/fork/video-playback/{id}/{sessionId}/main.m3u8` 附加 `?profile=mobile-hd`。普通登录会话可请求 720p、1080p 两档，按源片尺寸过滤，优先 HEVC。短边不足 720 像素、共享链接、API Key 及未指定此参数的请求沿用服务端原配置。会话和分片路径不变，客户端仅向主清单附加参数。

该参数表达画质偏好，不能证明设备身份或赋予访问权限。原有鉴权、资产权限和实时转码开关仍然生效。官方 SDK 不包含此 Fork 路由。
