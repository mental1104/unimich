# 重复检测业务与原 1000 锁（2026-12-08）

`AssetDetectDuplicatesQueueAll` 和 `AssetDetectDuplicates` 已有原生 Go 应用、pgx/sqlc、向量查询及 BullMQ 生产者。42 个场景、84 次原方法/Go 执行通过，独立 Node 逐场景核验分组、阶段、账本和队列，三组真实锁生命周期检查通过。累计业务主体为 **23/68（33.8%）**，完整重复检测消费队列与运行角色尚未接管。

机器记录见 [duplicate-detection-20261208.json](duplicate-detection-20261208.json)。向量与全部资产均为隔离库合成数据，没有读取真实照片或 embedding。

## 两个处理器的行为

批量任务强制刷新完整配置，ML、CLIP、重复检测三个开关都启用才继续。候选保留原未删除、archive/timeline 和 smart_search 连接；非 force 还要求存在未检测的 asset_job_status。这里没有排除 stack，其他用户的候选也不被额外过滤。

每 1000 项先提交 duplicate-detection 阶段账本，保留尝试次数、递增旧代次，再实际 addBulk。每个检测任务三次尝试、5000ms 指数退避，保留默认完成移除且不按资产 id 去重。生产失败后逐资产尽力标记 failed，已成功的其他批次保留；不把失败标记改成单条全批 UPDATE。Go 逐个标记的时序与原 Promise.allSettled 不同，终态比较不证明失败瞬间顺序一致。

单资产任务先取得进程内串行门和原 1000 会话锁，再读取缓存配置；停用也不能绕过锁边界。缺少资产或向量返回 failed，stack/hidden/locked 返回 skipped。显式任务不额外排除软删除资产。

搜索在独立事务中设置当前 CLIP probes。probes 由注入函数读取，未把构造时默认值固定为 1；完整角色的索引初始化仍需提供该状态。查询保留同 owner、同类型、可见、未删除、未 stack、排除自身，按数据库余弦距离取前 64，再使用包含边界的阈值筛选。Go 不重算距离、不增添 ID 排序。

分组优先沿用当前资产的 duplicateId，否则采用首个已有候选组，最后才生成 UUID。合并保持原 source 组全成员和指定资产 UPDATE 范围，包括未被搜索选中的隐藏、删除或其他 owner 的同组成员。检测时间只写 assetIdsToUpdate，不扩大为整个合并组。没有邻近项时清除当前旧组；分组合并与状态 upsert 独立提交，后者失败不回滚先前合并。

清除旧组直接更新原字段及同值 id，不装配服务没有使用的 EXIF/faces/edits 返回对象。本批对照仍调用完整原 AssetRepository.update，给原返回装配提供空关系，未以 SQL 桩替换原方法。

## 验证范围

使用固定 PostgreSQL 17.11、vector 0.8.1、VectorChord 0.4.3 和冻结 r318 原服务/仓库。每个场景执行两次，比较状态、数据库错误 message、配置实际读取次数、锁/搜索/合并/标记/批次顺序、分组和时间状态、账本代次/尝试及实际作业选项。queuedAt 和 duplicatesDetectedAt 比较原毫秒时刻，其他阶段时间验证保留/清除；未声称任意驱动错误包装文本一致。

| 场景组 | 已验证内容 |
| --- | --- |
| 开关与配置 | 三开关停用、缓存 true、强制刷新 false、两次执行间配置变化、实际配置读失败 |
| 单资产范围 | 缺失、stack、hidden/locked/archive、显式软删除、缺少向量和零向量 |
| 搜索与合并 | owner/type/状态筛选、阈值边界、64 项上限、新组/原组/候选组/多组/同组、无候选清组、probes=3 |
| 真实错误 | 向量维数不一致、实际 UPDATE/upsert 触发器失败，以及合并后状态失败的部分提交 |
| 批量 | force 形态、缺少状态行、1000/1001/2001 项、第二批明确的生产边界失败及真实阶段账本 |
| 会话锁 | 实际等待 1000 后取消、两连接池本地串行不死锁、仅终止本轮持锁后端后回收并重新取锁 |

建立了一份真实 VectorChord 索引并比较其存在时的业务终态，但没有断言参考查询和 Go 查询都采用 ANN 执行计划。生产模型维数、索引规模/召回率/性能、动态重建和完整索引启动流程尚未验收。

测试保留扩展 OID，只重建本轮合成关系。最初反复删 schema 导致 Node 驱动缓存过期 vector 类型的假差异已经修正，未把该错误当作原业务行为或 Go 优化结果。

Go vet/test/build、sqlc、脚本语法、任务清单和 130 条原迁移保留检查通过，专属容器及匿名卷清理已核验。复用了 sidecar 的 JSON truthy 规则并归入 worker_payload.go；其 28 场景/56 次实际 SQL/文件/队列对照已复测通过。

复现入口为 `node server/test/compatibility/run-worker-duplicates.mjs`，可用 GO 指定工具链。专属 PG 使用 network=none，Node/Valkey 仅共享其 loopback，无宿主端口、生产凭据或图库挂载。

## 剩余条件与回退

本批是业务、实际生产者和会话锁验收，不代表完整 JobService 账本/指标/重试消费组合、配置及索引启动/关闭、恢复、完整生产 schema 或客户端通过。运行入口继续只允许 RAW。此存储至少需要两个连接；完整角色叠加版本/租约/历史/清理/重复锁同时持有时，还需按实际启动与并发顺序重新预算池，不能直接沿用两连接测试配置。

基线为 dev 697fd0e9c、官方 v3.4.2，无上游同步。无生产图库操作、部署、API/迁移/安装身份变化、删除 TypeScript、目录提升、CI 修改、提交或推送。撤回新增重复检测 Go/SQL/测试，并恢复 sidecar 的原本地 truthy helper 即可，无生产数据回退。
