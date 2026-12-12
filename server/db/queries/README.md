# 手写查询输入

sqlc 的查询源放在这里，按真实业务划分文件。查询必须保留既有账号隔离、软删除、分页顺序和同步检查点语义；参数化输入，不拼接用户 SQL。

动态搜索逐条评估，优先有限的参数化查询。确需使用查询构造器时只放在 postgres 适配器中，保留具体输入输出类型及差分证据，不为形式统一制造大量可空条件。

首批 identity.sql 已接入 sqlc 1.31.1，覆盖用户、会话、密钥与 metadata 的真实持久化；sqlc.yaml 固定 UUID、时间和 nullable 类型映射。首次管理员注册使用事务锁，改密与撤销其他会话在一个事务中提交。生成的查询只能经 postgres 适配器访问。

albums.sql 包含成员角色、列表过滤、实际资产统计与地图坐标，以及相册/标签/资产引用事务所需查询。分享访问沿用所有权、相册及伙伴的原有范围；删除相册只删关系，不删除资产。全局封面修复沿用原服务的派生引用规则，仅在隔离环境执行验证。

download.sql 查询真实资源大小、相册/用户选择与运动资源，保留空列表和 selector 优先级及嵌入视频偏好；未改变原 schema 或迁移。ZIP 文件读取仍复用已鉴权原片选择与受根目录约束的文件适配器。

asset_lifecycle.sql 保留 owner/PIN 写权限、trashed/deleted/active 状态和两种恢复计数所需查询。API 只改状态，不直接删除数据库资产或文件；永久清理由原 worker 的既有任务完成。

sync.sql 定义原会话确认和按 UUID v7 上界/位置分页的只读增量查询，每批 256 条。检查点写入/重置由适配器事务控制；不自动确认发送、不清空审计、不执行 DDL。仅支持已实现的本人资产、EXIF、本人/公开资料子集。

asset_update.sql 保留核心/EXIF 编辑的原写入阶段，单项 upsert、批量仅更新既有行，所有资源更新限定 owner。编辑锁追加后由原 SidecarWrite 成功保存再解除；查询不写媒体文件，不执行迁移。

asset_metadata.sql 读取和写入原独立 JSON 键值表。冲突替换完整对象，时间由原触发器维护；删除按原事务逐键执行。上层先检查整批 owner/PIN 权限，查询不替代资源授权。

tags.sql 保存原标签树及祖先闭包，重命名事务递归更新后代路径，关联变更写 EXIF tags 编辑锁后由原 worker 写旁车。访问控制在 Tags 用例完成；查询不作为权限旁路。

stacks.sql 使用原主图合并规则在事务内创建和转移成员，解散由 FK 置空引用。嵌套日期保留 PG JSON 文本，详情加载 tags，创建/搜索不加载；权限在 Stacks 用例检查，无媒体文件操作。

shared_links.sql 保存分享记录及资产引用，并按链接而非 owner 计算匿名媒体范围。mutation/detail/list 保留不同过滤与 EXIF 加载形状，原非事务写入阶段和 slug 约束错误仍保留；认证入口每次查有效链接，禁止回退到 owner 会话。

共享相簿访问使用 SharedAlbumAccess 重新查链接当前关联，并按原 UUID 精确比较，不复用 owner 的普通成员权限。匿名下载用链接范围和下载开关检查，原 userId 时间线 selector 对分享一律拒绝。

server_info.sql 只读原版本历史、system_metadata 和服务器用户用量；原 worker 保持表/迁移所有权。计数和用量沿用不同的隐藏/外部库过滤，保留用户创建顺序。

SaveServerConfig 只 upsert 原 system-config 差异行；与 Redis 通知按原先后顺序执行，不宣称事务覆盖消息发布。

hls.sql 只读原视频/关键帧元数据和有效租约，不创建或修改 worker 的租约表。过期租约过滤沿用源行为；API 向原 worker 发送创建/续期/结束事件，由 worker 写租约和媒体缓存。

activity.sql 保留活动查询与统计的独立过滤规则；创建权限检查成员/开关，删除允许作者或有效 owner。点赞沿用先查后写，既有约束/触发器与媒体级联由原 schema 提供，本目录不执行 DDL。

partners.sql 操作原单向 partner 表，列表/get 过滤软删除用户，update-access 保留仅关系判断；时间线设置由接收者发起。创建/修改后按原非事务阶段加载对端，保留 PG JSON 时间。审计/同步标记由原 schema 触发器维护，无新 DDL。

memories.sql 操作原回忆和成员表，列表按分页后空成员过滤，统计忽略 id/分页且包含空成员；详情保留不同的隐藏人物规则。评级过滤仅控制可见性，不删除成员关系，创建事务与变更后触碰阶段沿用源顺序，后台生成/清理由原 worker 执行。

notifications.sql 保留原 get 的 deletedAt IS NOT NULL、单条更新排除软删除和批量更新包含软删除差异。应用在整批授权后写入，缺失 readAt 仍返回原空更新失败；审计与清理生命周期不在此查询层重写。

search_presets.sql 按原账号范围读写规则/目录，目录与旧列表投影独立。移动锁当前 user 并在事务内重排目标组，不覆盖名称或条件；原唯一约束与目录删除 SET NULL 继续有效，本目录不执行 DDL。

album_categories.sql 操作个人目录表，组归属在事务内检查可见性并锁分类。状态读取保留不可见组映射但不显示，分类删除经原 FK 移除映射，相簿/资产不变，无新 DDL。

`duplicates.sql` 读取原分组、解除关联及处置合并：相簿仅插入有 owner/editor 权限的关系，标签替换保留原 EXIF 锁，回收一次清除 duplicateId 并设置原状态；真实文件处理仍由 worker 完成。singleton 清理显式限定 owner，属于已记录的保护性差异。

`folders.sql` 保留 owner-only timeline 原路径查询：唯一父目录按数据库 collation 排序，子资源只匹配直接目录且转义 LIKE 元字符；应用仅去首尾斜杠，不清理路径或访问文件系统。

`libraries.sql` 使用原库表和原统计规则；`RegisteredExternalMedia` 只认可数据库登记的外部原片/派生文件路径，资源鉴权在应用层先执行。`schema/libraries.sql` 仅供 sqlc 分析，不用于迁移或执行 DDL。

queue_progress.sql 在同一快照按未软删除且非 hidden 的资产统计接入、元数据和缩略图覆盖率：新旧任务账本兼容，先按就绪条件分类，再按失败/排队/执行计数；同一查询快照排除已经入库或备份暂存的候选导入路径。为 sqlc 展开 LATERAL VALUES 和并行 unnest，六份实际 HTTP 进度另与原始 SQL 对照。这里没有业务写入或迁移，尚未做性能对照。
