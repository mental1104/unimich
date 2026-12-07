# Insta360 媒体核心：模板拼接原型

C++20 SDK 已实现受限 `p2` 标定读取、双鱼眼几何拼接，以及 INSP/INSV 的全景和平面导出。当前是等距鱼眼模板近似，不等同于 Insta360 Studio 的光流、畸变校正或 FlowState。

## 已实现的链路

- `insta360_core`：只依赖 C++ 标准库，包含标定解析、不可变采样查找表、RGB24 双线性采样与接缝羽化。提供完整全景和固定视角平面输出，也可生成使用相同标定及投影的 libplacebo GLSL。输入数据在调用期间借用，输出由调用方独占，可跨线程复用查找表。
- `insta360_media`：可选 FFmpeg 适配层。读取单文件双路方形视频 INSV、同步镜头时间戳并编码 H.264 MP4；复制第一路兼容音轨。读取 JPEG 容器的左右双鱼眼 INSP，并导出 JPEG。该适配层与 Immich 无运行依赖。
- 完整全景 MP4 带 `sv3d/equi` 及兼容 ExifTool 的 Google 球面 XML（`moov.trak.uuid`），完整全景 JPEG 带 GPano XMP。固定视角的平面导出不写球面投影标记。源 GPS、私人 EXIF 和镜头标定不复制到导出文件。
- 输出路径须不存在，防止覆盖原片或已有产物；中途失败可能留下不完整输出。丢帧、镜头最大时间偏差与音轨复制结果由调用结果显式报告。

`stitch.hpp` 是纯图像核心入口，`media.hpp` 是文件导出入口，`insta360-export` 是最小调用示例。核心可由移动端与服务端共用；本轮只验证了 Linux x86_64，尚无 Swift/JNI/C ABI 绑定和真机构建。

## 几何假设和支持边界

基础标定读取每个镜头的圆心、半径及标定画幅；归一化到单路方形画面后采样。当前采用背靠背光轴、等距鱼眼投影、默认半视场角 100°，在接缝两侧各 2° 内羽化。这些是明确的模板近似参数，不是对官方光学模型的完整还原。`p2` 内的姿态数值尚未验证其语义，不参与计算。

已用 X5 实拍验证。INSV 当前要求同一文件内恰好两路同尺寸方形视频；旧机型双文件、单路子弹时间等布局不支持。镜头按实际时间戳配对，误差容限为名义帧间隔的四分之一；先到的失配帧被丢弃并计数，单路积压超过八帧会失败。视频标定仅寻找前 64 KiB 与后 2 MiB，超出范围的记录可能无法识别。INSP 的标定可能夹在主 JPEG 与大预览之间，因此分块扫描，缓冲区有界。

当前没有重力校平、防抖、运动跟踪、光流、曝光融合、完整镜头畸变模型或 HDR 色彩处理。部分素材会倾斜或横转；近景、遮挡和跨镜头运动可见重影及接缝。当前 JPEG、RGB 和 H.264 输出均为 8 位，HDR 未验证。MP4 的 moov 当前位于文件末尾，尚未做 faststart；验收中的 HTTP 播放支持 Range。

## 独立构建与调用

纯核心可直接由其他 CMake 项目 `add_subdirectory` 后链接 `insta360_core`，无需 FFmpeg。独立构建核心时，可关闭测试依赖：

```sh
cmake -S packages/insta360-core -B /tmp/insta360-core -DBUILD_TESTING=OFF
cmake --build /tmp/insta360-core
```

启用文件导出需要 FFmpeg 6.1 及以上开发库和 pkg-config；测试还需要 GoogleTest、ffmpeg、ffprobe：

```sh
cmake -S packages/insta360-core -B /tmp/insta360-media -DINSTA360_BUILD_MEDIA_TOOLS=ON -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/insta360-media -j2
ctest --test-dir /tmp/insta360-media --output-on-failure
```

CLI 角度参数依次为 yaw、pitch、水平 FOV，单位为度；C++ `View` 使用弧度。视频时长单位为秒。以下路径仅为示例，输出文件须不存在：

```sh
insta360-export input.insv panorama.mp4 1920 960 3
insta360-export input.insv flat.mp4 1280 720 3 0 0 90
insta360-export input.insp panorama.jpg 1920 960
insta360-export input.insp flat.jpg 1280 720 0 0 90
insta360-export --shader input.insv stitch.glsl 1920 960
```

包目录提供独立 Dockerfile，在 Ubuntu 24.04 构建并执行公开合成媒体测试；原片不进入构建上下文。流式版本使用本地镜像 `insta360-sdk:stream-v2`，保留原有文件导出接口。运行时需将输入只读挂载，将输出目录单独挂载。

## 实际验证

- GCC 13、C++20、FFmpeg 6.1：八项核心测试及一项包含多个场景的媒体契约测试通过。契约覆盖 B 帧排空、音轨复制、输出时长和投影标记、已有文件保护、缺失标定、单路素材排除、镜头偏移计数、INSP 中段标定、平面导出及新增 shader 导出。
- 初版模板导出的九项测试曾在 AddressSanitizer 与 UndefinedBehaviorSanitizer 下通过，四个实现文件曾通过 clang-analyzer 检查；本轮 shader 扩展重新执行了常规九项测试，未重新执行这些专项分析。
- 五段真实 INSV 导出通过，覆盖 1920、2880、3840 镜头尺寸与不足一秒短片；当前样本没有同步丢帧，配对时间偏差为零。另从真实 INSP 生成全景 JPEG 和固定视角平面 JPEG，并从 INSV 直接导出平面视频。私人数据不纳入仓库夹具。
- 导出 JPEG 与 MP4 的等距柱状投影都经正式镜像内同版 ExifTool 读取确认。
- 三段拼接结果在现有网页播放器通过真实画面解码、播放、暂停和拖拽后画面变化检查，截图逐张查看；球面内容仍显示为平面透视视口。网页资源来自正式服务，图库 API 使用隔离夹具，未写入真实业务数据。

## Immich 按需播放

Web 对没有等距柱状投影标记的 INSV 先显示封面；用户点击播放后，才通过已鉴权的 `POST /api/fork/insta360-preview/:id/stream` 请求生成。读取详情、封面、状态、清单及分片均不会启动生成。三档首段发布后即可进入可拖拽的透视视口；`ready` 表示可起播，`complete` 才表示整段生成完成。旧 MP4 生成接口、普通 MP4 全景播放及官方移动端原有接口保留。

Server 使用 `IMMICH_FORK_INSTA360_ENABLED=true` 启用该入口。缓存默认位于 `/data/insta360-preview`，可用 `IMMICH_FORK_INSTA360_CACHE_DIR` 指定。原片位置、大小、修改时间及算法版本共同决定缓存身份；生成不会更新资产元数据或注册全库后台任务。分片和清单分别原子发布，每次读取仍验证官方资产权限，共享链接参数继续传递到子清单和分片。跨 API worker 使用 OS 文件锁，同一时刻只生成一段；其他视频收到可重试的忙碌提示。中断后半成品不视为完整缓存，再次点击可重试。

当前 NAS 流式路径使用 Intel QSV 硬解双轨、Vulkan/libplacebo 模板拼接和 QSV H.264 硬编。镜头先降到 1280×1280 再拼接，输出 1920×960／960×480／480×240 三档，目标视频码率分别为 4 Mbps／1 Mbps／280 kbps，音频为双声道 AAC 48 kbps。低档仍保留整个球面，代价是细节减少。浏览器从低档起播，随后按下载吞吐自动升降档；MediaSource 可用时优先 hls.js，否则回退原生 HLS。部分 Chromium 虽声明原生支持，却会跳过仍在生成的 EVENT 分片，因此不只凭 canPlayType 选择原生播放。当前硬件路径依赖已有 Intel 设备和驱动，未实现软件转码回退。

HLS 使用约两秒的 EVENT 分片，从开头边生成边播放。可跳转范围随已生成内容增长；尚不能跳到未生成的位置并从该处即时转码。关闭页面会停止客户端下载，已启动的单个生成任务继续完成缓存。缓存七天未访问后可回收；MP4 与 HLS 合计保留超过 20 GiB 或可用空间不足 2 GiB 时拒绝新生成。SDK 动态库和加载器隔离在 `/opt/insta360`，不替换正式服务的 FFmpeg 或硬件播放依赖。`docker/compile-insta360-preview.cjs` 和 `docker/Dockerfile.insta360-preview` 用于在已验证运行镜像上追加本功能。

重力调平、陀螺仪防抖和精细接缝融合仍未实现。没有新增 INSV 导入或扫描规则，不自动处理既有全库文件，不修改数据库、CI 或官方移动端。私人样本、导出及截图始终保存在仓库外。

## 参考

- [Insta360 Media SDK 接口](https://insta360develop.github.io/Insta360-Developer_Docs/en/x/desktop/media/)：输入与导出接口、模板及光流等拼接模式；不是本实现的完整算法规格。
- [FFmpeg MOV muxer](https://github.com/FFmpeg/FFmpeg/blob/n6.1/libavformat/movenc.c)：球面投影标签需要允许相应 MP4 扩展。
- [Google 球面视频元数据规范](https://github.com/google/spatial-media/blob/master/docs/spherical-video-rfc.md)：用于旧版读取器兼容的轨道 UUID 与投影 XML。
- 本仓库 `web/src/lib/components/asset-viewer/x5/x5-insp.ts` 和 `x5-insp-renderer.ts`：已有基础标定布局与几何投影的参考实现。
