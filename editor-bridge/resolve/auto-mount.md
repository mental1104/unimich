# Resolve 开机自动挂载与跨电脑接力

**平时只要登录电脑，连上家里网络，直接打开 Resolve 的网络项目库。** 两端都已安装登录任务时，无须先打开 Unimich 或手动连接盘符。换电脑前先保存并关闭工程，等项目锁释放。开机后网络还未就绪时，等约一分钟再打开工程。

## 看到红色「离线媒体」怎么办

先不要重新导入或手动重连。确认 NAS 已启动，两台电脑可以访问局域网，再按下表检查。

| 现象 | 先做什么 |
| --- | --- |
| 项目库打不开 | 检查 NAS 项目库连接。项目库与 SMB 素材共享是两项服务，挂载任务只负责素材。 |
| Mac 画面或配乐离线 | 在访达按 ⇧⌘G 打开 `~/NAS/UnimichUUID/Resolve` 和 `~/NAS/UnimichHome/music`。若打不开，用访达连接原来的 SMB 服务器并确认已登录。 |
| Windows 素材离线 | 在资源管理器打开原有的 home 映射盘。确认 `UnimichMedia\Resolve` 和 `music` 可读。使用已保存的服务器名，避免临时换成 IP 导致凭据或工程路径不匹配。 |
| 能看到目录但视频读不出来 | 在 Resolve 批次目录中实际打开一段素材。Originals 是按 UUID 提供文件的虚拟目录，单看目录列表无法判断服务正常。若 NAS 自身重启过，按下文恢复 UUID 服务。 |
| 只缺某一批次或一首音乐 | 检查该批次的链接和音乐共享。参照[跨平台路径映射](../README.md#resolve-跨平台项目库)检查专用路径的顺序。 |

恢复后重新打开工程。任务不会关闭 Resolve、改工程、删除本地文件、强制卸载共享或重建盘符。

**NAS 自身重启是另一种情况。** 本工具只恢复电脑端 SMB 访问。NAS 的只读 UUID 服务使用内存中的图库授权，若该服务也重启，先在配置了 `StartNAS` 的 Mac 素材中心恢复一次服务。电脑登录任务不保存或传递图库 API Key。

## 查看状态或立即重试

Mac 终端运行下列命令。正常时显示 `last exit code = 0`，两条挂载都有 `read-only`。最后一条命令可立即重试并显示结果。

```sh
launchctl print "gui/$(id -u)/local.unimich.resolve-mount" | grep -E 'state =|last exit|runs ='
mount | grep '/NAS/Unimich'
"$HOME/Library/Application Support/Unimich/ResolveMount/resolve-mount"
```

Windows 用日常剪辑账号打开普通 PowerShell。任务完成后 `LastTaskResult` 为 0 表示三个目录可访问，1 表示检查失败。要立即重试，运行最后一行，再重新查询结果。

```powershell
Get-ScheduledTaskInfo -TaskName 'Unimich Resolve Mount' | Select-Object LastRunTime,LastTaskResult,NextRunTime
Start-ScheduledTask -TaskName 'Unimich Resolve Mount'
```

两端都会在用户登录后运行一次，之后约每分钟重新检查。休眠或系统调度可能推迟执行。检测目录可用不代表逐条素材均可解码。

## 换机或重装时

已安装的电脑可跳过本节。保留原来的 Resolve 媒体存储映射和用户目录中的 `.config/unimich/resolve.json`，Host 填 NAS 的局域网 IPv4。新电脑先按[选片器配置](../README.md#resolve-跨平台项目库)设置路径。每台电脑只需装对应的一份。

- **Mac** 使用当前登录会话的 SMB 授权。现有 Mac mini 的 NAS 工作区登录任务先建立同一地址的 SMB 会话。新机器需确保保存的 SMB 登录可供 `mount_smbfs -N` 使用。解压 Mac 包，在该目录运行 `sh install-resolve-mount.sh`。安装器写入当前用户的 LaunchAgent。它只读挂载 home/UnimichMedia 和 home。已有其他卷、符号链接或非空本地目录占用目标时，先检查内容，保留原文件。
- **Windows** 用当前账号在资源管理器把 `\\NAS主机名\home` 映射为网络驱动器，勾选登录时重新连接并保存 SMB 凭据。解压 Windows 包，双击 `install-resolve-mount.cmd`。它从当前账号的持久映射中识别唯一的 home 共享，使用普通交互用户权限注册计划任务。主机名必须唯一解析到配置的 IPv4。任务通过 UNC 访问目录，不依赖特定盘符。更改服务器名称后重新运行安装器并同步 Resolve 路径映射。

## 停用

Mac 退出自动检查后保留现有挂载，Windows 保留原有的网络映射和凭据。以下操作不移除工程引用。

```sh
launchctl bootout "gui/$(id -u)/local.unimich.resolve-mount"
rm "$HOME/Library/LaunchAgents/local.unimich.resolve-mount.plist"
```

```powershell
Unregister-ScheduledTask -TaskName 'Unimich Resolve Mount' -Confirm:$false
```

## 从仓库重新打包

在 Mac 的 `editor-bridge` 目录执行。使用已有的桥接签名身份，生成的安装脚本与对应可执行文件必须放在一起。日常剪辑不需要编译。

```sh
set -eu
export GOCACHE="$PWD/../.cache/editor-bridge/go-build"
out="$PWD/../.cache/editor-bridge/resolve-mount"
mkdir -p "$out/mac" "$out/windows"
go test ./...
go build -trimpath -o "$out/mac/resolve-mount" ./cmd/resolve-mount
codesign --force -s "$(sh macos/identity.sh)" -i local.unimich.resolve-mount "$out/mac/resolve-mount"
codesign --verify --strict "$out/mac/resolve-mount"
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-H=windowsgui" -o "$out/windows/resolve-mount.exe" ./cmd/resolve-mount
cp macos/install-resolve-mount.sh "$out/mac/"
cp windows/install-resolve-mount.cmd "$out/windows/"
```
