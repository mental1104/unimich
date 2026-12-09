# 人脸识别两个业务处理器（2026-12-08）

`FacialRecognitionQueueAll`、`FacialRecognition` 已有原生 Go 主体、pgx/sqlc 向量/人物存储、900 锁及真实 BullMQ 生产者。33 个场景分别执行一次冻结 TypeScript 原方法和一次 Go 方法，每端 33 次、合计 66 次；独立 Node 回读分组、人物、归属、lastRun 和队列选项，全部通过。另三组真实 900 锁生命周期检查通过。完整消费者和角色尚未接管。

机器记录见 [facial-recognition-20261208.json](facial-recognition-20261208.json)，复现入口为 `node server/test/compatibility/run-worker-facial-recognition.mjs`，可通过 `GO` 指定工具链。

## 保留的原行为

两个任务都先取得本地串行门及原 PostgreSQL 900 会话锁，再按批量刷新/单脸缓存语义读配置。池至少需要两个连接；锁与业务查询分开，锁状态不明时物理关闭连接，取消和独立超时解锁不把带锁连接放回池。

批量任务只等待 thumbnailGeneration、faceDetection 的 active 归零，保留原一秒轮询；不会因 waiting 或 delayed 积压而无限等待。nightly 比较原 lastRun 与 PostgreSQL `MAX(facesRecognizedAt)::text` 的字符串，不改成时间解析比较。原 ISO 字符串与 PG 空格日期在同一天的字典序差异也保留并有场景对照。

非 force 遇识别 waiting 任务时跳过。force 只解关联指定 cluster 或全局的 ML 脸，复用已迁移的 PersonCleanup，再并行维护 asset_face/person。VACUUM 失败只警告，REINDEX CONCURRENTLY 错误传播。VectorChord 执行真实 face_index prewarm，vector 跳过该操作。

正常批次只选未归属 ML 脸；force 且无 cluster 时保留全部来源，force 带 cluster 才限定 ML 来源。流保留原 face deletedAt/isVisible 条件，不额外按资产删除或可见性过滤。每 1000 项生产 deferred:false 的原识别任务，最后才独立提交 lastRun；批次或状态失败不撤回已经成功的其他入队。识别阶段不新增原来没有的资产阶段账本。

单脸保留原来源、向量、已有归属和关联用户检查；搜索在独立事务设置实时 face probes，按同 cluster 用户、未删除资产、人物所有 owner 版本的出生日期约束搜索，先距离 LIMIT 再阈值筛选，不额外过滤隐藏/已删除候选脸。非核心只 defer 一次；第二次仍无人物时 skipped，不自我循环入队。

归属优先采用首次搜索中的人物组，再查已有组回退；仅核心脸可新建数据库默认 ID 的组。当前 owner 没有该组人物版本时，先独立创建人物，再以 priority=1 派发缩略图，最后单独归属当前脸。缩略图、人物创建或赋值失败保留原部分提交。业务未使用的 sharing 返回对象只投影为存在性，数据库外键/默认值仍由原 schema 维护。

## 已验证范围

| 场景 | 证据 |
| --- | --- |
| 入口 | 停用、缺脸、已删除脸、缺关联用户、人工来源、缺向量、已有归属、仅匹配自身 |
| 搜索和归属 | 核心新组、已有组、共享 owner 版本、第二次回退、隐藏/已删除候选脸仍可参与、已删除资产排除、出生日期版本约束 |
| 非核心 | archive 首次 defer、deferred 无组终止、deferred 匹配成功，不新增无限任务 |
| 错误和部分提交 | 非整数 minFaces、人物 INSERT 失败、缩略图生产边界失败、归属 UPDATE 失败，保留已提交组/人物/队列 |
| 批量 | 缺省、nightly 字符串跳过、waiting 跳过、force 全局/cluster、真实上游 Worker active 等待、实际 prewarm 缺索引错误、1001 项/第二批失败、lastRun 写入失败 |
| 会话锁 | 真实 900 等待后取消、两连接池本地串行不死锁、只终止本轮持锁后端后回收并重新取得锁 |

使用 PostgreSQL 17.11、vector 0.8.1、VectorChord 0.4.3、真实 512 维合成向量及冻结 r318 原服务/仓库。实际索引已建立并执行 prewarm，probes=3；未断言搜索采用 ANN 执行计划，未验收生产规模召回率或性能。

PG 为 network=none，Node/Valkey 只共享 loopback，无宿主端口、生产凭据或图库挂载。全部资产、人物、向量和数据库新组 ID 都是合成夹具，不运行实际模型，不访问原片。专属容器和匿名卷清理已核验。Go 测试程序编译、相关脚本语法和格式检查通过。

## 剩余条件

完整消费事件、角色配置/启动/恢复、生产 schema 与审计触发器、上游持续失联后的恢复、实际人物清理文件路径和规模性能尚未验收。Go 维护操作会等待在途并行 SQL 结束后返回错误，与原 Promise.all 的首次拒绝时机不同，不据终态对照声称失败瞬间时序相同。

基线 dev `697fd0e9c`、官方 v3.4.2，无上游同步；无生产操作、部署、API/迁移/安装身份变化、CI 修改或 Git 提交。撤回本批新增识别文件及生成查询即可，不涉及生产数据回退。TypeScript 和现有目录继续保留。
