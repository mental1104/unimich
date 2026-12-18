# Windows x64 素材中心

[Resolve 登录自动挂载和故障排查](../resolve/auto-mount.md)

使用现有 Go 选片服务和 Windows .NET Framework WinForms。只在当前用户注册协议。会话地址和只读 Key 均通过匿名管道交接，退出后重新输入。请先确认登录框中显示的是本人信任的站点。

1. 将以下配置保存为用户目录下的 `.config\unimich\resolve.json`（UTF-8 无 BOM），换成本人的 HTTPS 站点和 NAS 局域网 IPv4。先在资源管理器登录该 NAS 的 home 共享。已有映射盘时优先复用共享根目录（如 `\\nas\home`），仅接受唯一解析到配置 IPv4 且可访问 Originals 的映射。交付 UNC 路径，不依赖盘符。没有匹配时沿用配置 IP，NAS 端需要已启用 UnimichMedia UUID 服务。

   ```json
   {"Origin":"https://photos.example.org","Host":"192.168.1.10","StartNAS":false}
   ```

2. 解压后运行 `install.cmd`。安装器调用 Windows 自带的 Framework64 编译器，验证 FileDrop 与链接解析后安装到 `%LOCALAPPDATA%\UnimichPicker`。打开桌面 Unimich Picker，输入只读 API Key（asset.read、asset.view、asset.download、album.read）。选择相簿或搜索，勾选最多 500 项，可跨页保留。切换编辑器会清空选择。
3. 点击「准备素材」，把「拖到编辑器」拖入编辑器。Resolve 使用媒体池，Lightroom Classic 使用导入界面并核对添加位置，两者读取同一只读 UUID 原片。Lightroom 可优先 RAW。Affinity 接收本机 Unimich Media 下校验后的 Edits 副本。Windows 目前没有自动回传或 Mac 插件的自动导入，准备完成不能证明导入成功。

## 两端链接

`unimich://picker/resolve`、`unimich://picker/lightroom`、`unimich://picker/affinity` 仅唤起选片器并指定目标。Mac 执行仓库的 editor-bridge install 后生效。链接不携带素材、路径、参数或凭据。三款软件接收的是文件，不能假定其理解该 URL。相同素材 UUID 在 Mac 和 Windows 上的完整路径不同，已有 Resolve 工程可能需要重连。Lightroom 目录、Affinity 工程和修改记录不通过链接同步。

## 构建、验证和卸载

在 Mac 的 editor-bridge 目录运行以下命令，将生成的目录以及 windows 下的 .cs 和 .cmd 放在 Windows 同一目录。先运行 check.cmd，再运行 install.cmd。测试使用回环模拟图库和临时样本。

```sh
out=../.cache/editor-bridge/windows
mkdir -p "$out/tests"
GOOS=windows GOARCH=amd64 go build -trimpath -o "$out/editor-bridge.exe" .
GOOS=windows GOARCH=amd64 go test -c -o "$out/tests/test.exe" .
```

卸载前退出窗口，核对 HKCU\Software\Classes\unimich 的打开命令仍属于本程序，再删除该注册项、桌面快捷方式及安装目录。保留配置与 Unimich Media。Mac 移除 Unimich Protocol.app 可停用链接。
