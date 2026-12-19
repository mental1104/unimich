# Resolve 开机自动挂载与跨电脑接力

**平时只要登录电脑，连上家里网络，直接打开 Resolve 的网络项目库。** 选片器安装时会自动注册登录任务。配置完成后，无须先打开 Unimich 或手动连接盘符。换电脑前先保存并关闭工程，等项目锁释放。开机后网络还未就绪时，等约一分钟再打开工程。

## 剪辑环境

Mac 在素材中心侧栏进入「连接与设置 → 剪辑环境」。Windows 的登录框和选片器底栏都有「剪辑环境」，登录前也能检查。打开时自动检测，点「查看诊断」展开每项依据。异常时点「自动修复」重试原有挂载任务并复检。它沿用 StartNAS 和 ResolveAutoMount 设置，不强制卸载、不写入凭据、不改 Resolve 偏好或工程。出现系统网络卷访问提示时，先核实应用身份。连接或权限恢复后点「重新检测」。

| 检查 | 通过说明 |
| --- | --- |
| Unimich 图库、Resolve 项目库 | HTTPS ping 和配置 NAS 的 5432 端口 PostgreSQL 握手分别成功。账号登录、具体项目库及工程锁需在应用中核实。 |
| NAS 素材共享、配乐目录 | 能查询 Resolve 批次目录和 home/music。Mac 检查只读挂载来源，Windows 复用已验证的持久 home 映射。 |
| UUID 原片读取 | 从最近的标准批次抽取一条视频，按 UUID 读取首尾字节。无样本显示未核验。超时可能发生在枚举批次或读取原片时，需进一步检查 SMB、系统访问授权和 NAS 服务。 |
| 跨平台路径映射 | 检查 Resolve 已保存的三组 Root 与 MappedRoot 配对。不能证明所有批次已同步，也不检查工程内的每个引用。 |
| 登录自动挂载、NAS 开机恢复 | 分别检查本机任务与 NAS 定时器。Windows 或未启用 StartNAS 的 Mac 不通过 SSH 查询，显示未核验。 |

检测结果只反映本次抽查。任务已注册、目录存在、实际读片是三件事，换机前仍需保存并关闭工程。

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

**NAS 自行恢复，两台电脑都可以关机。** DSM 启动约 20 秒后首次尝试，任务退出约 45 秒后再试。卷或用户目录较晚就绪时会继续重试。发现本账号已有健康挂载时直接退出，不打断剪辑。服务自己建立挂载后会持续运行。图库、SMB 和项目库各有启动时间，能打开真实视频才说明读取链路正常。

配置了 `StartNAS` 的 Mac 仍可备用。登录任务约每分钟检查一次，仅在缺失时通过钥匙串助手和 SSH 尝试恢复。两端同时启动时由 NAS 上的锁避免重复挂载。关闭 Mac 的 `StartNAS` 可保留 SMB 登录任务和 NAS 独立恢复。

### 首次安装与升级（维护者）

每台 NAS 只配置一次，换电脑或升级桌面选片器不用重新授权。此安装脚本适用于使用 systemd、/volume1 和个人 home 的 DSM，限一个挂载账号。不要把私有目录发布为共享。

1. 按[选片器 NAS 部署](../README.md#nas-部署)准备对应版本的 nasfs、origin 和 FUSE。将同版本的 `editor-bridge/nasfs/install-recovery.sh` 传至 NAS，核对来源与摘要。用原挂载账号在脚本目录运行 `sudo sh ./install-recovery.sh`。管理员权限用于准备目录和注册系统任务，程序由原账号安装并运行。首次配置授权前可能暂时失败。更新 nasfs 时同步更新 home 下的程序并重跑安装脚本，健康挂载下次启动才会使用新版本。DSM 大版本升级后复查定时器。
2. 首次授权或轮换时，在已登录选片器的 Mac 上核实 NAS 的 SSH 主机密钥，确保同一账号免交互 SSH 可用，在 resolve.json 打开 `"StartNAS":true`。运行以下命令，完成后可按需关闭备用恢复。

```sh
helper=$(plutil -extract PickerHelper raw "$HOME/Applications/Unimich 素材中心.app/Contents/Info.plist")
"$(dirname "$(dirname "$helper")")/editor-bridge" -provision-nas
```

授权经管道和 SSH 标准输入传递。NAS 核对 HTTPS 站点和权限后，原子写入 `/volume1/@unimich-nasfs/<UID>/credential`（目录 0700、文件 0600，含明文只读密钥）。必需 asset.read 和 asset.download，仅额外允许 asset.view 和 album.read。不要打印、共享或提交该文件。日常启动不会改写授权。轮换时先配置新密钥，在维护窗口正常卸载旧挂载，确认新挂载能读视频后再撤销旧密钥。

### 检查与停用

在 NAS 上用原账号检查。定时器应为 enabled，已有其他健康挂载时 service 显示 inactive 且退出码为 0 属正常情况。

```sh
systemctl is-enabled unimich-nasfs.timer
systemctl list-timers --all | grep unimich-nasfs
systemctl show unimich-nasfs.service -p User -p Result -p ExecMainStatus
~/.local/share/unimich-nasfs/nasfs status
echo "$?"
```

- status 返回 0 表示只读挂载就绪。若素材不可读，检查图库、授权有效期和素材权限。
- 返回 3 表示缺少挂载或进程已断开。下一轮会重试。持续失败时检查卷、origin、私有文件权限、FUSE 和上面的服务退出码。
- 其他错误先检查目录和挂载身份。遇到其他文件系统或非空目录时保留原内容。仅对本账号已确认断开的 UUID 挂载尝试普通卸载，忙时等待下次重试。

维护前关闭所有客户端的 StartNAS，退出剪辑程序。在 NAS 运行 `sudo systemctl stop unimich-nasfs.timer`，随后用挂载账号执行 `fusermount -u "$(realpath ~/UnimichMedia/Originals)"`。忙时先关闭占用，勿强制卸载。维护后运行 `sudo systemctl start unimich-nasfs.timer`。永久停用时改用 `sudo systemctl disable unimich-nasfs.timer` 并保持计时器停止，按需删除该账号的 credential，保留工程批次及链接。若只回退到 Mac 恢复，重新开启 Mac 的 StartNAS。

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
