# Unimich 桌面选片工具（macOS）

本目录使用独立 Go 模块和 macOS 原生 SwiftUI 窗口。Go 端仅依赖标准库，使用现有 HTTP API。修改桌面工具时可以单独构建和测试，无需重建 NAS 服务。

| 位置 | 维护范围 |
| --- | --- |
| [macos/](macos/) 和 [native.go](native.go) | 原生窗口、访达启动器及会话生命周期 |
| [main.go](main.go) | 命令行参数和目标应用选择 |
| [selection/](selection/) | API 鉴权、原片下载、校验和相对路径清单 |
| [picker.go](picker.go) 和 [picker/](picker/) | 本机选片窗口、搜索、预览和交接 |
| [resolve/](resolve/) | Resolve 菜单脚本生成、安装、导入和重连 |
| [affinity/](affinity/) | Affinity 照片交接和应用启动 |

各目录的 Go 测试与实现放在一起。Resolve 运行的脚本由 [Unimich.lua](resolve/Unimich.lua) 模板生成。修改模板后重新构建并交接一次选片，避免直接编辑已安装的脚本。

## 构建与使用

在仓库根目录执行以下命令。检查包含 go vet 和 go test。Mac 还会执行 Swift 选片状态检查和启动器类型检查。Mac 默认将缓存和工具放在 .cache/editor-bridge/。

```sh
./unimich editor-bridge check
./unimich editor-bridge build
bridge="$PWD/.cache/editor-bridge/build/editor-bridge"
```

## 浏览选片

构建后双击本目录的 [Unimich.command](Unimich.command)，选择 Resolve 或 Affinity，输入可信的 HTTPS 服务器地址和只读 API Key。需要 asset.read、asset.view、asset.download，相簿列表额外需要 album.read。以下命令也可以启动选片窗口。

```sh
"$bridge" -browse -server https://photos.example.org -dir "$HOME/Unimich Media" -app resolve < "$KEY_FILE"
```

默认使用原生 SwiftUI 窗口。部署时把构建目录中的 `editor-bridge` 和 `Unimich Picker.app` 放在同一目录。窗口由桥接进程启动，关闭窗口后保留选片和菜单栏入口，使用 ⌘Q 退出。会话地址通过匿名管道传递，仅监听本机回环地址。只有显式加上 `-browser` 才会打开旧版网页，网页模式仍需在终端按 Ctrl+C 结束服务。

已有 Mac 登录钥匙串助手时，可用下面的命令安装统一入口和两个兼容入口。助手为单独配置的本机依赖，接受 resolve 或 affinity 参数，从登录钥匙串取密钥，经标准输入交给上一级目录中的桥接程序。仅传入受信任的助手路径。未配置助手时使用前述命令行或 Unimich.command。

```sh
sh editor-bridge/macos/install-launchers.sh "/absolute/path/to/desktop/UnimichPicker.app"
```

打开“应用程序”中的 Unimich 素材中心，旧的 Unimich Resolve 和 Unimich Affinity 仍可指定目标。左侧可选最近拍摄、收藏及相册，⌘F 聚焦搜索，⌘Return 发送。这些入口依赖原安装目录，移动后需要重新安装入口。

- 浏览缩略图、筛选相簿和收藏，输入关键词后按回车进行语义检索。搜索能力取决于服务器的模型与索引。跨页和切换筛选保留勾选顺序，每次最多 500 项。
- 点击发送或准备拖放时保存原片，工具在指定目录内为每批创建独立子目录，自动生成相对清单。重复发送会产生独立副本，保留工程仍在引用的文件。失败时检查空间、密钥权限及网络。
- Resolve 使用最近一次成功生成的脚本，发送下一批前先在目标素材箱执行一次菜单。Affinity 仅显示照片。当前没有内嵌面板或成片回传。

## 按素材 ID 交接或重开

使用可信 HTTPS 地址，标准输入从本机已有的私密文件读取仅有 asset.read 和 asset.download 权限的 API Key，勿把密钥放进命令参数。每次下载需要一个尚不存在的目录，空间需容纳完整原片。

```sh
"$bridge" -server https://photos.example.org -dir "$HOME/Trial" -app affinity UUID1 UUID2 < "$KEY_FILE"
"$bridge" -dir "$HOME/Trial" -app resolve
```

UUID1、UUID2 替换为所选素材的小写 UUID。工具按顺序请求资产详情和原片，核对 SHA-1，生成 selection.tsv，每行是 ID、制表符和 Media/ID/文件名。只用自己生成的可信目录。移动整个目录后用新位置重新执行第二条命令，本地重开只检查文件存在和清单路径，不重新校验内容。Affinity 仅打开照片副本，编辑请另存，避免覆盖项目素材。

Resolve 首次安装菜单后如未显示，重启应用。打开目标工程，选中独立素材箱，点击「工作区 → 脚本 → Unimich」。只处理当前素材箱。相同 ID 会尝试重连，已在目标路径的跳过。保留原文件名，重连前备份工程。中途异常可能已导入部分文件，可在控制台查看并修复后重试。脚本使用最近一次交接的本机绝对目录及相对清单，不含密钥。仅更新带工具标记的同名脚本。卸载时移除本工具生成的 ~/Library/Application Support/Blackmagic Design/DaVinci Resolve/Fusion/Scripts/Utility/Unimich.lua，保留工程依赖的素材。

尚未实现代理与跨平台路径转换。已在 Resolve 免费版 21.2.1 和 Affinity 3.3.3 使用合成 JPEG 与 MOV 验证，其他格式依赖编辑器支持。

## 素材中心（Mac）

- 运行后按 ⌥空格呼出。可在菜单栏叠层图标切换到 ⌃⌥空格或关闭快捷键。开启「跟随前台」时，呼出会识别 Resolve 或 Affinity。切换目标保留选择，含视频的批次不能发给 Affinity。
- 空格预览最后选中的素材，或从右键菜单单独预览。Esc 关闭。照片使用图库预览图，可放大至 4 倍。视频默认静音，播放地址不可用或返回 HLS 时可改为按区间读取原片，实际流量取决于播放器，支持格式取决于 macOS。
- 点击「准备拖放」，等待下载核验后从「拖出 N 项」拖到接收文件的窗口。也可以点击文件夹定位本地文件。紧接着发送同一批会复用这些文件，不会再次核对内容。工程引用期间请勿移动、修改或删除它们。
