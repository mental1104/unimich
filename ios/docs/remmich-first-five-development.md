# Remmich 前五项开发收口记录

**最新冻结快照：2026-11-25 16:10（Asia/Shanghai）。** 前五项约定功能的源码实现与集成已收口，开发口径为100/100/100/100/100/0/0，前五项100%、七阶段暂等权71.4%。整个长期目标与统一验收仍未完成；100不是编译、运行或真机验收通过率。

| 阶段 | 开发进度 | 冻结候选的实际内容 |
| --- | --- | --- |
| 1 真实搜索 | 100% | 官方/Fork真实查询、分页和筛选、按账号保存/改名/完整替换复用/删除；保留29d两项手机保存面板失败 |
| 2 备份可靠性 | 100% | 持久队列/恢复/排除、原视频/Live/RAW+JPEG、本机交集与本地优先、前台/系统后台、完整RAW/JPEG既有交集证明、默认关闭自动相簿组织和真实路由验证后的有界网络恢复均已接线 |
| 3 iPad与可视编辑 | 100% | 实时像素裁剪/旋转镜像/对照、稳定画布/跨viewport手势/键盘焦点、容器尺寸与iPad布局 |
| 4 照片与相簿管理 | 100% | 批量/封面/目录/日期位置评分/标签颜色/共享角色/公链/伙伴与accepted索引；完整owner/editor角色入口，删除仍仅owner |
| 5 浏览与组织 | 100% | 人物、随机/固定批次Viewer、全owner待整理、官方stack、主Photos/Library Scene及Steam完整后端组 |
| 6 AI | 0% | Copilot服务合同21项实测通过，原生client/UI已开独立分支，尚无完成收据，不折算原生进度 |
| 7 其余 | 0% | OAuth/passkey、锁定文件夹、特殊媒体等全部原目标保留 |

## 冻结提交与草稿交付

客户端完整源码固定为 **`0d5b4d4bea156e3da5176be5793047e75dbd2f60`**，正常merge父为`3e18319a49a78bb6feea072a4e6a40340b694071`与`0d30e95e361f1c03ea169ed3bae9883c8e848e29`。分支`codex/feature-remmich-first-five`已推送至[Draft PR12](https://github.com/mental1104/Remmich/pull/12)，base为dev；16:10核对远端head与该完整SHA一致、isDraft=true。产品源码自动合并，记录文件冲突保留双方；两位owner只读字节复核通过。完整范围见子仓`docs/first-five-development-candidate.md`。

最后三条备份开发线已合入：RAW交集`776be402→af5c22a`、网络恢复`73d6f10→3e18319`、自动组织及同processing租约桥`0985ed3→c0929df→0d30e95`。保留较新921/3de完整角色和所有前五项入口，没有用旧981整文件覆盖。自动组织在上传Task/唯一Coordinator完全退役后执行；实际GET/PUT前后和checkpoint继续核租约、账号/端点/路径及独立同意。网络每新token至多一轮，运行期间新事件不被旧失败清掉；未知上传重新走原摘要/查重/fresh路径，不直接重POST。RAW双完整本机SHA1及双fresh身份才可组织，不靠单UUID或文件名推断，不为组织下载iCloud/Immich原片。

## 实际检查、失败与未验项

- NAS整树SwiftFormat0.64.5：0/459需修改，1既有skip；4个shell脚本各自`bash -n`及diff通过。shell语法检查不是脚本业务或Swift测试执行。
- [Build45573957084](https://github.com/mental1104/Remmich/actions/runs/45573957084)明确 **SKIPPED**，符合Draft门禁；没有新的macOS编译/测试运行，不把跳过记通过。网络10函数/31声明场景、RAW11/44、自动组织/processing12/22及角色6/32均为未运行Swift；完整相簿同步46函数/118声明场景不是通过数。
- 旧29d/run45556521240终态failure：编译/API/App/iPad步骤success，手机原5项全过、新保存面板1/3，合计6/8。409草稿错误出现及replace确认消失的两项10秒等待根因未据xcresult/AX确认，保留统一验收修复，不称抖动或已修。旧bda/fed成功不覆盖新源码。
- 原地图/回忆/下载/分享/离线缓存入口保留；固定af5与c902的15份地图/回忆/导出源逐字一致，但共享层新增仍需最终运行回归。原分享已有视频播放质量分支，不能笼统记成仅静态图；Live组合分享与真机行为仍未验。
- 当前候选不是签名iPhone包；Swift/PhotoKit/后台OS调度、iPhone15Pro/iPadPro2022及官方客户端共存均未新增验收。真实隔离HTTP历史保留固定镜像与范围边界。
- 另在固定父b007的detached隔离树实跑Copilot controller/service两文件21项通过（16:12:47，5.90秒，Node24.22.1/Vitest5.0.5）；真Nest HTTP使用业务service替身，service用合成文件及repo/Codex替身，不证明真实模型/PG/Swift或真实服务验收。原生client/UI两路已独立启动，阶段6仍0%。

父gitlink仍为`a521360565c5571aab997f670bd6136f5aead274`，不提前推广；总候选未合客户端dev。本轮父仓只回填文档，不推父库、不改服务端/API/鉴权/数据库/官方mobile/生成SDK或生产。回退客户端不撤销既有资产、关系或恢复事实，必须保留v3账本读取与恢复能力。

## 历史快照（15:12，以下原文保留）

2026-11-25 15:12（Asia/Shanghai）快照。用户要求今天17:00前前五项开发达到100%，所有项目最后统一验收。以下百分比是开发工程估算；有代码、已整合、格式检查、Swift运行、真机验收分别记账，不把它们互相替代。

| 阶段 | 开发进度 | 当前证据与剩余 |
| --- | --- | --- |
| 1 真实搜索 | 100% | 29d5bf7含真实查询/筛选/分页/保存条件全部源码；已有CI的两项手机面板失败列入统一验收修复 |
| 2 备份可靠性 | 85% | 原持久队列/排除/恢复/双原图、f13手动映射、981创建、921编辑者目标、9c真实摘要回执、f875系统后台均已整合；RAW既有交集、自动组织前台/同后台租约、网络恢复仍在开发 |
| 3 iPad与可视编辑 | 100% | 原图预览/正交变换/像素裁剪/实时结果/前后对照已接；132→8958修稳定Canvas、跨viewport手势和键盘焦点；b349→89fc→bd30布局/原生scope/快捷键/容器回归源已合 |
| 4 照片与相簿管理 | 100% | 批量/封面/目录/日期位置评分/标签含颜色/共享/公链/伙伴已接；3de补全co-owner/editor三个入口与写前fresh核权，editor不能删除，个人category viewer映射保留 |
| 5 浏览与组织 | 100% | 人物、随机/原始Viewer顺序、待整理全owner、原生stack、Scene主Photos/Library、Steam专页完整分组已接；不猜游戏名/不伪造筛选交集小组 |
| 6 AI | 0% | 未开始，原全部目标保留 |
| 7 其余 | 0% | 未开始，登录/锁定/特殊媒体等范围保留 |

前五项暂均分97%；七阶段暂等权69.3%（约69%）。完整目标仍未完成。

## 当前真实整合头

客户端codex/integrate-remmich-management：e6d521a11f0ad11cf0f08488975e972201699c39。

从29d搜索正常合入f13备份，再接756管理/伙伴及075公链，8958编辑/布局bd30、tags36/db35、51待整理/随机、7dff原生stack/Scene/Steam，以及ead系统后台/创建/编辑者/摘要，最后3de角色修复。原分支/提交完整保留；tags两片以-x可追踪摘取，未引入其旧metadata祖先。

最后合并对客户端管理文件保留63个较新原方法并加入fresh管理GET；新的完整成员权限投影与备份编辑者投影同时保留，没有退回旧仅首owner策略。源码审计与全workflow范围SwiftFormat0.64.5实际0/454需改、1既有skip，diff通过。角色片6函数32声明场景、后台7函数9声明场景及其他新增Swift均未执行。

代码工作区：/volume2/code/worktrees/immich-nas-dev/remmich-parallel-management-integration。父gitlink及物理子dev仍a521360，远端子devc902；新总候选尚未push/合dev，不提前推广父pin。各子文档的“未合入”是各自旧提交快照，以本整合头和后续正常提交为准。

## 已结束的搜索CI与待统一验收项

源29d5bf7、run45556521240于06:43:07 UTC终态failure。实际步骤：Build app/test bundles、API package、App logic、iPad UI均success；iPhone UI failure。手机原5项全过；新保存面板3项中1过2失败，总8项6过2失败。

失败分别为SavedSearchPanelAcceptanceUITests的testConflictKeepsDraftAndRequiresReloadBeforeRetry（325行，saved-search-error等待exists超10秒）和testReplaceAndDeleteRequireConfirmation（339行，saved-search-confirm-replace等待消失超10秒）。目前只有原失败日志与步骤证据，尚未依据xcresult/AX判定根因，不能称纯测试抖动或已知产品根因。完整原始产物/设备验收后置，不追加单独搜索CI、不重跑掩盖失败。

核心bda的前轮45551432185全成功仍保留其版本边界，不能覆盖29d新增面板失败或本次454文件总候选。当前CI与报告都不是签名iPhone安装包/真机体验证明。

## 接下来的三条开发线

RAW/JPEG双完整本机SHA1与双fresh服务器身份、自动相簿组织（包括同processing租约headless入口）、真实route重新验证后的有界网络恢复分别独立推进。整合后必须保留新辅助账本版本/默认关闭同意、同账号/端点/权限/完整源证明及实际Task退役；不得盲重发未知POST或靠同名猜测相簿。

官方mobile、服务端现有API/鉴权/数据库/生产环境均未改；没有真实照片或设备原片删除。回退客户端不撤销已存在远端资产、成员关系、公开链接或恢复资料。
