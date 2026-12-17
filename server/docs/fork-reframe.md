# 方向修正和裁剪版本

## 使用

在 Web 照片编辑器或 Unimich iOS 的编辑页，旋转、镜像后保存会更新当前照片的显示方向。恢复原图会清除现有编辑参数。服务器原文件、原文件校验值、备份关联和 iOS 系统相册内容保持原样。下载原文件仍会得到上传时的字节。

缩小裁剪框后选择「裁剪另存为版本」或「另存版本」。此时旋转和镜像只进入新图。Web 构图复盘也可把主体对齐到建议位置，调整保留范围，确认后保存。复盘仅在本人的未编辑静态照片具备尺寸时开放保存，已有方向修正的照片可进入编辑器裁剪。

在照片详情的叠放栏中切到具体版本，从更多菜单选择「设为主要项目」来更换封面，或者用详情工具栏的删除按钮删除当前照片。「保留此项，其余删除」会影响其他成员。删除封面后优先选择同组仍可见的时间线照片，再考虑归档成员。恢复旧封面不会覆盖当前封面。

## 数据与任务

官方编辑接口不变。编辑缩略图成功后继续派发 SmartSearch，再沿用重复检测。编辑状态仍按原版处理人脸和文字可见性，原始检测坐标保留。独立摄影分析快照按原有更新策略运行。本次没有自动更改同组其他成片的方向。

新接口 `POST /api/fork/assets/{id}/crop-version` 需要登录和 asset.upload，另检查本人读写权限及可见性。请求包含原图详情中的 checksum 和官方格式的 edits。第一项必须是 crop，以 EXIF 方向校正后的原图像素为单位，后续可以有 rotate 和 mirror。成功返回 HTTP 200 以及新照片的 id。单个 API 进程同时只渲染一张，渲染超时 90 秒。单页静态图片最多 1.2 亿像素，Live Photo、离线源、超出边界和无法解码的源拒绝处理。

输出独立 JPEG。常规方向、仅裁切、起点对齐 MCU 的 YCbCr 或灰度 JPEG（输入至多 256 MiB）直接裁切 DCT 系数，右下边界可落在块内。部分边界块仍可能包含画面外的数据，不适合用作隐私遮挡。未对齐、需要方向变换或其他不适用的输入按指定像素边界渲染，以质量 100、4:4:4 写入 JPEG，仍可能有细微误差。保留 RGB ICC 配置和白名单拍摄信息，重置方向，不复制旧缩略图和区域坐标。连续裁切以当前版本文件为源。复用后期工作台上传、配额、内容去重和原生叠放机制。新版本有独立文件和资产 ID。先发布叠放，再调用元数据提取及常规上传任务链。接口成功不代表后台分析已全部完成。重复请求用相同源 ID、校验值和相同编辑序列定位同一工作台版本。已提交版本不会因请求重放自动恢复或重新创建。删除照片不清除工作台历史。

## 构建与排障

配置独立可写的 IMMICH_PHOTO_EDIT_DIR。无需启用摄影助手模型。API 镜像应携带 /usr/local/bin/unimich-reframe、libvips.so.42 和已有的 ExifTool、图片工具。构建 API 镜像时如上下文缺少裁剪程序，build-api-image.mjs 调用 tools/reframe/build.sh。设置 ZIG 指向 Zig 0.13.0 可执行文件，UNIMICH_VIPS_LIBRARY 指向与镜像相同的 linux/amd64 动态库。同目录需放置镜像的 libc.so.6。将 UNIMICH_TURBOJPEG_PREFIX 指向 Linux amd64 的 libturbojpeg0-dev 解包后的 usr 目录，需包含 turbojpeg.h、静态库和版权声明（已测试 Debian 2.1.5-2）。替换源码或依赖后先运行下方命令重新生成工具层。

```sh
sh tools/reframe/build.sh "$API_CONTEXT" "$UNIMICH_VIPS_LIBRARY"
go test ./internal/application -run 'TestCrop|TestRotationFollowUp'
```

TestRenderCrop 在装有完整工具层的 Linux 环境运行，覆盖导出、工作台预览及越界拒绝。TestCropStackLifecycle 只供隔离容器内的空 PostgreSQL 库 reframe_test 使用，要求设置 UNIMICH_CROP_TEST=isolated。禁止对图库运行测试建表语句。

接口写入失败后先检查工作台版本、叠放和元数据任务，再决定是否重试。回退需一起恢复 Web、API、worker 和客户端。已入库的照片和封面仍是原生数据，回退程序不会删除这些数据。
