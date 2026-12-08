# 首屏相册过渡、默认密度与最新照片优先（2026-12-05）

在 codex/fix-ios-pinch-performance（基于 3fa98baac）保留此前全部同步、展示只读 WAL、连续密度与紧凑排布修复。仅使用 iPad；手机逻辑以单测验证，本轮未操作 iPhone。无提交/推送/合入、NAS 部署或服务端 API/SDK/mobile 改动；数据库格式与备份权限门禁不变。

## 首屏过渡

RootView 的开场覆盖层改为轻量相册图标，由 UIKit/Core Animation 驱动旋转和透明度；没有每帧 SwiftUI TimelineView/Canvas 工作。遮罩沿用既有首屏加载状态，在首屏就绪后淡出，没有增加固定停留时间，也不等待历史目录、缩略图或整库同步完成。退出时保留 presentation pose，避免淡出前跳回初始角度。减少动态效果时静态显示；后台或离开窗口停止动画；遮罩在准备阶段拦截点击，退场时恢复交互。

截图验收使用独立 opt-in DEBUG 参数 remmich-startup-animation-capture，正常启动不截图。该参数会额外绘制两帧，不能把此轮混作性能基准。A98AD79A 新 run 的 350 ms 计划采样尚未进入动画，850 ms 计划采样记录两个 CA 动画 key、animating=true、presentation M12=-0.051；已实际查看截图，屏幕中部为相册图标与覆盖背景。计划延迟不是精确帧时间，也不把截图或 CA 元数据等同物理触摸、视频流畅度验收。

## 默认密度与近期工作顺序

新默认逻辑档位 photo5：手机 5 列、iPad 全屏横竖屏均 10 列，窄于 600 点的 iPad 分屏使用手机梯度。iPad 梯度为宽窗口 2/5/10/15/22/36，普通平板窗口 1/4/10/12/18/30。手机 1/3/5/10/15/30 不变，连续照片、零间距与左上日期范围保留。

偏好从 Timeline.photoDensity.v1 升级到 v2：缺失、无效或旧默认三列升级到 photo5，其他旧明确档位保留；v2 的用户缩放选择始终优先。仅变更本地密度偏好键，不清理账号、索引、队列或缓存。程序密度验收结束也恢复新的默认档位，不再留下旧三列。

当前可见项始终第一；完成后依次准备最近 48 张和较旧邻近窗口，合计预算仍最多 144 个推测描述符、两条推测消费者，主引擎 6 并发/512 容量保持。当前视口不动时，新到达照片也能触发新近期集合发布。近期集合由已排序目录末尾反向取 48 项，未在滚动主线程排序整库。

预热任务降低为 utility，仍由可见需求暂停/恢复。显式缓存任务在自己的 actor 上按 max(capturedAt, uploadedAt) 从新到旧排序：新上传的旧照片也能先于历史缓存工作；原来的两工作者、资源条件、缓存设置、持久回执与取消校验保留。历史预热遵循现有视口窗口与缓存容量渐进处理，重解码、文件工作和全量排序在原工作执行器进行，主线程只提交界面与有界调度状态。同步继续先原子发布最新批次，再追补历史，不把历史准备作为首屏显示条件。

## 验证与交付

第一完整测试宿主 883B7B43、最终宿主 52FE8AF0 均实机执行 124 项、8 suites：122 通过、两个既有失败方法共五条断言保持。新增默认手机/平板与 v1/v2 迁移、最近 48 项位于历史窗口之前、新上传旧照片的缓存排序均通过；现有后台缓存取消/存储统计和来源租约/WAL 隔离回归一同执行。

失败仍是 indexFailurePublishesCopyableDiagnosticsWithoutCredentials 的固定 Progress 文本，以及 speculativeKnownPhotosRequestsCannotOccupyVisibleCloudLoadingSlots 的四条旧断言；不跳过或放宽。最终包只比插件编译时增加了动画退场 pose 保留/独立视觉采样、近期集合变化触发发布、验收密度计数的私有函数体；无类存储布局或生产接口变更，保留插件哈希并在最终宿主重新执行全部 124 项。

最终 52FE8AF0-E002-30BE-AB01-8B91600DF1BC 签名构建、严格签名检查、匹配独立 dSYM 完成；源码/二进制/插件/配置哈希在私人 outputs/recent-first-delivery-provenance.json。15 个直接相关文件格式 lint 通过，全局独立契约仍缺既有 MediaAccountScope、LocalMediaSavePermit、LocalSearchRelation 等显式编译输入，失败保留。

视觉轮实际入口为 baseColumns=5、actualColumns=10，157,288 项目录；四腿最后 80/80、68/68、80/80、70/70，停稳约 1/2/5 秒均补齐。此轮包含截图开销，只作 UI/流程证据。无截图的两轮开场目录分别 596/157,288 项，入口 actualColumns 均为 10；四腿最终分别为 80/80、66/66、70/70、80/80，以及 80/80、68/68、80/80、70/70。另一次要求 205,870 项目录就绪才启动的完整目录复测，四腿最终为 80/80、70/70、80/80、70/70。三轮 12 腿在首次 settling 采样约 1/2/5 秒后均全齐，最长采样全空约 41 ms。两轮开场最大帧间隔仍 109.74/114.53 ms，完整目录最大 53.61 ms；不是消除所有长帧或原生手感验收。约 40 ms 采样间隔也不能排除采样间隙短暂缺图，缓存/后台进度持续变化，不计算跨轮优化百分比。正式报告为私人 outputs/ipad-recent-first-immediate-1.json、immediate-2.json 与 complete.json。六档新梯度在 205,870 项完整目录通过，实际列数 2/5/10/15/22/36，对应首次计划采样已解码/可见为 6/6、25/25、70/70、160/160、346/346、922/922，手动重试均零。日期范围可见，零分组标题，结束恢复 baseColumns=5（iPad 实际 10 列）。计划等待并非精确解码完成耗时，不作冷缓存结论。最终最新到达复核通过：32/32 最新服务端样本在页、指定 12/12 照片在页且实际解码，网格原片读取零次；仅证明抽样开场窗口，不宣称全库同步完成。报告 run 0540C9FC，私人 outputs/ipad-recent-first-arrivals.json。

为继续构建，仅透明压缩旧生成符号并验证字节哈希，移除八个已被保留交付包替代的旧 iPhone 实验 App；没有操作 iPhone，个人数据与构建缓存保留。清单在私人 outputs/album-startup-intermediate-cleanup.json，保留 980AF744 及更早关键基线可原位回退。最终交付包已原位安装 iPad，devicectl 返回 App installed；无测试参数的普通启动返回 Launched application。安装与启动日志分别为私人 outputs/ipad-recent-first-install.log 和 ipad-recent-first-ordinary-launch.log。
