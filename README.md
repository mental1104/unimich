# Unimich

<img src="webui/static/icon.svg" width="96" alt="Unimich 标志" />

以自托管相册为唯一事实源的照片与视频管理平台，当前客户端面向 Web 和原生 iPhone/iPad。服务端、Web 和 iPhone/iPad 客户端在同一仓库维护。服务端与 Web 基于 Immich，iOS 客户端源自 Remmich；上游版权和许可证保留。

仓库：[mental1104/unimich](https://github.com/mental1104/unimich)。`main` 维护产品稳定版本，`dev` 集成日常开发，两者包含 Go API、Web 和 iOS。当前移动端只维护 `ios/` 的 Swift 原生客户端，暂停 Android；旧 Flutter/Dart 客户端及专用工具链已从产品代码移除，历史仍可从 Git 恢复。

原 TypeScript `dev` 保留在维护标签 [`unimich-typescript-maintenance-20261207`](https://github.com/mental1104/unimich/tree/unimich-typescript-maintenance-20261207)。

| 模块 | 入口 |
| --- | --- |
| Go API / worker | [分层与构建](server/README.md) · [验收进度](server/docs/go-api/implementation-progress.md) |
| Go worker 与历史数据库兼容资料 | [server/](server/) |
| Web | [webui/](webui/README.md) |
| Resolve 与 Affinity 桌面选片工具 | [editor-bridge/](editor-bridge/README.md) |
| iOS | [ios/](ios/README.md) |
| API 契约 | [完整 OpenAPI](openapi/README.md) |

后台 worker 已接入完整 Go 运行入口；原 Nest/TypeScript 服务源码和产品启动器已移除，历史迁移及 schema 兼容资料保留在 `server/db/history/`。Web 和共享 SDK 仍使用 TypeScript，不属于旧后端删除范围。独立 Docusaurus 文档站已移除，运维与契约说明随对应组件维护。

从仓库根目录运行 `./unimich api build`、`./unimich web build` 或 `./unimich ios build`；对应检查使用 `check`。依赖准备、保留标识和部署边界见 [单仓维护与品牌兼容](.agents/unimich-monorepo.md)。这些入口不会部署或迁移数据。

原生 Go API 已上线；完整 Go worker 的部署状态见根目录 `change.log`。范围内基础 HTTP 回归为 809/809；经用户同意暂时停用 8 个未迁移 AI 评审/Copilot 路由。详见[上线与回退记录](server/docs/go-api/spectrum-and-deployment-r316.md)。Bundle ID、数据库和存储路径、协议、SDK 及现有安装身份保持兼容。

<details>
<summary>上游 Immich 项目说明与来源（保留原文）</summary>

<p align="center"> 
  <br/>
  <a href="https://opensource.org/license/agpl-v3"><img src="https://img.shields.io/badge/License-AGPL_v3-blue.svg?color=3F51B5&style=for-the-badge&label=License&logoColor=000000&labelColor=ececec" alt="License: AGPLv3"></a>
  <a href="https://discord.immich.app">
    <img src="https://img.shields.io/discord/979116623879368755.svg?label=Discord&logo=Discord&style=for-the-badge&logoColor=000000&labelColor=ececec" alt="Discord"/>
  </a>
  <br/>
  <br/>
</p>

<p align="center">
<img src="doc/design/immich-logo-stacked-light.svg" width="300" title="Login With Custom URL">
</p>
<h3 align="center">High performance self-hosted photo and video management solution</h3>
<br/>
<a href="https://immich.app">
<img src="doc/design/immich-screenshots.png" title="Main Screenshot">
</a>
<br/>

<p align="center">
  <a href="doc/readme_i18n/README_ca_ES.md">Català</a>
  <a href="doc/readme_i18n/README_es_ES.md">Español</a>
  <a href="doc/readme_i18n/README_fr_FR.md">Français</a>
  <a href="doc/readme_i18n/README_it_IT.md">Italiano</a>
  <a href="doc/readme_i18n/README_ja_JP.md">日本語</a>
  <a href="doc/readme_i18n/README_ko_KR.md">한국어</a>
  <a href="doc/readme_i18n/README_de_DE.md">Deutsch</a>
  <a href="doc/readme_i18n/README_nl_NL.md">Nederlands</a>
  <a href="doc/readme_i18n/README_tr_TR.md">Türkçe</a>
  <a href="doc/readme_i18n/README_zh_CN.md">简体中文</a>
  <a href="doc/readme_i18n/README_zh_TW.md">正體中文</a>
  <a href="doc/readme_i18n/README_uk_UA.md">Українська</a>
  <a href="doc/readme_i18n/README_ru_RU.md">Русский</a>
  <a href="doc/readme_i18n/README_bg_BG.md">Български</a>
  <a href="doc/readme_i18n/README_pl_PL.md">Polski</a>
  <a href="doc/readme_i18n/README_pt_BR.md">Português Brasileiro</a>
  <a href="doc/readme_i18n/README_sv_SE.md">Svenska</a>
  <a href="doc/readme_i18n/README_ar_JO.md">العربية</a>
  <a href="doc/readme_i18n/README_vi_VN.md">Tiếng Việt</a>
  <a href="doc/readme_i18n/README_th_TH.md">ภาษาไทย</a>
  <a href="doc/readme_i18n/README_ml_IN.md">മലയാളം</a>
</p>


> [!WARNING]
> ⚠️ Always follow [3-2-1](https://www.backblaze.com/blog/the-3-2-1-backup-strategy/) backup plan for your precious photos and videos!
> 
 

> [!NOTE]
> You can find the main documentation, including installation guides, at https://immich.app/.

## Links

- [Documentation](https://docs.immich.app/)
- [About](https://docs.immich.app/overview/introduction)
- [Installation](https://docs.immich.app/install/requirements)
- [Roadmap](https://immich.app/roadmap)
- [Demo](#demo)
- [Features](#features)
- [Translations](https://docs.immich.app/developer/translations)
- [Contributing](https://docs.immich.app/overview/support-the-project)

## Demo

Access the demo [here](https://demo.immich.app). For the mobile app, you can use `https://demo.immich.app` for the `Server Endpoint URL`.

### Login credentials

| Email           | Password |
| --------------- | -------- |
| demo@immich.app | demo     |

## Features

| Features                                     | Mobile | Web |
| :------------------------------------------- | ------ | --- |
| Upload and view videos and photos            | Yes    | Yes |
| Auto backup when the app is opened           | Yes    | N/A |
| Prevent duplication of assets                | Yes    | Yes |
| Selective album(s) for backup                | Yes    | N/A |
| Download photos and videos to local device   | Yes    | Yes |
| Multi-user support                           | Yes    | Yes |
| Album and Shared albums                      | Yes    | Yes |
| Scrubbable/draggable scrollbar               | Yes    | Yes |
| Support raw formats                          | Yes    | Yes |
| Metadata view (EXIF, map)                    | Yes    | Yes |
| Search by metadata, objects, faces, and CLIP | Yes    | Yes |
| Administrative functions (user management)   | No     | Yes |
| Background backup                            | Yes    | N/A |
| Virtual scroll                               | Yes    | Yes |
| OAuth support                                | Yes    | Yes |
| API Keys                                     | N/A    | Yes |
| LivePhoto/MotionPhoto backup and playback    | Yes    | Yes |
| Support 360 degree image display             | No     | Yes |
| User-defined storage structure               | Yes    | Yes |
| Public Sharing                               | Yes    | Yes |
| Archive and Favorites                        | Yes    | Yes |
| Global Map                                   | Yes    | Yes |
| Partner Sharing                              | Yes    | Yes |
| Facial recognition and clustering            | Yes    | Yes |
| Memories (x years ago)                       | Yes    | Yes |
| Offline support                              | Yes    | No  |
| Read-only gallery                            | Yes    | Yes |
| Stacked Photos                               | Yes    | Yes |
| Tags                                         | No     | Yes |
| Folder View                                  | Yes    | Yes |

## Translations

Read more about translations [here](https://docs.immich.app/developer/translations).

<a href="https://hosted.weblate.org/engage/immich/">
<img src="https://hosted.weblate.org/widget/immich/immich/multi-auto.svg" alt="Translation status" />
</a>

## Repository activity

![Activities](https://repobeats.axiom.co/api/embed/9e86d9dc3ddd137161f2f6d2e758d7863b1789cb.svg "Repobeats analytics image")

## Contributors

<a href="https://github.com/immich-app/immich/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=immich-app/immich" width="100%"/>
</a>

</details>
