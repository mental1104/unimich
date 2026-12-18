# Mac 开发与构建

从仓库根目录运行 `./unimich api build`、`./unimich worker build`、`./unimich web check` 或 `./unimich ios check`。默认缓存位于内置 SSD 上的仓库 `.cache/`，按组件分为 `server/`、`web/`、`ios/`，整个目录由 Git 忽略，不再挂载外置卷。Go 产物仍默认面向 NAS 的 Linux/amd64。

## iOS 快速迭代与多聊天并行

```sh
# 自动使用 CODEX_THREAD_ID；手动使用时可指定稳定的会话名称。
./unimich ios build --session feature-a
./unimich ios test --session feature-a --only-testing UnimichTests/PhotoBackupNativeAutomaticTests
# 相同代码直接重跑测试；输入不匹配时拒绝使用旧测试包。
./unimich ios test-built --session feature-a --only-testing UnimichTests/PhotoBackupWorkerTests
# 真机测试沿用现有 Bundle ID、Team 与签名身份。
./unimich ios test --session feature-a --platform device --device DEVICE_UDID
# 完成并导出必要证据后，清理本会话缓存及工具创建的临时模拟器。
./unimich ios clean --session feature-a
```

- `.cache/ios/sessions/<会话>/<平台>/DerivedData`：会话、模拟器与真机分别隔离构建数据库，避免 `build.db` 争用；包工作目录也按会话隔离。
- `.cache/ios/shared/`：共享下载缓存与模块缓存，避免重复下载，保留 Xcode/SwiftPM 自身的验证机制。
- `.cache/ios/results/<会话>/<平台>/`：默认保留最近两轮测试结果；必要发布验收证据另行导出。
- linked worktree 共享主仓库 `.cache/ios/locks/` 下的设备锁和构建名额，其余缓存保留在各工作区。
- 同一会话串行；独立会话可以并行编译，默认每轮 `-jobs 1`，内存至少 16 GiB 时最多两个构建，否则一个。可用 `UNIMICH_IOS_MAX_BUILDS` 和 `--jobs` 显式调整，但应先比较计时与内存结果。同一设备的安装测试单独串行，模拟器按会话创建。
- `build-for-testing` 与 `test-without-building` 分离。源码、资源、工程或构建入口变化会使测试收据失效；相同输入重跑测试不会重新编译。构建期间源码变化时拒绝发布收据，应使用独立 worktree 避免聊天交叉修改源码。
- Xcode、SDK、平台或工程位置不兼容时，先清理本会话上一轮的 DerivedData 再构建；普通代码修改保留增量产物。`clean` 不删除其他会话、共享缓存或已保留的测试结果。
- 本机模拟器只编译主机架构，真机只编译 arm64，避免通用模拟器目标额外生成另一套架构。构建日志启用 `-showBuildTimingSummary`，分别记录编译和测试耗时。全局插件、宏、安全及代码签名检查继续生效。

构建脚本回归可运行 `ruby docker/mac-development/ios-build-tests.rb`。它使用合成命令桩验证隔离、复用、锁、失败恢复和清理边界，不充当 iOS 模拟器或真机验收。

## NAS 镜像导出

从用户正常登录会话运行 Apple Container。实际镜像构建前核对其数据位置，遵循内置 SSD 与产物清理规则；系统服务的 XPC 连接错误应先检查执行会话，不重复启动构建服务。

使用 `docker/mac-development/export-nas-image.sh unimich-api:TAG "$(pwd)/.cache/server/artifacts/NAME.tar"`，worker 标签同理。脚本使用原生 `regctl` 转换为 NAS 当前 Docker 可载入的格式，并生成 `.sha256` 清单，拒绝覆盖归档。构建、导出、传输与部署按各自授权执行。

## 删除镜像后检查空间

Mac 上的 API、worker 镜像入口自动持有共享锁。其他镜像构建用 `python3 docker/mac-development/builder_guard.py --platform linux/amd64 -t TAG CONTEXT`，参数与 `container build` 一致。

用 `python3 docker/mac-development/install-image-reclaimer.py` 更新当前用户的登录任务。每 10 分钟和登录时自动核验。手动运行 `python3 docker/mac-development/reclaim-images.py` 可预览，添加 `--apply` 执行。仍按 NAS 同标签配置摘要和本地引用检查回收镜像。即使没有新镜像，也会重查上轮遗留的内部导出文件。

Apple Container 的虚拟机可能持续打开已删除的 `out.tar`。有残留且构建空闲时，脚本独占构建锁，原位停止并启动已有的 `buildkit` 容器。查看 `~/Library/Logs/xyz.unimich.reclaim-images.log`，确认 `remaining 0` 以及 `free_delta_bytes`。后者是同期全盘净变化，可能受其他任务影响。出现 `deferred` 时等待下轮，持续失败时核查构建进程、临时目录、根盘身份和 `container builder status`。禁止删除构建器或用 `container builder start` 代替原位启动。

## 低空间时提前检查

先安装上面的镜像回收服务，再运行 `sh docker/mac-development/install-disk-pressure.sh`。当前用户的 launchd 任务 `xyz.unimich.disk-pressure` 监听构建信号文件，以及安装时已有的 Codex Hindsight 事件目录。后者在 Stop、SessionEnd、Interrupt 和 PreCompact 时可能变化。只观察目录变化，不读取事件内容，不改 Codex 配置。如果之后才启用事件目录，重新运行安装命令即可。

会话没有新增同步命令。Mac 的 build-env.sh 只在信号文件存在时用 shell 内建命令写一个字节，不等待后台任务。launchd 对检查设置 30 秒节流。检查读取 Developer 所在盘的可用字节，80 GB 以上不触发额外回收。首次低于 80 GB、进入更低水位（40 或 20 GB）或较上次请求又减少至少 2 GB 时，尝试唤醒原回收服务。额外请求至少相隔 120 秒，不中断正在运行的回收。事件可能合并或错过，登录和每 10 分钟的原有检查独立运行。各档位使用同一安全清理规则。低于 20 GB 时日志级别为 3，不发送弹窗。

用 `sh docker/mac-development/disk-pressure-tests.sh` 测试触发策略。请求日志在 `~/Library/Logs/xyz.unimich.disk-pressure.log`，实际回收结果在原服务日志。停用额外检查时执行 `launchctl bootout "gui/$(id -u)/xyz.unimich.disk-pressure"`，移除对应的 LaunchAgents plist 和 `~/.local/lib/unimich/` 中的 build.request、disk-pressure.sh、disk-pressure.state 即可。
