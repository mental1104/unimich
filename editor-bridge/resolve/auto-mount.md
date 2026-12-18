# Resolve 开机自动挂载与跨电脑接力

**平时只要登录电脑，连上家里网络，直接打开 Resolve 的网络项目库。** 选片器安装时会自动注册登录任务。配置完成后，无须先打开 Unimich 或手动连接盘符。换电脑前先保存并关闭工程，等项目锁释放。开机后网络还未就绪时，等约一分钟再打开工程。

## 看到红色「离线媒体」怎么办

先不要重新导入或手动重连。确认 NAS 已启动，两台电脑可以访问局域网，再按下表检查。

| 现象 | 先做什么 |
| --- | --- |
| 项目库打不开 | 检查 NAS 项目库连接。项目库与 SMB 素材共享是两项服务，挂载任务只负责素材。 |
| Mac 画面或配乐离线 | 在访达按 ⇧⌘G 打开 `~/NAS/UnimichUUID/Resolve` 和 `~/NAS/UnimichHome/music`。若打不开，用访达连接原来的 SMB 服务器并确认已登录。 |
| Windows 素材离线 | 在资源管理器打开原有的 home 映射盘。确认 `UnimichMedia\Resolve` 和 `music` 可读。使用已保存的服务器名，避免临时换成 IP 导致凭据或工程路径不匹配。 |
| 能看到目录但视频读不出来 | 在 Resolve 批次目录中实际打开一段素材。Originals 是按 UUID 提供文件的虚拟目录，单看目录列表无法判断服务正常。若 NAS 自身重启过，按下文检查 UUID 服务。 |
| 只缺某一批次或一首音乐 | 检查该批次的链接和音乐共享。参照[跨平台路径映射](../README.md#resolve-跨平台项目库)检查专用路径的顺序。 |

恢复后重新打开工程。任务不会关闭 Resolve、改工程、删除本地文件、强制卸载共享或重建盘符。

## NAS 重启后

**让 Mac mini 保持开机并登录原来的剪辑账号。** NAS 的 SSH、图库和 SMB 可用后，Mac 登录任务约每分钟检查一次。UUID 服务缺失时自动调用已授权的钥匙串助手，在后台恢复 NAS 上的只读挂载。无需打开素材中心，Windows 也会使用恢复后的同一份素材。若 Windows 先启动而 Mac 尚未登录，恢复会等到 Mac 登录且钥匙串可用。

首次配置需在 Mac 完成选片器登录，在 `resolve.json` 中开启 `"StartNAS":true`，允许自动挂载，并确认已核验 NAS 主机密钥、可免交互 SSH 到同一私人账号。NAS 上的 nasfs 必须支持 `status`。健康检查只查询挂载身份，正常时不会取出图库密钥。缺失时，助手通过匿名管道和 SSH 标准输入传递授权，NAS 只在内存使用。原有健康挂载和正在使用的工程保持不动。

若等待后仍离线，在 Mac 终端按实际地址执行以下检查，将示例 IP 换成配置里的 Host。

```sh
ssh -o BatchMode=yes -o StrictHostKeyChecking=yes 192.168.1.10 '.local/share/unimich-nasfs/nasfs status'
echo "$?"
```

- 返回 0 表示该账号的只读 FUSE 挂载已就绪。此时仍要用真实素材确认图库可读。API Key 撤销、素材权限丢失或图库服务未启动都会影响读取。
- 返回 3 表示尚未挂载或服务异常退出。Mac 会自动重试。若持续出现，检查登录钥匙串、已安装的选片器助手和 NAS 的 FUSE 权限。
- 其他返回值先核对 SSH、nasfs 版本、origin 和挂载目录。遇到其他文件系统、目录非空或权限不匹配，保留原内容，不强制覆盖。只有已确认属于当前用户且已断开的 UUID 挂载才会尝试普通卸载，忙时留待下次重试。

将 `StartNAS` 设为 false 可关闭此 Mac 的服务恢复，保留 SMB 自动挂载。计划维护 NAS 时先停止所有恢复端的自动启动，再执行卸载，维护结束后恢复设置。

## 查看状态或立即重试

Mac 终端运行下列命令。正常时显示 `last exit code = 0`，两条挂载都有 `read-only`。最后一条命令可立即重试，稍后重新运行第一条查询结果。

```sh
launchctl print "gui/$(id -u)/local.unimich.resolve-mount" | grep -E 'state =|last exit|runs ='
mount | grep '/NAS/Unimich'
launchctl kickstart "gui/$(id -u)/local.unimich.resolve-mount"
```

Windows 用日常剪辑账号打开普通 PowerShell。任务完成后 `LastTaskResult` 为 0 表示三个目录可访问，1 表示检查失败。要立即重试，运行最后一行，再重新查询结果。

```powershell
Get-ScheduledTaskInfo -TaskName 'Unimich Resolve Mount' | Select-Object LastRunTime,LastTaskResult,NextRunTime
Start-ScheduledTask -TaskName 'Unimich Resolve Mount'
```

两端都会在用户登录后运行一次，之后约每分钟重新检查。休眠或系统调度可能推迟执行。检测目录可用不代表逐条素材均可解码。

## 换机或重装时

已安装的电脑可跳过本节。保留原来的 Resolve 媒体存储映射和用户目录中的 `.config/unimich/resolve.json`，Host 填 NAS 的局域网 IPv4。新电脑先按[选片器配置](../README.md#resolve-跨平台项目库)设置路径。每台电脑只需装对应的一份。

- **Mac** 使用当前登录会话的 SMB 授权。现有 Mac mini 的 NAS 工作区登录任务先建立同一地址的 SMB 会话。新机器需确保保存的 SMB 登录可供 `mount_smbfs -N` 使用。在仓库根目录运行 `./unimich editor-bridge install` 安装或更新素材中心。安装器写入当前用户的 LaunchAgent。它只读挂载 home/UnimichMedia 和 home。已有其他卷、符号链接或非空本地目录占用目标时，先检查内容，保留原文件。
- **Windows** 用当前账号在资源管理器把 `\\NAS主机名\home` 映射为网络驱动器，勾选登录时重新连接并保存 SMB 凭据。退出选片器，解压 Windows 选片器包，双击 `install.cmd`。它从当前账号的持久映射中识别唯一的 home 共享，使用普通交互用户权限注册计划任务。主机名必须唯一解析到配置的 IPv4。任务通过 UNC 访问目录，不依赖特定盘符。每次运行时重新识别映射，更改服务器名称后同步 Resolve 路径映射。

## 升级与停用

挂载功能与选片器共用 editor-bridge 和 resolve.json。日常更新只需升级选片器，原登录任务会被同名更新。没有配置文件时任务静默跳过，首次完成配置后下次检查生效。若要长期停用，在 resolve.json 中添加 `"ResolveAutoMount":false`，下次升级仍然有效。删除该字段可恢复默认行为。未配置或已停用时返回 0，表示跳过。

## 卸载选片器前

先移除对应系统的任务，再删除选片器。Mac 退出自动检查后保留现有挂载，Windows 保留原有的网络映射和凭据。以下操作不移除工程引用。

```sh
launchctl bootout "gui/$(id -u)/local.unimich.resolve-mount"
rm "$HOME/Library/LaunchAgents/local.unimich.resolve-mount.plist"
```

```powershell
Unregister-ScheduledTask -TaskName 'Unimich Resolve Mount' -Confirm:$false
```
