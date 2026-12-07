# 修图工作台图像工具

`unimich-photo-edit-image` 是 Go API 内部使用的单次 libvips 程序，已接入工作台上传、生成和重试。工具不包含 Node，不连接数据库、模型或 TypeScript API；任务、权限与报告由 Go API 管理。

内部操作包括 `inspect`、`preview`、`histogram`、`model-input`、`render` 和 `annotation`。`model-input` 对应原 4096/Q90 转换，工作台预览仍为 2400/Q93；成片为 Q92，标注使用 Go 固定模板生成的 SVG。Go 通过已打开文件描述符传递输入与输出，管理创建权限、路径归属、取消及失败输出回收。工具仅向 stdout 输出固定 JSON，错误诊断留在 stderr，不能直接回传为 HTTP 正文。

## 与原版的对应关系

预览保留冻结 Sharp 0.35.5 的处理顺序：检查 100M 像素与 5 通道限制、JPEG/WebP 解码阶段缩小、嵌入 ICC 转换、白底移除透明度、2400×2400 inside/withoutEnlargement 缩放、EXIF 旋转和镜像、sRGB、Q93/4:2:0 JPEG。没有套用头像工具的线性光缩放或 ICC 输出选项。

亮度统计对齐原 `measurePhotoEditImage`：removeAlpha、sRGB 和 8 位 RGB，按原双精度运算顺序计算暗/中/亮及近黑、近白比例。上传白名单判断区分单页 HEVC HEIF 与 AVIF、多页及 GIF。当前冻结运行库通过 Magick 解码 TIFF，原 Sharp 将格式标为 `magick`，因此该样本保留原上传拒绝结果；不能仅凭原 DTO 允许 TIFF 就认为当前运行库会接受。

## 构建和打包

沿用相邻 `../profile-image/CMakeLists.txt` 的 C++20、pkg-config vips-cpp 和全部告警门禁，目标为 `unimich-photo-edit-image`。当前在 Linux x86_64、GCC 14.2.0、libvips 8.16.1 开发头文件和冻结 8.18.7 运行库组合验证；其他架构与版本未验证。

`package-runtime.mjs` 依次接收工具 ELF、全新仓库外输出目录和私有 zlib ELF 的绝对路径。运行库、编码模块与字体复用既有 profile-image 稳定层，另复制原 Magick 模块描述、策略、私有 zlib 和来源通知。原 Node 的 zlib 为 1.3.2.1-motley-285e94b；独立程序必须使用同源 zlib 才能保持 PNG 压缩字节一致。`build-zlib.mjs` 校验固定 Node 源码包 SHA-256，只提取并编译其中公开 zlib，不打包 Node。

图像子进程的 `LD_LIBRARY_PATH` 必须以 `/usr/local/lib/unimich-photo-edit` 开头，再包含原 `/usr/local/lib:/lib/x86_64-linux-gnu:/usr/lib/x86_64-linux-gnu`；保留 `VIPS_CONCURRENCY=1`、`FONTCONFIG_PATH=/etc/fonts` 和 `MAGICK_CONFIGURE_PATH=/etc/ImageMagick`。私有 zlib 不改变其他 Go、PG 或头像进程的环境。Sharp、libvips、ImageMagick、zlib 许可证和来源收据随稳定层保存。

`package-metadata-runtime.mjs` 为原 NEF 内嵌预览提取复制冻结 ExifTool 13.59.3、Perl 5.40 和许可证，约 74.3 MB 未压缩；它们使用独立 `photo-edit-metadata-runtime/` 层，在业务二进制之前缓存。NEF 依次读取原四个二进制标签，全部失败才回退未编辑预览，不执行完整 RAW 显影。专用模型 CLI 沿用管理员的 `IMMICH_PHOTO_COPILOT_EXECUTABLE` 配置，不能借用个人登录目录或继承数据库秘密。

## 2026-12-06 接线验证

Go 调用在实际候选镜像中通过 30 组格式/文件对照、25 组允许上传的字节/预览/统计检查和 12 组目录边界。84 组渲染/标注与固定 SVG 对照通过。工作台三条写入入口已在原版和 Go 隔离 API 经完整 HTTP 执行，生成图像、预览、标注和 Markdown 的下载字节一致；真实模型提供者、HEIC 正例及 NEF 内嵌提取的完整 HTTP 正例仍未验收。

## 已执行验证与缺口

`server/test/compatibility/prepare-photo-edit-image-goldens.mjs` 在无网络、只读根目录的冻结原镜像生成合成参照，实际调用原服务预览方法和原亮度统计。`run-photo-edit-image-native.mjs` 回读候选镜像内 ELF 后直接运行，再由冻结 Sharp 独立解码；不挂载数据库或图库。

r251 的 30/30 组对照通过：包含透明度、灰度/16 位图、ICC/P3、CMYK、八种 EXIF 方向、JPEG/WebP 缩放、单像素长图、多页 WebP、GIF 动画、TIFF/Magick、AVIF 和亮度阈值。比较元数据、完整编码 SHA-256、全部 RGB 像素、尺寸、ICC 有无及原图/预览亮度统计，不做数值归一化；超限、损坏头部、截断 JPEG 三类错误均拒绝。

HEIC 正例尚未验证：冻结原镜像没有 HEVC 编码器，不能用这次 AVIF 测试替代 HEIC 解码证据。工作台目录分离、真实 multipart、分析排队/模型协议、渲染和标注、并发/取消/失败恢复及 HTTP 接线仍待完成。当前完整 HTTP 基线继续沿用 r250 的 806/809；工具工件通过不计作新增接口通过。

## Go 文件适配（r252，未接入 HTTP）

`internal/adapters/photoedit` 已增加工作台目录校验、内存上传格式检查、原字节/预览保存和亮度统计。目录校验解析符号链接并双向检查媒体/导入路径重叠；保护路径列表仍须由后续应用接线读取所有有效外部库后提供。写入通过 `os.Root` 的目录句柄限制子路径，使用 0700 用户/版本目录和 0600 原始上传文件。版本目录独占创建，碰撞时保留已有历史；预览、写入或取消失败仅回收本次新版本目录。

原生工具的格式检查改为完整内存解码，匹配原上传 Buffer 语义。Magick 从 `/proc/self/fd` 按文件名解码会失败，不能仅用普通文件路径工件验证 Go 的真实 FD 调用。预览和统计仍通过输入/输出 FD 传递，不继承 API 凭据或个人模型环境。

`run-photo-edit-workspace-native.mjs` 接收候选镜像、已编译 Go 测试 ELF、原版合成参照目录及全新证据目录，在无网络、只读根目录中执行，任何跳过均视为未通过。r252 实际执行 30 组格式检查，其中 25 组允许上传的样本继续核验原字节、精确预览和统计；另有 12 组目录隔离检查及碰撞保留、失败清理、取消前不写入、临时文件回收和越界哨兵保护。原版参照也改为 Buffer 检查，并独立核对允许上传样本的 Buffer/文件预览字节一致；更新后的原生图像工件 30/30 及三类错误对照通过。

新 Go 适配器由独立测试二进制执行，尚未装配到三个写入用例；候选主 API 二进制和两隔离 API 实例仍沿用 r250，未新增 HTTP 通过数。Go vet/test、C++ 告警门禁构建及离线集成检查通过。真实 multipart、版本索引/分析生命周期及三条写入路由继续待接，HEIC 正例、执行中取消、完整故障/并发和客户端仍未验收。
