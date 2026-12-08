# 上传队列与实时传输进度（2026-12-06）

本次继续在 `codex/fix-ios-pinch-performance` / `3fa98baacaecbf18f65189dbc8e01e8b3853a2c6` 工作区开发，未同步上游，未改服务端 API、官方 mobile/SDK，未提交、推送、合并或部署 NAS。

## 已实现的行为

- 图库同步详情和原备份页均进入同一上传队列；活动项、等待项、独立失败页分开。只创建这些任务的行，不为约 8.9 万条完成历史分配行对象。
- 复用经账号、Photos 权限及源版本验证的缩略图加载器。公开资源元数据可读时显示原片组合总大小，导出后用实际文件大小更新；未知项明确标识，不为计算大小下载 iCloud 原片。
- 使用 URLSession `didSendBodyData` 报告当前文件的发送字节，含 multipart 请求体；Live Photo/RAW+JPEG 各成员分别传输。100% 仅代表文件发送完，完整回执和 fresh GET 验证通过才完成任务。
- 并发上限 1–4，默认 1，账号独立保存，下一轮执行生效。多个槽位在同一原有运行 owner 下用 SQLite 事务原子领取，先保存 begin 再导出或发网络请求；失败、停止和取消先等槽位退役，再暂停未完成任务。
- 编辑模式可拖动等待项；SQLite 事务仅调整仍为 queued/paused 的位置，保留 active、失败、源版本、尝试次数和回执。集合已变化则拒绝排序，要求重试，不覆盖新状态。
- 失败页显示持久化的安全原因，单项重试仍使用原来重新导出、查重和验证入口；不直接重放未知 POST。
- 原生全库同步新增独立后台同意，默认关闭，需保持原自动同步和 Photos 权限。复用现有 BGProcessing 调度、账号/路由租约与取消屏障；到期安全暂停。未切换到会自动跟随重定向的后台 URLSession，现有上传拒绝重定向规则继续生效。
- 自动同步开关先保存小日志头；旧全库元数据准备在后续执行，进度每批反馈，保存开关不再等待完整 8.9 万任务恢复。

## iPhone 本次紧急核对

- 自动同步原已开启；14:06 抓到 originalCandidatesSelected、690 待处理、4 失败，并非开关关闭。
- 再次前台启动后，约 96 秒准备阶段后进入实际 uploadingPrimary；随后观察到待处理 683、671，本轮新增完成 6、18 项，失败总数 5，其中本轮预检待核查 1 项，不把该项误称为网络上传失败。
- Instruments 按 PID/进程名附加失败，全进程采样报告设备断连，没有获得可用的运行栈；不能据此断言具体慢函数。新版增加准备阶段的细分诊断，便于后续定位。
- 本机同步仍存在启动准备时间过长的问题；本轮优先交付可见队列及真实字节进度，没有宣称修复这一全部瓶颈。

## 验证与交付

- 快速保存同意的前一轮 iPad 回归已通过 73 项（fixture 修正为先注册真实账号库）；不放宽不存在/已移除账号不能自行重建的门禁。
- 队列普通交付包编译成功，UUID `9977FB46-795D-3721-A26A-9B83B2A29F8C`；深度严格签名校验通过。
- 按用户顺序先安装并启动 iPhone，再安装并启动 iPad，四项 devicectl 操作均成功；日志为 `iphone-upload-queue-{install,launch}.log` / `ipad-upload-queue-{install,launch}.log`。
- iPhone 安装后保留原自动同步同意，抓到新鲜 preparing/preflighting 记录，未主动关闭或重开同意；尚不据此宣称本轮全部上传已完成。
- 新队列测试编译发现并修正测试表达式漏写第二个 actor await；业务代码普通编译/安装不受此测试源问题影响。完整回归结果随后补记。
- 用户要求先 iPhone 后 iPad，普通签名交付包启动和功能回归分别核对；不要求用户再次信任证书来代替检查构建来源。

## 回退

保留已验证的 `Remmich-sync-live-delivery.app` 和 5 GiB/1 GiB 缓存预算包。新设置保存于独立 `photo_backup_transfer_settings` 表，旧版本忽略后不会扩大上传或后台权限；保留原任务表及回执。安装回退包不会撤销远端已完成上传。

## 追加：仅 Wi-Fi 上传

用户追加要求增加「仅通过 Wi-Fi 上传」入口。账号独立设置采用可选字段以兼容已交付设置 JSON，旧设置保持原行为。路径信号复用 AppSessionController 的 NWPathMonitor，未知状态不视为 Wi-Fi；开启策略后原片上传请求同时设置 `allowsCellularAccess=false`，不只检查开始时的网络。策略变更先退休旧 uploader，再按新策略继续，避免沿用旧蜂窝许可。

暂停不关闭原自动同步同意，Wi-Fi 恢复后请求同一原调度器续接；后台入口读取同一已保存设置。失去 Wi-Fi 需要保留当前回执、保存暂停，不能因为网络门禁而丢掉清理写入权。传输限制、旧 JSON 兼容与切网退休使用隔离测试验证；真机实际无线切换尚未实测。

14:50 设备清单显示 iPhone unavailable，iPad connected。iPhone 已有上述队列包；新增 Wi-Fi 入口不能在没有成功安装记录时声称已更新手机。

## 本机与服务器核查的等待依赖

已经确认 `planFromServer(serverFirst:true)` 在预检内部先取远端索引，再每 64 项本机读取→fresh 远端核对→复核/落盘，避免整份本机 iCloud 预扫。但 runSavedQueue 外层仍先完成原生扫描/候选准备及保存，再进入 prepareContinuity，所以两段仍有串行等待。这次没有宣称已实现两段完全并行；后续应优先将已保存队列的只读远端核查提前，同时保留源版本、完整分区、账号代际及原片上传许可门禁。

## 最终验证结果与真实交付边界

- 最终普通设备包 UUID `141F37B9-14F0-3E5B-868A-05554966A642`，严格深度签名校验通过，iPad devicectl 安装成功。启动因 Locked 被拒绝（CoreDevice 10002 / FBSOpenApplicationErrorDomain 7），不能宣称已做本次真机界面/切网验收。
- iPhone 曾成功安装并启动 9977FB46 队列包；追加 Wi-Fi 包安装被 CoreDevice 4016 拒绝，设备列表显示 unavailable。手机当前不应被描述为已有 Wi-Fi 入口。
- iPad 真机 XCTest 启动同样被锁屏阻止，因此停止等待，使用独立 Backup QA 模拟器完成定向回归：**145 项方法全部通过，展开参数 318 次，0 失败、0 跳过**。结果 `outputs/simulator-upload-wifi-final-tests.xcresult` 与对应 summary JSON。
- 首轮 143 通过、2 个旧后台方法失败：旧合成服务缺现有同步流/ACK 路由、JSONL MIME 与 fresh 原片 checksum/isOffline 字段。确认这些核查在 HEAD 已存在后，仅补齐隔离 HTTP 夹具，不放宽任何完成、取消、回执或权限断言；最终原两项也通过。
- 验证覆盖：原子 claim 唯一性/并发上限，活动与失败隔离，持久排序及竞态拒绝，真实 uploader 的蜂窝禁用请求标志，失去 Wi-Fi 后原任务暂停与恢复，旧设置 JSON 兼容，原生/旧系统后台入口，原片与 Live/RAW 完整性、账号/代际保护。
- 模拟器最初完整目标受低磁盘及无关测试优化编译影响，改为临时定向编译 30 个测试/夹具文件；应用仍 `-O`，测试 `-Onone`。测试结果不代表全量测试。工程配置已逐字恢复，git diff 确认 project.pbxproj 无改动。测试模拟器已关闭。
- 19 个相关 Swift 文件格式检查、en/zh-Hans 字符串 plutil、git diff --check 均通过。全局独立编译脚本仍失败，其显式 swiftc 输入缺 MediaAccountScope、LocalMediaSavePermit 及新增传输类型等依赖；完整 iOS 设备/模拟器工程构建通过，不能把这写成全局检查通过。
- 未实测：真机真实 Wi-Fi→蜂窝无线切换、手指拖动、iOS 自主授予后台时间；本机全库检查与服务器匹配的外层等待仍未解耦。

## 构建空间与回退归档

未删除任何设备照片、同步账本、源代码或活跃编译缓存。删除的是已被替代的实验 app 与无法启动的物理测试宿主，哈希记录保留。旧 FE、9977 队列、缓存预算、A7 handoff、早期基线包为释放构建空间改存 `.app.tar.gz`，对原始文件逐一核对 SHA256 后才移除解压目录；归档及校验清单位于 outputs 下的 upload-wifi-*-archive-verification.json。可用 `tar -xzf <package>.app.tar.gz` 恢复。新 141F 普通包仍保留解压目录。回退包不认识新增 Wi-Fi 策略，不能依赖旧版继续执行该网络限制。
