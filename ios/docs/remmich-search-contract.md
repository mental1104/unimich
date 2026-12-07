# Remmich 真实搜索：执行契约与验收

2026-11-24；客户端deva521360，父gitlink293c3e8。高级smart PR6头9969913完整CI45358465406成功，合入tree同b7e0a388；合后Build45361549041运行中。草稿PR7头6ed6568已整合其余筛选/参考图/完整保存恢复及iPhone/iPad合成UI，等待前链结束后独立CI，当前草稿CI正确跳过。服务端功能基线aa9aa667f（官方稳定v3.4.2，本地修复均未部署）。阶段仍进行中。用户已授权NAS修改客户端和macOS CI、子agent并行；无Mac/真机不阻断自动验证。保持SwiftUI/UIKit/AVKit；iPhone15Pro与iPadPro2022，排除XS、清理手机空间、永久删除和覆盖原片。

## 当前入口与实现选择

当前待验整合为PR7头364a54f，独立CI45365856977运行中，包含API/app、五项phone/tablet UI及原始截图附件导出；不以测试代码存在或格式通过当执行成功。补验同账号查询交错、分页互斥/令牌环路、真实保存条件状态机；Panel草稿/确认UI与真机仍未验证。父gitlink保持已完整受测a521360。

最新固定基线为客户端deva521360，父gitlink同步。PR6完整CI45358465406及合后Build45361549041/Tests45363349761全部成功；成功收据实际下载并核对tested_revision=a521360。其余筛选/交错与生命周期补测/双设备UI仍属于PR7草稿待测，不将当前成功外推至新增代码。

服务端编译环境补验：dc7c0d41a在独立冻结依赖下完成SDK/plugin-sdk、全量tsc与Nest构建，原共享依赖49条诊断已解除；原始测试配置131项单元/契约＋23项HTTP/实际PG通过。详见[隔离构建验证](remmich-server-build-validation.md)。未部署或验证真实ML；下方旧临时映射记录属于历史证据。

剩余筛选补验新增18项，合原23项共41项HTTP/PG通过：六类别/全景/四分辨率叠加标签任一后代OR和型号in，无标签独立场景；metadata及Forksmart两页完整三ID，反例更近/更新且不同账号/型号/标签/媒体证据。全量tsc及新文件严格lint通过，详见[组合筛选验收](remmich-search-remaining-filter-validation.md)。仍是合成身份和向量，不代表真实ML或Swift通过。

AppShellView 的 Search 分支已连接真实账户范围SearchView，不再传入演示FixtureAsset。结果使用TimelineAssetSummary及原生缩略图/AssetViewer；NativeSearchStore负责分页和发布代际，Infrastructure负责SDK转换。空白查询显示说明和筛选，不显示示例照片。新提交或应用登记条件重置分页；账号/端点失效清除结果、候选和登记状态。合成UI截图及交互验收仍未完成，不能由状态模型测试替代。

沿用ImmichClient与ImmichTimelineRepository及其身份/凭据/端点代际检查。生成操作已包含searchAssets/searchSmart/searchPerson/getSearchSuggestions，来源与最小Fork扩展见子仓库SCHEMA-PROVENANCE.md。ImmichQueuedReadTransport只将明确的metadata/smart只读POST交给可取消前台传输器，GET继续使用持久索引队列；不开放任意写入，不手改生成产物。

按可独立验收的顺序推进：S1 metadata真结果、筛选与游标 → S2 smart/人物及地点相机选项 → S3 Fork原子条件与EXIF → S4 保存条件CRUD/复用。四项均完成才可将“真实搜索”阶段标为完成。

## 路由、鉴权与响应

独立高级smart本地实现和客户端契约见[独立分页契约](remmich-fork-smart-pagination.md)。服务端已通过隔离检查但未部署；客户端PR6已受测并合入dev。官方smart V3继续无排名游标，客户端高级组合改走Fork独立游标，缺路由保留全部条件并提示受限。下文旧“客户端拒绝高级组合/草稿待CI”为过程证据；PR7新增条件与合成UI尚待自己的CI，不能用PR6成功代替。

所有 URL 相对用户验证过的 /api 根；登录 Bearer会话，不使用管理员凭据。延续现有无重定向、TLS校验、账号隔离和私有响应不缓存策略。

| 方法/路由 | 权限 | 请求和成功返回 |
|---|---|---|
| POST /api/search/metadata | asset.read；共享链接仅限经检查的相簿范围 | MetadataSearchDto → 200 SearchResponseDto |
| POST /api/search/smart | asset.read | SmartSearchDto → 200 SearchResponseDto；ML未启用可400 |
| GET /api/search/person?name=... | person.read | PersonResponseDto[]；默认不请求隐藏人物 |
| GET /api/search/suggestions?type=... | asset.read | 字符串数组；includeNull=true时实际上可有null，Schema的string[]说明存在已知不一致 |
| GET /api/fork/search-presets | userPreference.read；非公共分享入口 | 200 [{id,name,conditions}]，按名字排序 |
| POST /api/fork/search-presets | userPreference.update | 201 {id,name,conditions} |
| PATCH /api/fork/search-presets/:id | userPreference.update | 完整{name,conditions}替换，200 {id,name,conditions} |
| DELETE /api/fork/search-presets/:id | userPreference.update | 204，无响应体 |

类型/地点/相机筛选不需要公共 Photon；地点候选优先来自当前账号 search/suggestions。search/places 为地名地理库查询，不等于当前账号图库地点候选，不混用。

## 完整脱敏消息示例

metadata 首屏请求（Content-Type: application/json；Authorization由当前会话注入，不写入示例/日志）：

```json
{"size":60,"withExif":true,"filter":{"type":{"eq":"IMAGE"},"visibility":{"eq":"timeline"},"originalFileName":{"like":"synthetic"}},"orderBy":{"field":"fileCreatedAt","direction":"desc"}}
```

符合当前 SearchResponseDto 的完整空结果响应：

```json
{"albums":{"total":0,"count":0,"items":[],"facets":[]},"assets":{"total":0,"count":0,"items":[],"facets":[],"nextPage":null,"nextCursor":null}}
```

非空 items 按官方 AssetResponseDto 完整解码并映射既有媒体模型，不另外定义一个伪兼容“照片”结构；字段依据 open-api/immich-openapi-specs.json。响应可能包含下一页 token；不要把token解码为客户端offset。

smart 旧式分页首屏请求（不和结构化filter/orderBy/cursor混合）：

```json
{"query":"synthetic beach","type":"IMAGE","visibility":"timeline","size":60,"page":1,"withExif":true}
```

Fork EXIF 条件请求示例，metadata独立执行、不调用CLIP：

```json
{"size":60,"filter":{"iso":{"gte":400},"exposureTime":{"lte":0.008},"orientation":{"eq":"landscape"},"hasAlbums":{"eq":false},"type":{"eq":"IMAGE"}}}
```

创建登记请求：

```json
{"name":"Synthetic landscape","conditions":{"mediaType":"image","orientation":"landscape","albumStatus":"notIn","exifConditions":[{"field":"iso","operator":"gte","value":400}]}}
```

对应成功响应（合成ID）：

```json
{"id":"11111111-1111-4111-8111-111111111111","name":"Synthetic landscape","conditions":{"mediaType":"image","orientation":"landscape","albumStatus":"notIn","exifConditions":[{"field":"iso","operator":"gte","value":400}]}}
```

GET登记返回上述对象数组；PATCH请求仍须包含name和conditions。登记不是可执行任意查询树：拒绝userId、分页、任意SQL、空条件、重复EXIF字段/运算符槽位。名称trim后1–100字符；最多20项EXIF条件，字段为iso/fNumber/exposureTime/focalLength，运算符gt/gte/lt/lte/eq，快门单位为秒、焦距mm。null评分/标签与省略字段不同。

## 分页与过滤不变量

- metadata结构化请求使用不透明nextCursor；后续请求只增加原样cursor，保留原始条件和size，不发送page。当前Fork也支持filter+page，但不将这个兼容例外当成跨版本保证。
- smart旧式查询使用assets.nextPage返回的数字字符串；必须校验有效正整数，不凭返回数量递增。不要将nextPage作为cursor。
- **smart V3 当前明确没有分页**：searchSmartV3只取size，mapResponse两种token均null。不得反复发送page冒充下一页；UI不能把size上限说成全部匹配数量。S2/S3必须验证既有旧式路径能覆盖哪些条件；无法覆盖的smart+EXIF组合需要独立契约方案，不能悄悄改变官方smart行为。
- Fork smart会先抽取EXIF词、优先处理命中相簿目录的文本，再处理中文文本OR，最后才进入CLIP；响应token类型取决于实际路径。没有token就是终页，不能用items.count==size猜测。
- assets.total当前由mapResponse写为本页assets.length，不是全局命中数。界面展示“已加载N项”；若需要总数，独立核实statistics权限和语义。
- 人物/标签集合按既有any规则；不同筛选字段AND。元数据/描述/路径/OCR模式分别映射对应filter字段，不把所有文字都发CLIP。中文OR、目录命中语义在服务端，客户端不复制搜索引擎。
- 日期采用用户所选日历日的本地边界，按Web asLocalTimeISO语义核实序列化，不把本地日界线默默换成UTC零点。不得发送UI日期标签作为ISO时间。
- 新查询、清空、账号/凭据/端点改变递增代际并取消旧任务；请求取消后迟到响应仍必须验证代际，结果/候选/登记都不能写入新账号。分页最多一项在途，按资产ID去重并保留服务器顺序。
- 取消不显示失败提示；断网显示可重试并保留已加载页。失败页原token保留，成功后才前进。防止重复token无限加载；POST搜索是只读，但不自动无界重试。

## 错误、能力与写入边界

400显示条件/版本或smart不可用错误，不伪装空结果；401沿用会话过期；403保留权限拒绝；5xx/超时为可重试失败。不得把服务器原始错误体或查询里的私人路径记入日志。

登记重名409；不存在或其他账号ID更新/删除404。409保留草稿，404刷新列表。新增登记POST响应丢失不能自动重复创建；先重新读取确认。DELETE成功204才移除本地项。

仅对无副作用GET登记探测的404/405/501判为该扩展不可用；401/403/网络/JSON错误不得误判为“不支持”。登记存在不证明所有Fork过滤字段受支持；不认识的扩展不能悄悄丢弃。官方服务器保留标准搜索，Fork条件需可识别能力证据或明确的已验证服务端范围。当前不新增服务端API/迁移。

## 已执行的服务端验收（2026-11-24）

- 镜头跟进：先复现中文/EXIF分支镜头丢失（2失败/40通过），补既有平铺转换后搜索六文件109项、组合筛选HTTP/PG5项通过。九条合成资产增加错误镜头反例；普通中文未指定ISO时低ISO记录仍可返回，不能以额外过滤掩盖镜头正确性。日志`/tmp/remmich-lens-{before,unit,http}.log`。对应客户端草稿PR #5尚待独立CI和与PR #4的新基线合并，服务修复未部署。

- 回收站范围跟进：加入第八条合成已回收资产，先复现默认EXIF搜索混入回收站；修复后相关六文件107项及`native-search-filter.repository.spec.ts`四项HTTP/真实SQL通过，覆盖默认排除、显式包含、回收时间范围及锁定401。旧式转换遵循legacy的withDeleted/离线例外；官方结构化API仍由显式filter选择范围。日志`/tmp/remmich-exif-trash-{before,unit,http}.log`，均为隔离库，未部署生产。

- 新增`native-search-filter.repository.spec.ts`的2项HTTP/真实PG场景通过：七条合成资产记录，每个反例只改变归档、城市、所有者、ISO、收藏或评分之一；`POST /search/smart`仅返回匹配全部条件的本人ID，page终态正确，不调用ML。非提权锁定范围HTTP401。Controller/DTO/Service/Repository/SQL均为实际实现，身份及无关服务为夹具，没有媒体文件或生产数据。运行沿用上述临时依赖medium配置，原始输出`/tmp/remmich-native-search-http.log`。

- EXIF文本解析回归：先复现原实现丢失已选基础平铺字段（1失败/34通过），修复后服务37项、搜索相关六文件104项通过。仅在有效EXIF提取时合并既有地点/相机/人物/日期/收藏/归档/评分转换；普通文字和非法除零表达式仍走原页码路径，锁定内容二次认证与已有数值上下界保留。本次不覆盖所有旧平铺字段到结构化字段的完整等价，也未解决向量V3分页；未部署生产。

- 评分契约新增8项，`search.dto.spec.ts`总12项通过：metadata eq支持null/0/1/5；smart旧式支持null/1/5并保留page，拒绝0，省略rating不会补null。客户端本地0f3a005用文档支持的生成器类型替换保留null，尚待Swift/CI；未评分smart不需要新服务端API，0/其他高级条件组合仍需可靠分页方案。

- 临时依赖环境下，原搜索service/controller、搜索DTO、保存条件DTO、filter/cursor六个测试文件共91项通过。使用`/tmp/remmich-search-unit.config.mjs`保留原unit配置及上述两包映射，没有继承PG全局夹具；原始输出`/tmp/remmich-search-unit.log`。这是服务逻辑/HTTP控制器边界回归，不是完整应用或真机验收。

- `server/src/dtos/search-preset.dto.spec.ts`：12项通过，验证地点、日历日、null/缺省、EXIF上下界与非法条件拒绝。
- `server/test/medium/specs/repositories/search-preset.repository.spec.ts`：2个HTTP/真实PG场景通过。新增国家/省州/城市、null、EXIF上下界的POST→GET→独立Repository读取往返断言；覆盖跨账号GET不泄露、PATCH/DELETE404、自有更新200/删除204、创建与改名重名409、冲突后原项不变。
- 使用原medium globalSetup新建Testcontainers PG14/VectorChord0.4.3及随机测试数据库，迁移只运行在新测试容器；没有连接生产。身份通过现有AuthService夹具注入，实际Controller/Guard/DTO/Service/Repository和HTTP状态码参与测试，但不覆盖真实登录/会话数据库或完整生产应用启动。
- 共享node_modules仍是旧依赖：原入口先因react-email5无导出失败，随后发现缺少@simplewebauthn/server。本次在`/tmp/remmich-search-test-dependencies`安装源码要求的react-email6.0.0和@simplewebauthn/server14.0.3，临时Vite配置只重定向这两个导入，保留原globalSetup；未修改共享依赖。实际执行配置`/tmp/remmich-search-medium.config.mjs`，原始输出`/tmp/remmich-search-medium.log`。这不证明完整仓库依赖或生产构建已修复。
- 目标测试文件ESLint严格检查和Prettier基础选项检查通过；完整Prettier插件入口仍缺@ianvs/prettier-plugin-sort-imports。客户端ca271bb编译已通过，CI45336010250仍在运行API/app测试；本地国家/省州7e4714e待独立CI。

正常依赖完整时，在server目录使用仓库标准入口即可复跑（仅建立隔离测试库）：

```sh
# 启动原medium夹具；测试容器独立于生产，身份由合成夹具提供。
./node_modules/.bin/vitest run --config test/vitest.config.medium.mjs test/medium/specs/repositories/search-preset.repository.spec.ts
```

## CI验收场景

| 编号 | 合成场景 | 必须证明 |
|---|---|---|
| Q01 | 空白/首次进入 | 无FixtureAsset、无私人数据、说明与筛选入口 |
| Q02 | metadata首屏与空结果 | 准确POST/鉴权/请求体，真实媒体映射及空态 |
| Q03 | metadata续页与重复项 | cursor原样、顺序稳定、ID去重、只一个分页任务 |
| Q04 | smart旧式/V3/中文目录 | nextPage与nextCursor分别处理、无token不假分页 |
| Q05 | 快速搜索A→B且A迟到 | 只有B发布；取消不弹错 |
| Q06 | 账户/端点/凭据切换 | 旧结果、候选、登记全部失效 |
| Q07 | 人物/地点/相机/类型/日期 | UUID与字段映射、日界线、nil与空集合语义 |
| Q08 | 断网/401/403/400/500 | 错误区分、已加载页保留、失败token可重试 |
| Q09 | EXIF/媒体分类/方向/入簿 | 正确映射、单位、组合条件不丢失 |
| Q10 | 保存/修改/删除/复用 | POST201/PATCH200/DELETE204、字段完整、409草稿保留 |
| Q11 | 标准服务端缺Fork | 404等能力降级；403/网络失败不误判 |
| Q12 | iPhone/iPad截图与交互 | 原生布局、旋转、键盘遮挡与结果打开查看器 |

单元/URLProtocol测试可跑CI；Q12需合成数据UI测试设施，当前未建立。真实媒体上传、后台行为与真机性能不由这些测试替代。

## 官方基线扩展条件拒绝验证

- 直接从官方标签`v3.4.2`提取`server/src/dtos/search.dto.ts`，未编辑来源文件，Git blob为`3f11e01fe91ec43d9119b09f6d0cddd63f64213f`。该文件与已固定上游OpenAPI快照均明确拒绝未知结构化过滤字段（strictObject / additionalProperties:false）。
- 临时Vitest场景实际执行该DTO：正常城市/可见性过滤原样保留；iso、fNumber、focalLength、exposureTime、orientation分别产生`unrecognized_keys`，路径为filter，不能删除后成功。6项通过，日志`/tmp/remmich-official-search-validation/result.log`，配置与测试同目录；使用当前项目依赖/导入别名，不是启动完整官方服务器或测试任何生产实例。
- 因此这五个字段在该官方DTO上不会被静默忽略，无须基于该假设新增Fork能力端点。客户端现有400应继续显示条件/版本错误，不回退为删条件重试；仍需为用户完善不支持提示和合成UI验收。此结论不外推到其他版本、其他字段或未知运算符。

## 跨页联调证据

- 排名仓库准备验收：复用`test/medium/specs/services/search.service.spec.ts`已有smart排名用例，增强为三条正确资产（其中两条同相似度）＋四条更相近反例（ISO/评分/城市/账号分别不符），真实PG向量距离排序。两页ID并集准确、无重复，同分按ID稳定，重复读取终页相同；定向1项通过、25项跳过，日志`/tmp/remmich-smart-ranking-medium.log`。不调用推理服务，没有真实媒体。
- 该检查直接调用SearchRepository，只证明未变化数据下当前向量查询的过滤/排序/offset续页基础，不证明官方HTTP已有分页、并发图库变化下快照一致、向量索引全量性能或客户端高级组合可用。官方SmartSearchDto没有cursor，服务层仍不返回排名续页令牌；后续须独立Fork契约，不修改官方语义。
- 此测试文件普通ESLint被既有`unicorn/no-unnecessary-parameters`注释引用当前依赖未提供的规则阻塞，未修改的HEAD也同样失败；`eslint --no-inline-config ... --max-warnings 0`通过，未改源码指令/规则/共享依赖。基础Prettier与diff检查通过。

- 最新基线：客户端dev/父gitlink已固定5cd3acf；PR头CI45346238915、合入后Build45348642591及Tests45349745161均成功，成功收据与产物提交匹配。镜头PR #5头0186586在前链结束后转就绪，独立CI待验；不外推其新增Swift测试已通过，也不等于真机验收。

- 客户端验证更新：PR #4头eabc102已完整通过CI45346238915并合入dev5cd3acf，合并树与受测头一致；日期夹具修复已验证。合并后Build45348642591仍在运行，父gitlink暂67ec731。镜头草稿PR #5已同步该dev（0186586），组合评分/镜头往返测试待独立CI。本文此前“等待PR #4”表述为历史状态，不代表该修复仍失败。

- 目录命中补充：相簿发现与权限仓库改为实际SQL实现，夹具含两个本人同名相簿与一个他人同名相簿，成员有重复及错误镜头反例。旧式/结构化两种smart请求均分两页，只返回正确镜头的两条预期ID，终页明确结束，不调用ML。文件现10项通过，日志`/tmp/remmich-search-directory-http.log`；严格ESLint及基础Prettier通过。此处仍用合成HTTP认证，不代表真实登录验收。

- `native-search-filter.repository.spec.ts`增加三条真实HTTP/PG续页场景：纯EXIF、中文、中文＋EXIF。每页size=1，读取响应nextPage进入第二页，核对两个独立预期资产ID、无重复、终页两个token均null；相同条件重取首屏保持顺序。城市/归档/收藏/null评分/镜头与回收站条件完整保留，不调用ML。
- 运行`./node_modules/.bin/vitest run --config /tmp/remmich-search-medium.config.mjs test/medium/specs/repositories/native-search-filter.repository.spec.ts`，本文件8项通过（原5项＋新增3项），原始日志`/tmp/remmich-search-pagination-http.log`。实际Controller/DTO/Service/Repository/SQL，合成身份及隔离临时依赖映射；数据库只在新测试容器中创建/迁移，不访问生产图库。
- 上述三场景证据覆盖旧式page请求；新增两场景覆盖目录命中。均不覆盖智能向量排名分页、Swift UI或真实客户端。目标测试严格ESLint及基础Prettier通过。

## 本轮验证与未完成项

- 客户端dev67ec731：PR头完整CI45338292119、合入后的Build45340652820和Tests45341601145成功，包含API及模拟器app逻辑测试、版本收据。S1基础结果/游标与S4原生保存条件CRUD/复用已集成；S2/S3已有基础能力，但仍受以下缺口限制。不是全阶段完成或真机验收。
- PR #4的8825298在CI45343739181编译成功；59个API测试中一个日期测试因夹具漏用应用日期编码器而失败五处断言，模拟器测试跳过。eabc102已推送修复、保留全部断言，CI45346238915待完成；未合入dev/父gitlink。镜头PR #5仍待同步并独立验证。
- 服务端搜索六文件109项、保存条件HTTP/独立PG两场景、组合筛选HTTP/真实SQL五场景通过。共享依赖有入口不匹配，实际使用隔离临时依赖映射，不修改原工作区；身份为合成夹具，未验证真实登录或生产实例。具体命令和历史失败见上文，不将早期27项或加载失败当作当前全部结果。
- 分页缺口：smart V3无排名分页；客户端仍拒绝smart+EXIF/方向/入簿和smart评分0组合。旧式smart页码不冒充结构化游标；中文/目录分支及纯EXIF文本需继续核验跨页完整性，不能仅以首屏或无令牌证明全部结果。
- 条件缺口：deviceModels、媒体分类/全景/分辨率、标签及queryAssetId尚未完整原生接入。保存对象保留这些字段，复用明确拒绝不支持条件，不能部分应用。五个已接Fork字段在官方v3.4.2 DTO上明确拒绝（见上方6项检查）；仍需完善标准服务器不支持提示及UI验收，不把400变成删条件重试。
- 验收缺口：Q12尚无搜索合成UI设施。已有-ui-testing-signed-in可复用，但尚未建立搜索结果/分页/错误夹具及iPhone/iPad截图、旋转、键盘和查看器交互证据；不能写成整个客户端不存在UI测试入口。所有实际照片、真机与官方客户端共存仍未验收。

源码依据：server/src/controllers/search.controller.ts、search-preset.controller.ts；dtos/search.dto.ts、search-preset.dto.ts；services/search.service.ts、search-preset.service.ts；repositories/search-preset.repository.ts；web/src/lib/managers/search-manager.svelte.ts、utils/search-presets.ts；clients/remmich/AppShellView/SearchView/ImmichClient/ImmichTimelineRepository。
