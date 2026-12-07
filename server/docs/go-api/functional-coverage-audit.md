# Go API 功能与验收总账（2026-12-07）

> r311补充：AUTH-01和AUTH-02已按原矩阵业务要求逐项核对通过；[场景验收表](scenario-acceptance.json)记录需求与证据映射。2/79是本次逐项评审进度，不是总体完成率。下文r301统计保留为历史快照。

> r302后续：此前22个缺失同步分支已补入，并通过已列非空/更新/删除/回填/分页场景的81份完整JSONL对照。详见[同步验收记录](sync-completion-r302.md)。下文r301数值及源码缺口是当时快照；当前完整变体及旧备份兼容仍未验收完成。

当前没有经过逐项审查的总体完成百分比。路由注册、正常响应状态覆盖、基础回归和完整功能验收分开记录；不能用其中一项的百分比替代总体进度。

本轮只读回查14个所属隔离状态目录，读取1449份运行摘要，接受646份原生Go候选运行的HTTP证据。统计器读取120429条记录，其中95181条可匹配范围内接口。当前API镜像为`sha256:5d3d69664e8522dc186f049aeeba5afd908c35c97f906f783163dce1da7a5974`。没有发起新业务请求、修改数据库或重建容器。

## 统计口径

| 指标 | 数值 | 可以说明什么 |
| --- | --- | --- |
| 普通接口登记 | 399/399 | method/path已注册，不证明内部所有分支完成 |
| 当前镜像已观察到声明的2xx状态 | 140/399，35.1% | 本镜像有可匹配的正常状态证据，不等于完整成功闭环 |
| 历史及当前候选镜像已观察到声明的2xx状态 | 387/399，97.0% | 历史上有正常状态证据，不自动算作当前镜像验收 |
| 当前仅有非2xx或门禁状态记录 | 259/399 | 尚需核对正向证据，不代表259个接口都未实现 |
| 基础回归 | 809/809 | 固定基础断言通过，不能证明全部场景或实体分支 |
| 完整功能及场景验收 | 未建立可计算的完成分子 | 不发布总体完成率 |

范围为399个普通合同、79个业务场景；另有11个维护模式合同和9项共用门禁，不能被普通接口状态覆盖率替代。新增AI的FORK-04/FORK-05继续按既有约定暂缓。全量原始证据索引保留在仓库外，仓库中的[functional-coverage.json](functional-coverage.json)保存399个接口的状态计数、可回查样例、已知缺口及待评审variant。

## 已确认的实质缺口

| 缺口 | 当前源码事实 | 下一步 |
| --- | --- | --- |
| JSONL增量同步 | 31个请求类型中，9个分支有处理，其中包含4个明确弃用拒绝；其余22个进入未实现错误 | 迁移原查询、删除审计、回填、ACK及完整JSONL对照 |
| 旧SQLite备份状态导入 | 有旧文件且PostgreSQL模块配置为空时，保留文件并明确拒绝初始化 | 迁移原导入规则，验证安装身份和恢复资料不变 |
| 旧数据库恢复/待执行迁移 | 只接受当前完整迁移账本；旧集群导出及待执行原生迁移明确拒绝 | 在独立库验证原恢复链路及真实回滚，再补实现 |

这不是穷尽后的缺口清单。新增总账明确保留`knownGapInventoryExhaustive=false`，其余功能分支需继续源码和实际协议复核，不能从某次2xx推断全部完成。

22个缺失同步类型：PartnersV1、StacksV1、PartnerAssetsV2、PartnerStacksV1、AlbumAssetsV2、AlbumsV1、AlbumsV2、AlbumUsersV1、AlbumToAssetsV1、AlbumAssetExifsV1、AssetOcrV1、PartnerAssetExifsV1、MemoriesV1、MemoriesV2、MemoryToAssetsV1、MemoryToAssetsV2、PeopleV1、AssetFacesV2、AssetFacesV3、UserMetadataV1、AssetMetadataV1、AssetEditsV1。

## 不应误判为缺失的记录

统计器不补猜缺失的HTTP method/path。一些头像下载、头像上传、智能搜索和恢复专项已有独立证据，但其记录格式不能直接匹配本工具，因此不进入对应的状态分子。后续可以补充有源码依据的证据映射，不能为提高百分比直接推断。

原版`server/src/utils/config.ts`无条件关闭Passkey。注册/认证的4个入口返回400、WebAuthn well-known返回404，是当前参照的禁用行为；不能为了得到2xx而擅自启用功能。OAuth移动跳转的原控制器明确返回307，而冻结OpenAPI只声明200；该正常跳转也不会进入此处的“已声明2xx”分子。

历史及当前候选中，有12个接口没有可匹配的已声明2xx记录：上述5个Passkey相关入口、OAuth移动跳转、头像读/写、两个智能搜索入口、会话锁定和备份start-restore。这是证据格式与覆盖待核对项，不是12个已确认未实现的接口。

## 使用与维护

在仓库根目录执行`node server/test/compatibility/audit-functional-http-coverage.mjs <隔离证据根目录的绝对路径> <输出JSON的绝对路径>`。工具只接受所属状态目录和原生候选镜像历史，跳过失败或无法解析的运行，不执行证据中的文本。维护模式按原矩阵独立核验；本工具不将HEAD推断成GET，也不将错误状态记为正常返回。

每个接口的variant仍需要核对响应正文、头、权限、重试和真实回读或产物。目前全部标记为`not_reviewed_by_this_status_audit`，没有把自动统计当成人工审查通过。后续补同步实现时，以22个类型的实际JSONL、检查点和回填对照关闭具体缺口，再逐项更新验收状态。

本轮原始审计位于`/volume2/workflow/code/scratch/immich-go-api-execution-20261203/functional-ledger-r301/audit-final.json`，未提交、推送、合并或部署生产。
