# 人脸检测两个业务处理器（2026-12-08）

`AssetDetectFacesQueueAll`、`AssetDetectFaces` 已有原生 Go 应用、pgx/sqlc、检测/识别/后台队列生产者及图片 ML 协议适配器。25 个场景分别调用一次冻结 TypeScript 原方法和一次 Go 方法，每端 25 次、合计 50 次；独立 Node 回读真实数据库和队列，并逐项比较实际 multipart 请求，全部通过。完整消费、配置生命周期和真实模型推理尚未验收。

机器记录见 [face-detection-20261208.json](face-detection-20261208.json)，复现入口为 `node server/test/compatibility/run-worker-face-detection.mjs`，可通过 `GO` 指定工具链。

## 原行为与实现

批量任务刷新配置，ML/人脸开关均启用才继续。原 `force === false` 才筛选未识别状态，缺省、null 和其他假值不能替换成 false；force 缺省时另排入 PersonCleanup。truthy force 先全删 machine-learning 来源脸、复用已迁移的 PersonCleanup，再并行对三表 VACUUM/REINDEX CONCURRENTLY。VACUUM 错误只警告并继续 reindex，与原仓库一致；Go 等待全部在途操作退出后才返回错误。

候选保留原未删除、非 hidden、存在状态/预览条件和 fileCreatedAt 降序。每 1000 项先提交 face-detection 阶段账本，再批量生产三次尝试、5000ms 指数退避任务；保留旧 attempts、递增 generation。生产失败尽力逐项标记本批 failed，不回滚先前批次；瞬间并发失败标记顺序不保证与 Promise.allSettled 相同。

单资产查询保留 EXIF 内连接、全部旧脸和编辑预览优先；没有资产/EXIF/预览返回 failed，hidden 返回 skipped，显式 locked/软删除不额外排除。查询只投影原业务实际使用的 EXIF 存在性，不装配未使用的 EXIF 返回对象。

模型请求复用已验证的图片 helper，发送原 facial-recognition 的 detection/recognition 配置。IoU 使用原尺寸归一化和严格大于 0.5，匹配时优先人工/EXIF 脸。原 ML 首次匹配仅从待删集合移除，并不新增 embedding；第二次重复匹配或非 ML 匹配才插入 embedding。没有匹配才生成 UUID 和新脸。

新增脸、删除旧 ML 脸和插入 face_search 保留在单个 CTE 语句内，新增时删除依赖 added，不改成向量 upsert，也不绕过外键和原资产状态触发器。刷新后，新脸及当前资产仍未归属的已匹配 ML 脸继续派发识别；有新脸时额外投递原带去重键的 FacialRecognitionQueueAll(force:false)。最后独立提交 facesRecognizedAt，入队/标记失败不回滚已提交的脸。

## 实际验证与限制

| 场景 | 已核验证据 |
| --- | --- |
| 选择与可见性 | 新脸、编辑预览、hidden、locked、显式软删除、缺资产/EXIF/预览、停用 |
| 脸匹配 | 旧 ML 保留、已有归属不重复派发、人工匹配/优先、未检出 ML 删除、IoU 恰好 0.5 不匹配 |
| 原子错误 | 重复匹配导致实际 face_search 主键冲突、512 维向量不匹配、SQL 状态触发器失败；核对脸/embedding 的部分提交或回滚 |
| 批量与阶段 | force 缺省/false/null/true、原降序、真实强制清理与三表维护、1001 项、第二批生产边界错误及阶段终态 |
| 实际协议 | 原方法/Go 的 entries、合成图片字节、MIME、blob 文件名；HTTP 503 的失败行为；识别任务 opts 和全库去重参数 |

隔离库使用真实 PostgreSQL 17.11、vector 0.8.1、VectorChord 0.4.3、512 维合成向量和 Valkey；模型服务为 loopback HTTP 合成响应端点，不代表实际模型推理。脸插入使用原 asset_face_set_asset_state 函数的 SELECT FOR SHARE 逻辑，验证 owner/visibility 填充。完整生产 schema、审计触发器及真实客户端尚未验收。

PG network=none，Node/Valkey 仅共享 loopback，无宿主端口、生产凭据或图库挂载。合成图片位于专属容器 /tmp，容器及匿名卷清理已核验。脚本语法、相关包编译与格式检查通过。

基线 dev `697fd0e9c`、官方 v3.4.2，无上游同步。仍需接入完整消费/事件/配置角色，验证识别队列失败后的真实消费重试、进程恢复、任意异常 ML 响应、完整人物清理文件路径及大规模资源占用。本批未启用生产角色，无 API/迁移/安装身份变化、部署、Git 提交、CI 修改、TypeScript 删除或目录提升；撤回本批新增文件及生成查询即可。
