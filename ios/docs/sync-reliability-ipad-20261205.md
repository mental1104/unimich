# iPad 最新照片同步恢复验证（2026-12-05）

来源为 `codex/fix-ios-pinch-performance`，基于 `3fa98baac`。用户指定仅用 iPad，后续不再操作 iPhone。本轮保留之前性能修改，不触及服务端、官方客户端或 API，不清库/重置队列，不修改生产照片，不强制全量重扫。

## 最新照片到达检查

通过 NAS 只读事务确认当前账号今天存在新增照片，随后在 iPad 使用当前账号的 fresh 默认时间线读取，核对精确的 12 项私人样本。样本身份与目录副本仅保存在工作区 `outputs/`，不提交。

旧包实际 fresh 最新月为 76/76，最新样本 32 项和精确样本 12 项在当前 Photos 页均为零；当前页 83,788 项。运行凭据与启动时间一致，最终报告 `cohortPageOrGridImagesIncomplete`，不是旧缩放报告。此证据说明最新月份尚未进入当前页面，不能把问题仅归为缩略图加载。

暂停 iPad App 后，通过官方 CoreDevice 复制索引和 WAL。副本 `PRAGMA quick_check` 返回 `ok`；accepted generation 为 40，未暂停，仍有历史游标；持久伙伴策略凭据为 41，双方不同。过程中先复制的运行中副本一致性检查失败，已排除并删除，不据此推断设备数据库损坏。

## 原因和最小修复

既有同步器在 SQL accept 前先原子写策略凭据；如果这两步之间取消/退出，凭据指向未接受代际。重启正确地拒绝凭此复用旧行，并 fresh 重核已接受月份；但原来的短月份恢复只允许“证书匹配”或“完全无证书”。存在同策略但代际不符的凭据时，历史半桶导致整个批次失败，连完整的最新月也不能发布。

现在同一已知策略、凭据不匹配代际时，允许使用已有“仅 fresh 返回行”的恢复路径。仍须先退休旧元数据读取并 fresh 核对全部已接受月份；不以错代际凭据授权保留遗漏旧行。恢复结果持久标记未完成月份，不能报整库完成。未知/改变策略、日期校正、完整核验、重复身份、错月、账号/端点退休和策略 bookend 约束不放宽。

另修正完整核验的读取来源：存在伙伴策略时明确使用管理 fresh reader，不能使用普通持久 GET 的旧完整响应。普通增量与历史接续的缓存策略不变。

新增真实 SQLite 回归构造 accept 前中断凭据，随后让历史月缺行而最新月到达新照片：新照片应进入新 accepted 代际；未经当前凭据证明的旧遗漏行不得复用，短月凭据必须绑定新代际，完全核验依然拒绝半桶。

## 定向回归

Xcode 27.2、iPadOS 27.3、Debug -O arm64/jobs 1。旧冻结宿主 UUID `7D995633-0A11-3E8E-A785-2E9A1D26EE3D` 与修复宿主 `6ABAB822-B863-34C1-83D8-2EC0C02DCE06` 使用同一新测试插件，真实设备运行三套索引测试：旧包 71 项中 68 通过、3 失败；修复包 69 通过、2 失败，零跳过。新增 `interruptedSamePolicyCheckpointRecoversArrivalsWithAShortHistoricalMonth()` 在旧包抛 incompleteMonths，修复包通过，包括最后的完整核验严格拒绝断言。

剩余失败两边一致：`LibraryIndexSynchronizationTests.indexFailurePublishesCopyableDiagnosticsWithoutCredentials`（预期 0/0，实际诊断 1/1），以及 `PartnerTimelineIndexTests.shortSameMonthPublishesArrivalsAndRetainsItsIncompleteCheckpoint` 的 certified/overfull 参数（普通合成缓存仍返回旧的同计数成员）。未改断言，不报全绿。私人结果为 `outputs/ipad-sync-recovery-{before,after}-v2-tests.xcresult`。首次仅方法过滤漏掉括号导致零执行，明确排除；后续使用整套测试真实执行。

SwiftFormat 与 diff-check 通过；全局独立契约再次运行仍在既有依赖清单缺失处失败（MediaAccountScope/LocalMediaSavePermit 等），未绕过。无新生产数据写入或持久格式变更。

## 真机显示闭环

第一版恢复包到达探针早于服务器路由就绪，报告 TimelineReadError、未获得月份；这次不能算同步验收。已让 DEBUG 到达检查等待 connected 后再消费启动机会，并在路由变化时重新评估；不改变普通产品的连接/同步或备份行为。

最终包 UUID `834C26CF-60D6-398F-A63E-B6D0EA75EE7C` 已签名构建、严格签名验证、iPad 原位安装并启动。最终宿主重跑同三套测试仍为 69/71 通过，失败集合不变、无跳过。

真实到达检查首次通过：服务端最新月 76/76，最新样本 32/32 在当前 Photos 页，精确样本 12/12 进入当前页且实际 UIImageView 解码交付 12/12，原片读取零次。当前页当时为首窗 596 项；不能把它当作整库数量或性能测量。

停止 App 后再次复制索引/WAL，quick_check=ok，accepted generation 已从 40 推进到 42，凭据也为 42；accepted 记录 90,045 项，12 项样本全部实际存入 accepted，最新月 76 项。历史游标推进至 2025-08，预期全库 157,311；2026-01/04/05 仍明确为不完整月份，last_error 仍诚实报告核验未完成。没有强制全量重扫或把短月改为成功。

保留缓存的进程重启后再次通过：当前 Photos 页 90,045 项，最新样本 32/32、精确样本 12/12 均在当前页，12/12 实际解码，原片读取零次。已恢复 iPad 零参数普通启动。保留旧冻结包可原位回退，不卸载或删除个人数据。

性能仍是未完成事项：用户最新反馈连续滚动后长期缺图。程序到达检查只用于同步正确性，不是触摸性能或全媒体验收。
