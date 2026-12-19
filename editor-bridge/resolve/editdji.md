# 从 Unimich 选片到 EditDJI 分镜和 Resolve 粗剪

适用于 Windows 11 的 Unimich 选片器、[EditDJI](https://github.com/lumibrew/EditDJI/tree/11d9942) 和 Node.js 24 LTS 最新补丁版。转换脚本无 npm 依赖。EditDJI 的 Python、FFmpeg、FFprobe 按其说明单独安装。

1. 打开 unimich://picker/resolve，选同一帧率、零起始时码的 Action 视频。准备素材，从「拖到编辑器」**复制**到全新空目录 D:\Trip。确认文件名仍为 UUID.mp4 或 UUID.mov。此步骤需要本地副本空间。不要拖整个 Originals 目录。
2. 用 EditDJI 导入 D:\Trip。给助手的指令可以用「只用 D:\Trip 这批素材，选 30 秒，等速直切，时间线帧率跟源片一致，保留两处环境声。给我分镜，保留含 clipId、sourceIn、sourceOut 的 shots.json，先不渲染。」如使用云端助手，请自行限定它可以查看的画面和位置数据。
3. 确认分镜，在脚本所在目录用 PowerShell 执行下方命令。替换项目路径和 NAS 主机名。第三个参数是此次导入的独立目录，第四个是选片器原片共享目录。脚本只读打开索引，逐条校验用到的本地视频和 NAS 原片，按出现顺序引用 NAS 原片，输出文件必须不存在。

~~~powershell
node .\editdji.mjs D:\TripWork\shots.json D:\EditDJI\数据库\media.db D:\Trip \\NAS\home\UnimichMedia\Originals D:\TripWork\rough.fcpxml
~~~

4. 在 Resolve 的测试工程导入时间线，核对首尾帧、剪点、原声同步和 NAS 重连，再调色、加字幕和渲染。XML 只传递直切和原始音视频引用，音频取舍、LUT、裁切、字幕和动效需在 Resolve 处理。避免二次套用 D-Log M 还原。换机时沿用已有路径映射。

索引的 fps 是平均值，不能识别所有可变帧率或非零时码素材。仅适合已确认的同帧率 CFR。未验证 Resolve 实机导入和 Windows UNC 路径解析。运行 node --test editdji.test.mjs 可检查转换逻辑。
