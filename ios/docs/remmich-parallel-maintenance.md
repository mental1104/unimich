# Remmich 跨阶段并行维护

**当前执行方式（2026-11-25 09:37）恢复并行开发、串行集成**：用户最新明确开启子agent，每轮表格和百分比报告真实进展。root跟进51e5d10的CI45437064970第3次job138907981130，已编译成功/API93项通过，应用/UI待验；三个独立子任务分别收尾备份草稿/取消隔离、评分修复适配当前父基线、官方原生堆叠择取适配。新切片不得自行push/CI/合dev或操作生产，不改变当前受测头。

**此前“串行/子任务停止”及以下旧分工表均为历史；当前任务由root按最新授权逐一派发，不自动复活旧任务。**

2026-11-25当前分工以本表为准；此前角色名称和“当前/运行中”均为下面的历史记录。首要交付仍是设备Photos与Immich自动关联、本地优先显示与播放。iPad产品专项继续后放，基础设备回归保留。

| 工作 | 当前负责者与独立位置 | 实际状态及下一证据 |
| --- | --- | --- |
| 本地图片、视频及Live Photo整合 | root；`remmich-parallel-integration`，PR8头51e5d1099a60f90f3111e1d69d975b33fdecb24a | 已推新原生动态/源绑定/音频/搜索宿主/平板准备修复；375文件格式、脚本语法/diff及27脚本场景通过；唯一CI45437064970排队，新Swift/native/UI未验 |
| 备份相簿排除 | `mac_build_prompt_check`复用执行者；`remmich-parallel-backup-exclusions` | 在既有a1b5ae7上修跨账号扫描草稿及扫描前后权限一致性，补Controller→SQLite场景；独立开发，未纳PR8/Swift/CI |
| 照片元数据可靠性 | `browsing_organization`；`immich-remmich-rating-reextract` | 已据官方语义定位-1 rejected重提取丢失，补精确回归；保留GPS0/0的官方Null Island行为，不按旧夹具扩大修改；尚未交付 |
| 本地匹配不可访问候选 | `browsing_organization/phone_ui_review`；`remmich-parallel-local-match-inaccessible-400` | 已核当前源码与两份真实HTTP400精确错误体；仅收敛确定不可访问候选，不泛化400/401/403/5xx或写入错误；独立开发，未纳PR8 |
| Mac设备构建 | 用户已获Mac本地Codex提示词，固定a7138e0 | NAS现有SSH认证被拒绝，未在Mac执行；a713编译/API93/App925通过但phone2/5、tablet未测，compiled-only为模拟器产品 |
| iPad专项、扩展元数据/标签、官方/场景叠栈及后续AI | 原独立分支与补丁保留 | 当前不混入本地媒体候选；已有代码不等于Swift验证或功能完成，后续逐项整合。整体阶段1–7仍未完成 |

所有执行者都使用独立工作区。root统一决定集成和串行CI；当前各支线不得自行push/CI、合dev或操作生产。子dev与父gitlink保持完整受测a521360，父仓库不推送既有私人历史。

## 历史分工与候选记录

用户最新明确iPad专项后放：ipad_visual_editing当前负责的是LocalMedia匹配和CI缓存路径审计，名字不代表继续扩iPad UI；原resize/layout分支与补丁保留暂停。root负责本地媒体加载/官方metadata流及CI，management继续匹配HTTP契约，organization仅收口通用Photos场景投影，不扩iPad键鼠/分屏。既有设备回归与活动CI保持，目标设备不变。

21:00：424a22a联合编译成功、API93项通过，CI45394307543仍App逻辑测试，compiled-only产物已下载核SHA，dev/gitlink不变。用户新首要任务是“本机Photos↔Immich关联并优先本地显示/播放，避免下载Immich媒体”，不是iCloud备份。root持有CI、只读metadata流与MediaLibraryController接线；ipad暂停resize分支并保留stage/补丁，转LocalMedia匹配/公开PhotoKit元数据；management已保存元数据/标签HTTP报告3c1f1e0，转全新owner-only sync JSONL契约；organization继续独立主Photos场景几何投影，不碰Media加载器。新本地优先能力尚未整合、未Swift验证，不纳今晚候选。

20:31当前：候选424a22a已推送PR8，唯一CI45394307543运行；a207/45392189009已failure后才推，修复仅涉及四个HTTP测试夹具Sendable捕获，不改业务/检查。此前应用本体可链接，联合测试包和运行检查仍待验，dev/父gitlink保持a521360。下方旧SHA/“仍运行”均是历史快照。

当前root负责候选CI/共享契约/证据整合；ipad_visual_editing在独立backup-exclusions工作区收尾相簿排除与缺失选择恢复；photo_album_management已交元数据40f190d+标签36a8500，另做隔离公开HTTP验收；browsing_organization已交官方叠栈87fabda，收尾独立Fork场景叠栈。iPad布局b349f5c/89fc8e5也独立保留。新功能均不纳今晚候选、不自行push/CI，长期2–5继续并行，不因候选冻结而全部停工。

19:13更新：当前候选d21356d，唯一CI45382038782实际运行。62623eb的45379628014于19:05:37编译失败（仅self.total与private可见性初始化器），两项已修；同轮加入有源证据的motion完成前回读及fixture更新。所有改动已推送PR8，客户端仍冻结新功能。NAS并行补隔离HTTP验收准备，不接触生产、不改受测头；新CI结果待验。

18:57更新：总候选PR8已就绪，固定62623eb，唯一CI45379628014确认运行；同头45379604079为草稿跳过。所有本轮页面桥接/已交切片和CI取证修复已纳入，当前冻结新功能只修阻断，成功编译/测试待此run。75分钟预算、早期compiled-only产物与阶段日志不代表已测试。dev/父gitlink保持a521360，以下草稿/c9c3aba均为先前快照。

当前交付优先级更新：用户要求2026-11-24 **21:00前可编译一版验收候选**。四条线已完成切片汇总至客户端草稿[PR8](https://github.com/mental1104/Remmich/pull/8)，分支codex/feature-parallel-client-slices，当前推送c9c3aba；不再扩大今晚功能范围。备份持久队列/接管、可视编辑与viewer刷新、批量相簿/目录、随机/待整理/人物已接，编译及真实测试待统一CI，不是阶段完成。具体范围与签名/验收边界见[晚间候选](remmich-tonight-candidate.md)。未交堆叠WIP保持独立分支，后续长期目标不缩小。

CI最新权威终态：搜索45367778128在18:37:51取消，annotation为超过45分钟；编译/API成功，App逻辑与phone UI失败，tablet残留in_progress不是活跃工作。日志404/空ZIP、artifact0，没有可用断言正文。由管理agent改现有流水线的时间预算/早期产物/阶段日志，不放宽检查，下一轮只启动总候选一条macOS链。父gitlink/deva521360不提前更新；无发布或生产操作。

2026-11-24，用户明确要求阶段2备份、3 iPad/可视编辑、4照片/相簿管理、5浏览/组织并行。这覆盖此前“搜索验收结束后才开始后续开发”的顺序限制；搜索继续验收，后续开发不等待它结束。总目标、原片安全和生产边界不变。

| 方向 | 执行者 / 独立客户端分支 | 当前交付切片 | 文件边界 |
| --- | --- | --- | --- |
| 备份可靠性 | root / codex/feature-backup-reliability | 持久队列、取消、重试与账号隔离；先检查已有Live Photo/原片语义 | PhotoBackupView、新Backup目录；共享LibraryMutationClient和总集成由root负责 |
| iPad与可视编辑 | ipad_visual_editing / codex/feature-ipad-visual-editing | 实图预览、拖拽裁剪、旋转/镜像、前后对照和iPad布局 | 独占AssetManagementView、新Editing目录；MediaLibraryController仅增加专用未编辑预览请求 |
| 照片与相簿管理 | photo_album_management / codex/feature-photo-album-management | 真实相簿成员批量操作、部分结果和封面 | AlbumManagementView、新Batch/Domain Management目录；不改编辑页或共享客户端 |
| 浏览与组织 | browsing_organization / codex/feature-browsing-organization | 随机照片、本人待整理相簿入口及真实读取 | Library集合导航/页面、新Organization目录；SDK/Repository只改明确随机和fresh管理读取 |

四个worktree均位于 `/volume2/code/worktrees/immich-nas-dev/remmich-parallel-{backup,editor,management,organization}`，起点为已推送搜索PR7头364a54f。各路只提交自身分支，不自行推送、开CI、合dev或部署。root统一处理共享入口、契约和串行macOS CI；父gitlink只指向已推送、验证的客户端dev。

共享契约已在客户端root分支提交4a01d68：ManagedAsset可选projectionType/updatedAt/checksum与EXIF orientation，官方PATCH相簿改名/封面，精确写状态和成员ID/恢复计数确认。已写离线契约，格式/diff通过，Swift执行未验证。编辑/管理分支按同一提交引入，不能各自重写共享通道。

接口集成约定：root在AssetViewerView给编辑入口传media/previewRevision，在AlbumsView给管理入口传source/media；管理定义ManagementTimelineProviding窄协议，organization在原Repository实现绑定原代际的前台fresh timeline reader，root最终声明conformance。fresh读取不能复用已完成GET缓存，每次发请求前后都检查原账号/端点代际。随机每批最多60、刷新重抽，无服务端游标时不伪造全库续页；待整理严格复用本人customGroupName.trim等于“待整理”的相簿规则。

搜索PR7首轮CI45365856977编译测试包失败，定位到新增HTTP fixture Task的Swift6 sending捕获；App编译已过，API/app/UI未执行。root以b26fa53显式Sendable快照捕获修复并推送，当前活动CI45367778128，不能提前记通过。父gitlink仍为完整受测a521360；本轮四个方向的代码不能使用此前搜索成功替代各自验证。

禁止生产部署/迁移、私人媒体测试、永久删除/覆盖原片或清理手机空间；不适配XS。各方向完整目标保持，当前切片交付后继续本方向下一项，不将已写代码或局部格式检查当阶段完成。
