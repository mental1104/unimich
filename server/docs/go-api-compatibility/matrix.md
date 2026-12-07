# Immich API 场景测试矩阵

冻结基线：`dae0ca73b0a2d6310fa7005c53cac697ff73d7d0`，API 3.4.2。核心注册表的 59 个控制器提供 356 个文档操作；锁定备份依赖的 11 个控制器另提供 53 个未入文档操作。合计 409 个常规模式操作，分配到 81 个业务场景。

维护进程另有 11 个同路径合同变体；总计 420 个“方法＋路径＋运行模式”合同，列出 2469 个待实现验收分支组。分支组还需展开为具体输入和可执行断言，不等于已实现的测试数量。

这是覆盖设计，不是运行结果。每行均处于 planned / not_captured / not_run；已有生产 smoke 只提供部分证据，不表示该操作的全部分支通过。

其中 81 个常规模式操作的成功响应合同待补齐：原 OpenAPI 的 28 个动态响应，以及未进入该文档的 53 个依赖操作。必须先在正确功能配置下捕获真实响应合同。

## 场景索引

| 场景 | 业务闭环 | 操作数 | 执行配置 |
| --- | --- | ---: | --- |
| BOOT-01 | 发现实例、版本和客户端能力 | 9 | isolated-external |
| BOOT-02 | 网站发现、WebAuthn 关联和定制样式 | 3 | isolated |
| BOOT-03 | 实例统计与存储容量的权限边界 | 2 | isolated-admin |
| AUTH-01 | 首次管理员注册与禁止重复初始化 | 1 | fresh-install |
| AUTH-02 | 密码登录、令牌验证、改密和退出 | 5 | isolated |
| AUTH-03 | PIN 设置、修改、重置及当前会话解锁 | 5 | isolated |
| AUTH-04 | 多设备会话配对、维护和撤销 | 7 | isolated |
| AUTH-05 | API Key 的最小权限、轮换和撤销 | 8 | isolated |
| AUTH-06 | OAuth 登录、绑定、解绑及单点退出 | 7 | isolated-oidc |
| AUTH-07 | Passkey 注册、登录与凭据管理 | 8 | isolated-browser |
| USER-01 | 用户发现、个人资料与日历热图 | 6 | isolated |
| USER-02 | 个人偏好及默认配置继承 | 5 | isolated |
| USER-03 | 头像上传、读取和删除 | 3 | isolated |
| USER-04 | 用户与管理员引导状态持久化 | 5 | isolated |
| USER-05 | 用户和服务端许可证生命周期 | 6 | isolated-license |
| USER-06 | 管理员管理临时用户及恢复 | 13 | isolated-admin |
| UPLOAD-01 | 上传预检、新建与内容判重 | 2 | isolated-workers |
| ASSET-01 | 资产查询、编辑、批量更新和信息复制 | 7 | isolated-workers |
| ASSET-02 | 自定义资产 metadata 键值与批量管理 | 6 | isolated |
| ASSET-03 | 无损编辑记录、渲染与恢复 | 3 | isolated-workers |
| ASSET-04 | 资产后台作业及 OCR 结果 | 2 | isolated-workers |
| DELETE-01 | 回收站、指定恢复和彻底清理 | 4 | isolated-workers |
| FILES-01 | 原片、缩略图和直接视频播放 | 3 | isolated-workers |
| FILES-02 | 打包下载信息及流式 ZIP 下载 | 2 | isolated |
| FILES-03 | 派生资产文件搜索、读取及删除 | 4 | isolated-workers |
| ALBUM-01 | 相簿创建、查询、修改与删除 | 6 | isolated |
| ALBUM-02 | 相簿资产单批及多相簿关联 | 3 | isolated |
| ALBUM-03 | 共享相簿成员、角色与撤权 | 3 | isolated |
| ACT-01 | 共享相簿评论、点赞及活动计数 | 4 | isolated |
| SHARE-01 | 匿名分享链接及密码、期限和权限 | 9 | isolated |
| SHARE-02 | 伙伴关系、时间线可见性与撤销 | 5 | isolated |
| TAG-01 | 标签层级、幂等 upsert 与资产关联 | 10 | isolated |
| STACK-01 | 普通叠放创建、主图切换及解散 | 8 | isolated |
| DUP-01 | 重复组读取、分组解除及重复处置 | 4 | isolated-workers |
| PEOPLE-01 | 人物创建、资料维护、检索与删除 | 10 | isolated |
| PEOPLE-02 | 人物合并、面孔重新归属及旧合并入口 | 3 | isolated |
| PEOPLE-03 | 人物与共享用户关系 | 3 | isolated |
| PEOPLE-04 | 手工面孔框、查询、移动及删除 | 4 | isolated |
| PEOPLE-05 | 跨用户聚类组邀请与离组 | 8 | isolated-workers |
| MEMORY-01 | 回忆创建、资产管理与统计 | 9 | isolated |
| SEARCH-01 | 元数据过滤、分页、探索和随机抽取 | 5 | isolated |
| SEARCH-02 | 官方与 Fork 智能搜索及缓存降级 | 2 | isolated-model |
| SEARCH-03 | 城市、地点、人物和输入建议检索 | 4 | isolated |
| GEO-01 | 地图标记、反向地理和本地化地点 | 5 | isolated |
| TIMELINE-01 | 时间轴桶、时区及筛选一致性 | 2 | isolated |
| FOLDER-01 | 原始文件夹路径浏览 | 2 | isolated |
| SYNC-01 | JSONL 全量/增量同步、断流和恢复 | 1 | isolated-stream |
| SYNC-02 | 同步 ACK 的会话隔离及重置 | 3 | isolated-stream |
| FLOW-01 | 工作流定义、触发、执行日志和分享导出 | 9 | isolated-workers |
| PLUGIN-01 | 插件、方法和模板能力发现 | 4 | isolated |
| NOTICE-01 | 用户通知读取、已读更新及删除 | 6 | isolated |
| NOTICE-02 | 管理员通知、模板及测试邮件 | 3 | isolated-smtp |
| LIBRARY-01 | 外部图库创建、更新和删除 | 6 | isolated-library |
| LIBRARY-02 | 外部路径校验、扫描及统计终态 | 3 | isolated-library |
| QUEUE-01 | 队列发现、作业控制、重试及旧管理入口 | 8 | isolated-queues |
| CONFIG-01 | 实例配置、默认值、公开投影及系统状态 | 11 | isolated-admin |
| MAINT-01 | 进入维护模式、维护认证及退出 | 4 | isolated-maintenance |
| BACKUP-01 | 数据库备份列举、下载、上传和恢复 | 5 | disposable-restore |
| INTEGRITY-01 | 完整性报告生成结果、下载和删除 | 5 | isolated-workers |
| FORK-01 | 已保存搜索规则、目录与拖动排序 | 9 | isolated |
| FORK-02 | 相簿分类与组归属 | 5 | isolated |
| FORK-03 | 相似场景完整分组查询 | 1 | isolated |
| FORK-04 | Media AI 审阅可用性、目录和 HTML 快照 | 4 | isolated-review |
| FORK-05 | Photo Copilot 会话、消息、SSE 与停止 | 6 | isolated-model-stream |
| FORK-06 | 照片后期建议、版本文件与提交 | 8 | isolated-model-stream |
| HLS-01 | 官方 HLS 主表、变体、分片及会话释放 | 4 | isolated-media |
| HLS-02 | Fork 同次打开的 HLS 会话复用 | 3 | isolated-media |
| HLS-03 | Insta360 全景准备、流状态和诊断 | 7 | isolated-insta360 |
| POLICY-01 | Fork 流水线策略及管理命令 | 2 | isolated-queues |
| POLICY-02 | Fork 时间线日期修复控制与进度 | 2 | isolated-library |
| POLICY-03 | Fork iPhone 备份进度、控制及引用保护 | 2 | isolated-library |
| FUTO-01 | 备份模块设备授权、会话和访问票据 | 6 | isolated-futo |
| FUTO-02 | 备份后端、配置和文件系统浏览 | 5 | isolated-futo |
| FUTO-03 | 备份集成、数据库转储及回滚 | 6 | disposable-restore |
| FUTO-04 | 备份任务列表、取消和脱敏日志下载 | 5 | isolated-futo |
| FUTO-05 | 备份引导、恢复密钥、遥测选择与恢复续行 | 8 | isolated-futo-external |
| FUTO-06 | 备份仓库创建、导入、后端变更及删除同步 | 10 | isolated-futo |
| FUTO-07 | 备份快照浏览、保留清理及恢复 | 6 | disposable-restore |
| FUTO-08 | 备份计划创建、修改和撤销 | 4 | isolated-futo |
| FUTO-09 | 备份支持模式的启用、范围和关闭 | 2 | isolated-futo-external |
| FUTO-10 | 开发重置入口在生产拒绝、在测试中可恢复 | 1 | disposable-futo-debug |

## BOOT-01 发现实例、版本和客户端能力

前置夹具：固定发布版本、离线版本检查替身、启停功能两份配置。
执行配置：`isolated-external`；实现状态：planned。

步骤：

1. 未登录客户端发现实例。
2. 读取版本、媒体类型与功能开关。
3. 使用不允许访问的身份读取相同入口。

验收依据：

- 路径、状态、字段类型、版本含义及公开信息范围一致。
- 可变版本检查数据由替身固定，不能任意删除字段后比较。

边界：空版本历史、版本检查不可达、功能开关关闭。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ServerController_getAboutInfo` | `GET /api/server/about` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/server.controller.ts#L33) |
| `ServerController_getApkLinks` | `GET /api/server/apk-links` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/server.controller.ts#L44) |
| `ServerController_getServerConfig` | `GET /api/server/config` | 200 | success, legacy-contract | [控制器](../../../server/src/controllers/server.controller.ts#L114) |
| `ServerController_getServerFeatures` | `GET /api/server/features` | 200 | success, legacy-contract | [控制器](../../../server/src/controllers/server.controller.ts#L99) |
| `ServerController_getServerVersion` | `GET /api/server/version` | 200 | success | [控制器](../../../server/src/controllers/server.controller.ts#L77) |
| `ServerController_getSupportedMediaTypes` | `GET /api/server/media-types` | 200 | success | [控制器](../../../server/src/controllers/server.controller.ts#L140) |
| `ServerController_getVersionCheck` | `GET /api/server/version-check` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/server.controller.ts#L186) |
| `ServerController_getVersionHistory` | `GET /api/server/version-history` | 200 | success | [控制器](../../../server/src/controllers/server.controller.ts#L88) |
| `ServerController_pingServer` | `GET /api/server/ping` | 200 | success | [控制器](../../../server/src/controllers/server.controller.ts#L66) |

## BOOT-02 网站发现、WebAuthn 关联和定制样式

前置夹具：固定 origin、WebAuthn 关联列表、自定义 CSS 文件。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 按真实根路径请求两个 well-known 文件。
2. 加载自定义 CSS。
3. 切换缺失或空配置。

验收依据：

- 不错误增加 /api 前缀。
- 响应内容、Content-Type、缓存及跨域语义与基线一致。

边界：缺失文件、空样式、未知来源。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AppController_getCustomCss` | `GET /custom.css` | 200 | success, stream-or-file | [控制器](../../../server/src/controllers/app.controller.ts#L32) |
| `AppController_getImmichWellKnown` | `GET /.well-known/immich` | 200 | success | [控制器](../../../server/src/controllers/app.controller.ts#L14) |
| `AppController_getWebAuthnWellKnown` | `GET /.well-known/webauthn` | 200 | success | [控制器](../../../server/src/controllers/app.controller.ts#L25) |

## BOOT-03 实例统计与存储容量的权限边界

前置夹具：只含固定夹具的隔离库、已知容量的数据卷。
执行配置：`isolated-admin`；实现状态：planned。

步骤：

1. 以管理员读取统计和存储状态。
2. 新增本轮媒体后回读变化。
3. 用普通用户读取存储并验证统计拒绝。

验收依据：

- 数量与夹具真实行数一致，容量字段只比较类型、单位和合理变化而不写死宿主剩余空间。
- 统计要求管理员；存储要求 server.storage 权限，普通会话也可读取，不能统一按管理员接口判断。

边界：空库、不可写卷、普通用户访问、容量耗尽的独立配置。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ServerController_getServerStatistics` | `GET /api/server/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/server.controller.ts#L129) |
| `ServerController_getStorage` | `GET /api/server/storage` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/server.controller.ts#L55) |

## AUTH-01 首次管理员注册与禁止重复初始化

前置夹具：零用户的全新数据库与已有管理员的独立快照。
执行配置：`fresh-install`；实现状态：planned。

步骤：

1. 首次创建管理员。
2. 正常登录回读管理员身份。
3. 再次调用首次注册入口。

验收依据：

- 只创建一个管理员；重复初始化不会新建用户或提升权限。
- 两条分支分别保存状态和错误正文。

边界：并发首次注册、非法邮箱、弱或缺失密码。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AuthController_signUpAdmin` | `POST /api/auth/admin-sign-up` | 201 | success, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L53) |

## AUTH-02 密码登录、令牌验证、改密和退出

前置夹具：U1、独立会话、旧密码与新密码。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 登录获取正常会话。
2. 验证身份与认证状态。
3. 改密后分别使用旧新密码。
4. 退出并复用旧令牌探测。

验收依据：

- Cookie 属性、会话有效期和失效时点一致。
- 旧凭据按基线被拒绝，不只比较登录响应。

边界：错误密码、禁用账号、过期令牌、重复退出、并发改密。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AuthController_changePassword` | `POST /api/auth/change-password` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L76) |
| `AuthController_getAuthStatus` | `GET /api/auth/status` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/auth.controller.ts#L111) |
| `AuthController_login` | `POST /api/auth/login` | 201 | success, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L30) |
| `AuthController_logout` | `POST /api/auth/logout` | 200 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L88) |
| `AuthController_validateAccessToken` | `POST /api/auth/validateToken` | 200 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L64) |

## AUTH-03 PIN 设置、修改、重置及当前会话解锁

前置夹具：U1 的两个独立会话和锁定区域资产。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 设置 PIN 并锁定会话 A。
2. 用正确和错误 PIN 解锁。
3. 修改及重置 PIN。
4. 观察会话 B 和普通资产权限。

验收依据：

- 锁定资源的读写权限真实变化。
- PIN 变化、会话作用域与错误重试规则一致。

边界：无 PIN、错误长度、错误旧 PIN、重复锁定、撤销会话。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AuthController_changePinCode` | `PUT /api/auth/pin-code` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L135) |
| `AuthController_lockAuthSession` | `POST /api/auth/session/lock` | 204 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L171) |
| `AuthController_resetPinCode` | `DELETE /api/auth/pin-code` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L147) |
| `AuthController_setupPinCode` | `POST /api/auth/pin-code` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L123) |
| `AuthController_unlockAuthSession` | `POST /api/auth/session/unlock` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/auth.controller.ts#L159) |

## AUTH-04 多设备会话配对、维护和撤销

前置夹具：U1 的两个设备会话、U2 的独立会话。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建设备会话并列出。
2. 通过 PUT 和 PATCH 更新设备信息。
3. 锁定、撤销单会话及全部会话。
4. 复用已撤销凭据。

验收依据：

- 设备清单与实际认证失效一致。
- 撤销只影响当前账号；PUT/PATCH 历史语义分别验证。

边界：未知会话、跨用户 ID、当前会话自撤销、重复撤销。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SessionController_createSession` | `POST /api/sessions` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/session.controller.ts#L21) |
| `SessionController_deleteAllSessions` | `DELETE /api/sessions` | 204 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/session.controller.ts#L43) |
| `SessionController_deleteSession` | `DELETE /api/sessions/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/session.controller.ts#L81) |
| `SessionController_getSessions` | `GET /api/sessions` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/session.controller.ts#L32) |
| `SessionController_lockSession` | `POST /api/sessions/{id}/lock` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/session.controller.ts#L93) |
| `SessionController_updateSession` | `PUT /api/sessions/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/session.controller.ts#L55) |
| `SessionController_updateSessionV3` | `PATCH /api/sessions/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/session.controller.ts#L70) |

## AUTH-05 API Key 的最小权限、轮换和撤销

前置夹具：U1 会话、受限 Key、U2 Key。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建并回读权限范围。
2. 用 Key 调用允许和禁止操作。
3. 更新权限、轮换并探测旧 Key。
4. 删除并验证认证失效。

验收依据：

- 秘密只在约定时机返回；列表与详情不泄露秘密。
- 不能授予当前 Key 不拥有的权限；轮换后旧 Key 失效。

边界：空权限、未知权限、越权升级、跨账号读取、PUT/PATCH 差异。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ApiKeyController_createApiKey` | `POST /api/api-keys` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/api-key.controller.ts#L16) |
| `ApiKeyController_deleteApiKey` | `DELETE /api/api-keys/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/api-key.controller.ts#L98) |
| `ApiKeyController_getApiKey` | `GET /api/api-keys/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/api-key.controller.ts#L49) |
| `ApiKeyController_getApiKeys` | `GET /api/api-keys` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/api-key.controller.ts#L27) |
| `ApiKeyController_getMyApiKey` | `GET /api/api-keys/me` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/api-key.controller.ts#L38) |
| `ApiKeyController_rotateApiKey` | `POST /api/api-keys/{id}/rotate` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/api-key.controller.ts#L86) |
| `ApiKeyController_updateApiKey` | `PUT /api/api-keys/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/api-key.controller.ts#L60) |
| `ApiKeyController_updateApiKeyV3` | `PATCH /api/api-keys/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/api-key.controller.ts#L75) |

## AUTH-06 OAuth 登录、绑定、解绑及单点退出

前置夹具：隔离 OIDC 提供方、两名用户、回调来源白名单。
执行配置：`isolated-oidc`；实现状态：planned。

步骤：

1. 启动授权并完成回调。
2. 绑定已有用户再解绑。
3. 管理员仅对测试账号解除绑定。
4. 执行 backchannel logout 及移动重定向。

验收依据：

- state、nonce、redirect URI、账号关联和会话撤销符合基线。
- 合法提供方签名必须验证；错误配置拒绝不能代替成功路径。

边界：无效签名、重放、错误 issuer/audience、过期 code、回调来源不允许。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AuthAdminController_unlinkAllOAuthAccountsAdmin` | `POST /api/admin/auth/unlink-all` | 204 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/auth-admin.controller.ts#L13) |
| `OAuthController_finishOAuth` | `POST /api/oauth/callback` | 201 | success, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/oauth.controller.ts#L66) |
| `OAuthController_linkOAuthAccount` | `POST /api/oauth/link` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/oauth.controller.ts#L92) |
| `OAuthController_logoutOAuth` | `POST /api/oauth/backchannel-logout` | 200 | success, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/oauth.controller.ts#L120) |
| `OAuthController_redirectOAuthToMobile` | `GET /api/oauth/mobile-redirect` | 200 | success | [控制器](../../../server/src/controllers/oauth.controller.ts#L24) |
| `OAuthController_startOAuth` | `POST /api/oauth/authorize` | 201 | success, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/oauth.controller.ts#L40) |
| `OAuthController_unlinkOAuthAccount` | `POST /api/oauth/unlink` | 200 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/oauth.controller.ts#L108) |

## AUTH-07 Passkey 注册、登录与凭据管理

前置夹具：两个账号、真实浏览器虚拟认证器、固定 RP/origin；当前 utils/config.ts 强制关闭 Passkey，启用正例尚无法建立。
执行配置：`isolated-browser`；实现状态：planned。

步骤：

1. 请求注册挑战并完成注册。
2. 列出、改名、读取凭据。
3. 通过挑战登录。
4. 删除凭据后再次登录。

验收依据：

- 挑战一次性与过期、RP/origin、签名和账号绑定一致。
- 虚拟认证器走公开 WebAuthn 流程，不能硬编码成功响应。

边界：重放挑战、跨 origin、错误签名、跨用户凭据 ID。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PasskeyController_deletePasskey` | `DELETE /api/passkeys/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/passkey.controller.ts#L141) |
| `PasskeyController_finishAuthentication` | `POST /api/passkeys/authentication/finish` | 201 | success, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/passkey.controller.ts#L80) |
| `PasskeyController_finishRegistration` | `POST /api/passkeys/registration/finish` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/passkey.controller.ts#L52) |
| `PasskeyController_getPasskey` | `GET /api/passkeys/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/passkey.controller.ts#L115) |
| `PasskeyController_searchPasskeys` | `GET /api/passkeys` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/passkey.controller.ts#L104) |
| `PasskeyController_startAuthentication` | `POST /api/passkeys/authentication/start` | 200 | success, repetition-and-readback | [控制器](../../../server/src/controllers/passkey.controller.ts#L68) |
| `PasskeyController_startRegistration` | `POST /api/passkeys/registration/start` | 200 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/passkey.controller.ts#L40) |
| `PasskeyController_updatePasskey` | `PATCH /api/passkeys/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/passkey.controller.ts#L126) |

## USER-01 用户发现、个人资料与日历热图

前置夹具：U1、U2、1970 年跨日跨时区媒体。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 查询当前用户和允许公开的用户资料。
2. 分别经 PUT/PATCH 修改 U1。
3. 按时区查询热图。

验收依据：

- 公开字段与私有字段边界一致。
- 跨日分桶和用户隔离正确；修改结果回读可见。

边界：不存在用户、未认证、空搜索、极端时区、不可修改字段。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `UserController_getMyCalendarHeatmap` | `GET /api/users/me/calendar-heatmap` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/user.controller.ts#L66) |
| `UserController_getMyUser` | `GET /api/users/me` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/user.controller.ts#L55) |
| `UserController_getUser` | `GET /api/users/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/user.controller.ts#L198) |
| `UserController_searchUsers` | `GET /api/users` | 200 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/user.controller.ts#L44) |
| `UserController_updateMyUser` | `PUT /api/users/me` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user.controller.ts#L77) |
| `UserController_updateMyUserV3` | `PATCH /api/users/me` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/user.controller.ts#L88) |

## USER-02 个人偏好及默认配置继承

前置夹具：两个用户、非默认语言/主题/备份偏好。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 读取默认与当前配置。
2. 通过两个历史更新接口修改单项。
3. 回读偏好及有效用户配置。

验收依据：

- 缺省、null、部分更新和默认继承与基线一致。
- 不改变其他用户及实例设置。

边界：未知字段、非法枚举、空更新、PUT/PATCH 差异。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ConfigUserController_getUserConfig` | `GET /api/config` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/config-user.controller.ts#L14) |
| `ConfigUserController_getUserConfigDefaults` | `GET /api/config/defaults` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/config-user.controller.ts#L25) |
| `UserController_getMyPreferences` | `GET /api/users/me/preferences` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/user.controller.ts#L95) |
| `UserController_updateMyPreferences` | `PUT /api/users/me/preferences` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user.controller.ts#L106) |
| `UserController_updateMyPreferencesV3` | `PATCH /api/users/me/preferences` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/user.controller.ts#L120) |

## USER-03 头像上传、读取和删除

前置夹具：合成头像、U1 与 U2。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 上传头像。
2. 通过公开约定读取头像。
3. 删除后读取缺省头像状态。

验收依据：

- 实际图片字节、媒体类型和缓存行为一致。
- 头像更新不改原片库。

边界：非图片、超限文件、错误 ID、重复删除、跨用户写入。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `UserController_createProfileImage` | `POST /api/users/profile-image` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user.controller.ts#L209) |
| `UserController_deleteProfileImage` | `DELETE /api/users/profile-image` | 204 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/user.controller.ts#L226) |
| `UserController_getProfileImage` | `GET /api/users/{id}/profile-image` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/user.controller.ts#L238) |

## USER-04 用户与管理员引导状态持久化

前置夹具：U1、管理员 A、普通用户 B。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 读取初始状态。
2. 设置并回读用户引导。
3. 重置用户引导。
4. 管理员设置实例引导。

验收依据：

- 用户状态和实例状态不混淆；重启后持久化。
- 普通用户不能修改管理员引导。

边界：重复设置、未知步骤、越权、缺失字段。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SystemMetadataController_getAdminOnboarding` | `GET /api/system-metadata/admin-onboarding` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/system-metadata.controller.ts#L18) |
| `SystemMetadataController_updateAdminOnboarding` | `POST /api/system-metadata/admin-onboarding` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/system-metadata.controller.ts#L29) |
| `UserController_deleteUserOnboarding` | `DELETE /api/users/me/onboarding` | 204 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/user.controller.ts#L186) |
| `UserController_getUserOnboarding` | `GET /api/users/me/onboarding` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/user.controller.ts#L164) |
| `UserController_setUserOnboarding` | `PUT /api/users/me/onboarding` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user.controller.ts#L175) |

## USER-05 用户和服务端许可证生命周期

前置夹具：合法的测试许可证与无效/过期许可证；隔离实例。
执行配置：`isolated-license`；实现状态：planned。

步骤：

1. 读取未激活状态。
2. 安装合法测试许可证并回读。
3. 删除并确认回到未激活状态。

验收依据：

- 用户和实例作用域、校验结果及秘密字段暴露一致。
- 缺少合法测试许可证时本场景阻塞，不能以无效许可证用例替代。

边界：无效签名、错误主体、过期、普通用户修改实例许可证。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ServerController_deleteServerLicense` | `DELETE /api/server/license` | 204 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/server.controller.ts#L174) |
| `ServerController_getServerLicense` | `GET /api/server/license` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/server.controller.ts#L151) |
| `ServerController_setServerLicense` | `PUT /api/server/license` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/server.controller.ts#L163) |
| `UserController_deleteUserLicense` | `DELETE /api/users/me/license` | 204 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/user.controller.ts#L152) |
| `UserController_getUserLicense` | `GET /api/users/me/license` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/user.controller.ts#L130) |
| `UserController_setUserLicense` | `PUT /api/users/me/license` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user.controller.ts#L141) |

## USER-06 管理员管理临时用户及恢复

前置夹具：隔离管理员、临时用户、配额和会话夹具。
执行配置：`isolated-admin`；实现状态：planned。

步骤：

1. 创建、查询和搜索临时用户。
2. PUT/PATCH 更新资料与偏好。
3. 查询该用户统计、热图和会话。
4. 删除后恢复测试用户。

验收依据：

- 管理操作确实作用于指定临时用户。
- 配额、删除/恢复生命周期及普通用户拒绝一致。

边界：重复邮箱、越权角色提升、未知用户、PUT/PATCH 差异。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `UserAdminController_createUserAdmin` | `POST /api/admin/users` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user-admin.controller.ts#L37) |
| `UserAdminController_deleteUserAdmin` | `DELETE /api/admin/users/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user-admin.controller.ts#L85) |
| `UserAdminController_getUserAdmin` | `GET /api/admin/users/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/user-admin.controller.ts#L48) |
| `UserAdminController_getUserCalendarHeatmapAdmin` | `GET /api/admin/users/{id}/calendar-heatmap` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/user-admin.controller.ts#L100) |
| `UserAdminController_getUserPreferencesAdmin` | `GET /api/admin/users/{id}/preferences` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/user-admin.controller.ts#L141) |
| `UserAdminController_getUserSessionsAdmin` | `GET /api/admin/users/{id}/sessions` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/user-admin.controller.ts#L115) |
| `UserAdminController_getUserStatisticsAdmin` | `GET /api/admin/users/{id}/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/user-admin.controller.ts#L126) |
| `UserAdminController_restoreUserAdmin` | `POST /api/admin/users/{id}/restore` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user-admin.controller.ts#L178) |
| `UserAdminController_searchUsersAdmin` | `GET /api/admin/users` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/user-admin.controller.ts#L26) |
| `UserAdminController_updateUserAdmin` | `PUT /api/admin/users/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user-admin.controller.ts#L59) |
| `UserAdminController_updateUserAdminV3` | `PATCH /api/admin/users/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/user-admin.controller.ts#L74) |
| `UserAdminController_updateUserPreferencesAdmin` | `PUT /api/admin/users/{id}/preferences` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/user-admin.controller.ts#L152) |
| `UserAdminController_updateUserPreferencesAdminV3` | `PATCH /api/admin/users/{id}/preferences` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/user-admin.controller.ts#L167) |

## UPLOAD-01 上传预检、新建与内容判重

前置夹具：JPEG/PNG/SVG/HEIC/RAW/视频/Live Photo/XMP 合成或许可样本，全部 1970 年。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 批量预检 checksum。
2. 上传新文件并记录 created ID。
3. 重复上传相同字节及相同设备身份。
4. 不同用户上传相同内容。
5. 等待元数据处理完成。

验收依据：

- 新建和重复响应及配额变化一致。
- 重复结果绝不交给破坏性测试；元数据和时间在后台处理后仍正确。
- 普通上传、外部备份引用、CoW 关闭/开启分别以独立配置验收。

边界：中断/重试、并发重复、错误 MIME/扩展名、超限、缺失字段、旁车与 Live Photo 部分失败。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AssetMediaController_checkBulkUpload` | `POST /api/assets/bulk-upload-check` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset-media.controller.ts#L233) |
| `AssetMediaController_uploadAsset` | `POST /api/assets` | 200,201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset-media.controller.ts#L60) |

## ASSET-01 资产查询、编辑、批量更新和信息复制

前置夹具：U1/U2 各自拥有的 1970 年资产、元数据锁定夹具。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 回读资产。
2. 修改收藏、可见性、日期和评分。
3. 批量更新含成功及拒绝 ID 的集合。
4. 复制允许的信息并查询统计。

验收依据：

- 状态与元数据真实持久化、后续提取不覆盖锁定字段。
- 批量部分失败与单项回读一致；不能把复制信息误当成复制原片。

边界：跨账号、非法评分/坐标、空批次、重复 ID、PUT/PATCH 差异。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AssetController_copyAsset` | `PUT /api/assets/copy` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L99) |
| `AssetController_getAssetInfo` | `GET /api/assets/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/asset.controller.ts#L88) |
| `AssetController_getAssetStatistics` | `GET /api/assets/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/asset.controller.ts#L33) |
| `AssetController_updateAsset` | `PUT /api/assets/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L137) |
| `AssetController_updateAssets` | `PUT /api/assets` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L56) |
| `AssetController_updateAssetsV3` | `PATCH /api/assets` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/asset.controller.ts#L68) |
| `AssetController_updateAssetV3` | `PATCH /api/assets/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/asset.controller.ts#L152) |

## ASSET-02 自定义资产 metadata 键值与批量管理

前置夹具：U1 两个测试资产、含 Unicode 和嵌套值的合法 metadata。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 写入单项与批量 metadata。
2. 按资产及键读取。
3. 更新同一键。
4. 分别删除单键与批量键。

验收依据：

- JSON 类型、覆盖/合并、缺省与删除语义一致。
- 未指定键保留，其他账号不可读写私有 metadata。

边界：保留键、未知键、空值、超限、混合归属批次。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AssetController_deleteAssetMetadata` | `DELETE /api/assets/{id}/metadata/{key}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L214) |
| `AssetController_deleteBulkAssetMetadata` | `DELETE /api/assets/metadata` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L125) |
| `AssetController_getAssetMetadata` | `GET /api/assets/{id}/metadata` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/asset.controller.ts#L163) |
| `AssetController_getAssetMetadataByKey` | `GET /api/assets/{id}/metadata/{key}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/asset.controller.ts#L200) |
| `AssetController_updateAssetMetadata` | `PUT /api/assets/{id}/metadata` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L185) |
| `AssetController_updateBulkAssetMetadata` | `PUT /api/assets/metadata` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L111) |

## ASSET-03 无损编辑记录、渲染与恢复

前置夹具：带方向信息的 1970 年测试图片、已记录原片 SHA-256。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 保存编辑动作。
2. 读取动作并等待派生图。
3. 再次编辑。
4. 删除编辑并回读。

验收依据：

- 动作顺序、派生图及后续缩略图一致。
- 原片字节始终保持；编辑清除后恢复原始展示。

边界：非法裁剪/旋转、空动作、并发保存、派生任务失败。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AssetController_editAsset` | `PUT /api/assets/{id}/edits` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L237) |
| `AssetController_getAssetEdits` | `GET /api/assets/{id}/edits` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/asset.controller.ts#L226) |
| `AssetController_removeAssetEdits` | `DELETE /api/assets/{id}/edits` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L252) |

## ASSET-04 资产后台作业及 OCR 结果

前置夹具：含中英文文字的合成图、真实隔离 worker。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 对本轮资产提交指定作业。
2. 等待作业终态。
3. 读取 OCR 与处理状态。

验收依据：

- 提交成功、执行终态和 OCR 产物形成完整证据链。
- 重入不制造重复元数据或不可回收任务。

边界：未知作业、无 worker、执行失败、重复提交、跨用户资产。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AssetController_getAssetOcr` | `GET /api/assets/{id}/ocr` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/asset.controller.ts#L174) |
| `AssetController_runAssetJobs` | `POST /api/assets/jobs` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L44) |

## DELETE-01 回收站、指定恢复和彻底清理

前置夹具：只含本轮测试数据的独立账号与可恢复文件。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 将测试资产移入回收站。
2. 按指定 ID 恢复。
3. 再次删除后测试整账号恢复。
4. 清空测试账号回收站并等终态。

验收依据：

- 可见性、同步删除/恢复事件、统计和实际文件结果一致。
- 整账号操作只允许在无真实数据的独立实例/账号执行。

边界：空回收站、重复恢复、混合所有权、引用文件不能被误删。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AssetController_deleteAssets` | `DELETE /api/assets` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset.controller.ts#L76) |
| `TrashController_emptyTrash` | `POST /api/trash/empty` | 200 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/trash.controller.ts#L16) |
| `TrashController_restoreAssets` | `POST /api/trash/restore/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/trash.controller.ts#L40) |
| `TrashController_restoreTrash` | `POST /api/trash/restore` | 200 | success, unauthenticated, authorization, auth-scheme-parity, repetition-and-readback | [控制器](../../../server/src/controllers/trash.controller.ts#L28) |

## FILES-01 原片、缩略图和直接视频播放

前置夹具：图片/视频/Live Photo/编辑图与原片散列。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 读取原片、不同缩略图和播放文件。
2. 发送完整及分段 Range 请求。
3. 验证浏览器或客户端所需响应头。

验收依据：

- 长度、SHA-256、Content-Type、Content-Disposition、Range/Content-Range 和缓存一致。
- 编辑文件选择与原片选择不能混淆。

边界：无效/越界 Range、HEAD、未生成文件、跨用户及共享链接权限。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AssetMediaController_downloadAsset` | `GET /api/assets/{id}/original` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/asset-media.controller.ts#L101) |
| `AssetMediaController_playAssetVideo` | `GET /api/assets/{id}/video/playback` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/asset-media.controller.ts#L180) |
| `AssetMediaController_viewAsset` | `GET /api/assets/{id}/thumbnail` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, stream-or-file | [控制器](../../../server/src/controllers/asset-media.controller.ts#L119) |

## FILES-02 打包下载信息及流式 ZIP 下载

前置夹具：测试相簿、Live Photo 和多文件资产。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 请求下载清单与分卷信息。
2. 请求 ZIP 流。
3. 独立解压并核对条目、名称和字节散列。

验收依据：

- ZIP 可完整读取，清单与实际内容一致。
- 重复名称、Live Photo 配对和下载大小约定一致。

边界：空集合、缺失资产、部分无权限、下载中断、超出分卷边界。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `DownloadController_downloadArchive` | `POST /api/download/archive` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, stream-or-file | [控制器](../../../server/src/controllers/download.controller.ts#L28) |
| `DownloadController_getDownloadInfo` | `POST /api/download/info` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, stream-or-file | [控制器](../../../server/src/controllers/download.controller.ts#L16) |

## FILES-03 派生资产文件搜索、读取及删除

前置夹具：已生成原图缩略图/预览/编码视频的测试资产。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 按条件列出资产文件。
2. 读取指定文件详情和下载。
3. 删除可删除的派生文件并复查。

验收依据：

- 文件类别、筛选、分页与实际字节一致。
- 删除派生文件不会误删原片；需要重建的作业有终态证据。

边界：未知文件、只读类型、跨用户、重复删除。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AssetFilesController_deleteAssetFile` | `DELETE /api/asset-files/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/asset-file.controller.ts#L44) |
| `AssetFilesController_downloadAssetFile` | `GET /api/asset-files/{id}/download` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/asset-file.controller.ts#L56) |
| `AssetFilesController_getAssetFile` | `GET /api/asset-files/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/asset-file.controller.ts#L33) |
| `AssetFilesController_searchAssetFiles` | `GET /api/asset-files` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/asset-file.controller.ts#L22) |

## ALBUM-01 相簿创建、查询、修改与删除

前置夹具：两名用户、空相簿和本轮资产。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建空及带资产相簿。
2. 列表/详情/统计交叉回读。
3. 改名、描述、封面及排序。
4. 删除相簿后确认原片保留。

验收依据：

- 详情不被假定内嵌资产；成员通过搜索回读。
- 相簿统计、封面与普通资源权限一致。

边界：未知封面、其他用户相簿、空描述、名称过滤、重复删除。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AlbumController_createAlbum` | `POST /api/albums` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L40) |
| `AlbumController_deleteAlbum` | `DELETE /api/albums/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L89) |
| `AlbumController_getAlbumInfo` | `GET /api/albums/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/album.controller.ts#L62) |
| `AlbumController_getAlbumStatistics` | `GET /api/albums/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/album.controller.ts#L51) |
| `AlbumController_getAllAlbums` | `GET /api/albums` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/album.controller.ts#L29) |
| `AlbumController_updateAlbumInfo` | `PATCH /api/albums/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L73) |

## ALBUM-02 相簿资产单批及多相簿关联

前置夹具：U1 两个相簿、两个资产、U2 私有资产。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 单相簿批量加入。
2. 同一批加入多个相簿。
3. 按相簿过滤回读。
4. 移除指定关联。

验收依据：

- 逐项成功/失败与关系、封面和计数一致。
- 移除关联不删除资产。

边界：重复关联、混合权限、空 ID 数组、不存在相簿/资产。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AlbumController_addAssetsToAlbum` | `PUT /api/albums/{id}/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L113) |
| `AlbumController_addAssetsToAlbums` | `PUT /api/albums/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L128) |
| `AlbumController_removeAssetFromAlbum` | `DELETE /api/albums/{id}/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L139) |

## ALBUM-03 共享相簿成员、角色与撤权

前置夹具：owner、editor、viewer 三账号和共享相簿。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 邀请两个角色。
2. 分别尝试查看/编辑/增删关联。
3. 切换角色。
4. 移除成员后立即探测权限。

验收依据：

- 共享允许与拒绝均验证；不能把其他用户访问一概判为越权。
- 权限撤销、成员列表及实时事件一致。

边界：自移除 owner、重复邀请、非法角色、已撤权会话。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AlbumController_addUsersToAlbum` | `PUT /api/albums/{id}/users` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L154) |
| `AlbumController_removeUserFromAlbum` | `DELETE /api/albums/{id}/user/{userId}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L185) |
| `AlbumController_updateAlbumUser` | `PUT /api/albums/{id}/user/{userId}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album.controller.ts#L169) |

## ACT-01 共享相簿评论、点赞及活动计数

前置夹具：共享相簿、允许/禁止活动两份配置。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 添加评论和点赞。
2. 按资产/相簿查询与统计。
3. 删除自己的活动并复查。

验收依据：

- 内容、过滤、作者和计数一致。
- 活动关闭及成员角色规则一致。

边界：重复点赞、空评论、他人活动删除、跨相簿 ID。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ActivityController_createActivity` | `POST /api/activities` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/activity.controller.ts#L35) |
| `ActivityController_deleteActivity` | `DELETE /api/activities/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/activity.controller.ts#L65) |
| `ActivityController_getActivities` | `GET /api/activities` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/activity.controller.ts#L23) |
| `ActivityController_getActivityStatistics` | `GET /api/activities/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/activity.controller.ts#L54) |

## SHARE-01 匿名分享链接及密码、期限和权限

前置夹具：测试相簿、单资产分享、启用/禁用下载上传的链接。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建链接并以匿名身份登录。
2. 读取当前分享与管理详情。
3. 增删资产、修改权限、设置过期。
4. 删除链接后重试原 URL。

验收依据：

- 密码、过期、下载/上传能力和访问范围真实生效。
- 管理接口与匿名 me 接口的身份规则分开验证。

边界：错误密码、失效 key、跨用户修改、分享外的资产、重放登录。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SharedLinkController_addSharedLinkAssets` | `PUT /api/shared-links/{id}/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/shared-link.controller.ts#L151) |
| `SharedLinkController_createSharedLink` | `POST /api/shared-links` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/shared-link.controller.ts#L113) |
| `SharedLinkController_getAllSharedLinks` | `GET /api/shared-links` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/shared-link.controller.ts#L58) |
| `SharedLinkController_getMySharedLink` | `GET /api/shared-links/me` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/shared-link.controller.ts#L91) |
| `SharedLinkController_getSharedLinkById` | `GET /api/shared-links/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/shared-link.controller.ts#L102) |
| `SharedLinkController_removeSharedLink` | `DELETE /api/shared-links/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/shared-link.controller.ts#L139) |
| `SharedLinkController_removeSharedLinkAssets` | `DELETE /api/shared-links/{id}/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/shared-link.controller.ts#L167) |
| `SharedLinkController_sharedLinkLogin` | `POST /api/shared-links/login` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/shared-link.controller.ts#L69) |
| `SharedLinkController_updateSharedLink` | `PATCH /api/shared-links/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/shared-link.controller.ts#L124) |

## SHARE-02 伙伴关系、时间线可见性与撤销

前置夹具：两名独立用户、归档/锁定/回收站/普通资产。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 建立伙伴关系（包括旧入口）。
2. 切换时间线选项。
3. 从伙伴账号搜索和同步。
4. 解除关系后再读。

验收依据：

- 只有约定的资产集合对伙伴可见。
- 撤销后搜索、时间线、下载和同步均不再泄露。

边界：自分享、重复伙伴、未知用户、单向/双向关系。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PartnerController_createPartner` | `POST /api/partners` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/partner.controller.ts#L27) |
| `PartnerController_createPartnerDeprecated` | `POST /api/partners/{id}` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/partner.controller.ts#L38) |
| `PartnerController_getPartners` | `GET /api/partners` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/partner.controller.ts#L16) |
| `PartnerController_removePartner` | `DELETE /api/partners/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/partner.controller.ts#L64) |
| `PartnerController_updatePartner` | `PUT /api/partners/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/partner.controller.ts#L49) |

## TAG-01 标签层级、幂等 upsert 与资产关联

前置夹具：父子标签、Unicode 名称、U1/U2 测试资产。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建及 upsert 层级标签。
2. 通过 PUT/PATCH 修改。
3. 单标签与批量关联资产。
4. 移除关联并删除标签。

验收依据：

- 层级、ID、颜色、资产过滤和关系数量一致。
- 标签删除不删除原片；重复 upsert 规则一致。

边界：层级循环、重复名、混合所有权、空批次、旧接口。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `TagController_bulkTagAssets` | `PUT /api/tags/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/tag.controller.ts#L57) |
| `TagController_createTag` | `POST /api/tags` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/tag.controller.ts#L24) |
| `TagController_deleteTag` | `DELETE /api/tags/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/tag.controller.ts#L101) |
| `TagController_getAllTags` | `GET /api/tags` | 200 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/tag.controller.ts#L35) |
| `TagController_getTagById` | `GET /api/tags/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/tag.controller.ts#L68) |
| `TagController_tagAssets` | `PUT /api/tags/{id}/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/tag.controller.ts#L113) |
| `TagController_untagAssets` | `DELETE /api/tags/{id}/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/tag.controller.ts#L128) |
| `TagController_updateTag` | `PUT /api/tags/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/tag.controller.ts#L79) |
| `TagController_updateTagV3` | `PATCH /api/tags/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/tag.controller.ts#L90) |
| `TagController_upsertTags` | `PUT /api/tags` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/tag.controller.ts#L46) |

## STACK-01 普通叠放创建、主图切换及解散

前置夹具：同账号三张合成图片和一张 U2 图片。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建并搜索叠放。
2. 修改主图及成员。
3. 移出单成员。
4. 单个与批量解散。

验收依据：

- 主图、成员及资产 stack 回读一致。
- 解散不删除原片，最小成员数边界一致。

边界：重复成员、跨用户、无效主图、PUT/PATCH 差异。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `StackController_createStack` | `POST /api/stacks` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/stack.controller.ts#L28) |
| `StackController_deleteStack` | `DELETE /api/stacks/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/stack.controller.ts#L89) |
| `StackController_deleteStacks` | `DELETE /api/stacks` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/stack.controller.ts#L40) |
| `StackController_getStack` | `GET /api/stacks/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/stack.controller.ts#L52) |
| `StackController_removeAssetFromStack` | `DELETE /api/stacks/{id}/assets/{assetId}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/stack.controller.ts#L101) |
| `StackController_searchStacks` | `GET /api/stacks` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/stack.controller.ts#L17) |
| `StackController_updateStack` | `PUT /api/stacks/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/stack.controller.ts#L63) |
| `StackController_updateStackV3` | `PATCH /api/stacks/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/stack.controller.ts#L78) |

## DUP-01 重复组读取、分组解除及重复处置

前置夹具：隔离近似图片组、已知保留项与删除项。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 等待重复检测终态。
2. 读取分组。
3. 分别解除组及执行处置策略。
4. 回读保留项和被处置项。

验收依据：

- 解除重复标记与删除资产是不同操作。
- 处置结果、回收站/文件状态及任务终态一致。

边界：不存在组、只读共享资产、无效保留项、重复处置。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `DuplicateController_deleteDuplicate` | `DELETE /api/duplicates/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/duplicate.controller.ts#L40) |
| `DuplicateController_deleteDuplicates` | `DELETE /api/duplicates` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/duplicate.controller.ts#L28) |
| `DuplicateController_getAssetDuplicates` | `GET /api/duplicates` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/duplicate.controller.ts#L17) |
| `DuplicateController_resolveDuplicates` | `POST /api/duplicates/resolve` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/duplicate.controller.ts#L52) |

## PEOPLE-01 人物创建、资料维护、检索与删除

前置夹具：测试人物、日期与缩略图来源均为合成素材。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建、查询和批量更新人物。
2. 切换隐藏/名称/生日/封面。
3. 读取统计和缩略图。
4. 单个及批量删除人物。

验收依据：

- 人物元数据、筛选、封面与统计一致。
- 删除人物不删除资产；缩略图权限独立验证。

边界：错误生日、未知人物、跨账号、PUT/PATCH 差异。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PersonController_createPerson` | `POST /api/people` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L66) |
| `PersonController_deletePeople` | `DELETE /api/people` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L88) |
| `PersonController_deletePerson` | `DELETE /api/people/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L137) |
| `PersonController_getAllPeople` | `GET /api/people` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/person.controller.ts#L55) |
| `PersonController_getPerson` | `GET /api/people/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/person.controller.ts#L100) |
| `PersonController_getPersonStatistics` | `GET /api/people/{id}/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/person.controller.ts#L149) |
| `PersonController_getPersonThumbnail` | `GET /api/people/{id}/thumbnail` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/person.controller.ts#L160) |
| `PersonController_updatePeople` | `PUT /api/people` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L77) |
| `PersonController_updatePerson` | `PUT /api/people/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L111) |
| `PersonController_updatePersonV3` | `PATCH /api/people/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/person.controller.ts#L126) |

## PEOPLE-02 人物合并、面孔重新归属及旧合并入口

前置夹具：两个人物、多个测试面孔与资产。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 分别经新旧合并入口合并。
2. 重新分配面孔。
3. 读取人物及资产面孔关系。

验收依据：

- 来源与目标 ID、面孔关系和计数正确迁移。
- 失败不会部分丢失关系，原片保持不变。

边界：自合并、跨用户、空列表、不存在目标。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PersonController_mergePeople` | `POST /api/people/merge` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L192) |
| `PersonController_mergePersonLegacy` | `POST /api/people/{id}/merge` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/person.controller.ts#L205) |
| `PersonController_reassignFaces` | `PUT /api/people/{id}/reassign` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L177) |

## PEOPLE-03 人物与共享用户关系

前置夹具：具备明确共享许可的两账号和人物。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 建立人物用户关联。
2. 查询可见关联。
3. 替换及移除关联。
4. 从两侧账号验证权限。

验收依据：

- 公开关联和私有人物信息范围符合基线。
- 幂等更新不产生重复关联。

边界：非成员用户、混合归属人物、撤权后回读。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PersonController_getUsersForPeople` | `GET /api/people/users` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/person.controller.ts#L225) |
| `PersonController_removeUsersFromPeople` | `DELETE /api/people/users` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L247) |
| `PersonController_upsertPeopleUsers` | `PUT /api/people/users` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/person.controller.ts#L236) |

## PEOPLE-04 手工面孔框、查询、移动及删除

前置夹具：已知尺寸的合成图、两个测试人物。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建面孔框。
2. 查询面孔。
3. 重新归属。
4. 删除面孔并查询人物统计。

验收依据：

- 坐标与图片方向关系、人物绑定和计数一致。
- 只修改面孔记录，不改变原片。

边界：越界/反向框、未知资产、跨账号归属、重复删除。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FaceController_createFace` | `POST /api/faces` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/face.controller.ts#L22) |
| `FaceController_deleteFace` | `DELETE /api/faces/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/face.controller.ts#L60) |
| `FaceController_getFaces` | `GET /api/faces` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/face.controller.ts#L34) |
| `FaceController_reassignFacesById` | `PUT /api/faces/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/face.controller.ts#L45) |

## PEOPLE-05 跨用户聚类组邀请与离组

前置夹具：三名测试用户、独立聚类 worker。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 发起并查询加入请求。
2. 接受请求和读取成员。
3. 触发重新生成人物并等终态。
4. 删除请求及离组。

验收依据：

- 请求与成员状态机、权限和人物可见性一致。
- 离组和重算不泄露其他租户数据。

边界：拒绝/重复请求、非管理员接受、最后成员离组、任务失败。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ClusterGroupController_acceptClusterGroupRequest` | `POST /api/cluster-groups/requests/{id}/accept` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/cluster-group.controller.ts#L29) |
| `ClusterGroupController_clusterGroupRegeneratePeople` | `POST /api/cluster-groups/{id}/regenerate-people` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/cluster-group.controller.ts#L96) |
| `ClusterGroupController_createClusterGroupRequest` | `PUT /api/cluster-groups/{id}/requests` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/cluster-group.controller.ts#L78) |
| `ClusterGroupController_deleteClusterGroupRequest` | `DELETE /api/cluster-groups/requests/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/cluster-group.controller.ts#L41) |
| `ClusterGroupController_getClusterGroupRequests` | `GET /api/cluster-groups/requests` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/cluster-group.controller.ts#L18) |
| `ClusterGroupController_getClusterGroupRequestsForGroup` | `GET /api/cluster-groups/{id}/requests` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/cluster-group.controller.ts#L53) |
| `ClusterGroupController_getClusterGroupUsers` | `GET /api/cluster-groups/{id}/users` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/cluster-group.controller.ts#L67) |
| `ClusterGroupController_leaveClusterGroup` | `POST /api/cluster-groups/{id}/leave` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/cluster-group.controller.ts#L108) |

## MEMORY-01 回忆创建、资产管理与统计

前置夹具：1970 年跨日期资产、空及非空回忆。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 创建并检索回忆。
2. PUT/PATCH 更新元数据。
3. 添加及移除资产。
4. 读取统计并删除回忆。

验收依据：

- 日期、类型、已读等字段和资产集合一致。
- 删除回忆不删除资产。

边界：重复关联、未知回忆、跨用户资产、空回忆。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `MemoryController_addMemoryAssets` | `PUT /api/memories/{id}/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/memory.controller.ts#L107) |
| `MemoryController_createMemory` | `POST /api/memories` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/memory.controller.ts#L35) |
| `MemoryController_deleteMemory` | `DELETE /api/memories/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/memory.controller.ts#L95) |
| `MemoryController_getMemory` | `GET /api/memories/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/memory.controller.ts#L58) |
| `MemoryController_memoriesStatistics` | `GET /api/memories/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/memory.controller.ts#L47) |
| `MemoryController_removeMemoryAssets` | `DELETE /api/memories/{id}/assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/memory.controller.ts#L122) |
| `MemoryController_searchMemories` | `GET /api/memories` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/memory.controller.ts#L23) |
| `MemoryController_updateMemory` | `PUT /api/memories/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/memory.controller.ts#L69) |
| `MemoryController_updateMemoryV3` | `PATCH /api/memories/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/memory.controller.ts#L84) |

## SEARCH-01 元数据过滤、分页、探索和随机抽取

前置夹具：固定日期/评分/尺寸/格式/方向/标签/相簿组合及 U2 反例。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 逐项及组合过滤。
2. 分页遍历并验证去重和完整性。
3. 按大小查询。
4. 读取统计、探索及随机结果。

验收依据：

- 固定夹具的包含项和排除项逐一核对，不能只断言数组。
- 随机结果比较约束、权限和去重，不要求两次返回同一顺序。
- 旧扁平字段与新 filter 结构分别验收。

边界：null/缺省、空结果、非法游标、并发插入分页、取值边界。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SearchController_getExploreData` | `GET /api/search/explore` | 200 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/search.controller.ts#L94) |
| `SearchController_searchAssets` | `POST /api/search/metadata` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search.controller.ts#L30) |
| `SearchController_searchAssetStatistics` | `POST /api/search/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search.controller.ts#L42) |
| `SearchController_searchLargeAssets` | `POST /api/search/large-assets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/search.controller.ts#L66) |
| `SearchController_searchRandom` | `POST /api/search/random` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search.controller.ts#L54) |

## SEARCH-02 官方与 Fork 智能搜索及缓存降级

前置夹具：固定 embedding 提供方、可用/不可用缓存、固定媒体样本。
执行配置：`isolated-model`；实现状态：planned。

步骤：

1. 用相同查询访问两个独立接口。
2. 重跑并观察缓存。
3. 模拟模型不可用及恢复。

验收依据：

- 分别以各接口基线比较结果、排序与边界，不假定二者完全同义。
- 模型替身固定结果；缓存不会混入其他用户资产。

边界：空文本、多语言、模型错误/超时、缓存冷暖、过滤交叉。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ForkSearchController_searchSmart` | `POST /api/fork/search/smart` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/fork-search.controller.ts#L18) |
| `SearchController_searchSmart` | `POST /api/search/smart` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search.controller.ts#L82) |

## SEARCH-03 城市、地点、人物和输入建议检索

前置夹具：固定地点数据、人物名字和有权限的资产集合。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 使用不同语言查询。
2. 按城市查资产。
3. 取得搜索建议并用于真实搜索。

验收依据：

- 建议与实际搜索数据相符，权限和本地化稳定。
- 排序、限制及 Unicode 处理符合基线。

边界：空输入、非法类型、无匹配、同名地点/人物。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SearchController_getAssetsByCity` | `GET /api/search/cities` | 200 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/search.controller.ts#L127) |
| `SearchController_getSearchSuggestions` | `GET /api/search/suggestions` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/search.controller.ts#L139) |
| `SearchController_searchPerson` | `GET /api/search/person` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/search.controller.ts#L105) |
| `SearchController_searchPlaces` | `GET /api/search/places` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/search.controller.ts#L116) |

## GEO-01 地图标记、反向地理和本地化地点

前置夹具：合成 GPS、跨日期变更线和多语言地名、离线地理数据库。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 读取全库及相簿地图标记。
2. 反向地理查询。
3. Fork 地名搜索及翻译查询。

验收依据：

- 经纬度、可见资产范围、聚合与语言回退一致。
- 服务端返回的原始值和本地化值不混淆。

边界：缺失 GPS、极值坐标、反向地理数据不可用、跨账号相簿。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AlbumController_getAlbumMapMarkers` | `GET /api/albums/{id}/map-markers` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/album.controller.ts#L102) |
| `MapController_getForkLocalizedNames` | `GET /api/map/fork/localized-names` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/map.controller.ts#L23) |
| `MapController_getForkSearchPlaces` | `GET /api/map/fork/search-places` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/map.controller.ts#L34) |
| `MapController_getMapMarkers` | `GET /api/map/markers` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/map.controller.ts#L41) |
| `MapController_reverseGeocode` | `GET /api/map/reverse-geocode` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/map.controller.ts#L52) |

## TIMELINE-01 时间轴桶、时区及筛选一致性

前置夹具：1970 年多日、时区边界、归档/锁定/伙伴资产。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 查询桶清单。
2. 逐桶拉取。
3. 切换时间区间、顺序和过滤身份。

验收依据：

- 桶统计与实际资产一致，无遗漏/重复。
- 本地日期与 UTC 时刻、伙伴时间线权限符合基线。

边界：空桶、边界时刻、未知桶、无权限用户。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `TimelineController_getTimeBucket` | `GET /api/timeline/bucket` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/timeline.controller.ts#L26) |
| `TimelineController_getTimeBuckets` | `GET /api/timeline/buckets` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/timeline.controller.ts#L15) |

## FOLDER-01 原始文件夹路径浏览

前置夹具：专属只读外部目录树、同名子目录和两用户素材。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 读取可见唯一路径。
2. 进入指定目录取资产。
3. 切换用户及权限。

验收依据：

- 路径层次、直接子目录和结果归属一致。
- 不能通过规范化路径越过可见根目录。

边界：空目录、Unicode、路径穿越、符号链接、前缀相似目录。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ViewController_getAssetsByOriginalPath` | `GET /api/view/folder` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/view.controller.ts#L26) |
| `ViewController_getUniqueOriginalPaths` | `GET /api/view/folder/unique-paths` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/view.controller.ts#L15) |

## SYNC-01 JSONL 全量/增量同步、断流和恢复

前置夹具：多会话、独立同步快照、增删改与伙伴关系变化。
执行配置：`isolated-stream`；实现状态：planned。

步骤：

1. 首次同步逐行消费。
2. 写入本轮资源后增量同步。
3. 中途断开后从检查点恢复。
4. 撤销共享并再次同步。

验收依据：

- Content-Type 为 application/jsonlines+json；逐行完整且检查点及时到达。
- 实体、顺序、删除墓碑和断线恢复与基线一致，不把它当 SSE。
- 慢消费者和客户端断开不会丢变更或无界缓冲。

边界：Accept-Encoding 压缩、小增量、过期检查点、未知实体、撤权。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SyncController_getSyncStream` | `POST /api/sync/stream` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, stream-or-file | [控制器](../../../server/src/controllers/sync.controller.ts#L20) |

## SYNC-02 同步 ACK 的会话隔离及重置

前置夹具：同一账号两会话、已实际消费的同步检查点。
执行配置：`isolated-stream`；实现状态：planned。

步骤：

1. 读取空 ACK。
2. 提交检查点并回读。
3. 删除指定 ACK 后再次同步。

验收依据：

- 检查点作用于正确会话；ACK 和真实可恢复位置一致。
- 不把随机测试 ACK 写进正式客户端会话。

边界：重复/过期/逆序 ACK、错误实体、跨会话重置。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SyncController_deleteSyncAck` | `DELETE /api/sync/ack` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/sync.controller.ts#L72) |
| `SyncController_getSyncAck` | `GET /api/sync/ack` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/sync.controller.ts#L48) |
| `SyncController_sendSyncAck` | `POST /api/sync/ack` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/sync.controller.ts#L59) |

## FLOW-01 工作流定义、触发、执行日志和分享导出

前置夹具：独立 worker、只写测试 metadata 的工作流。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 查询可用触发器。
2. 创建/读取/更新工作流。
3. 用测试资产触发并等执行终态。
4. 读取日志和分享表示。
5. 删除工作流。

验收依据：

- 触发条件、执行次数、日志及资产副作用一致。
- 分享表示不包含秘密，失败不会被日志成功条目掩盖。

边界：非法触发器/动作、重复事件、执行失败、PUT/PATCH 差异。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `WorkflowController_createWorkflow` | `POST /api/workflows` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/workflow.controller.ts#L25) |
| `WorkflowController_deleteWorkflow` | `DELETE /api/workflows/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/workflow.controller.ts#L107) |
| `WorkflowController_getWorkflow` | `GET /api/workflows/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/workflow.controller.ts#L58) |
| `WorkflowController_getWorkflowForShare` | `GET /api/workflows/{id}/share` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/workflow.controller.ts#L69) |
| `WorkflowController_getWorkflowLogs` | `GET /api/workflows/{id}/logs` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/workflow.controller.ts#L119) |
| `WorkflowController_getWorkflowTriggers` | `GET /api/workflows/triggers` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/workflow.controller.ts#L47) |
| `WorkflowController_searchWorkflows` | `GET /api/workflows` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/workflow.controller.ts#L36) |
| `WorkflowController_updateWorkflow` | `PUT /api/workflows/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/workflow.controller.ts#L80) |
| `WorkflowController_updateWorkflowV3` | `PATCH /api/workflows/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/workflow.controller.ts#L96) |

## PLUGIN-01 插件、方法和模板能力发现

前置夹具：固定已安装与禁用插件集、无秘密的模板。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 查询插件与指定插件。
2. 查询可用方法及模板。
3. 切换禁用或未知插件。

验收依据：

- 实际可调用能力与发现结果一致。
- 模板和配置响应不泄露秘密。

边界：未知插件、空结果、权限不足、插件依赖缺失。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PluginController_getPlugin` | `GET /api/plugins/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/plugin.controller.ts#L54) |
| `PluginController_searchPluginMethods` | `GET /api/plugins/methods` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/plugin.controller.ts#L32) |
| `PluginController_searchPlugins` | `GET /api/plugins` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/plugin.controller.ts#L21) |
| `PluginController_searchPluginTemplates` | `GET /api/plugins/templates` | 200 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/plugin.controller.ts#L43) |

## NOTICE-01 用户通知读取、已读更新及删除

前置夹具：两账号各自通知、分页边界。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 列表和读取通知。
2. 单条及批量已读更新。
3. 单条及批量删除。
4. 从其他账号回读。

验收依据：

- 已读、过滤、分页和删除状态持久化。
- 批量只作用于当前账号允许的条目。

边界：未知通知、空批次、重复删除、混合所有权。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `NotificationController_deleteNotification` | `DELETE /api/notifications/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/notification.controller.ts#L83) |
| `NotificationController_deleteNotifications` | `DELETE /api/notifications` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/notification.controller.ts#L45) |
| `NotificationController_getNotification` | `GET /api/notifications/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/notification.controller.ts#L57) |
| `NotificationController_getNotifications` | `GET /api/notifications` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input | [控制器](../../../server/src/controllers/notification.controller.ts#L22) |
| `NotificationController_updateNotification` | `PUT /api/notifications/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/notification.controller.ts#L68) |
| `NotificationController_updateNotifications` | `PUT /api/notifications` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/notification.controller.ts#L33) |

## NOTICE-02 管理员通知、模板及测试邮件

前置夹具：只投递到隔离 SMTP sink 的配置、测试收件用户。
执行配置：`isolated-smtp`；实现状态：planned。

步骤：

1. 读取渲染模板。
2. 创建指定用户通知。
3. 发送测试邮件并从 sink 读取原始 MIME。

验收依据：

- 收件范围、模板变量、正文及投递结果一致。
- 受理成功与邮件实际进入 sink 分别有证据。

边界：模板未知、变量缺失、SMTP 拒绝/超时、普通用户调用。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `NotificationAdminController_createNotification` | `POST /api/admin/notifications` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/notification-admin.controller.ts#L23) |
| `NotificationAdminController_getNotificationTemplateAdmin` | `POST /api/admin/notifications/templates/{name}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/notification-admin.controller.ts#L46) |
| `NotificationAdminController_sendTestEmailAdmin` | `POST /api/admin/notifications/test-email` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/notification-admin.controller.ts#L34) |

## LIBRARY-01 外部图库创建、更新和删除

前置夹具：独立管理员、专属只读输入目录、持久化代表指纹夹具。
执行配置：`isolated-library`；实现状态：planned。

步骤：

1. 创建外部库并设置导入/排除路径。
2. PUT/PATCH 修改并回读。
3. 删除测试图库并检查源文件。

验收依据：

- 库配置、拥有者与指纹关系一致。
- 图库删除不删除挂载源原件，不能用新 checksum 改写既有备份关系。

边界：路径重叠、未知用户、只读根、跨库引用、PUT/PATCH 差异。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `LibraryController_createLibrary` | `POST /api/libraries` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/library.controller.ts#L33) |
| `LibraryController_deleteLibrary` | `DELETE /api/libraries/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/library.controller.ts#L73) |
| `LibraryController_getAllLibraries` | `GET /api/libraries` | 200 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/library.controller.ts#L22) |
| `LibraryController_getLibrary` | `GET /api/libraries/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/library.controller.ts#L44) |
| `LibraryController_updateLibrary` | `PUT /api/libraries/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/library.controller.ts#L55) |
| `LibraryController_updateLibraryV3` | `PATCH /api/libraries/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/library.controller.ts#L66) |

## LIBRARY-02 外部路径校验、扫描及统计终态

前置夹具：专属输入树、只读/离线文件、可控扫描 worker。
执行配置：`isolated-library`；实现状态：planned。

步骤：

1. 校验有效及无效路径。
2. 扫描并等待结束。
3. 读取统计及导入资产。
4. 文件新增/移动/缺失后再次扫描。

验收依据：

- 数量、离线标志、重新导入与锁释放一致。
- 反复扫描幂等；原文件散列不变。

边界：符号链接逃逸、权限拒绝、扫描中取消/重启、并发扫描。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `LibraryController_getLibraryStatistics` | `GET /api/libraries/{id}/statistics` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/library.controller.ts#L98) |
| `LibraryController_scanLibrary` | `POST /api/libraries/{id}/scan` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/library.controller.ts#L110) |
| `LibraryController_validate` | `POST /api/libraries/{id}/validate` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/library.controller.ts#L85) |

## QUEUE-01 队列发现、作业控制、重试及旧管理入口

前置夹具：独立 Valkey、worker、单一测试作业与故障作业。
执行配置：`isolated-queues`；实现状态：planned。

步骤：

1. 列出队列和作业。
2. 经新旧入口暂停/恢复/重试。
3. 等待成功或失败终态。
4. 只清空隔离队列。

验收依据：

- 队列状态、去重、幂等、重试次数和事件一致。
- 清空、暂停及恢复不影响其他实例；历史入口分别保留合同。

边界：无 worker、未知队列、非法命令、失败重入、执行中清空。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `JobController_createJob` | `POST /api/jobs` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/job.controller.ts#L32) |
| `JobController_getQueuesLegacy` | `GET /api/jobs` | 200 | success, unauthenticated, authorization, auth-scheme-parity, legacy-contract | [控制器](../../../server/src/controllers/job.controller.ts#L21) |
| `JobController_runQueueCommandLegacy` | `PUT /api/jobs/{name}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/job.controller.ts#L45) |
| `QueueController_emptyQueue` | `DELETE /api/queues/{name}/jobs` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/queue.controller.ts#L74) |
| `QueueController_getQueue` | `GET /api/queues/{name}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/queue.controller.ts#L33) |
| `QueueController_getQueueJobs` | `GET /api/queues/{name}/jobs` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/queue.controller.ts#L59) |
| `QueueController_getQueues` | `GET /api/queues` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/queue.controller.ts#L22) |
| `QueueController_updateQueue` | `PUT /api/queues/{name}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/queue.controller.ts#L44) |

## CONFIG-01 实例配置、默认值、公开投影及系统状态

前置夹具：独立管理员与普通用户、固定配置、可重启实例。
执行配置：`isolated-admin`；实现状态：planned。

步骤：

1. 读取新旧配置及默认值。
2. 修改允许的选项。
3. 回读公开投影与系统状态。
4. 重启后检查持久化和生效值。

验收依据：

- 新旧入口各自字段/合并规则与基线一致。
- 秘密不进入公开配置；不允许普通用户更改全局选项。

边界：未知键、非法值、部分更新、配置依赖不满足、空默认值。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ConfigAdminController_getAdminConfig` | `GET /api/admin/config` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/config-admin.controller.ts#L14) |
| `ConfigAdminController_getAdminConfigDefaults` | `GET /api/admin/config/defaults` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/config-admin.controller.ts#L25) |
| `ConfigAdminController_updateAdminConfig` | `PUT /api/admin/config` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/config-admin.controller.ts#L36) |
| `ConfigPublicController_getPublicConfig` | `GET /api/public/config` | 200 | success | [控制器](../../../server/src/controllers/config-public.controller.ts#L14) |
| `ConfigPublicController_getPublicConfigDefaults` | `GET /api/public/config/defaults` | 200 | success | [控制器](../../../server/src/controllers/config-public.controller.ts#L25) |
| `SystemConfigController_getConfig` | `GET /api/system-config` | 200 | success, unauthenticated, authorization, auth-scheme-parity, legacy-contract | [控制器](../../../server/src/controllers/system-config.controller.ts#L18) |
| `SystemConfigController_getConfigDefaults` | `GET /api/system-config/defaults` | 200 | success, unauthenticated, authorization, auth-scheme-parity, legacy-contract | [控制器](../../../server/src/controllers/system-config.controller.ts#L33) |
| `SystemConfigController_getStorageTemplateOptions` | `GET /api/system-config/storage-template-options` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/system-config.controller.ts#L63) |
| `SystemConfigController_updateConfig` | `PUT /api/system-config` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, legacy-contract | [控制器](../../../server/src/controllers/system-config.controller.ts#L48) |
| `SystemMetadataController_getReverseGeocodingState` | `GET /api/system-metadata/reverse-geocoding-state` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/system-metadata.controller.ts#L41) |
| `SystemMetadataController_getVersionCheckState` | `GET /api/system-metadata/version-check-state` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/system-metadata.controller.ts#L52) |

## MAINT-01 进入维护模式、维护认证及退出

前置夹具：可销毁实例与独立数据库、有效维护会话。
执行配置：`isolated-maintenance`；实现状态：planned。

步骤：

1. 正常模式读取状态及 detect-install。
2. 进入维护模式并核对凭据。
3. 在维护进程执行允许动作。
4. 退出并恢复普通 API。

验收依据：

- 普通/维护模式下实际注册路由和认证边界分别有证据。
- 正常模式 maintenance login 明确拒绝；进入维护后成功路径仍必须测试。

边界：错误维护 token、过期 cookie、重复进入/退出、进程重启。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `MaintenanceController_detectPriorInstall` | `GET /api/admin/maintenance/detect-install` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/maintenance.controller.ts#L35) |
| `MaintenanceController_getMaintenanceStatus` | `GET /api/admin/maintenance/status` | 200 | success | [控制器](../../../server/src/controllers/maintenance.controller.ts#L24) |
| `MaintenanceController_maintenanceLogin` | `POST /api/admin/maintenance/login` | 201 | success, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/maintenance.controller.ts#L46) |
| `MaintenanceController_setMaintenanceMode` | `POST /api/admin/maintenance` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/maintenance.controller.ts#L57) |

## BACKUP-01 数据库备份列举、下载、上传和恢复

前置夹具：可销毁的 API/DB/worker/文件卷、含已知标记的备份。
执行配置：`disposable-restore`；实现状态：planned。

步骤：

1. 列举并下载指定备份。
2. 校验压缩包和内容散列。
3. 上传测试备份。
4. 进入真实恢复流程并重启回读标记。
5. 删除测试备份。

验收依据：

- 只恢复本测试栈，恢复后用户/资产/迁移状态符合固定快照。
- 恢复受理不等于完成；删除只处理本轮备份文件。

边界：损坏备份、路径穿越、版本不兼容、上传中断、空间不足。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `DatabaseBackupController_deleteDatabaseBackup` | `DELETE /api/admin/database-backups` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/database-backup.controller.ts#L57) |
| `DatabaseBackupController_downloadDatabaseBackup` | `GET /api/admin/database-backups/{filename}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/database-backup.controller.ts#L41) |
| `DatabaseBackupController_listDatabaseBackups` | `GET /api/admin/database-backups` | 200 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/database-backup.controller.ts#L30) |
| `DatabaseBackupController_startDatabaseRestoreFlow` | `POST /api/admin/database-backups/start-restore` | 201 | success, repetition-and-readback | [控制器](../../../server/src/controllers/database-backup.controller.ts#L68) |
| `DatabaseBackupController_uploadDatabaseBackup` | `POST /api/admin/database-backups/upload` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/database-backup.controller.ts#L86) |

## INTEGRITY-01 完整性报告生成结果、下载和删除

前置夹具：独立库内刻意缺失/损坏文件的夹具及报告。
执行配置：`isolated-workers`；实现状态：planned。

步骤：

1. 等待完整性检查终态。
2. 读取摘要及报告列表。
3. 下载 JSON/CSV 或具体文件。
4. 删除本轮报告。

验收依据：

- 报告指向夹具中的真实异常；CSV/文件可独立解析。
- 删除报告不删除媒体或全局其他报告。

边界：未知报告、非法类型、路径穿越、普通用户访问。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `IntegrityAdminController_deleteIntegrityReport` | `DELETE /api/admin/integrity/report/{id}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/integrity-admin.controller.ts#L66) |
| `IntegrityAdminController_getIntegrityReport` | `GET /api/admin/integrity/report` | 200 | success, unauthenticated, authorization, auth-scheme-parity, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/integrity-admin.controller.ts#L38) |
| `IntegrityAdminController_getIntegrityReportCsv` | `GET /api/admin/integrity/report/{type}/csv` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/integrity-admin.controller.ts#L77) |
| `IntegrityAdminController_getIntegrityReportFile` | `GET /api/admin/integrity/report/{id}/file` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/integrity-admin.controller.ts#L50) |
| `IntegrityAdminController_getIntegrityReportSummary` | `GET /api/admin/integrity/summary` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/integrity-admin.controller.ts#L27) |

## FORK-01 已保存搜索规则、目录与拖动排序

前置夹具：两账号、两个目录、多个包含空值的有效规则。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 读取条件目录和现有规则。
2. 创建目录及规则。
3. 更新条件、移动目录并调整位置。
4. 执行保存条件搜索。
5. 删除规则与目录。

验收依据：

- 规则与真实查询结果一致，排序在重启后保留。
- 删除目录的规则归属行为与基线一致。

边界：非法条件、跨账号 ID、重复位置、空目录、并发移动。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SearchPresetController_create` | `POST /api/fork/search-presets` | 201；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search-preset.controller.ts#L23) |
| `SearchPresetController_createFolder` | `POST /api/fork/search-presets/folders` | 201；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search-preset.controller.ts#L35) |
| `SearchPresetController_delete` | `DELETE /api/fork/search-presets/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search-preset.controller.ts#L67) |
| `SearchPresetController_deleteFolder` | `DELETE /api/fork/search-presets/folders/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search-preset.controller.ts#L47) |
| `SearchPresetController_getAll` | `GET /api/fork/search-presets` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/search-preset.controller.ts#L17) |
| `SearchPresetController_getCatalog` | `GET /api/fork/search-presets/catalog` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, empty-bounds-pagination | [控制器](../../../server/src/controllers/search-preset.controller.ts#L29) |
| `SearchPresetController_move` | `PATCH /api/fork/search-presets/{id}/position` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search-preset.controller.ts#L54) |
| `SearchPresetController_update` | `PATCH /api/fork/search-presets/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search-preset.controller.ts#L61) |
| `SearchPresetController_updateFolder` | `PATCH /api/fork/search-presets/folders/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/search-preset.controller.ts#L41) |

## FORK-02 相簿分类与组归属

前置夹具：两个账号、默认分类、多个相簿组。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 读取初始分类。
2. 创建并改名分类。
3. 分配相簿组。
4. 删除分类后回读默认归属。

验收依据：

- 分类只改变组织关系，不改变相簿资产和分享。
- 默认分类与组归属更新一致。

边界：默认分类删除、跨账号组、空名称、重复分配。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `AlbumCategoryController_assign` | `PUT /api/fork/album-categories/group` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album-category.controller.ts#L32) |
| `AlbumCategoryController_create` | `POST /api/fork/album-categories` | 201；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album-category.controller.ts#L25) |
| `AlbumCategoryController_delete` | `DELETE /api/fork/album-categories/{id}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album-category.controller.ts#L47) |
| `AlbumCategoryController_getState` | `GET /api/fork/album-categories` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/album-category.controller.ts#L18) |
| `AlbumCategoryController_rename` | `PATCH /api/fork/album-categories/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/album-category.controller.ts#L40) |

## FORK-03 相似场景完整分组查询

前置夹具：固定完整场景组、部分无权限成员、空组。
执行配置：`isolated`；实现状态：planned。

步骤：

1. 查询包含测试资产的分组。
2. 分页或分批查询完整组。
3. 从另一账号及伙伴身份查询。

验收依据：

- 组完整性、主项、排序与授权裁剪符合现有合同。
- 不能用普通 stack 行为替代场景分组语义。

边界：未知 ID、重复 ID、无权限成员、超限批次。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `SceneStackController_query` | `POST /api/fork/scene-stacks/query` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, repetition-and-readback | [控制器](../../../server/src/controllers/scene-stack.controller.ts#L17) |

## FORK-04 Media AI 审阅可用性、目录和 HTML 快照

前置夹具：许可的只读审阅快照、固定 revision、正常 Web 会话。
执行配置：`isolated-review`；实现状态：planned。

步骤：

1. 检查可用状态。
2. 按 profile 和 revision 翻页。
3. 读取指定详情与 HTML 快照。

验收依据：

- 目录、排序、跨页 revision 和详情一致。
- Web 会话与 API Key 的可用范围按基线分别验收；HTML 不越过账号目录。

边界：功能关闭、快照缺失、过期 revision、limit 0/1/50/51、照片/视频条件混用。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `MediaAiReviewController_available` | `GET /api/fork/media-ai-review/available` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/media-ai-review.controller.ts#L46) |
| `MediaAiReviewController_catalog` | `GET /api/fork/media-ai-review/catalog/{profile}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/media-ai-review.controller.ts#L76) |
| `MediaAiReviewController_catalogDetail` | `GET /api/fork/media-ai-review/catalog/{profile}/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/media-ai-review.controller.ts#L119) |
| `MediaAiReviewController_snapshot` | `GET /api/fork/media-ai-review/snapshot` | 200 | success, unauthenticated, authorization, auth-scheme-parity, stream-or-file | [控制器](../../../server/src/controllers/media-ai-review.controller.ts#L56) |

## FORK-05 Photo Copilot 会话、消息、SSE 与停止

前置夹具：隔离确定性模型提供方、测试照片、启用/关闭配置。
执行配置：`isolated-model-stream`；实现状态：planned。

步骤：

1. 读取能力及会话清单。
2. 新建或恢复会话。
3. 发送消息并消费 SSE 至终态。
4. 断线重连后停止任务。

验收依据：

- 消息、快照、事件顺序和最终状态一致。
- 断开 SSE 不等于停止后台；stop 受理后继续验证任务终止。

边界：功能关闭、提供方超时、会话跨资产/跨账号、重复发送/停止。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PhotoCopilotController_events` | `GET /api/fork/photo-copilot/assets/{assetId}/sessions/{id}/events` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/photo-copilot.controller.ts#L40) |
| `PhotoCopilotController_list` | `GET /api/fork/photo-copilot/assets/{id}/sessions` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/photo-copilot.controller.ts#L25) |
| `PhotoCopilotController_open` | `POST /api/fork/photo-copilot/assets/{id}/sessions` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/photo-copilot.controller.ts#L33) |
| `PhotoCopilotController_send` | `POST /api/fork/photo-copilot/assets/{assetId}/sessions/{id}/messages` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/photo-copilot.controller.ts#L47) |
| `PhotoCopilotController_status` | `GET /api/fork/photo-copilot` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/photo-copilot.controller.ts#L18) |
| `PhotoCopilotController_stop` | `POST /api/fork/photo-copilot/assets/{assetId}/sessions/{id}/stop` | 201 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/photo-copilot.controller.ts#L54) |

## FORK-06 照片后期建议、版本文件与提交

前置夹具：测试原片散列、合法编辑版本、隔离模型和版本目录。
执行配置：`isolated-model-stream`；实现状态：planned。

步骤：

1. 读取项目及资产版本。
2. 生成建议并等待终态。
3. 上传版本并下载指定文件。
4. 提交版本及重试失败版本。

验收依据：

- 版本关系、文件字节、状态迁移及原片保护符合基线。
- 启用/关闭两种配置均验收；提交是否替换展示或原片以源码和基线固定。

边界：恶意文件名/路径穿越、错误格式、跨用户版本、重复提交/重试。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PhotoEditAdviceController_commit` | `POST /api/fork/photo-edit-advice/assets/{assetId}/versions/{id}/commit` | 201；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/photo-edit-advice.controller.ts#L84) |
| `PhotoEditAdviceController_file` | `GET /api/fork/photo-edit-advice/assets/{assetId}/versions/{id}/files/{file}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/photo-edit-advice.controller.ts#L68) |
| `PhotoEditAdviceController_generate` | `POST /api/fork/photo-edit-advice/assets/{id}/generate` | 201；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/photo-edit-advice.controller.ts#L40) |
| `PhotoEditAdviceController_get` | `GET /api/fork/photo-edit-advice/assets/{assetId}/versions/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/photo-edit-advice.controller.ts#L60) |
| `PhotoEditAdviceController_list` | `GET /api/fork/photo-edit-advice/assets/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination | [控制器](../../../server/src/controllers/photo-edit-advice.controller.ts#L32) |
| `PhotoEditAdviceController_projects` | `GET /api/fork/photo-edit-advice` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/photo-edit-advice.controller.ts#L24) |
| `PhotoEditAdviceController_retry` | `POST /api/fork/photo-edit-advice/assets/{assetId}/versions/{id}/retry` | 201；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/photo-edit-advice.controller.ts#L77) |
| `PhotoEditAdviceController_upload` | `POST /api/fork/photo-edit-advice/assets/{id}/versions` | 201；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/photo-edit-advice.controller.ts#L47) |

## HLS-01 官方 HLS 主表、变体、分片及会话释放

前置夹具：小型合成音视频、独立转码 worker、可控容量。
执行配置：`isolated-media`；实现状态：planned。

步骤：

1. 读取主播放表并取得会话。
2. 读取媒体播放表和真实分片。
3. 独立解码验证时间线。
4. 结束会话并确认释放。

验收依据：

- 媒体类型、URI、编码/时长和实际可解码分片一致。
- 会话释放、超时和容量行为有独立证据；不能只比较 m3u8 文本。

边界：跨账号会话、非法变体/文件名、Range、并发限制、停止中的播放。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `VideoStreamController_endSession` | `DELETE /api/assets/{id}/video/stream/{sessionId}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/video-stream.controller.ts#L186) |
| `VideoStreamController_getMainPlaylist` | `GET /api/assets/{id}/video/stream/main.m3u8` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, stream-or-file | [控制器](../../../server/src/controllers/video-stream.controller.ts#L43) |
| `VideoStreamController_getMediaPlaylist` | `GET /api/assets/{id}/video/stream/{sessionId}/{variantIndex}/playlist.m3u8` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, stream-or-file | [控制器](../../../server/src/controllers/video-stream.controller.ts#L72) |
| `VideoStreamController_getSegment` | `GET /api/assets/{id}/video/stream/{sessionId}/{variantIndex}/{filename}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/video-stream.controller.ts#L115) |

## HLS-02 Fork 同次打开的 HLS 会话复用

前置夹具：同资产同打开 ID 与不同打开 ID、低容量配置。
执行配置：`isolated-media`；实现状态：planned。

步骤：

1. 读取能力。
2. 同打开 ID 重复获取主表。
3. 不同 ID 同时打开。
4. 重复释放租约。

验收依据：

- 同次打开复用约定的服务端租约，不因轮询无界创建会话。
- 能力、缓存头、账号隔离和资源释放一致。

边界：重复释放、过期打开 ID、容量满、跨用户 ID。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `ForkVideoPlaybackController_capabilities` | `GET /api/fork/video-playback/capabilities` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, stream-or-file | [控制器](../../../server/src/controllers/fork-video-playback.controller.ts#L17) |
| `ForkVideoPlaybackController_playlist` | `GET /api/fork/video-playback/{id}/{sessionId}/main.m3u8` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, empty-bounds-pagination, stream-or-file | [控制器](../../../server/src/controllers/fork-video-playback.controller.ts#L25) |
| `ForkVideoPlaybackController_release` | `DELETE /api/fork/video-playback/{id}/{sessionId}` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, stream-or-file | [控制器](../../../server/src/controllers/fork-video-playback.controller.ts#L34) |

## HLS-03 Insta360 全景准备、流状态和诊断

前置夹具：有许可的最小 INSV、SDK 可用/不可用、隔离派生目录。
执行配置：`isolated-insta360`；实现状态：planned。

步骤：

1. 读取状态并准备预览。
2. 准备流并等待可用。
3. 读取派生 MP4、分片和播放状态。
4. 提交诊断并检查日志范围。

验收依据：

- 准备状态与真实文件、可解码流和原片散列一致。
- SDK 缺失拒绝与 SDK 可用成功路径分别验证。

边界：非 INSV、文件穿越、重复准备、并发容量、SDK 错误、断流恢复。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `Insta360PreviewController_playback` | `GET /api/fork/insta360-preview/{id}/video.mp4` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/insta360-preview.controller.ts#L53) |
| `Insta360PreviewController_playbackDiagnostic` | `POST /api/fork/insta360-preview/{id}/stream/diagnostic` | 204 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback, stream-or-file | [控制器](../../../server/src/controllers/insta360-preview.controller.ts#L87) |
| `Insta360PreviewController_prepare` | `POST /api/fork/insta360-preview/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/insta360-preview.controller.ts#L44) |
| `Insta360PreviewController_prepareStream` | `POST /api/fork/insta360-preview/{id}/stream` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/insta360-preview.controller.ts#L74) |
| `Insta360PreviewController_status` | `GET /api/fork/insta360-preview/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/insta360-preview.controller.ts#L36) |
| `Insta360PreviewController_streamFile` | `GET /api/fork/insta360-preview/{id}/stream/{filename}` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, stream-or-file | [控制器](../../../server/src/controllers/insta360-preview.controller.ts#L96) |
| `Insta360PreviewController_streamStatus` | `GET /api/fork/insta360-preview/{id}/stream` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input | [控制器](../../../server/src/controllers/insta360-preview.controller.ts#L66) |

## POLICY-01 Fork 流水线策略及管理命令

前置夹具：独立队列、管理员、明确终态的测试作业。
执行配置：`isolated-queues`；实现状态：planned。

步骤：

1. 读取策略。
2. 对命名流水线执行允许命令。
3. 读取实际控制状态和任务变化。

验收依据：

- 只影响指定流水线，策略、持久化开关及任务生命周期一致。
- 禁用后已有持久化引用和恢复资料仍有效。

边界：未知流水线、非法命令、重复命令、普通用户。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `PipelineController_command` | `PUT /api/admin/fork/pipeline/{name}` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/pipeline.controller.ts#L30) |
| `PipelineController_getPolicy` | `GET /api/admin/fork/pipeline` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/pipeline.controller.ts#L23) |

## POLICY-02 Fork 时间线日期修复控制与进度

前置夹具：独立 1970 年媒体、旁车锁定、扫描检查点。
执行配置：`isolated-library`；实现状态：planned。

步骤：

1. 读取日期处理进度。
2. 启动/暂停/恢复允许的命令。
3. 等待终态并回读日期和旁车。

验收依据：

- 进度检查点、失败和最终日期一致。
- 暂停/重启不丢失已记录的锁定与恢复资料。

边界：空库、错误命令、重复启动、任务失败/重入。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `TimelineDateController_command` | `PUT /api/admin/fork/timeline-date` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/timeline-date.controller.ts#L29) |
| `TimelineDateController_getProgress` | `GET /api/admin/fork/timeline-date` | 200；正文待捕获 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/timeline-date.controller.ts#L22) |

## POLICY-03 Fork iPhone 备份进度、控制及引用保护

前置夹具：独立外部库根、历史根、已存在内容和不同客户端指纹。
执行配置：`isolated-library`；实现状态：planned。

步骤：

1. 读取进度。
2. 执行允许的备份控制命令。
3. 通过实际上传驱动备份。
4. 重启后核对引用和处理进度。

验收依据：

- 状态、代表指纹、引用关系及文件散列一致。
- 关闭策略不会使已持久化的客户端备份关系失效。

边界：缺失根目录、越界/重叠路径、并发相同内容、离线/删除引用、普通用户。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `IphoneBackupController_command` | `PUT /api/admin/fork/iphone-backup` | 200 | success, unauthenticated, authorization, auth-scheme-parity, scope-isolation, invalid-input, repetition-and-readback | [控制器](../../../server/src/controllers/iphone-backup.controller.ts#L23) |
| `IphoneBackupController_getProgress` | `GET /api/admin/fork/iphone-backup` | 200 | success, unauthenticated, authorization, auth-scheme-parity | [控制器](../../../server/src/controllers/iphone-backup.controller.ts#L16) |

## FUTO-01 备份模块设备授权、会话和访问票据

前置夹具：隔离备份账号提供方、两个设备和维护 token。
执行配置：`isolated-futo`；实现状态：planned。

步骤：

1. 启动连接账号及登录设备授权。
2. 轮询有效/未完成授权。
3. 建立备份会话并创建票据。
4. 到期后重复访问。

验收依据：

- Immich 全局管理员守卫与模块内部会话守卫叠加关系按真实基线验证。
- 票据、Cookie、到期与重放规则一致。

边界：无权管理员、错误设备 code、过期票据、错误维护 token。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoAuthController_connectDeviceAuthorize` | `POST /api/futo-backups/auth/oidc/device/authorize` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/auth.controller.js:55` |
| `FutoAuthController_connectDeviceToken` | `POST /api/futo-backups/auth/oidc/device/token` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/auth.controller.js:67` |
| `FutoAuthController_createSession` | `POST /api/futo-backups/auth/session` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/auth.controller.js:109` |
| `FutoAuthController_createTicket` | `POST /api/futo-backups/auth/ticket` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/auth.controller.js:126` |
| `FutoAuthController_sessionDeviceAuthorize` | `POST /api/futo-backups/auth/session/device/authorize` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/auth.controller.js:81` |
| `FutoAuthController_sessionDeviceToken` | `POST /api/futo-backups/auth/session/device/token` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/auth.controller.js:94` |

## FUTO-02 备份后端、配置和文件系统浏览

前置夹具：专用备份根目录、无外网本地后端、只含合成文件。
执行配置：`isolated-futo`；实现状态：planned。

步骤：

1. 列出后端并创建本地后端。
2. 读取/修改备份配置。
3. 浏览允许根目录及子目录。

验收依据：

- 实际目录与后端配置一致，秘密字段不回传。
- 路径浏览不可越过专用根，不能操作家目录或真实备份。

边界：路径穿越、符号链接、不可写后端、错误配置。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoBackendController_createLocalBackend` | `POST /api/futo-backups/backend/local` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/backend.controller.js:41` |
| `FutoBackendController_getBackends` | `GET /api/futo-backups/backend` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/backend.controller.js:29` |
| `FutoConfigController_getConfig` | `GET /api/futo-backups/config` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/config.controller.js:29` |
| `FutoConfigController_updateConfig` | `PUT /api/futo-backups/config` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/config.controller.js:41` |
| `FutoFilesystemController_getFileListing` | `GET /api/futo-backups/fs` | 200；正文待捕获 | success, unauthenticated, authorization, invalid-input, empty-bounds-pagination | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/filesystem.controller.js:26` |

## FUTO-03 备份集成、数据库转储及回滚

前置夹具：完全可销毁的 Immich 栈、独立 restic 仓库和数据库。
执行配置：`disposable-restore`；实现状态：planned。

步骤：

1. 读取集成状态。
2. 配置集成和数据库转储。
3. 记录或忽略测试警告。
4. 启动真实回滚并等待标记恢复。

验收依据：

- 转储、回滚受理、真实终态与恢复后的标记形成证据链。
- 不能向现有生产备份目录或服务发起操作。

边界：备份缺失、数据库不兼容、转储失败、并发回滚。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoIntegrationsController_configureImmichDatabaseDump` | `POST /api/futo-backups/integrations/immich/database-dump` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/integrations.controller.js:92` |
| `FutoIntegrationsController_configureImmichIntegration` | `POST /api/futo-backups/integrations/immich` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/integrations.controller.js:67` |
| `FutoIntegrationsController_getImmichBackupStatus` | `GET /api/futo-backups/integrations/immich/status` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/integrations.controller.js:55` |
| `FutoIntegrationsController_getIntegrations` | `GET /api/futo-backups/integrations` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/integrations.controller.js:43` |
| `FutoIntegrationsController_ignoreImmichDatabaseDumpWarning` | `POST /api/futo-backups/integrations/immich/database-dump/ignore-warning` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/integrations.controller.js:80` |
| `FutoIntegrationsController_startImmichRollback` | `POST /api/futo-backups/integrations/immich/rollback` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/integrations.controller.js:105` |

## FUTO-04 备份任务列表、取消和脱敏日志下载

前置夹具：正在执行及已经结束的隔离备份作业。
执行配置：`isolated-futo`；实现状态：planned。

步骤：

1. 读取任务列表和详情。
2. 取消确实运行中的任务。
3. 下载普通日志和支持日志。

验收依据：

- 取消终态、资源释放及任务详情一致。
- 日志可解析且支持日志脱敏，不把真实秘密放入夹具。

边界：任务已结束、未知 ID、重复取消、日志缺失。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoJobController_cancelJob` | `DELETE /api/futo-backups/jobs/{id}` | 204；正文待捕获 | success, unauthenticated, authorization, scope-isolation, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/job.controller.js:94` |
| `FutoJobController_downloadJobLog` | `GET /api/futo-backups/jobs/{id}/download` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, stream-or-file | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/job.controller.js:109` |
| `FutoJobController_downloadJobSupportLog` | `GET /api/futo-backups/jobs/{id}/support-log/download` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, stream-or-file | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/job.controller.js:124` |
| `FutoJobController_getJob` | `GET /api/futo-backups/jobs/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/job.controller.js:80` |
| `FutoJobController_getJobs` | `GET /api/futo-backups/jobs` | 200；正文待捕获 | success, unauthenticated, authorization, invalid-input | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/job.controller.js:67` |

## FUTO-05 备份引导、恢复密钥、遥测选择与恢复续行

前置夹具：全新备份状态、合成恢复密钥、无外发遥测替身。
执行配置：`isolated-futo-external`；实现状态：planned。

步骤：

1. 读取引导状态。
2. 读取/导入并确认恢复密钥。
3. 跳过额外配置或选择遥测。
4. 恢复后继续并报告合成错误。

验收依据：

- 密钥生命周期、引导标记和恢复续行一致。
- 遥测/错误报告只进入隔离接收端，不外发用户资料。

边界：错误/旧恢复密钥、重复确认、报告接收方不可用。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoOnboardingController_confirmRecoveryKey` | `POST /api/futo-backups/onboarding/recovery-key` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/onboarding.controller.js:88` |
| `FutoOnboardingController_continueAfterRestore` | `POST /api/futo-backups/onboarding/restore/continue` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/onboarding.controller.js:124` |
| `FutoOnboardingController_currentRecoveryKey` | `GET /api/futo-backups/onboarding/recovery-key` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/onboarding.controller.js:62` |
| `FutoOnboardingController_enableTelemetry` | `POST /api/futo-backups/onboarding/telemetry` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/onboarding.controller.js:112` |
| `FutoOnboardingController_importRecoveryKey` | `PUT /api/futo-backups/onboarding/recovery-key` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/onboarding.controller.js:74` |
| `FutoOnboardingController_onboardingStatus` | `GET /api/futo-backups/onboarding` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/onboarding.controller.js:48` |
| `FutoOnboardingController_reportError` | `POST /api/futo-backups/onboarding/report-error` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/onboarding.controller.js:136` |
| `FutoOnboardingController_skipOnboardingExtraConfig` | `POST /api/futo-backups/onboarding/skip` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/onboarding.controller.js:100` |

## FUTO-06 备份仓库创建、导入、后端变更及删除同步

前置夹具：专用空仓库及已有合成备份仓库、两个本地测试后端。
执行配置：`isolated-futo`；实现状态：planned。

步骤：

1. 创建及检查仓库。
2. 执行一次备份并等待任务终态。
3. 检查导入并导入合成仓库。
4. 修改配置/主后端。
5. 删除并同步删除状态。

验收依据：

- 仓库状态、后端文件及任务产物一致。
- 仓库删除只允许本轮独占目录，原始夹具散列保持。

边界：恢复密码错误、同仓库并发、导入重复、只读后端。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoRepositoryController_checkImportRepository` | `GET /api/futo-backups/repository/{id}/import` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:169` |
| `FutoRepositoryController_createBackup` | `POST /api/futo-backups/repository/{id}` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:155` |
| `FutoRepositoryController_createRepository` | `POST /api/futo-backups/repository` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:72` |
| `FutoRepositoryController_deleteRepository` | `DELETE /api/futo-backups/repository/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:129` |
| `FutoRepositoryController_getRepositories` | `GET /api/futo-backups/repository` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:87` |
| `FutoRepositoryController_importRepository` | `POST /api/futo-backups/repository/{id}/import` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:184` |
| `FutoRepositoryController_inspectRepositories` | `GET /api/futo-backups/repository/inspect` | 200；正文待捕获 | success, unauthenticated, authorization, invalid-input | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:99` |
| `FutoRepositoryController_reconfigureRepositoryPrimaryBackend` | `PUT /api/futo-backups/repository/{id}/backend` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:199` |
| `FutoRepositoryController_syncRepositoryDeletion` | `POST /api/futo-backups/repository/{id}/sync-deletion` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:142` |
| `FutoRepositoryController_updateRepository` | `PATCH /api/futo-backups/repository/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:113` |

## FUTO-07 备份快照浏览、保留清理及恢复

前置夹具：两个已知文件树版本及其快照、独立恢复目录。
执行配置：`disposable-restore`；实现状态：planned。

步骤：

1. 列出快照和文件树。
2. 恢复整个快照和指定恢复点。
3. 独立读取恢复文件散列。
4. 忘记快照并 prune 后再列出。

验收依据：

- 恢复内容、路径范围、保留策略及实际空间状态符合基线。
- 任务终态与恢复文件共同证明完成。

边界：不存在快照、路径穿越、恢复中取消、失败后重试。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoRepositoryController_forgetSnapshot` | `DELETE /api/futo-backups/repository/{id}/snapshots/{snapshot}` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:277` |
| `FutoRepositoryController_getSnapshotListing` | `GET /api/futo-backups/repository/{id}/snapshots/{snapshot}/listing` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, empty-bounds-pagination | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:293` |
| `FutoRepositoryController_getSnapshots` | `GET /api/futo-backups/repository/{id}/snapshots` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:213` |
| `FutoRepositoryController_pruneRepository` | `POST /api/futo-backups/repository/{id}/snapshots/prune` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:227` |
| `FutoRepositoryController_restoreFromPoint` | `POST /api/futo-backups/repository/{id}/snapshots/{snapshot}/restore-from-point` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:258` |
| `FutoRepositoryController_restoreSnapshot` | `POST /api/futo-backups/repository/{id}/snapshots/{snapshot}` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/repository.controller.js:241` |

## FUTO-08 备份计划创建、修改和撤销

前置夹具：隔离时钟/时区、专用仓库、无真实数据的调度器。
执行配置：`isolated-futo`；实现状态：planned。

步骤：

1. 创建计划并读取。
2. 更新时间和启用状态。
3. 推进时钟验证一次触发。
4. 删除后确认不再触发。

验收依据：

- 计划持久化、时区、任务去重和撤销一致。
- 生产不注册任何计划。

边界：错误表达式、DST 边界、重复计划、运行中删除。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoScheduleController_createSchedule` | `POST /api/futo-backups/schedule` | 201；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/schedule.controller.js:36` |
| `FutoScheduleController_getSchedules` | `GET /api/futo-backups/schedule` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/schedule.controller.js:49` |
| `FutoScheduleController_removeSchedule` | `DELETE /api/futo-backups/schedule/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/schedule.controller.js:77` |
| `FutoScheduleController_updateSchedule` | `PATCH /api/futo-backups/schedule/{id}` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/schedule.controller.js:61` |

## FUTO-09 备份支持模式的启用、范围和关闭

前置夹具：隔离支持接收端、合成诊断资料、固定到期时间。
执行配置：`isolated-futo-external`；实现状态：planned。

步骤：

1. 读取关闭状态。
2. 启用约定的支持会话。
3. 观察到期并关闭。

验收依据：

- 可访问资料范围、到期、关闭及秘密脱敏符合基线。
- 不与真实支持人员或第三方服务通信。

边界：未授权、重复开启、无效期限、接收端不可用。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoSupportModeController_getSupportMode` | `GET /api/futo-backups/support-mode` | 200；正文待捕获 | success, unauthenticated, authorization | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/supportMode.controller.js:29` |
| `FutoSupportModeController_updateSupportMode` | `PUT /api/futo-backups/support-mode` | 200；正文待捕获 | success, unauthenticated, authorization, scope-isolation, invalid-input, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/supportMode.controller.js:41` |

## FUTO-10 开发重置入口在生产拒绝、在测试中可恢复

前置夹具：两份可销毁栈：production 和 development 配置。
执行配置：`disposable-futo-debug`；实现状态：planned。

步骤：

1. 在 production 配置调用重置并确认拒绝。
2. 在 development 配置写入合成状态后重置。
3. 重新初始化并回读。

验收依据：

- 生产拒绝与开发真实清空分别验收，不以错误状态代替成功路径。
- 重置只触及该模块专属测试状态。

边界：普通用户、重复重置、运行中任务、重启恢复。

| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |
| --- | --- | --- | --- | --- |
| `FutoDevelopmentController_resetOrchestrator` | `POST /api/futo-backups/debug/reset` | 201；正文待捕获 | success, unauthenticated, authorization, repetition-and-readback | [锁定依赖清单](../../test/compatibility/supplemental-routes.json)；`@futo-org/backups-orchestrator-api@1.18.1/dist/controllers/development.controller.js:22` |

## 维护模式的同路径合同变体

下列路由在维护进程中由不同控制器和维护守卫承接。状态码、公开/维护身份、正文及任务行为必须单独捕获，不能从正常进程通过推断维护进程通过。

| 维护操作 | 请求 | 对应正常操作 | 维护源码声明成功码 | 身份 | 源码 |
| --- | --- | --- | --- | --- | --- |
| `MaintenanceWorkerController_getServerConfig` | `GET /api/server/config` | `ServerController_getServerConfig` | 200 | 维护进程公开分支，仍需校验响应范围 | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L47) |
| `MaintenanceWorkerController_pingServer` | `GET /api/server/ping` | `ServerController_pingServer` | 200 | 维护进程公开分支，仍需校验响应范围 | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L52) |
| `MaintenanceWorkerController_getServerVersion` | `GET /api/server/version` | `ServerController_getServerVersion` | 200 | 维护进程公开分支，仍需校验响应范围 | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L57) |
| `MaintenanceWorkerController_listDatabaseBackups` | `GET /api/admin/database-backups` | `DatabaseBackupController_listDatabaseBackups` | 200 | 维护 token | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L63) |
| `MaintenanceWorkerController_downloadDatabaseBackup` | `GET /api/admin/database-backups/{filename}` | `DatabaseBackupController_downloadDatabaseBackup` | 200 | 维护 token | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L70) |
| `MaintenanceWorkerController_deleteDatabaseBackup` | `DELETE /api/admin/database-backups` | `DatabaseBackupController_deleteDatabaseBackup` | 200 | 维护 token | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L81) |
| `MaintenanceWorkerController_uploadDatabaseBackup` | `POST /api/admin/database-backups/upload` | `DatabaseBackupController_uploadDatabaseBackup` | 201 | 维护 token | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L88) |
| `MaintenanceWorkerController_maintenanceStatus` | `GET /api/admin/maintenance/status` | `MaintenanceController_getMaintenanceStatus` | 200 | 维护进程公开分支，仍需校验响应范围 | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L98) |
| `MaintenanceWorkerController_detectPriorInstall` | `GET /api/admin/maintenance/detect-install` | `MaintenanceController_detectPriorInstall` | 200 | 维护进程公开分支，仍需校验响应范围 | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L103) |
| `MaintenanceWorkerController_maintenanceLogin` | `POST /api/admin/maintenance/login` | `MaintenanceController_maintenanceLogin` | 201 | 维护进程公开分支，仍需校验响应范围 | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L108) |
| `MaintenanceWorkerController_setMaintenanceMode` | `POST /api/admin/maintenance` | `MaintenanceController_setMaintenanceMode` | 201 | 维护 token | [控制器](../../../server/src/maintenance/maintenance-worker.controller.ts#L123) |

## OpenAPI 之外的替换门禁

### X-01 Socket.IO 握手、事件、重连与用户房间隔离

通过 /api/socket.io 的真实 Socket.IO 协议验证鉴权、更新/删除/任务事件、重连和跨账号隔离；不能用裸 WebSocket echo 替代。
源码：`server/src/repositories/websocket.repository.ts`。

### X-02 API 进程启动、就绪、优雅退出和在途请求

相同公开启动参数下验证依赖未就绪、SIGTERM、流和上传在途、资源释放与再次启动；不替换 worker 来掩盖协议不兼容。
源码：`server/src/workers/api.ts`。

### X-03 保留 worker 的数据库、队列和事件合同

API 使用现有模式、作业名称/载荷和事件驱动未修改的 worker；真实任务终态及文件产物证明兼容。禁止自动迁移正式数据库。
源码：`server/src/workers/microservices.ts`。

### X-04 HTTP 全局语义与反向代理

核对 /api 前缀例外、HEAD/OPTIONS/CORS、错误封套、Cookie、Origin/Host/代理头、正文限额及断开连接行为。
源码：`server/src/app.common.ts`。

### X-05 网页静态资源与路由承接

明确 Go 容器是否继续承接现有 SSR/静态入口；未改网页在原入口加载、深链刷新、登录及资源请求必须正常。
源码：`server/src/services/api.service.ts`。

### X-06 官方客户端和 Remmich 的真实路径

固定客户端版本执行登录、上传判重、增量同步、Live Photo、播放下载和删除重试；HTTP 与 Schema 测试不能代替该验收。
源码：`ios/AGENTS.md`。

### X-07 媒体与旁车的文件安全

所有夹具记录初始及结束 SHA-256；外部库只读源、引用代表文件、原片和已恢复备份关系在并发/失败/重启下保持约定。
源码：`server/src/services/asset-media.service.ts`。

### X-08 依赖故障、并发和可恢复性

分别注入数据库/Valkey/模型/磁盘暂时故障、超时及响应丢失，验证真实失败类别、有限重试、去重和恢复；不以跳过失败换取通过。
源码：`server/src/services/sync.service.ts`。

### X-09 备份模块的实时通信与独立代理协议

验证 /api/futo-backups/socket.io 的正常模式管理员认证与维护模式认证、作业事件及重连；依赖包的 restic proxy/后端 HTTP 交互使用独立协议夹具，不由 53 条控制器路由替代。
源码：`server/src/app.module.ts`。

