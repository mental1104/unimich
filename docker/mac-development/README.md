# Mac 开发与构建

从仓库根目录使用 `./unimich api build`、`./unimich worker build`、`./unimich ios check` 和 `./unimich ios build`。入口先调用主机已有的 `xcode-ssd-mount` 校验外置卷，再将缓存、临时目录和主要产物放到 `/Volumes/AppleBuild/Unimich`。Go 产物默认面向 NAS 的 Linux/amd64；iOS 构建使用单任务、模拟器目标，不签名或安装真机包。

镜像入口为 `./unimich api image unimich-api:TAG /absolute/prepared-context`，worker 对应使用 `worker image`。上下文须按现有服务端工具准备，位于仓库外，包含 Linux/amd64 静态程序和完整运行时；小型测试镜像不能代替完整产品镜像验证。

## Container 会话

Apple Container 的 API 服务当前注册在 `user/501`，数据位于外置卷。应在该用户的正常终端或 SSH 登录会话中运行镜像构建和导出。系统 LaunchDaemon 启动的 code-server 终端可能报告 `XPC connection error: Connection invalid`，即使服务仍在运行；先核对执行会话，不重复启动服务、不创建第二份内置磁盘缓存，也不据此判断桌面被锁定。

## 导出至 NAS

使用 `docker/mac-development/export-nas-image.sh unimich-api:TAG /Volumes/AppleBuild/Unimich/artifacts/NAME.tar`，worker 标签同理。该脚本使用 Mac 原生 `regctl` 转换 OCI 为 NAS 当前 Docker 可载入的格式，并生成 `.sha256` 清单，拒绝覆盖已有归档。它不传输、不部署、不访问业务卷。

传输后在目标目录核对清单，再单独执行获授权的导入和隔离验收。不要以文件系统导入替代镜像导入，否则会丢失镜像配置。

## 验证边界

已记录的本机验证包括 Go API/worker 交叉编译、10 组 iOS 离线契约，以及 iOS Simulator arm64/x86_64 的测试构建。小型 Linux/amd64 镜像已完成构建、格式转换和 NAS 隔离运行验证；完整产品镜像尚未构建。模拟器测试构建不等于运行 XCTest 或真机验收。

编辑器、鉴权网关和 HTTPS 转发器使用系统启动项；当前运行和匿名拒绝已检查。真实重启后的可用性与登录后的浏览器操作仍待验收。系统启动安装器需要正常管理员认证，不应通过放宽登录或签名规则绕过验证。
