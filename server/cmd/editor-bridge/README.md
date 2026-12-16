# Unimich 桌面选片交接试验（macOS）

在 server 目录执行 `go build -o editor-bridge ./cmd/editor-bridge`。使用可信 HTTPS 地址，标准输入从本机已有的私密文件读取仅有 asset.read 和 asset.download 权限的 API Key，勿把密钥放进命令参数。每次下载需要一个尚不存在的目录，空间需容纳完整原片。

```sh
./editor-bridge -server https://photos.example.org -dir "$HOME/Trial" -app affinity UUID1 UUID2 < "$KEY_FILE"
./editor-bridge -dir "$HOME/Trial" -app resolve
```

UUID1、UUID2 替换为所选素材的小写 UUID。工具按顺序请求资产详情和原片，核对 SHA-1，生成 selection.tsv，每行是 ID、制表符和 Media/ID/文件名。只用自己生成的可信目录。移动整个目录后用新位置重新执行第二条命令，本地重开只检查文件存在和清单路径，不重新校验内容。Affinity 仅打开照片副本，编辑请另存，避免覆盖项目素材。

Resolve 首次安装菜单后如未显示，重启应用。打开目标工程，选中独立素材箱，点击「工作区 → 脚本 → Unimich」。只处理当前素材箱。相同 ID 会尝试重连，已在目标路径的跳过。保留原文件名，重连前备份工程。中途异常可能已导入部分文件，可在控制台查看并修复后重试。脚本使用最近一次交接的本机绝对目录及相对清单，不含密钥。仅更新带工具标记的同名脚本。卸载时移除本工具生成的 ~/Library/Application Support/Blackmagic Design/DaVinci Resolve/Fusion/Scripts/Utility/Unimich.lua，保留工程依赖的素材。

试验不含图库浏览、自动回传、代理和跨平台路径转换。已在 Resolve 免费版 21.2.1 和 Affinity 3.3.3 使用合成 JPEG 与 MOV 验证，其他格式依赖编辑器支持。
