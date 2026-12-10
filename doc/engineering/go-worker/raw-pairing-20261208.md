# RAW 自动叠放原生业务链路（2026-12-08）

原 `AssetStackNikonPair` 任务及 `nikonPairing` 队列名称保持原值。应用处理器、PostgreSQL 事务归组及 Redis 用户通知发布已用 Go 实现，首个处理器通过真实队列业务链路；生产 worker 角色与真实生命周期监听器尚未装配，不能声称完整 worker 已替换。

## 数据层与原方法对照

冻结原 worker 的实际 `StackRepository.autoStackRawPair` 与 Go 在独占 PostgreSQL 上分别重放 **35 组**固定合成关系，回读所有资产/叠放关系、变化 ID 和重复调用结果。夹具包含同名大小写、相机/时间、JS 日期毫秒精度、各库与所有者隔离、外部标识、可见性、回收站、编辑上传排除、已有叠放追加/合并、重复与并发触发。原结果及镜像/源码摘要见[机器证据](raw-pairing-20261208.json)。

事务内写入失败及等待用户 advisory 锁时取消的额外检查通过：没有留下半建叠放或改变资产引用。本批使用最小关系表，没有运行完整生产 FK/触发器/迁移，因此不能替代完整生产 schema 的后续验收。

实现保留原 `.nef/.dng/.jpg/.jpeg/.heic/.heif` 范围，不把相机/时间匹配改成新的拍摄分组算法。同用户锁、已有目标选择、源组全部成员移动与仅向空 stackId 候选追加的行为均沿用；没有新增跨用户合并或操作媒体文件。

## ICU 与封面选择

复用已存在的 ICU 78.3 原生工具，新增 `sort` 模式返回稳定下标；同名大小写与封面排序不依赖不同版本的 Go Unicode 近似实现。冻结 Node 默认为 en-US/variant、numeric=false，**34 个**大小写、数字、中文、emoji、组合字符及空白样例与原输出一致。

新工件同时通过原有 **30 个查询计划、280 对区域名称、37 个小写参考**，没有改写原搜索规则。CMake 在现有严格告警配置下构建成功；本机未安装 clang-format/clang-tidy，未宣称执行这些检查。既有 ICU 版权及来源资料保留。当前候选工件是本机测试产物，后续 worker 打包必须带支持 sort 的同版工具，不能用旧工件冒充。

## 真实队列与通知

独立 Node 客户端调用原 `AssetJobRepository.queueAssetTasks` 并使用 BullMQ 6.4 向原队列生产任务，保留 assetId 作为 jobId、单次尝试及完成移除。Go 原生消费者执行统一控制层、真实阶段账本与 RAW 处理器，并通过 Redis 发布原用户房间通知。

首次完成后，Node 确认原任务已移除再按同一 ID 产生第二代任务。最终独立核验：

| 对象 | 结果 |
| --- | --- |
| 两份合成资产 | 进入同一叠放，JPEG/HEIC 封面规则与原实现一致 |
| 原任务阶段账本 | completed、attempts=2、generation=2 |
| 任务移除 | 两代任务均按原完成移除策略消失 |
| Redis 客户端通知 | 仅一次 `on_asset_stack_update`，无参数，仅原用户房间 |
| 重复任务 | 成功但无额外组变更或重复通知 |

任务开始/成功/完成监听器是测试记录器；该测试没有证明生产遥测、错误通知或其他全局钩子已装配。Redis 报文由 Node 原 adapter 依赖解码，尚未进行真实 Socket.IO 客户端或手机验收。原发布路径的 Redis 断线和通知丢失恢复仍需专项验证。

## 复现与边界

在已有本地镜像及工具工件的环境运行 `node server/test/compatibility/run-worker-raw-pairing.mjs`，可用 `GO` 指定 Go 工具链。固定镜像 ID、C++ 源码和各测试摘要记录于机器证据。ICU 工具仍使用仓库 `server/go-api/tools/search-unicode/` 的源码/CMake/Dockerfile，本轮复用了本机已冻结的 ICU builder 缓存，未重新下载或替换 ICU。

PostgreSQL 使用 network=none，客户端及 Valkey 共享其私有 loopback；无宿主端口、生产配置或媒体挂载，数据在 tmpfs。工具和业务均在本轮随机名称/所有权标签容器中验证，退出后逐项核验删除容器及匿名卷。

当前通过隔离业务链路的处理器为 1 个；完整替换验收仍为 **0/68 装饰器任务，另有 3 个自定义队列待迁**。后续继续迁移实际监听器、入口与其他处理器，满足退出条件后再提升 Go Module 至 `server/`。本轮未部署、移动模块或删除 TypeScript 后端。
