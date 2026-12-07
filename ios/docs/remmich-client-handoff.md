> 2026-12-02 维护入口更新：Remmich 已从 `clients/remmich` 子模块迁移到本仓库普通目录 `ios/`。以下时间线仅保留历史；当前分支、构建和 CI 规则以 [iOS 单仓维护](root-monorepo-history.md) 为准。

# 给 NAS 主导维护的工作交接提示词

**最新 AI 范围（2026-11-25 16:24）**：用户要求先读取入库内容，打磨后再引入提问。原生聊天两路已停止并单独保存未发布草稿，不进候选；现从0d5独立开发已存项目/版本/建议报告/已有评估及分析输入/标注/成品的纯GET浏览。生成、提问、上传、重试、提交和评审写入全部后置，不算已完成。模型关闭仍可读已有结果，GET不隐式启动模型；详[只读范围与草稿边界](remmich-ai-readonly-scope.md)。下面16:10“聊天已启动”已被本决定覆盖；前五项100%、总体71.4%及统一验收欠项保持。

**最新源码收口（2026-11-25 16:10）**：前五项开发100/100/100/100/100，阶段6/7仍0/0；七阶段暂等权71.4%。完整候选`0d5b4d4bea156e3da5176be5793047e75dbd2f60`已正常合入RAW既有交集、默认关闭自动相簿组织/同processing租约桥与有界网络恢复，保留搜索、iPad编辑、完整角色管理和浏览组织全部入口。已推分支`codex/feature-remmich-first-five`与[Draft PR12](https://github.com/mental1104/Remmich/pull/12)，base dev、远端head已核一致；未合dev，父pin仍a521不改。

**验证独立记账**：NAS 0/459 Swift需格式修改、1既有skip，4脚本`bash -n`及diff过；[Build45573957084](https://github.com/mental1104/Remmich/actions/runs/45573957084)为Draft **SKIPPED**，无新macOS运行。新Swift/PhotoKit/后台/设备未执行。29d/45556521240已知手机保存面板2项失败根因未定，编译/API/App/iPad步骤成功与手机6/8原样保留；不称测试抖动、不用旧成功覆盖新总候选。验收按用户决定在全部项目末尾统一进行，不另加搜索专项轮次。

**继续维护边界**：原地图/回忆/下载/分享/离线缓存及本地优先保留；原分享已有普通视频播放质量分支，Live组合分享不据此算通过。阶段6原生client/UI已独立启动但仍0%；另固定父b007的Copilot controller/service两文件21项实跑通过（16:12:47，5.90秒），仅真Nest HTTP+业务替身/合成文件+repo/Codex替身，不是模型/PG/Swift/真实服务验收。阶段7完整范围不缩减。详细冻结范围、静态证据与待验项见[前五项收口](remmich-first-five-development.md)及[统一验收](remmich-unified-acceptance.md)。下面各带时间段为历史，不覆盖本段。

**最新执行决定（2026-11-25 15:12）**：用户要求今天17:00前前五项开发100%，所有项目最后统一验收；iPad也纳本轮开发收口。按开发口径当前100/85/100/100/100/0/0，前五项97%、总体约69%。相簿最后完整角色入口已补并合e6d521a；备份剩RAW既有交集、自动组织及网络恢复三路并行，不追加专项搜索CI。详[前五项实际整合与剩余](remmich-first-five-development.md)及[最终统一验收](remmich-unified-acceptance.md)。

**搜索实际证据**：核心bda的CI45551432185全成功；29d/PR10的[CI45556521240](https://github.com/mental1104/Remmich/actions/runs/45556521240)已06:43:07 UTC终态failure。编译/API/App逻辑/iPad UI步骤成功；iPhone原5项全过、新3项1过2等待失败，合计6/8。失败是409草稿错误出现与replace确认消失的10秒等待，根因未据AX判定，不能称抖动或已修。按用户安排列入统一验收处理，不重跑/不追加搜索链。PR9修复已在29d，PR11仍草稿；父pin/物理子dev a521、远端子devc902不提前改。

**当前总候选e6d521a11f0ad11cf0f08488975e972201699c39**已合搜索、原备份可靠性、f13手动相簿同步、981安全创建、921编辑者目标、9c完整摘要回执、f875系统后台、日期/标签含颜色/成员/公链/伙伴、iPad与编辑、人物/随机/待整理/原生stack/Scene/Steam及3de完整角色入口。全454 Swift lint通过、1既有skip，原方法/共享源/记录保持审计过。新增Swift/系统/设备仍未执行，不借核心CI盖章；工作区在remmich-parallel-management-integration，未推送总候选或合dev。

**真实隔离HTTP**：共享成员68请求/340断言与公开链接82请求/546断言均过。公开链接确认POST隐藏元数据强制禁下载、PATCH允许保留；有效受密码保护key直读合成空相簿仍200，不能泛称所有媒体有统一密码门，原片上传/下载执法未验证。全部该轮容器/网络/凭据/DB/WAL已清理，脱敏证据保留。两轮绑定固定缓存镜像，OCI base-images标签不是当前dev应用构建收据；详[共享HTTP](remmich-album-sharing-http-acceptance.md)及[公链HTTP](remmich-album-public-link-http-acceptance.md)。未改生产或官方mobile/API/SDK。

**开发工程估算：100/85/100/100/100/0/0，前五项97%，七阶段暂等权69.3%（约69%）。** 100表示本轮明确开发内容收口，统一验收未完成且存在已记录手机失败。旧本地优先75%为验证关口口径，不拿来代替开发或真机验收。以下时间快照保留历史，以本段为准。

**当前进度（2026-11-25 12:10）**：PR8完整通过并合客户端devc902。PR9首轮888e944的方案发现、编译、API93项、应用测试步骤及iPad5/5通过；手机只在bootstatus准备180秒超时，未执行手机UI，整轮45538155086为failure。窄修73dda3d已推[PR9](https://github.com/mental1104/Remmich/pull/9)，唯一新[CI45544821063](https://github.com/mental1104/Remmich/actions/runs/45544821063)核实时运行；37个真实脚本桩通过，仅允许本轮命名CI设备在首次脚本准备超时后同UDID恢复一次，原UI失败不重试。已启动完成事件监听，按用户要求继续后续开发，不持续轮询。

**12:15后续源码交付**：前台自动备份6b3885b已提交，默认关闭/账号持久化/使用保存的包含排除及iCloud同意/合并照片事件，20声明场景未Swift执行，NAS全树381文件格式过；目录相簿兼容b835a74已提交，24声明场景未运行，复用df816解码。其他独立已提交：备份59e/真实RAW+JPEG18次HTTP，日期c20/104声明场景，官方堆叠d5/46场景，Scene2dc/79场景，保存搜索完整面板UI418/3项，相簿成员共享8786762/41场景及现行albumUsers响应兼容df816a5/16场景。这些新Swift场景均未执行，不借用核心收据。备份工程估算60→65%、管理50→55%；七阶段95/65/40/55/40/0/0，暂等权42.1%（约42%），本地优先核心75%。父gitlink及本地子dev仍a521，真实设备/官方客户端共存未验，生产未改。以下旧时间段为历史快照。

**当前状态（2026-11-25 11:09）**：PR8源fedba7a的CI45530789116完整success：编译/API93/App982/phone5/5/tablet5/5及产物/源码检查全部过，原日志已下载。已正常合远端客户端devc902a8f，树与fed相同；合后Build45536384915因Xcode找不到共享Remmich scheme而失败，独立App scheme+发现检查已写待验，父gitlink及本地子dev工作区仍a521360。下一备份候选59e9102从c902正常合排除/恢复/精确400及775c6fc+00a2b2f，只有文档冲突且保留双方全行，380文件格式过；真实合成DNG/JPEG18次HTTP及四次原片下载通过，但Swift新场景未执行。日期c20e300/104场景和Scene2dc5ca4/79场景均独立未运行，不混当前修复；官方stackd5仍保留。长期工程估算95/60/40/50/40/0/0、暂等权约41%，核心75%；无生产变动。详[核心证据](remmich-local-live-ci-20261125.md)与[双原图HTTP](remmich-raw-jpeg-http-acceptance.md)。

**最新手机证据（2026-11-25）**：51e5d10手机UI为4/5通过，只有账号切换81行找不到account-button。root已复核原log及同pid43841的AX0363：真实搜索关闭按钮为Close，现helper只识别Cancel/close，导致搜索仍激活；最小补分支正在独立处理，不删断言、不改Media/fixture。平板仍执行，编译/API93/App982及真实native正例已过。备份真实排队中cancel/换号回归另已源码整合59cd836、仅格式/diff通过，不能称运行通过。长期阶段90/55/40/45/40/0/0，等权约39%；核心候选四关口75%。[原始证据与边界](remmich-local-live-ci-20261125.md)；以下旧手机进行/37%为历史。

**最新核验（2026-11-25 09:46）**：当前51e5d10已通过新版编译、API93项及App982项/126suite。真实PhotoKit工厂与非nil本地Live路由正反例已在原日志核对通过，手机UI进行、平板待验；不能扩称真实设备Photos权限/动画声音通过。评分补丁经新242测试/类型检查后已另合本地父dev49a3e993f，未部署；备份重读/草稿修复已在下一独立分支e3b430d整合、静态377文件通过，官方堆叠d5c03f仍独立，二者Swift运行未验。[当前证据](remmich-local-live-ci-20261125.md)。长期阶段估算80/55/40/45/40/0/0，等权约37%；以下旧“应用待验/35%”为历史。

**最新进展（2026-11-25 09:37）**：51e5d10的新native Live Photo候选已实际联合编译成功，编译收据/合并树/归档形状已独立核对，API93项/23suite通过。CI45437064970第3次job138907981130已进入应用测试，完整原生运行和UI尚未验收；详[本轮编译与API证据](remmich-local-live-ci-20261125.md)。用户随后明确恢复子agent并行开发、root串行集成；每轮表格和百分比报告实际结果。备份/评分/官方堆叠三线独立工作，当前受测头不变，以下旧“串行/编译中”是带时间历史。

**最新核验（2026-11-25 09:26）**：用户已要求改为串行迭代，先完成自动匹配、本地图片/视频及Live Photo候选，不再派发并行开发。PR8仍固定51e5d1099a60f90f3111e1d69d975b33fdecb24a。CI45437064970前两次均因托管runner未能分配而结束，无任何源码/测试步骤；第3次job138907981130已真正启动，格式、离线契约和模拟器选择通过，应用/测试包联合编译进行中，API/App/UI尚未执行。不能把前两次基础设施失败写成源码失败，也不能把新检查通过写成已可安装。

后续补丁均保留独立分支：相簿排除与账号/权限门禁、重读队列入口、精确HTTP400不可访问候选、服务端-1评分重提取。它们没有进入当前51e5受测头；评分独立报告记录242项测试/类型检查通过，但未新HTTP或部署。子dev/父gitlink仍a521360，Mac提示词仍固定上一可编译a713。以下00:27和更早为历史快照，不替代本段。

**当前候选（2026-11-25 00:27核对）**：PR8已推`51e5d1099a60f90f3111e1d69d975b33fdecb24a`，唯一新[CI45437064970](https://github.com/mental1104/Remmich/actions/runs/45437064970)已创建、核实时queued。已整合严格fresh still/motion配对、本机pairedVideo SHA1、完整源绑定、最终双fresh、实际查看器native播放/音频所有权、无CloudID Live静态匹配，以及搜索宿主/手机可访问性和平板准备有界恢复修复。NAS全仓375个Swift格式、脚本语法/diff及27个真实脚本桩场景通过；新增真实JPEG/MOV→PHLivePhoto工厂及非nil成功/最终版本和摘要变化测试，**新Swift/PhotoKit/UI执行结果待本轮CI，不能先称通过**。子dev/父gitlink仍a521，Mac提示词仍固定下面可编译的a713，生产未改。

**上一可编译候选**：`a7138e0d581a574541d6a48f88455892606ab983`；[CI45418380493](https://github.com/mental1104/Remmich/actions/runs/45418380493)、job138530787561已终态failure。应用与测试包编译成功，API93项/23suite、App925项/118suite通过；手机UI5项中2通过3失败；平板准备180秒超时，未执行测试。普通照片/视频本地匹配与媒体路由已有本轮逻辑测试证据，整体UI与真机尚未验收，不能称完整CI通过。

编译收据实际核对`status=compiled-only`、source=a7138e0、checkout=3443ef7、run=45418380493；归档含`Debug-iphonesimulator/Remmich.app`，是模拟器产品，**不是签名iPhone安装包**。原始证据保存在`/tmp/remmich-pr8-a7138e0-{api,app,phone,tablet,compiled}/`；详细结果见[候选记录](remmich-tonight-candidate.md)。Mac现有SSH认证被拒绝，未在Mac执行构建、签名或安装；已交用户锁定a713的Mac本地Codex编译提示词。a713不含新原生Live动态；该功能现已整合51e5d10并等待独立CI，不复用旧收据。子dev/父gitlink保持完整受测`a521360565c5571aab997f670bd6136f5aead274`，生产未改。

用户最新顺序更正：**iPad专项优先级后放**。现阶段先做设备已有照片与Immich的可靠关联、本地优先显示/播放，同时修复现有CI及推进备份可靠性；保留既有iPad基础兼容回归，不删设备范围、不跳过已经开始的双设备CI。iPad专用布局/分屏/台前调度/键鼠扩展暂不推进；既有布局提交与未提交resize分支/补丁全部保留，后续继续，不混入本地匹配代码。

**以下为历史快照，旧“当前/最新”不替代顶部状态。** 22:38时PR8头为f7476b25e0f5ca6eca112a018d973ad24db5b92d，CI45416257307/job138523150951当时联合编译；随后因LocalMediaChecksumLookupTests缺Photos导入而失败，a7138e0已修复。更早45412142375的3处抛错metadata嵌套require宏及Nuke导入诊断已由f747修复，保留全部断言。

22:16当前：本地优先候选44dbafde3b4645df73de3581c010a682b9774887已推PR8；唯一CI45412142375/job138508488617于22:15创建，核实时排队，Swift编译/运行未验。NAS全仓SwiftFormat359文件、shell语法及diff通过；真实媒体入口19场景已写待执行。上一424a的CI45394307543于21:33终态cancelled：编译/API93项通过，App830项报告11issue、phone5项2过3失败、tablet连接超时无完整结果；新头含对应修复，不能复用旧编译收据证明新功能。dev/父gitlink仍a521，不是签名真机包。以下21:00及更早为历史快照。

**最新用户优先级必须保留**：用户所说“云端”是Immich，需求是设备Photos与Immich大量交集的可靠关联，浏览/放大/播放优先本地，避免重复请求Immich照片/视频；仍允许索引/metadata/fresh状态读取。44dbafd已整合元数据/本机SHA1、fresh严格校验、原子恢复、自动扫描/照片库观察/设置与MediaLibraryController/Nuke/VideoPlaybackSession入口；取消/换号不回源，元数据失败继续独立hash。Live Photo静态帧可本机，动态/明确原片仍原路径，未知/RAW+JPEG不猜测。元数据、普通资产、指纹就绪外置库已分别合成HTTP验证；新Swift/设备待验，不算备份完成或清理证据。生产只读核对target配置有效、版本c15f4ca与隔离镜像一致，公开ready/total/pending无现有鉴权入口仍未知；没有修改生产或触发指纹。

已保存docs/remmich-metadata-tags-http-acceptance.md：指定缓存c15镜像189次HTTP、423断言396通过27失败，标签120全部通过；异步派生后时区/0坐标/-1评分不稳定，当前源码还未重验/修复。测试项目、数据、凭据已回收。以下旧“最新”是历史快照。

20:31当前：候选424a22a693af0bc341008dfb238b7b792a47a179已推送PR8，唯一CI45394307543运行。上一a207的45392189009已failure，仅目录HTTP夹具Task sending诊断；四个同型测试响应器按此前受测模式显式Sendable捕获并保留取消/锁/退出握手。此前查看器、嵌套宏、CGFloat及工厂宏诊断已分别修复；应用本体可链接，但联合测试包仍无成功结果，API/App/UI运行未完成。具体失败链见docs/remmich-tonight-candidate.md，不宣称可安装。dev/父gitlink仍完整受测a521360，无部署。

长期阶段2–5继续独立并行：相簿排除收尾；iPad布局b349f5c/89fc8e5、元数据40f190d/标签36a8500、官方叠栈87fabda已有独立提交，均未纳今晚候选、未Swift验证；场景叠栈正在收尾。不可把未整合代码算用户已获得能力。以下19:29及更早记录是历史快照，后续交接以顶部当前SHA/实际CI结果为准。

19:29最新：当前候选2ff5b8caaf32a5c275624626c26ab4c2e1121222，第三轮CI45383819035/job138409447991仍编译中；d21356d的45382038782已19:19终态failure，仅viewer清理表达式类型检查预算错误，已最小提取helper修复。API/App/UI尚未运行。另已完成全新隔离31次公开HTTP请求与四份原片逐字节/SHA256验证、判重/回收站/401，实际复现motion坏状态，测试项目与凭据已回收；详docs/remmich-backup-http-acceptance.md。Swift/PhotoKit/真机未验证；仍不部署、不改父gitlink。

19:13最新：当前候选已推进d21356d792141ca21dd96a454a0dbf99642c5749，唯一CI45382038782已运行；62623eb的45379628014在19:05:37编译失败，明确只有self.total与private可见性初始化器两错，均已修。另补motion fresh验证与测试，未扩大功能。新编译/运行结果待验；Mac应取当前候选而非旧deva521360，App最低26.6/联合UI最低27，按docs/remmich-tonight-candidate.md交接。父gitlink仍a521360；无签名安装/发布部署。下方18:57快照是上一轮历史。

最新晚间快照（18:57）：用户目标为今晚21:00前可编译验收候选。客户端[PR8](https://github.com/mental1104/Remmich/pull/8)已就绪、固定62623ebc9b93f426387ad4e1c73ebb727e1bdcd7，唯一[CI45379628014](https://github.com/mental1104/Remmich/actions/runs/45379628014)已启动；45379604079仅草稿跳过。四线已交切片及viewer/Albums桥接全部汇总，范围冻结；现有CI已增75分钟预算、compiled-only早期产物及阶段日志，不放宽测试。成功编译/模拟器结果尚待此run，不提前更新deva521360或父gitlink，不发布部署。详docs/remmich-tonight-candidate.md；下方运行中/草稿/c9c3aba是历史快照。

## 搜索开发进展快照（2026-11-24，阶段未完成）

- 用户最新顺序更正：阶段2–5已实际四路并行，root负责备份/共享契约/CI，三个新子agent分别负责iPad可视编辑、照片相簿管理、浏览组织，均独立工作区/分支，见docs/remmich-parallel-maintenance.md。共享gateway4a01d68已交编辑/管理；代码开发不再等待搜索结束，但CI/集成仍串行。搜索首轮45365856977在测试fixture Task捕获处编译失败，App已编译；修复b26fa53已推送，当前CI45367778128运行，API/app/UI尚未验证。父gitlink保持完整受测a521360，禁止提前更新或部署。

- PR7已就绪：头364a54fd33d224cb6a25a2f71eb60f1df30ae0ce，活动CI45365856977已确认运行；同头45365851857为草稿更新跳过。并行成果另补查询A/B首屏及续页迟到、分页互斥/环路、真实Store→manager→HTTP保存条件409/重载/保留最新字段/账号端点，以及可直接查看的双设备原始附件/manifest。284文件SwiftFormat（1排除）、Shell/diff检查通过，新Swift/UI实际执行仍待此CI。前链已完整成功，父gitlink保持a521360；禁止提前更新至PR7。下方草稿/旧头状态是历史，不是新运行结果。

- 最新固定基线：客户端dev/父gitlinka521360565c5571aab997f670bd6136f5aead274。PR6头CI45358465406、合后Build45361549041及Tests45363349761均成功，合并tree同b7e0a388；实际下载14906396937成功收据，build_run_id和tested_revision匹配该链与提交。PR7继续草稿，另补同账号查询交错、分页互斥/令牌循环、保存搜索生命周期及可直接查看的UI截图；新增Swift仍待PR7自己的CI。无真机、发布或生产部署，旧运行中/293c3e8为历史。

- 剩余筛选HTTP补验：基线4b0dce170新增18项，与原23项共41项HTTP/真实PG通过；涵盖六媒体类别、全景、四分辨率、标签后代OR/无标签、多型号及完整分页，两条入口均验证。全量tsc/定向严格lint通过；文档docs/remmich-search-remaining-filter-validation.md。认证/ML为合成替身，不替代客户端PR7 CI或真机，不部署。

- 最新交付状态：PR6头9969913完整CI45358465406成功（编译/API/模拟器app/产物与源码检查），已合客户端deva521360，tree与受测头同b7e0a388。合后Build45361549041运行中，父gitlink仍293c3e8，不能提前固定。其余并行成果已统一正常merge及交叉修复为草稿PR7：https://github.com/mental1104/Remmich/pull/7，头6ed6568；标签/设备/参考图/媒体与保存条件、5项离线UI及串行phone/tablet CI均待该分支实际验证。草稿CI45362537658跳过，前链结束后才就绪。下方旧“PR6草稿/未接Swift/旧gitlink”均为过程历史。

- 服务端构建阻塞已解除：独立冻结锁文件依赖下，SDK/plugin-sdk、全量tsc（src/test）和Nest构建成功；原共享环境49条诊断消失，无须源码/锁文件补丁。同环境原配置131项单元/契约＋23项HTTP/真实PG通过，详情见docs/remmich-server-build-validation.md。未部署、未验证真实ML或生产启动。参考图与设备分组新增独立子agent，搜索UI继续；标签筛选已提交待统一整合。

- 最新固定基线：客户端dev/父gitlink293c3e8，镜头PR头CI45351609830、合入后Build45354685643及Tests45356209059均成功，收据/测试结果产物head_sha匹配293c3e8。高级smart PR #6头9969913已在前链结束后转就绪，独立CI待验，不更新到父gitlink。用户明确授权子agent并行，现分为独立服务端构建环境、标签搜索、搜索合成UI工作区；root另做媒体筛选，最终统一集成和串行macOS CI。下方旧草稿/5cd3acf/等待镜头链状态为历史。

- 高级smart客户端草稿已推送：PR #6 https://github.com/mental1104/Remmich/pull/6，头9969913，基于dev293c3e8。已接独立Fork读取/完整条件/三类分页隔离/缺扩展提示，补wire/媒体/错误不回退/取消/登记测试；仅本地SwiftFormat和diff通过，等待独立CI，未合入dev或父gitlink。镜头合入后Build45354685643成功，Tests45356209059已过API/启动模拟器、正在app回归；PR #6保持草稿，不并行构建。父gitlink仍5cd3acf，子模块工作区回dev293c3e8。

- 镜头PR #5头0186586已完整通过CI45351609830（60项API＋模拟器app等）并合入dev293c3e8，合并tree与受测头均bf29ff77。合并后Build45354685643运行中，后续Tests按产物提交验证；父gitlink暂5cd3acf，不误暂存领先的子模块工作区。服务端独立高级smart功能已本地合入aa9aa667f，131/21项检查及接入任务见独立契约，未部署、未接Swift。

- 高级smart服务端本地实现：新增鉴权POST /api/fork/search/smart，完整结构化过滤及账号/模型/条件绑定游标，复用中文/EXIF/目录分支与排名SQL，不改官方smart无排名token契约；未部署、未接Swift。十文件131项及HTTP/独立PG21项通过（新11＋既有10），含实际Swagger路径发现；类型/静态检查边界和完整客户端任务见docs/remmich-fork-smart-pagination.md。父gitlink仍5cd3acf；镜头PR #5的CI45351609830已完整成功，待合并及合入后的验证。

- smart排名仓库准备：增强既有medium用例，真实PG合成向量证明城市/ISO/评分0/账号过滤先于排名分页，同分按ID排序、两页并集无重复、终页重取稳定。定向1通过/25跳过，日志/tmp/remmich-smart-ranking-medium.log；普通ESLint有基线旧规则指令问题，no-inline-config模式通过，不改共享依赖。尚未新增Fork分页接口或开放客户端高级smart组合。

- 当前基线更新：客户端dev/父gitlink固定5cd3acf，PR头CI45346238915、合入后Build45348642591及Tests45349745161均成功；后者成功收据/结果上传完成，两个产物元数据head_sha均匹配5cd3acf。镜头PR #5头0186586已在前一链完成后转就绪，独立CI待验证；不将它提前固定。下方67ec731/草稿/等待合并后测试为过程历史，没有新真机安装/发布/生产部署。

- 官方基线校验补充：从v3.4.2提取原DTO（blob3f11e01f），在临时Vitest配置中执行6项通过：正常城市/可见性保留，客户端五个Fork字段均明确unrecognized_keys，非静默删除。日志/tmp/remmich-official-search-validation/result.log；仅原DTO＋当前依赖，不是完整官方HTTP服务/真机。不要仅凭“可能静默忽略”新增能力接口；继续保留400错误、完善用户不支持提示，不删条件重试。

- 当前客户端：PR #4的eabc102完整CI45346238915成功，含59项API、模拟器app、产物和源码检查，已合入dev5cd3acf。合并树与受测头同为9f666980，合并后Build45348642591运行中，后续Tests待构建产物；父gitlink仍67ec731，工作区子模块dev暂领先gitlink，不能随文档提交误暂存它。PR #5已同步dev，头0186586，完整保留镜头/评分并增加组合往返测试，保持草稿直至dev验证链结束再独立CI。下方待测头和运行状态为历史快照。

- 目录分页补充：同一HTTP/PG文件现10项通过，新增旧式/结构化目录命中两页场景；相簿发现与权限使用真实SQL，两个本人同名相簿重复成员不重复返回、错误镜头排除。日志/tmp/remmich-search-directory-http.log；合成认证/隔离依赖边界保持，下方旧计数为历史记录。

- 最新分页验收：组合筛选HTTP/实际PG文件现8项通过（此前5＋纯EXIF/中文/中文＋EXIF跨页3），两页size=1核对预期ID并集、无重复、终页与首屏重取顺序稳定；不调用ML。日志/tmp/remmich-search-pagination-http.log。仅合成身份与隔离测试库，不替代目录命中/向量排名/Swift UI验收，下方旧计数为历史记录。

- PR #4最新跟进：8825298的CI45343739181已失败，编译/格式/离线契约通过，59个API测试中仅日期测试失败五处时间字符串断言。原因是测试直接创建SDK客户端却没有使用应用的ImmichDateTranscoder，零毫秒被默认编码器省略；模拟器测试未运行。修复3a2d692、记录整理eabc102已推送，全部断言保留，当前新CI45346238915运行中，以下旧运行状态保留为历史。父gitlink仍67ec731，PR #5仍草稿，无生产变更。

- 客户端PR #3（https://github.com/mental1104/Remmich/pull/3）已合入dev67ec731，父gitlink更新至该已推送、已验证提交。合入头bcaf66f完整CI45338292119成功；dev Build45340652820和Tests45341601145均成功，包含API、模拟器app测试和测试版本收据。Tests按Build产物的tested-revision检出，不能用其他提交结果替代。没有发布/部署或新真机验收。
- 已进入dev：真实metadata游标/smart旧式页码、人物/日历日/国家/省州/城市/相机/媒体类型/收藏/归档筛选、账号内候选、EXIF/方向/入簿，以及保存条件的原生创建、改名、完整复用、确认替换/删除。复用保留原生缩略图和查看器，GET持久索引保持，明确只读POST走可取消前台通道；Feature不导入SDK。
- 保存条件不部分应用；未支持字段原样保留但拒绝复用。改名先重读完整条件，替换先重读名称；服务端无CAS，跨客户端并发仍有最后写入覆盖风险。失败/取消写入后需重读，账户/端点切换清除列表与草稿。
- 可空字段修复PR #4（https://github.com/mental1104/Remmich/pull/4）已转就绪，头8825298，独立CI45343739181运行中。包含评分Any/Unrated/0–5与登记复用，以及普通metadata/独立视频显式trashedAt.eq:null，避免客户端省略默认回收站排除条件；smart旧式支持Unrated/1–5，0仍受限。准备源等价引用提取、归一比较、幂等性/Python/SwiftFormat通过，新增Swift/wire检查待本轮CI，不更新父gitlink到该待测提交。草稿门禁此前实际skipped，当前没有并行macOS构建。
- 镜头PR #5（https://github.com/mental1104/Remmich/pull/5）为草稿，头0cc51e7，从dev67ec731创建；已实现镜头字段、按make/model加载官方候选、两类分页保留及保存条件完整/仅镜头复用。Swift/wire检查待验证；等PR #4合入后同步新dev再转就绪，不并行构建，不提前更新父gitlink。
- 服务端证据：当前搜索service/controller/DTO/filter/cursor六文件109项通过；保存条件HTTP/独立PG两场景通过，组合筛选HTTP/实际SQL另五场景通过（九条合成资产、镜头/回收站/账号/锁定边界、不调用ML）。使用合成身份与临时依赖版本映射，不代表真实登录或完整环境通过。详情见docs/remmich-search-contract.md。
- 服务端跟进：已复现并修复Fork EXIF文本解析丢失已选基础平铺筛选及默认混入回收站；锁定权限/普通分页回归保持。尚未部署；其他旧平铺字段的完整转换和向量V3分页仍不能据此算完成。详情见搜索契约。
- 未完成：其余扩展字段控件与完整复用、smart高级组合可靠分页、合成UI/账户切换回归及真机验收。不进入备份阶段；无服务端API/数据库/生产变更。历史提交、失败与成功检查见change.log，不从旧检查推断新提交通过。

## 当前长期目标与执行授权（2026-11-24 更新）

- 用户已启动长期目标：按真实搜索 → 备份可靠性 → iPad/可视裁剪 → 照片/相簿管理 → 浏览组织/叠栈 → AI → 其余登录/锁定/特殊媒体依次推进。保留Remmich原生技术栈与体验；单项验证后再进入下一项。
- 用户暂时没有Mac/真机测试条件，明确允许NAS实现Swift并借助标准免费macOS CI编译、测试；不以等待Mac会话作为阻塞。下方“Swift只交Mac”的早期分工由本条更新；实际签名安装和真机体验仍不能在NAS声称完成。
- 设备范围为iPhone15Pro和iPadPro2022 11英寸；XS、清理手机空间/删除设备原片明确排除，不默认增加永久删除或覆盖原片。
- 真实搜索的当前dev/PR和检查状态以文档顶部快照为准；阶段完整验收后才进入备份。契约见docs/remmich-search-contract.md。

请接手我的 Immich 服务端与 Remmich 客户端协同开发，由 NAS 主导需求、服务端、API契约、联调与验收。无Mac时按已授权范围由NAS实现Swift、通过标准免费macOS CI编译和测试；签名安装及真机体验保留待交接，不把CI当真机验收。

## 仓库与分支

- 服务端仓库：git@github.com:mental1104/immich.git。NAS 主目录 `/volume2/code/apps/immich-nas-dev`，底层路径可能显示为 `/volume2/workflow/code/apps/immich-nas-dev`。先读 `/volume2/code/AGENTS.md`、仓库 AGENTS.md、`.agents/skills/immich-fork-development/SKILL.md` 和 change.log。
- 服务端 main 继续只同步官方稳定版本；dev 维护个人功能和构建，个人功能不反向合入 main，保留历史。不要把 Immich 官方开发 main 强行当稳定基线。
- 本次接入独立工作区 `/volume2/code/worktrees/immich-nas-dev/remmich-client`。以这里当前 dev、change.log、git status 和 git log 的实际结果为准。
- 原服务端目录在 `codex/feature-media-ai-analysis`，有约 52 项已有未提交变更，不能 checkout/reset/stash/覆盖，更不能当成本次可发布代码。其他 registered worktree 同样保留。
- 客户端 Fork 已建立：https://github.com/mental1104/Remmich 。upstream 是 Ender-Wang/Remmich，main=672f02e（本次核实的上游），默认开发/构建分支为小写 dev。第一批功能 7c98098，地名回归修复 79d3e17；执行时重新核实最新提交。
- 父仓库子模块路径 `clients/remmich`，URL `https://github.com/mental1104/Remmich.git`，branch=dev，父仓库仍以 gitlink 固定版本。先推送并验证子仓库，再更新父仓库 gitlink，禁止无验证的 update --remote 后直接发布。
- 本次父仓库只接入子模块、交接文档和 change.log，没有修改服务端代码、生产容器或数据库。NAS dev 在接入前比 origin/dev 多 423 个已有提交；未经确认不要把这些旧历史一起推到公网。先保留本地集成，再把待发布的具体范围交我确认。
- NAS 文件系统可能把工作区普通文件呈现为可执行。隔离集成使用 `git -c core.filemode=false` 核对/精确暂存，避免提交数千个纯权限差异；不要修改其他工作区或全局配置。

## 产品与兼容性要求

这是我自己的全功能客户端 Fork，不受原作者只读产品定位限制：照片备份、编辑和管理均在范围内。服务端必须同时兼容官方 Immich 客户端和 Remmich。能复用官方 API 就复用，不能共用时新增独立且正确鉴权的 `/api/fork/...` API；禁止改变官方路径、DTO、权限、登录、上传、同步和媒体语义来迁就客户端。

不要索要或记录账户密码、token、真实私有照片；不要在公开 Issue/CI/提交中包含敏感媒体和环境文件。依赖及构建来源需要可追溯，不承诺绝对无投毒。客户端公共 Photon 坐标查询默认关闭；开启需要用户明确选择。不要关闭 TLS 校验。

## 已完成的客户端功能与入口

- iPhone 15 Pro 已安装并启动 0.7.1（5），bundle `io.github.espeonblue.Remmich`。iPad 延后。
- Profile → Account → 照片备份：选择相簿后手动前台上传原始照片、视频和 Live Photo 配对；流式 SHA1、服务器查重、失败信息；iCloud 下载默认关闭。离开页面或后台停止，不删除手机原片。尚无持久上传队列、后台自动备份；RAW+JPEG 组合会拒绝按完整备份处理。
- 照片查看器底部滑杆：收藏、归档、描述编辑、回收站/恢复、加入/移出相簿。只操作官方 API，永久删除/覆盖原图未提供。
- 无损编辑：加载既有编辑参数，旋转、镜像、像素坐标裁剪、恢复原图。当前没有实时裁剪预览；视频/Live Photo/特殊图像受官方服务端限制。保存前再读参数可检测打开后的变化，但不是原子 compare-and-swap。
- 相簿页选项：创建、重命名、删除相簿（保留媒体）；已有 Fork 相簿大组/分组筛选、目录名搜索。不支持的服务器回退到标准相簿。
- 原版 Search 仍是演示数据；不能宣称已经接入真正搜索。条件登记、EXIF 搜索、场景叠栈、Steam 分组、AI 编辑建议/修图历史/审核尚未原生移植。这些是后续开发项，不是只读禁令。
- 详细矩阵与安全边界：子模块内 `docs/fork-compatibility.md`、`docs/fork-security.md`、change.log、AGENTS.md。

## 验证现状与必须继续跟进的事项

- 最新状态（2026-11-24）：客户端 PR #1 修复模拟器选择，dev 0af1897 的 Build 45317784262 与 Tests 45318759645 均成功，取代下方“回归待 CI”的历史状态。设备范围现为 iPhone 15 Pro 与 iPad Pro 2022 11英寸；明确排除 XS。能力及待选目标见 [能力清单](remmich-capability-matrix.md)。

- NAS 于 2026-11-24 接手复核：79d3e17 的 Build 因 runner 无 iPhone 17 Pro 模拟器失败；Tests 在 Build 成功门禁停止，未运行回归。证据、当前基线与 Mac 任务见 [接手核查](remmich-maintenance-audit.md)。

- Mac 的设备目标编译、签名 app/test 构建成功；安装和启动已实际验证。
- `bash Scripts/check-fork-contracts.sh` 的八组离线契约检查通过，不访问真实图库；格式检查通过。
- iPhone 定向测试：35 项通过，1 个参数化地名路由切换测试失败（自定义端点场景的两条断言）。新增公共坐标同意和跨账户代际隔离测试通过。失败原因是关闭公共查询的逻辑误取消了无关自建地名服务的待处理请求；79d3e17 已收窄取消条件。修复的完整回归仍需确认 CI，不能写“全部测试已过”。不要为重跑测试打断我正在试用的手机。
- GitHub Build/Tests 已配置在 dev；Actions 固定完整提交，SwiftFormat 0.64.5 有 SHA256 验证。Release 是手动，需要匹配的成功测试收据，没有发布 IPA 或部署 NAS。先查看最新 Actions 状态，失败则根据日志形成修复任务。
- API 契约测试和编译不等于实机验收。需要逐项验证 iCloud 原片、Live Photos、重复/回收站文件、权限失败、断网取消、编辑后呈现及官方客户端共存。使用隔离测试账户与合成图片；未经明确操作不要改我的生产照片。

## 分工与下一步

1. 先核实上述 Git 状态、子模块提交、最新 CI 和已部署服务端版本，保持原生产环境不变。
2. NAS 负责审计 dev 相对 main 的真实变化、维护兼容矩阵、定义/测试官方和 fork API。优先安排备份可靠性与真实搜索，其后完善可视裁剪、批量管理、AI/场景能力。
3. 将客户端任务发回 Mac 时，每项给出：用户入口和行为、准确路由/HTTP 方法、鉴权/权限、完整脱敏请求响应示例、错误码、版本/能力探测、取消/重试/幂等规则、测试样例和验收标准。不要只说“把服务端功能继承过去”。
4. Mac 本地路径 `/Users/espeonblue/Documents/Codex/2026-11-23/ender-wang-remmich-iphone-ipad-fork/Remmich`；M1/8GB，Xcode 27.2，单任务 `-jobs 1 COMPILER_INDEX_STORE_ENABLE=NO`，缓存应保留。签名由 Mac Keychain/Apple 账户处理，不复制私钥到 NAS。Mac 返回验证过的 dev commit 和构建/测试证据，NAS 再 pin 子模块。
5. NAS 可以运行 API/服务端测试、发起 GitHub macOS CI、下载日志/产物，并集中展示结果。真正 iOS 界面的模拟器截图/录屏必须由 Mac 或 macOS CI 产出，使用合成数据；当前尚未实现截图预览流水线。NAS 的 Web 预览只能证明 Web/API，不能替代 SwiftUI 效果。最后仍需真机验收照片权限、后台限制和播放/编辑。
6. 不升级系统、不购买会员、不自动部署生产；有必须确认的公开推送、数据修改或账户操作时，先准备可审查的具体结果再找我。把修复原因和可复用验证写进项目文档。
- 2026-11-24晚间目标：用户要求21:00前一版可编译验收候选。阶段2–5已交切片汇总到草稿[PR8](https://github.com/mental1104/Remmich/pull/8)，已推送c9c3aba；工作区remmich-parallel-integration，范围/限制见docs/remmich-tonight-candidate.md。代码全仓格式检查通过，Swift/模拟器与真实设备尚未验证。旧搜索CI45367778128权威终态为18:37:51取消，annotation明确45分钟超时；编译/API成功、App/phone失败、无日志/产物，tablet残留步骤不代表仍运行。下一轮为总候选留早期编译产物/分阶段日志，保留检查。dev/父gitlinka521360不提前更新，无部署或发布。
