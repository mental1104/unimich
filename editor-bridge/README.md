# Unimich 桌面选片工具（macOS 和 Windows）

本目录使用独立 Go 模块、macOS SwiftUI 和 Windows WinForms 窗口。桌面 Go 模块仅依赖标准库，使用现有 HTTP API。修改桌面工具时可以单独构建和测试，无需重建 NAS 服务。

| 位置 | 维护范围 |
| --- | --- |
| [macos/](macos/) 和 [native.go](native.go) | 原生窗口、访达启动器及会话生命周期 |
| [main.go](main.go) | 命令行参数和目标应用选择 |
| [selection/](selection/) | API 鉴权、NAS 原片引用、Affinity 下载校验和相对路径清单 |
| [picker.go](picker.go) 和 [picker/](picker/) | 本机选片窗口、搜索、预览和交接 |
| [resolve/](resolve/) | Resolve 菜单脚本生成、安装、导入和重连 |
| [affinity/](affinity/) | Affinity 照片交接和应用启动 |
| [lightroom/](lightroom/) 和 [macos/Lightroom.swift](macos/Lightroom.swift) | Lightroom Classic 增效工具、收藏夹交接、JPEG 回传 |

自动挂载随选片器安装与升级。Mac 使用 `./unimich editor-bridge install`，Windows 由 Mac 在仓库根目录执行 `./unimich editor-bridge windows` 生成完整安装包。登录任务调用同一个 editor-bridge，不打开选片界面。参见[维护说明](resolve/auto-mount.md)。

各目录的 Go 测试与实现放在一起。Resolve 运行的脚本由 [Unimich.lua](resolve/Unimich.lua) 模板生成。修改模板后重新构建并交接一次选片，避免直接编辑已安装的脚本。

## Mac 安装与升级

在仓库根目录运行 `./unimich editor-bridge install`。需要 Go、Xcode 和可用的 Apple Development 或 Developer ID Application 证书。首次有多个候选时通过 UNIMICH_BRIDGE_SIGN_IDENTITY 指定证书 SHA-1。成功后在 ~/.config/unimich/bridge-signing-id 固定指纹，后续 build 和 install 都使用此身份，证书不可用时中止。build 仅编译，install 负责重编、正常退出空闲的 Picker、更新并打开。升级前完成交接，未发送勾选不会跨进程保留。

从已有素材中心启动器读取助手位置并原位保留助手。不要移动或删除原安装目录。新装使用 ~/Library/Application Support/Unimich/Bridge，首次引导填写图库站点、NAS 局域网地址和钥匙串密钥。NAS 需已有下文的 UUID 服务和 SMB 权限。首次启用自动导入要在系统辅助功能内允许 UnimichPicker。新机器、证书更换或系统重置权限后可能需重新确认。安装时为新环境预置 Resolve 菜单，实际发送时更新脚本。异常时退出素材中心，从安装目录的 .previous-bridge 恢复上版 editor-bridge 和 Unimich Picker.app，保留助手、配置和批次。

## Lightroom Classic（Mac，实机验收中）

在标准位置安装 Lightroom Classic 后运行 `./unimich editor-bridge install`。插件随素材中心复制到用户的 Adobe Lightroom Modules 目录。重启 Lightroom，在「文件 → 增效工具管理器」核对 Unimich 已启用。保持素材中心运行，首次导入请允许 Lightroom 访问网络卷。

- 前台按素材中心快捷键或用 Lightroom 的「从 Unimich 选片或导入相簿」。选择 Lightroom，勾选后点右下角发送，或点照片墙下方左侧的「导入相簿全部照片」读取当前完整快照。使用与 Resolve 相同的只读 NAS UUID 挂载。手选进入「Unimich / 选片」，整簿进入相簿名带 ID 前缀的收藏夹，重复发送按路径复用，不删除旧成员。
- 「优先 RAW」默认开启并记住选择，适用于手选和整簿。发送时在同一叠放内查找与 JPG 主图拍摄时刻相同的唯一在线 RAW，命中后按实际 UUID 去重。无匹配、离线或有歧义时保留原选择。回执显示单张格式或批量 RAW 数量。遇到不支持的 RAW 时升级 Lightroom Classic，或关闭开关并选 JPG 重试。回传仍为 JPEG。
- 目录写入逐项执行。若中途失败，已加入目录的照片可能保留，排除故障后重试。只在插件核对收藏夹成员并回执后登记可回传的原片。超时后即使照片已出现，也请从素材中心重新发送一次。
- 勾选「自动叠放新版本」，调色后在 Lightroom 的文件菜单使用「保存所选照片为 Unimich 新版本」。插件检查图库和照片路径，导出原尺寸 sRGB JPEG 至交接目录。素材中心复用既有工作台草稿和独立上传密钥，单张上限 32 MiB，提交成功后清理本次渲染。失败可授权后重试。关闭自动叠放会暂停处理待回传的文件。普通 Lightroom 调整、保存目录或导出到其他位置不会触发回传。
- 运行 `./unimich editor-bridge check`。另在 editor-bridge 目录用 Lua 5.1 运行 `lua lightroom/test.lua` 做模拟验证。实机还要验证网络卷授权、重复导入、混合相簿、调色及网页叠放。

## Resolve 相簿交接


打开目标工程并选中素材箱。素材中心运行时按 ⌥ 空格，进入「照片时间线」手选，或点「相簿」选择一个相簿。选「全部」「照片」「视频」后点击底部左侧对应的相簿导入按钮，核对相簿名、类型和数量后确认。⌘ Return 只发送底部手选列表。相簿导入独立于搜索框、已选列表和已加载页数，不受手选 500 项限制。

每次点击重新查询该相簿的全部分页，核对前后数量、更新时间和 UUID 唯一性，再按类型生成新批次。无法完整读取或有不支持的目标文件时停止，避免静默漏片。相簿变化后再次导入即可追加或重连，移出相簿的素材不会自动从工程删除。大批次请等 Resolve 处理结束再发送下一批，具体格式支持和最终结果以素材箱为准。

## 构建与使用


在仓库根目录执行以下命令。检查包含 go vet 和 go test。Mac 还会执行 Swift 选片状态检查和启动器类型检查。Mac 默认将缓存和工具放在 .cache/editor-bridge/。

```sh
./unimich editor-bridge check
./unimich editor-bridge build
bridge="$PWD/.cache/editor-bridge/build/editor-bridge"
```

## 浏览选片

构建后双击本目录的 [Unimich.command](Unimich.command)，选择 Resolve 或 Affinity，输入可信的 HTTPS 服务器地址和只读 API Key。需要 asset.read、asset.view，下载和部分视频预览还需要 asset.download，相簿列表额外需要 album.read。以下命令也可以启动选片窗口。

```sh
"$bridge" -browse -server https://photos.example.org -dir "$HOME/Unimich Media" -app resolve < "$KEY_FILE"
```

默认使用原生 SwiftUI 窗口。部署时把构建目录中的 `editor-bridge` 和 `Unimich Picker.app` 放在同一目录。窗口由桥接进程启动，关闭窗口后保留选片和菜单栏入口，使用 ⌘Q 退出。会话地址通过匿名管道传递，仅监听本机回环地址。只有显式加上 `-browser` 才会打开旧版网页，网页模式仍需在终端按 Ctrl+C 结束服务。

已有 Mac 登录钥匙串助手时，可用下面的命令安装统一入口和两个兼容入口。助手为单独配置的本机依赖，接受 resolve 或 affinity 参数，从登录钥匙串取密钥，经标准输入交给上一级目录中的桥接程序。仅传入受信任的助手路径。未配置助手时使用前述命令行或 Unimich.command。

```sh
sh editor-bridge/macos/install-launchers.sh "/absolute/path/to/desktop/UnimichPicker.app"
```

打开“应用程序”中的 Unimich 素材中心，旧的 Unimich Resolve 和 Unimich Affinity 仍可指定目标。左侧可选照片时间线、收藏及相簿，⌘F 聚焦搜索，⌘Return 发送。这些入口依赖原安装目录，移动后需要重新安装入口。

- 浏览缩略图、筛选相簿和收藏，输入关键词后按回车进行语义检索。搜索能力取决于服务器的模型与索引。跨页和切换筛选保留勾选顺序，手选每次最多 500 项。
- Resolve 发送与准备拖放使用只读 SMB 引用。Affinity 仍下载并校验原片、创建编辑副本。工具在指定目录按本地创作日 YYYY-MM-DD 和批次创建独立子目录，自动生成相对清单。重复发送会产生独立批次，保留工程仍在引用的文件。失败时检查空间、密钥权限及网络。
- Resolve 使用最近一次成功生成的脚本，手动模式下发送下一批前先在目标素材箱执行一次菜单。Affinity 仅显示照片。当前没有内嵌面板。

## Resolve 按 UUID 引用 NAS 原片

Resolve 使用只读文件视图 `UnimichMedia/Originals/<素材 UUID>.<小写扩展名>`。NAS 通过现有鉴权接口查询素材并按 Range 读取原片。访问需要 asset.read 和 asset.download。保留 UUID、扩展名和读取权限，在 Unimich 内正确更新原片位置后，目录变化不需要修改工程。删除再入库、替换 UUID 或直接在磁盘移动但未更新图库会断链。旧版直指物理目录的批次需重新发送并在原素材箱重连。Mac 的批次清单和符号链接仍须保留。

### NAS 部署

在 Mac 的 editor-bridge/nasfs 下运行以下命令。独立 Linux 模块依赖 go-fuse。测试在 Mac 运行，目标为 linux/amd64。

```sh
UNIMICH_BUILD_COMPONENT=editor-bridge ../../docker/mac-development/build-env.sh go test ./...
UNIMICH_BUILD_COMPONENT=editor-bridge GOOS=linux GOARCH=amd64 CGO_ENABLED=0 ../../docker/mac-development/build-env.sh go build -trimpath -o ../../.cache/editor-bridge/build/nasfs .
```

在已有 FUSE 和个人 SMB home 共享的 NAS 上，以个人账号创建仅本人可访问的 `~/UnimichMedia/Originals` 空目录和 `~/.local/share/unimich-nasfs/`。后者放置 nasfs 可执行文件和单行 origin 文件，内容为可信 HTTPS 图库来源。保持父目录为 0700。挂载只读，目录 0500、文件 0400，内核按用户检查权限，允许 SMB 服务查询属性。此视图供同一私人账号使用，能按 UUID 打开该 API Key 有权下载的素材，不作为多人共享目录。缓存和预读由系统管理，不生成完整原片副本。

升级时以原账号将构建产物传到同一目录的临时文件，核对 SHA-256、设置 0700 权限后原子替换 nasfs。保留原 origin 与旧版回退文件，不必停止健康挂载。运行 `nasfs status` 验证当前状态。新代码在下次启动服务时生效。仓库根目录的 `./unimich editor-bridge check` 也会执行 nasfs 测试和 Linux amd64 静态检查。

### 客户端

Mac 与 Windows 都使用用户主目录下的 `.config/unimich/resolve.json`。例如 `{"Origin":"https://photos.example.org","Host":"192.168.1.10","StartNAS":false}`，Host 为可信 NAS 的局域网 IPv4。两端先用本人的 SMB 账号连接 home。Mac 将 home/UnimichMedia 只读挂载至 ~/NAS/UnimichUUID。先打开目标工程并选好素材箱。未授权时点「准备并切到 Resolve」，再执行「工作区 → 脚本 → Unimich」。若要一键导入，点击「设置一键导入…」，在 macOS 辅助功能中允许素材中心，必要时重新打开。授权后点击「导入 Resolve 当前素材箱」，程序会尝试调用中英文菜单中的 Unimich。已请求只表示菜单调用被接受，最终结果以媒体池为准。脚本会选中最后处理的素材。发送后保留勾选，点「清空」开始下一批。

DSM 可独立恢复 UUID 服务，开机无需 Mac 或 Windows 在线。按[安装、授权和维护说明](resolve/auto-mount.md#nas-重启后)安装同版本定时器并显式配置一次只读授权。密钥保存在 SMB 共享外的账号私有目录。只在核实主机密钥和免交互 SSH 的可信 Mac 上开启 StartNAS 作为备用。日常登录和发送不会覆盖 NAS 的持久授权。

### Resolve 跨平台项目库

从 Mac「连接与设置」或 Windows 登录框、选片器底栏进入「剪辑环境」，可[检查连接和原片读取](resolve/auto-mount.md)，重试已配置的挂载任务。

[开机自动挂载、离线排查与换机安装](resolve/auto-mount.md)

两台机器使用同一个项目库。先在一端保存并关闭工程，等锁释放，再在另一端打开。备份工程后，在 Resolve 偏好设置的媒体存储中配置本地根目录和另一端的映射根目录。将专用路径放在覆盖它的 home 映射前。下表中的本机目录要展开为实际绝对路径，NAS 名称要与已登录的共享一致。

| Mac 本地目录 | Windows 本地目录 |
| --- | --- |
| `~/Unimich Media` | `\\NAS\home\UnimichMedia\Resolve` |
| `~/NAS/UnimichUUID/Originals` | `\\NAS\home\UnimichMedia\Originals` |
| `~/NAS/UnimichHome/music`（使用此音乐目录时） | `\\NAS\home\music` |

Resolve 21.2.1 在 Mac 上读取 Windows 工程时会将 UNC 转换为单斜杠开头的路径。Mac 的 MappedRoot 应填 `/NAS/home/UnimichMedia/Originals` 等规范化路径，将 NAS 换成 Windows 实际使用的主机名。Windows 的 Root 保持 UNC，MappedRoot 填 Mac 的绝对路径。

在 Mac 的 resolve.json 中加入 `"ResolveAliases":true` 以启用批次同步，默认关闭。需要已核验主机密钥并能免交互 SSH 登录同一 NAS 私人账号。每次准备标准 Resolve 批次时，桥接程序在该账号的 UnimichMedia/Resolve 下按日期、批次、Media、UUID、原文件名建立相对符号链接。原片仍由 Originals 提供，SMB 必须能读取共享内的链接。同步冲突会停止交付，已建立的同目标链接可以重试。关闭配置保留旧引用。Mac 和 NAS 重启后先确认 SMB 挂载和 UUID 服务可用。

对旧工程，使用已安装的 editor-bridge 执行 `editor-bridge -sync-resolve "$HOME/Unimich Media/日期/批次"`。只接受标准批次及其原始 UUID 链接。其他本地文件仍需单独配置共享。恢复旧偏好设置前先关闭 Resolve，保留工程引用的批次和 NAS 链接。

Windows x64 安装、跨平台 unimich 链接和拖放说明见 [Windows 素材中心](windows/README.md)。

## 按素材 ID 交接或重开


使用可信 HTTPS 地址，标准输入从本机已有的私密文件读取仅有 asset.read 和 asset.download 权限的 API Key，勿把密钥放进命令参数。每次交接需要一个尚不存在的目录，Affinity 需留足下载和编辑空间，Resolve 使用上述 NAS 映射。

```sh
"$bridge" -server https://photos.example.org -dir "$HOME/Trial" -app affinity UUID1 UUID2 < "$KEY_FILE"
"$bridge" -dir "$HOME/Trial" -app resolve
```

UUID1、UUID2 替换为所选素材的小写 UUID。工具按顺序请求资产详情和原片，核对 SHA-1，生成 selection.tsv，每行是 ID、制表符和 Media/ID/文件名。只用自己生成的可信目录。移动整个目录后用新位置重新执行第二条命令，本地重开只检查文件存在和清单路径，不重新校验内容。Affinity 打开 Edits 下按素材 ID 隔离的副本，普通保存保留副本修改。

Resolve 首次安装菜单后如未显示，重启应用。打开目标工程，选中独立素材箱，点击「工作区 → 脚本 → Unimich」。只处理当前素材箱。相同 ID 会尝试重连，已在目标路径的跳过。保留原文件名，重连前备份工程。中途异常可能已导入部分文件，可在控制台查看并修复后重试。脚本使用最近一次交接的本机绝对目录及相对清单，不含密钥。仅更新带工具标记的同名脚本。卸载时移除本工具生成的 ~/Library/Application Support/Blackmagic Design/DaVinci Resolve/Fusion/Scripts/Utility/Unimich.lua，保留工程依赖的素材。

尚未实现代理与跨平台路径转换。已在 Resolve 免费版 21.2.1 和 Affinity 3.3.3 使用合成 JPEG 与 MOV 验证，其他格式依赖编辑器支持。

## 素材中心（Mac）

- 打开「相簿」先显示全部分区和各自的普通相簿数（含 0 本）。超过 12 本且含多个分组的分区先展开分组，其余直接列出相簿。输入分区、分组或相簿名可跨区搜索，点选具体相簿后才可整簿导入。切换分区保留胶片条。目录沿用当前账号的分区映射和分组别名，默认分区在前，其他按账号保存的网页顺序，旧排序首次打开网页相簿页时同步，选片器刷新后生效。读取分区失败时保留相簿并提示刷新。

- 运行后按 ⌥空格呼出。可在菜单栏叠层图标切换到 ⌃⌥空格或关闭快捷键。在「连接与设置」中开启「跟随前台」，呼出时识别 Resolve、Affinity 或 Lightroom Classic，也可用右上角菜单切换。切换目标保留选择，含视频的批次只能交给 Resolve。NAS、脚本和上传授权收在「连接与设置」。
- 单击勾选，双击或空格预览。空格优先使用指针下的素材，其次是最后勾选项或首个可预览项。左右键切换，P 选中，X 取消，空格或 Esc 关闭。照片使用图库预览图，滚轮可放大至 4 倍，拖动查看局部。视频默认静音，播放地址不可用或返回 HLS 时可改为按区间读取原片，实际流量取决于播放器，支持格式取决于 macOS。
- 时间线按拍摄日分组，滚动至末尾继续加载。悬停显示元数据，视频停留 0.4 秒后尝试静音播放，最多 8 秒。选两张以上照片后点胶片条的「对比」，固定首张，左右键切换右图。同一批已加载结果中主文件名和拍摄时间精确到秒一致、唯一对应的一对 RAW/JPEG 可右键对比或一起勾选。两项仍独立计数。
- 底部胶片条可逐项移除。手选列表含当前已加载结果之外的项目时会提示确认。筛选相簿隐藏原相簿时，先另选相簿才能整簿导入。整簿确认前后分别读取快照，若 UUID 列表有变化则停止。
- 点击「准备拖放」，等待准备完成后从「拖出 N 项」拖到接收文件的窗口。也可以点击文件夹定位本地文件。紧接着发送同一批会复用这些文件，不会再次核对内容。工程引用期间请勿移动、修改或删除它们。

## 保存、另存与成片入库（Mac）

| 操作 | Resolve | Affinity |
| --- | --- | --- |
| 保存 | 在「网络」中打开 PostgreSQL 项目库，⌘S 保存当前工程 | 直接编辑 Edits/素材ID 下的工作副本，⌘S 只影响本地副本。RAW、图层或格式限制可能要求另存 |
| 另存 | 「文件 → 另存项目」在当前库中保留另一份工程，仍引用同一批媒体 | 「文件 → 另存为」保留可编辑的 .af 工程，建议保存在工作副本旁 |
| 导出 | 在已保存的网络工程中选中时间线，执行「工作区 → 脚本 → Unimich Export」。脚本先保存工程，再以 H.264 快速导出为带版本号的成片 | 「文件 → 导出」将成图存到相应 Edits/素材ID 下，或在图库中单选原片并通过「选择其他导出文件」指定 |
| 入库 | 「成片入库」选定已完成的 MOV/MP4 等视频，核对路径及选片数量后上传 | 「成片入库」选定编辑后的工作副本或导出图，核对后上传 |

- 首次发送到 Resolve 安装脚本。发送和准备拖放都会创建 Exports。若首次未显示，重启 Resolve。导出脚本只接受网络工程，使用视频轨道中首个可识别的选片批次作为暂存目录。成片关联该批选片清单，不解析剪辑决定列表。多批次或含外部素材的项目建议从 Resolve 另行导出到其他目录，在素材中心重新选择来源后手动指定成片。
- 导出或原地保存后请等编辑器写完再上传。工作副本列表可能包含未修改照片。近期列表来自最近 14 个日期目录，每个日期最多扫描 60 批，显示前 40 个候选。归档时间为本地选片日期。原始素材仍由 Unimich 管理，工程引用的本机 Media 不应删除、改名或移动。PostgreSQL 中的工程不包含本机视频文件。
- 上传使用单独的 asset.upload 密钥，首次确认上传时保存在 Mac 登录钥匙串，按 HTTPS 站点隔离。只读选片密钥保持不变。上传前在私有临时目录制作请求快照，至少需留出一个成片的磁盘空间。普通成片 POST /api/assets 时校验 SHA-256。不会覆盖或删除图库原片，也不会上传工程。服务器判重时不会改写已存在文件的关联。
- 新成片通过已有资产元数据键 unimich.editor 保存编辑器与选片 ID。可在素材中心右键点击成片，选择「查看关联选片」。只能查看当前账号仍有权读取的素材。没有改变 Web 相册、堆叠或客户端同步协议。
- 卸载导出脚本时只移除与 Unimich.lua 同目录且带工具标记的 Unimich Export.lua。停用自动回传应先关闭「自动叠放新版本」。停用普通上传和版本提交可在服务器撤销专用上传密钥，并在本机钥匙串中移除对应站点的 Unimich Desktop Publish 项。

## Affinity 自动叠放

Mac 原生素材中心切到 Affinity 后默认勾选「自动叠放新版本」。首次点击「授权自动叠放…」，若 macOS 要求确认，请核对请求方和 Unimich Desktop Publish 钥匙串项目。新用户可在「成片入库」配置独立上传密钥。旧临时签名转为固定签名时，上传项目可能单独要求授权，与 Resolve 辅助功能授权相互独立。

从素材中心发送到 Affinity 后，在当前工作副本旁导出 PNG、JPEG、TIFF、HEIC 或 WebP 单图（最大 32 MiB），或原地保存已修改的受支持工作副本。透明度请使用 PNG。素材中心运行期间每 4 秒检查已登记的 Edits/素材 UUID 目录，两次文件大小和修改时间一致后核对批次、原片和图片格式。请只将要叠放到这张照片的成图放在该目录。关闭开关暂停已登记目录的处理，再次开启会继续。工程、隐藏文件和未改动的原图不回传。

复用工作台版本 API。选片凭据通过现有 asset.read 路由创建版本草稿，独立 asset.upload 凭据确认加入叠放，不调用替换原片接口。草稿成功收到回执后按站点、原图和成图内容记住版本 ID。失败时点「查看原图版本」在已登录的工作台提交，或授权后点「重试叠放」。草稿请求断线且未取得 ID 时先在网页核对版本历史。手动入口为「成片入库 → 作为新版本叠放」，「上传到 Unimich」仍独立入库。

### Affinity 脚本与剪贴板回传（Mac）

素材中心运行时选 Affinity，勾选「自动叠放新版本」。在「Affinity 脚本」菜单分别复制需要的脚本，粘贴到 Affinity 的「窗口 → 脚本 → 脚本编辑器」，保存到脚本库。首次使用按 [Affinity 官方说明](https://www.affinity.studio/help/running-scripts/) 启用脚本，允许相应脚本的文件访问，仅添加当前工作区（默认 ~/Unimich Media）。无需网络或动态代码生成权限。脚本含本机工作区路径，不含密钥。换工作区或升级脚本后需重新复制。Node 用于 Mac 的 check 测试，无需随应用分发。

- 「从 Unimich 选片」请求素材中心切到 Affinity。「在 Unimich 中查看原片」仅接受已登记原片 UUID。控制请求有效期 60 秒，素材中心每 4 秒检查。若离线时留下过期请求，启动素材中心并等待下一轮后重试。
- 「保存为 Unimich 新版本」读取当前文档，用工作副本旁的隐藏登记文件校验文件名。整个文档输出为临时 PNG，成功且不超过 32 MiB 后改名交给现有队列。另存为工程后需切回原工作文档。普通保存及同目录导出仍会触发既有队列，不要同时走两种流程。
- 备用入口为 Affinity「编辑 → 拷贝合并项」，返回素材中心只选曾发送的对应照片，点「从剪贴板保存新版本…」。核对原片和预览后再提交。剪贴板转换可能影响色彩或位深。
- 「授权自动叠放…」取得的上传凭据限本站本进程复用。关闭开关、退出或提交被拒绝后清除。脚本不接触上传凭据。以「已叠放」和原片版本条为准，已有草稿可从「查看原图版本」补交。

Affinity 3.3.3 实机已核对菜单复制和剪贴板确认框。脚本开关关闭，实际脚本执行和新版本自动提交尚未验收。脚本测试使用模拟 SDK，回放已提交图片只验证队列和判重。

### Lightroom Classic 批量编辑的单张回传

在 editor-bridge 运行 `go build -o "$HOME/.local/bin/lrpublish" ./cmd/lrpublish`，将二进制安装到本人专用目录。调用 `lrpublish -base https://example.org -dir <编辑UUID目录>`，从受信任的凭据提供器通过标准输入管道依次传入两行选片和上传 API 密钥。禁止将密钥写入命令参数或交接目录。使用与素材中心相同的站点地址。建议每张原片的同一编辑仅使用一份可写目录，本机 APFS 支持回执所需的硬链接。

- 在 Lightroom 输出完成且人工或自动审片通过后调用。保留整份目录，其中 request 记录选片器交接，manifest.json 记录站点、原片、编辑 UUID、Catalog、风格、导出参数与可选父版本，develop.json 记录实际调整，result.jpg 为最高 32 MiB 的成片，done 内容为编辑 UUID。调整恢复仍需原片与适配的 Lightroom 配置文件，目录不包含整个 Catalog。
- 工具比对站点、请求、原片、完成标志，以编辑 UUID 和三份文件的 SHA-256 摘要绑定工作台备注。提交前逐字节比对工作台成片，提交后用资产 checksum 核对 JPEG。receipt.json 的 version 同时是新资产 ID。原有界面手动保存流程保持不变。
- 超时后重跑同一命令，已有草稿或已提交版本会被复用。若仅有 draft-intent.json 且服务端未找到对应草稿，需核查站点与工作台历史并确认先前请求已终止、没有创建草稿，再将该意图文件移到归档目录重试。禁止用新 UUID 重试同一导出。更改内容需创建新编辑，父版本使用旧回执中的 version。不同机器不要同时发布同一编辑。

### Mac 素材中心自动叠放已审片的年度成片

将同一构建中的签名 Picker 与 editor-bridge 配对使用，在素材中心启用「自动叠放新版本」并授权。已通过 Lightroom 选片器完成拍摄原片导入和渲染的目录可在审片通过后原子写入 `~/Unimich Media/Lightroom/annual/<编辑 UUID>/approved`。内容为 JSON 对象，字段为原片 UUID `source`、编辑 UUID `edit`、原片十六进制 SHA-1 `sourceSHA1` 以及分别来自 result.jpg、develop.json、manifest.json 的小写十六进制 SHA-256 `jpegSHA256`、`developSHA256`、`manifestSHA256`。仅将能使用本人上传权限的受信任工作流放在此目录，勿开放给其他用户写入。未通过审片或仅用于恢复测试的版本不创建 approved。

素材中心后台每轮最多处理一张，校验插件请求、started 与 done、站点、线上原片 UUID 与扩展名、只读 UUID 挂载中原片的实际 SHA-1、三份文件摘要、远端草稿内容。签名应用用现有入库授权提交，再由选片器读回提交状态和成片资产校验和，成功后保留 receipt.json，跳过后续扫描。草稿不明时遵循前文恢复规则。授权或网络恢复后更新原 approved 修改时间重试。不要同时用命令行和界面提交同一编辑。

### 在 Mac 选片器里审片

将发送目标切换到 Lightroom Classic，点照片墙标题旁的「年度审片」。打开或刷新时在后台读取当前站点的 annual 工程，优先定位已选原片 ID。列表按原片聚合，可以搜索风格、状态、资产 ID 或编辑 ID。同一原片的「原始基准」排在左边，横向滚动查看其他风格。缺少基准时使用原片预览接口，列内缩略图只用于比较，点「工程」可定位原分辨率文件。

推荐、淘汰、撤销和重试都追加到 `annual/<edit>/reviews/<时间>-<UUID>.json`，字段为 source、edit、at（UTC）、action（recommend、reject、restore、retry）、reason。按时间取同图最新推荐，版本被淘汰期间不展示为推荐。淘汰必须填写理由，保留历史和所有文件。上述操作是本地审片决定，不创建 approved，也不改变已有线上叠放。待叠放期间无法标记淘汰。修复网络、挂载或授权后可重试同一份 approved；Lightroom 导出失败需另建编辑，避免覆盖工程。

自动叠放启动时检查现有批准记录，之后用 FSEvents 收集变化的编辑目录，每次只从候选队列处理一个。事件丢失时重新核对，另每 30 分钟重新核对一次；若系统无法启动监听则每分钟核对一次。收到文件事件本身不代表批准，提交前仍执行同样的原片与工程校验。
