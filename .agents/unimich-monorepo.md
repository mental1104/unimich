# Unimich 单仓维护与品牌兼容

2026-12-04，个人 Immich Fork 与 Remmich iOS 客户端统一使用 **Unimich** 品牌，定位为“面向所有平台、以自托管相册为唯一事实源”。GitHub 仓库现为 [mental1104/unimich](https://github.com/mental1104/unimich)，保留原仓库重命名历史。仓库此前由原 `mental1104/immich` 直接重命名，仓库 ID 为 `1369344141`，保留提交、分支和上游关系。旧独立 Remmich 仓库保留历史参考用途，不再作为个人产品的日常开发入口。

## 目录与构建

| 目录 | 职责 | 根目录入口 |
| --- | --- | --- |
| `server/` | API / worker 共用 Go Module，pgx + sqlc + chi；结构见 [后端说明](../server/README.md) | `./unimich api build`、`./unimich worker build`、`./unimich api check` |
| `server/src/` | TypeScript 参考 API、原 worker、已有数据库迁移 | 保留 `server/mise.toml` 的构建与检查任务 |
| `webui/` | Unimich Web，SvelteKit，使用本仓库 SDK | `./unimich web build`、`./unimich web check` |
| `ios/` | Unimich iPhone/iPad 客户端，普通 Git 目录 | `./unimich ios build`、`./unimich ios check` |
| `package/sdk/`、`openapi/` | 共享 API 契约和 SDK | Web 入口先构建 SDK；生成链使用迁移后的目录 |
| `server/test/compatibility/` | Go/TypeScript HTTP 对照及验收 | 沿用已有隔离栈和运行器 |

当前仅维护 `ios/` 原生客户端，旧 Flutter 工具链已移除。Go 模块已提升至 `server/`；原 TS worker 和迁移源码继续保留，镜像切换与移除 TS 后端不随本轮目录整理执行。

不再增加 `clients/`、第二个 Go 服务目录或重复客户端仓库。2026-12-07 按用户要求，将现有 Go 重构整合到 `main` 和 `dev`。`main` 维护产品稳定版本，`dev` 集成后续开发；原 TypeScript `dev` 固定在维护标签 `unimich-typescript-maintenance-20261207`（`dae0ca73b0a2d6310fa7005c53cac697ff73d7d0`）。分支整合不触发本地生产部署，未上线的 worker 空闲 CPU 优化仍需独立部署。

运行入口需要对应工具：Go 1.27.4（也可通过 `GO` 指定现有工具链）、锁定的 pnpm/Node，以及 iOS 所需的 macOS/Xcode。首次 Web 构建前执行 `corepack pnpm --filter immich-web --filter @immich/sdk install --frozen-lockfile`。Go 二进制输出到 `build/unimich-api`；Web 保留原构建输出目录；iOS 构建使用现有 `Unimich.xcodeproj` 和 `Remmich` scheme，不改变签名设置。检查入口只执行开发检查，不部署、不迁移数据、不清理媒体。

## 展示品牌与兼容标识

Web 页标题、导航与分享页字标、登录页、PWA 名称使用 Unimich。Web 在加载翻译时只覆盖自有页面文案，不修改与官方移动端共享的 `i18n/` 源；官方 Immich 资源、购买与支持、Android 客户端、My Immich 名称保留原归属。图形沿用既有资源，本轮只改文字品牌。

iOS 安装后的显示名称、登录页、个人页与自有界面文案使用 Unimich。以下标识保持原值：

| 标识 | 保持原因 |
| --- | --- |
| `io.github.espeonblue.Remmich` 及测试 Bundle ID | 保持安装升级和沙箱归属；发布时还需沿用原签名团队与权限 |
| Keychain service、后台任务与后台传输标识、UserDefaults 键 | 保留登录、任务、语言与偏好恢复入口 |
| `Remmich` 应用支持目录、缓存命名空间、SQLite 布局 | 保留本地索引和缓存，不把品牌更新变成数据迁移 |
| 系统“照片”中的 `Remmich` 相簿及保存收据 | 保留旧保存、重试与本机浏览的资源定位；界面中提及该相簿时仍显示其实际名称 |
| `ios/Unimich*` 工程、模块、scheme 与资源名 | 按用户 2026-12-11 确认统一命名；脚本与 CI 同步引用，保留旧 Bundle ID、证书及持久化标识以兼容现有数据 |
| SideStore source identifier 与 app bundleIdentifier | 保持既有源与安装身份；可见名称及单仓内容 URL 已更新 |
| 数据库、卷与媒体路径、容器与镜像名、`IMMICH_*` 环境变量 | 与当前部署、原 worker 和既有备份配置兼容 |
| `/api`、鉴权、Cookie、Redis/BullMQ 键、OpenAPI operationId、SDK 包名与 Go module path | 本轮不改变协议与代码导入契约，HTTP 验收继续沿用 |

服务器 OpenAPI 的展示标题改为 Unimich，生成器、文件名、路径及 API 内容保持既有生成链。不会手工修改生成的 SDK 或冻结的验收证据。Go 重构接口数量和通过率不因改名增加，最新实际结果仍以 [实现进度](https://github.com/mental1104/unimich/blob/0e6e6b976320abfe53d54cce2eaa8c0f42a5284c/docs/go-api/implementation-progress.md) 为准。

## 部署与后续决定

检查时线上 `immich_server` 运行 `immich-server:remove-photo-edit-nav-20261202`，来源为现有 homelab Compose。Go 镜像仅在独立验收栈运行。本轮不修改生产 Compose、域名、数据库、存储或真实图库，不构建或发布生产镜像，不更新设备安装。品牌变化需要后续经批准的 Web/服务端发布和 iOS 签名安装才能在线上出现。

仍需在相应发布前决定并验证：SideStore 新 URL 的发布与旧源订阅跳转、GitHub 仓库改名后的外部 webhook/runner/发布权限，以及真实设备同 Bundle ID、同签名的升级结果。系统相簿名、缓存路径和 Bundle ID 当前均保留；未来如需改名，应单独设计迁移并验证旧收据、凭据与数据恢复。

根目录与 `ios/` 的许可证及上游版权保留。Unimich 服务端/Web 来源于 [immich-app/immich](https://github.com/immich-app/immich)，iOS 来源于 [Ender-Wang/Remmich](https://github.com/Ender-Wang/Remmich)；上游产品、依赖、历史记录和来源说明不作机械改名。

## 本轮检查记录

- 根构建入口：Shell 语法检查通过；Go vet、test、api build 通过，产物为 build/unimich-api。Go test 成功不代表 HTTP 全量验收通过；本轮未重复运行与品牌无关的全量 HTTP 套件。
- Web：依赖按 frozen-lockfile 安装，SDK 构建、TypeScript 检查、Svelte 检查和生产构建通过。Svelte 检查为 0 错误、0 警告；构建仍报告既有 alias 弃用、tsconfig paths 与大 chunk 提示。
- 品牌专项：Chromium/Vitest 2 个用例通过，覆盖中英文登录品牌、上游购买/官方资源不改、共享翻译源不变及 ICU/富文本/URL 保真。首次浏览器运行因镜像和 Playwright 版本不匹配未执行测试；安装锁定版本浏览器后重跑通过。
- iOS 静态核验：两种语言共 1856 个文案键及占位符匹配；Bundle ID 与 SideStore 身份不变；Keychain、SQLite、系统相簿定位、缓存、后台同步等 6 个高风险文件逐字匹配本轮起点。SideStore 内容 URL 均对应本仓库实际文件。
- iOS 编译入口已尝试，NAS 缺少 xcodebuild，未执行编译、签名、模拟器或真机升级验收。
- git diff --check 通过；未修改 .github/workflows、mobile、共享 i18n 源、许可证或锁文件；原有 HLS 两个文件的其他任务改动保持。

## Unimich 名称确认

2026-12-04，项目正式名称确定为 **Unimich**，替代尚未发布的 Immix 展示名称。构建与检查统一使用 `./unimich`，旧命令入口已删除。GitHub 当前仓库地址仍是 `mental1104/immix`，因此现有仓库链接与 SideStore 内容地址保留有效地址；尚未执行远端仓库再次改名。现有本地工作区路径不搬迁，继续原位推进 Go 重构。

“所有平台”是产品定位；当前可维护模块是服务端、Web 与个人 iOS 客户端，不表示新增原生客户端或已经完成全部平台支持。旧名称 Immix 的历史查重不构成 Unimich 的名称或商标核验。

## Unimich 本轮验证

- `./unimich api check`、`./unimich api build` 通过，产物为 `build/unimich-api`；Shell 语法检查通过，旧 `immix` 入口和旧文档跳转文件已删除，当前开发说明无旧命令引用。
- Web TypeScript、Svelte 检查与生产构建通过；Svelte 为 0 错误、0 警告。Chromium 品牌专项 2/2 通过。首次本机浏览器因缺少 libatk 未启动，随后使用现有 Playwright 容器及锁定浏览器重跑通过；既有 alias、tsconfig 和 chunk 提示保留。
- 两种语言各 1856 个资源键及格式占位符匹配；Bundle ID 和 SideStore 安装身份与当前 HEAD 相同。iOS 检查入口实际尝试后因 NAS 缺少 swiftc 停止，编译、签名和真机升级未验证。
- `git diff --check` 通过，原有两份 HLS 修改保持。本轮未新增功能、重跑无关完整 HTTP 套件、提交、推送或部署；线上名称尚未更新。
