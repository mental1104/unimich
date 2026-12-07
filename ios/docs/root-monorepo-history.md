> 当前产品为 Unimich，统一构建与保留标识见 [单仓维护说明](../../.agents/unimich-monorepo.md)。

# Unimich iOS 在 ios/ 中维护

2026-12-02 起，个人 iPhone / iPad 客户端直接维护在 `mental1104/unimich` 的 `dev` 分支，目录为 `ios/`。服务端在 `server/`、网页在 `web/`；官方 Flutter 客户端仍在 `mobile/`。2026-12-07 起，`main` 和 `dev` 统一维护包含 Go API、Web、iOS 的 Unimich；原 TypeScript 基线保留在 `unimich-typescript-maintenance-20261207`。

## 历史与目录

从 Remmich `664e8487dc7d1b598b4a70b7fe8a2e45e1745eaa` 导入完整源码，并以普通双亲合并保留全部原提交。原 `clients/remmich` gitlink 及其 .gitmodules 配置已移除；`e2e/test-assets` 子模块继续保留。旧 Remmich 仓库不删除，历史分支/暂停草稿不因此启用。产品 Swift、资源、Xcode 配置及 API 包锁文件保持原样；本轮只调整维护入口和路径。

```sh
git clone --branch dev https://github.com/mental1104/unimich.git
cd unimich/ios
open Remmich.xcodeproj
# 单独运行 API 包测试
swift test --jobs 1 --package-path Packages/ImmichAPI
```

Mac 负责 Xcode、签名及设备验证；NAS 维护同一 dev 的后端与接口。仅针对 e2e 验证时才按需初始化测试资产子模块。原工作区、签名、缓存和历史安装包不迁移或删除。

## CI 与发布

根目录 `ios-build.yml`、`ios-test.yml`、`ios-release.yml` 为唯一有效的客户端工作流。Build 在 dev/PR 的 ios 或 iOS 工作流变更时运行，保留手动启动定义；Tests 作为可复用工作流，由同一次成功 Build 后置调用，消费同一仓库、同一提交、同一次运行的产物；不依赖默认 main 尚未包含的 workflow_run 触发器。手动 Release 保留 Build→Tests→Release 的 SHA/仓库/分支及产物收据校验，并要求收据来自同一次整体成功的 iOS Build 运行，标签改为 `ios-vX.Y.Z-beta.N`，避免与后端版本冲突。SideStore 文件位于 `ios/source.json`，只允许更新 dev。没有自动发布或正式部署。

旧独立客户端的上游同步工作流不迁入：它曾把 Remmich main 推到仓库 main，不能作用于后端。在安装了 git-subtree 的维护机上改用 `bash ios/Scripts/sync-upstream.sh`（NAS 当前最小 Git 不带该工具，脚本会在写入前停止并提示），在干净工作区创建本地分支并以 subtree 合并上游，只准备待验证结果，不推送、不修改 main。冲突需显式处理。

## 验证边界

迁移前契约脚本 `check-fork-contracts.sh` 的源码依赖清单不完整，单独 swiftc 检查仍是已知阻塞；本轮只修正其按脚本位置定位 ios 根目录，不缩减检查或添加替身来掩盖错误。完整 GitHub CI 与真机验收不能由目录迁移、格式检查或项目发现成功推断。最终实际执行结果见本次交付说明。

## 回退

如需回退，应对迁移合并提交使用 `git revert -m 1 <迁移合并SHA>`，保留既有历史；不要 reset 或强推 dev。独立 Remmich 原 SHA 可从父提交历史或旧仓库恢复。本轮不改变后台 API、数据库或线上部署。

## 本轮已执行检查

- Xcode 27.2 从迁移后的 ios/ 发现 Remmich、RemmichSearchUI、ImmichAPI 三个 scheme；设备目标 showBuildSettings 成功，项目路径、bundle ID 和 Swift 6 保持。
- 固定 SwiftFormat 0.64.5 检查 557 文件通过（1 个既有跳过）。
- actionlint 1.7.7 校验三个根目录 iOS 工作流通过；验证配置明确声明既有自定义 xcode-27 runner，未改成其他运行环境。shellcheck/pyflakes 未安装，未声称执行这两个额外检查。两个修改脚本 bash -n 通过。
- 迁入源码与原客户端逐文件 Git blob 核对；原后端业务目录未改变；客户端完整 tip 是迁移提交的祖先。
- Mac 可用空间约 3.6 GiB，本轮未启动新的全量编译/模拟器/真机测试，保留既有缓存和安装包。既有契约检查脚本依赖阻塞仍需后续修复。

### 默认分支与手动发布入口

Immich 远端默认分支仍为 main，本轮不改设置、不把客户端放入 main。push/PR 的 iOS Build 及同次可复用 Tests 可在 dev 生效；纯 workflow_dispatch 的 Release 新入口目前尚未完成线上可用性验证，不能宣称已有 Run workflow 按钮或已可发布。GitHub 对手动触发和默认分支的要求见 [官方事件说明](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#workflow_dispatch)。后续若启用发布，需要单独确定默认分支/入口方案并实际验证，成功测试和手动发布门禁继续保留。
