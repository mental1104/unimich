# Remmich 2026-11-24 晚间验收候选

**当前验证候选（2026-11-25 10:09）**：PR8头fedba7ae83d8f0519229c7ef994c732bade21954已推，新CI45530789116/job138925269150通过格式/离线契约、正在联合编译。phone识别真实Close；tablet采用真实可达的isPresented退出入口，测试优先按search-dismiss标识点击；本机Live说明与实际功能一致，未混入后续备份/metadata/stack切片。373文件格式/diff及保留5case/32断言核查通过，后续运行待验。上一51e5的45437064970已终态failure，编译/API93/App982过、phone/tablet各4/5；不能用旧收据批准新头。[完整证据](remmich-local-live-ci-20261125.md)。

**本轮手机结论**：51e5d10五项手机UI四过一失败；Viewer像素、空/错误、旋转键盘、分页重试通过，剩账号按钮81行。真实AX显示当前关闭按钮为Close，helper未识别其大写形式；独立最小修复待新CI。平板执行中，整链仍不能记通过；编译/API93/App982与native正例证据不变，详[运行报告](remmich-local-live-ci-20261125.md)。

**最新运行结果（2026-11-25 09:46）**：51e5d10编译/API93/App982项均通过；原应用日志明确包含真实PhotoKit对象工厂、非nil本地Live路由最终pair正反例与静态SHA1→Controller→持久恢复→Nuke正例。应用产物14982907069已下载到持久证据目录。手机UI仍执行、平板未开始，整链/真机未验；详[本轮证据](remmich-local-live-ci-20261125.md)，旧“应用运行待验”不再作为当前状态。

**最新实证（2026-11-25 09:37）**：51e5d10的应用/联合测试包已在CI45437064970第3次编译成功；产物14982133988的内外收据、合并测试树和源码树一致，API产物14983021652记录93项/23suite通过。应用/原生重建和UI仍在后续验证，不能称完整CI或真机验收通过。详[本轮编译证据](remmich-local-live-ci-20261125.md)；以下旧“排队/编译中”是历史，用户最新已恢复并行开发、root串行集成。

**最新验证（2026-11-25 09:26）**：PR8仍为51e5d1099a60f90f3111e1d69d975b33fdecb24a。CI45437064970第3次job138907981130正在联合编译；格式、离线契约和模拟器选择已实际通过，API/App/双设备UI尚未执行。前两次job138597646576和138612513833均无步骤，check注释为“The job was not acquired by Runner of type hosted even after multiple attempts”；它们不能证明源码编译成功或失败。现已按用户要求串行，仅跟进当前候选；后续独立补丁不混入本轮，dev/父gitlink仍a521，未签名安装或部署。下方00:27的queued是历史。

**当前候选（2026-11-25 00:27核对）**：PR8已推`51e5d1099a60f90f3111e1d69d975b33fdecb24a`，唯一[CI45437064970](https://github.com/mental1104/Remmich/actions/runs/45437064970)已创建、核实时queued。已接实际Live Photo原生动态配对/字节证明/完整源校验/最终pair回读/查看器与音频，并包含搜索手机宿主修复、同一CI平板首次准备超时的一次有界恢复。新增真实JPEG/MOV公开PhotoKit重建和三条非nil路由测试，工厂失败不skip或伪造成功。NAS375个Swift格式、shell语法/diff及27个真实脚本桩场景通过；新编译、API/App、phone/tablet结果待此链，不复用旧收据。官方API/SDK/生产无变更，子dev/父gitlink仍a521；Mac端仍可固定a713先编译。

## 上一可编译候选a713的实际证据

`a7138e0d581a574541d6a48f88455892606ab983`的[CI45418380493](https://github.com/mental1104/Remmich/actions/runs/45418380493)、job138530787561已终态failure。以下结果均来自该提交的实际阶段产物，编译通过与整链通过分别记录。

| 阶段 | 实际结果 | 证据与限制 |
| --- | --- | --- |
| 应用及测试包编译 | 成功 | 产物14933897491；收据`status=compiled-only`、source=a7138e0、checkout=3443ef7、run=45418380493；归档含`Products/Debug-iphonesimulator/Remmich.app`及联合xctestrun，非签名iPhone安装包 |
| API | 93项/23suite通过 | `RemmichAPITests.log`，1.768秒 |
| App逻辑 | 925项/118suite通过 | `RemmichPRTests.log`，126.384秒，Xcode记录`TEST EXECUTE SUCCEEDED`；含普通本地匹配、恢复、流读取和真实媒体路由测试 |
| 手机搜索UI | 5项中2通过、3失败 | 空/错误状态、分页重试通过；账号切换入口、查看器打开、旋转后搜索框可交互断言失败，未隐去或放宽 |
| 平板搜索UI | 未执行测试 | `xcodebuild.log`仅设备准备；bootstatus等待180秒后超时，不能记为平板业务断言失败或通过 |

NAS原始证据目录为`/tmp/remmich-pr8-a7138e0-api/`、`/tmp/remmich-pr8-a7138e0-app/`、`/tmp/remmich-pr8-a7138e0-phone/`、`/tmp/remmich-pr8-a7138e0-tablet/`与`/tmp/remmich-pr8-a7138e0-compiled/`。外部编译收据与归档身份已核对；模拟器产品不能直接安装iPhone。Mac现有SSH认证被拒绝，未在Mac执行构建、签名或安装；已提供用户锁定a713的Mac本地Codex提示词，由现有Mac工作区及Keychain执行设备编译。实际签名/安装与设备照片库仍未验证。

该候选支持普通照片/视频的本地匹配与优先路由；完整原生Live Photo动态**未纳入a713，也不算完成**，现已整合51e5d10等待本轮CI。子dev/父gitlink保持完整受测`a521360565c5571aab997f670bd6136f5aead274`；无生产或官方客户端改动。

## 历史候选记录

以下保留2026-11-24各轮当时状态，旧“当前/最新/待执行”不替代顶部a713的实际结果。22:38的f7476b25e0f5ca6eca112a018d973ad24db5b92d及CI45416257307/job138523150951随后因LocalMediaChecksumLookupTests缺Photos导入而失败，a713已修。f747此前修复45412142375中的3处metadata抛错宏与测试缺Nuke导入，保留全部断言。

**当前候选（22:16核实）**：本地优先版本`44dbafde3b4645df73de3581c010a682b9774887`已推送[PR8](https://github.com/mental1104/Remmich/pull/8)。唯一新[CI45412142375](https://github.com/mental1104/Remmich/actions/runs/45412142375)、job138508488617于22:15创建，核实时排队，尚无新编译/Swift运行结论。NAS全仓SwiftFormat359文件、shell语法及diff检查通过；新增真实媒体入口19场景已写，未执行。客户端dev/父gitlink仍完整受测a521360，不提前更新；没有签名真机安装包。

上一424a22a的CI45394307543于21:33终态cancelled，不能说仍在运行：应用/测试包联合编译及API93项/23suite通过；App830项/106suite报告11个issue，手机UI5项中2通过3失败，平板设备连接超时且无完整结论。原始阶段证据已下载，具体运行失败、缓存精确版本、旧夹具、手机点击区/门禁与串行模拟器准备已有补丁纳入新候选，效果待新CI。其14921605789产物只是compiled-only模拟器归档；旧编译收据不能验证本地优先代码。

下表为此前失败链；当前424a22a已越过这些联合编译错误。修复只针对实际诊断，不删除断言、不放宽Swift并发检查。编译成功和API测试不能替代应用逻辑、双设备UI或签名真机验收。

本地优先候选已整合：官方元数据或本机SHA1匹配、fresh账号/类型/版本/编辑校验、按账号原子持久恢复、设置启用、已有权限下自动刷新，以及真实缩略图/预览/大图和普通视频入口。本机miss回退原有Immich资源，取消/换号停止，元数据不可用继续独立hash并显示警示。Live Photo本轮只支持本机静态帧，动态及明确原片导出仍为原路径；RAW+JPEG/不明版本不猜测。完整Swift/模拟器/真机结果仍待验，不能把实现或合成HTTP当验收通过。

| 已结束CI | 受测提交 | 具体失败与后续修复 |
| --- | --- | --- |
| 45383819035 | 2ff5b8c | 查看器整段SwiftUI modifier链超出类型检查预算；795fd393拆为保持原顺序的opaque View边界 |
| 45386575394 | 795fd393 | PeopleManagementContractTests嵌套`#require`宏；85f96c8b先读取Data/JSON再检查对象，保留断言 |
| 45388361344 | 85f96c8b | 裁剪测试`CGSize`中的`.nan`类型歧义；c258df2b显式`CGFloat.nan/zero` |
| 45390035103 | c258df2b | BatchAssetManagementStoreTests两处宏转发含`@Sendable`工厂调用；a207b3ba先取得Task再`#require` |
| 45392189009 | a207b3ba | 目录HTTP夹具Task闭包sending并发诊断；424a22a对同型目录/批量/人物/备份接管夹具显式捕获Sendable快照与脚本，保留锁/取消/退出握手 |

今晚候选冻结新功能；长期各路在独立分支继续开发，不全局停工。相簿排除正在补不可用选择恢复；iPad相簿页布局b349f5c/89fc8e5、元数据40f190d与标签36a8500、官方叠栈87fabda已写但未整合或经Swift验证；场景叠栈只读入口开发中。这些均不计入本候选或已交付功能。

**以下20:31及更早的SHA/运行状态均为历史快照，当前状态以上述21:00核实为准。**

**当前候选（19:24起）**：`2ff5b8caaf32a5c275624626c26ab4c2e1121222` 已推送PR8，唯一[第三轮CI45383819035](https://github.com/mental1104/Remmich/actions/runs/45383819035)运行，job138409447991。第二轮d21356d于19:19:41编译失败，仅AssetViewerView.swift:681的清理表达式超出类型检查预算；已提取独立清理方法、显式类型循环，保留状态/事件和清理顺序。19:29权威job仍在编译，尚无成功产物。前两轮合计三处具体编译问题的修复均已提交，不放宽编译器或测试。

已新增[31次公开HTTP隔离验收报告](remmich-backup-http-acceptance.md)及[源码/测试层级证据](remmich-backup-contract-evidence.md)。全新DB/Valkey/媒体、受信缓存镜像revision c15f4ca、容器loopback curl；四份有效合成原片下载逐字节/SHA256一致，判重/回收站/401符合契约，实际复现motion已trash而still仍可关联。root再次独立cmp四份下载及重复后原片、核31响应/cleanup零残留均通过。测试项目已回收、凭据已删除；这仍不代表Swift/PhotoKit/真Live Photo或本地aa9源码已运行通过。

**最新快照（19:13）**：当前固定候选为 `d21356d792141ca21dd96a454a0dbf99642c5749`，已推送同一PR8；唯一[修复后CI45382038782](https://github.com/mental1104/Remmich/actions/runs/45382038782)已启动。上一62623eb的CI45379628014于19:05:37编译失败，只有两处实际诊断：备份闭包缺`self.total`，查看器跨文件调用private可见性初始化器。两项均已修；另已补Live Photo完成前独立回读motion的ID/owner/VIDEO/非回收站验证与测试，不宣称两次读取是原子配对。当前成功编译/运行测试仍待此新run，下方62623eb/18:57记录为上一轮历史，不能当作当前受测头。

Mac交接必须从 `codex/feature-parallel-client-slices` 获取并锁定上述当前候选，不是仅pull旧`dev`。App与逻辑测试最低iOS/iPadOS26.6、family1/2；联合UI测试最低27。26.6真机使用 `Remmich` scheme；保留Automatic/Apple Development及Mac Keychain，M1/8GB沿用 `-jobs 1 COMPILER_INDEX_STORE_ENABLE=NO` 并核当前Xcode。不要自动升级系统、卸载清数据或转移私钥。版本仍0.7.1(5)，实际装包身份须核Git SHA，不能靠显示版本号判断。

当前无可用Mac执行/消息派发工具，NAS已执行可用的CI路径并准备具体交接；尚未声称已在Mac签名安装。服务端新高级smart游标属于本地dev扩展，本线程未部署；目标服务器缺路由时必须按不支持处理，候选编译不表示这些服务器扩展已在生产可用。

目标：按用户最新要求，在今晚 **21:00（Asia/Shanghai）前**准备一版可编译、可继续签名安装验收的客户端候选。长期阶段1–7仍保持完整；这次候选不代表全部阶段完成，不自动部署NAS服务、执行迁移或修改生产照片。

候选PR：[mental1104/Remmich #8](https://github.com/mental1104/Remmich/pull/8)。分支为 `codex/feature-parallel-client-slices`，NAS工作区 `/volume2/code/worktrees/immich-nas-dev/remmich-parallel-integration`。当前固定提交 `62623ebc9b93f426387ad4e1c73ebb727e1bdcd7` 已推送，PR已就绪；18:57启动唯一[候选CI45379628014](https://github.com/mental1104/Remmich/actions/runs/45379628014)。同SHA的45379604079为草稿跳过，不能算受测。最终验收应锁定实际成功编译/受测的完整SHA，不能只依赖浮动分支名。父gitlink/客户端dev仍是已完整受测的 `a521360565c5571aab997f670bd6136f5aead274`，未提前更新。

| 候选内容 | 可见入口与行为 | 当前验证边界 |
| --- | --- | --- |
| 持久前台备份 | 账户中的照片备份；先扫描保存，明确继续；单项重试/取消；重开保留队列与部分Live Photo回执 | SQLite/worker/真实Controller→HTTP测试已写；Swift与真实PhotoKit/iCloud尚未执行 |
| 可视无损编辑 | 查看器管理→编辑；真实原图预览、手势裁剪、镜像旋转、对照、键盘像素操作 | 9个Sharp合成像素场景通过；SwiftUI/UIKit/真机待验。参数保存不代表异步派生已完成，最多4次真实读取并可显式刷新 |
| 照片与相簿 | 相簿管理→照片/封面；已加载成员选择、批量结果、封面；大组/分组创建与归属移动 | 真实HTTP/状态/代际测试已写；主相簿页面已接前台写后刷新；Swift执行待验 |
| 浏览与人物 | Library随机照片/本人“待整理”相簿、People→Manage个人改名/隐藏/有向合并 | 原生入口已接；新HTTP/状态测试已写，尚未执行 |
| 搜索 | 真实分页、Fork筛选与保存条件，包含此前PR7的当前代码 | PR7旧头编译/API包通过，运行测试失败且整个job超时取消；本候选需统一重验 |

已实际通过NAS全仓SwiftFormat0.64.5检查（336文件，22跳过）、相关Shell语法及diff检查。以上不能替代Swift编译、模拟器或真机验收。候选CI已启动但尚无成功结果，不能宣布可安装或全部测试通过。

搜索旧CI `45367778128` 的权威终态为cancelled，结束于18:37:51；check annotation明确超过45分钟上限。编译和API包成功，App逻辑及phone UI步骤失败；tablet的in_progress是取消后的残留步骤状态，不能当作仍在运行。job日志404、整个run日志为空ZIP、artifact为0，没有具体断言证据。新候选已纳入CI取证修复：现有串行job预算75分钟，编译后立即上传明确为compiled-only的产物及source/checkout SHA收据，API/App/phone/tablet结束后各自立即留存已有日志/结果；原测试、草稿/runner/最终发布门禁保持。YAML、15段Shell语法、7个artifact名唯一性、门禁比较及实际exit65管道保留检查通过；不猜改业务或吞测试。

Mac侧继续使用交接文档中的现有工作区、Xcode和Keychain签名方式，拉取实际受测的候选SHA；保留签名私钥在Mac，不复制到NAS。NAS负责把CI SHA、编译结果、未通过/未执行的测试和本页更新成可核对的交接材料。CI的无签名模拟器产物不等于可直接安装的iPhone/iPad包；实际签名、安装和照片权限仍需Mac/设备路径验证。

本候选未加入未完成的官方堆叠WIP，也未完成后台自动备份、相簿排除/同步、完整RAW+JPEG、更多元数据/共享管理、Fork场景叠栈/Steam展示或AI阶段。这些仍在长期目标中。手机空间清理、永久删除与覆盖原图继续排除。

回退：候选保持独立分支和可追踪提交，dev/父gitlink保持旧受测版本。回退客户端不会撤销用户已确认的服务端改名、合并、相簿或编辑操作；保留备份恢复资料及原片，不能把旧版无法读取的新行存储当成空队列覆盖。
