# 头像原生处理工具

`unimich-profile-image` 是 Go API 内部调用的单次转换程序。HTTP、权限、配置、数据库引用和文件删除仍由 Go 用例处理。程序只接收输入、输出、颜色空间、格式、尺寸、质量和渐进标志七个参数；不连接数据库或 worker。Go 使用已打开文件描述符传递输入和输出，不把用户提供的路径交给工具。

处理顺序对齐冻结 Sharp 0.35.5：解码和自动方向、ICC 处理、线性光缩放、raw 中间结果，再编码 JPEG/WebP/JXL。透明像素的 premultiplied 标志也保留原行为。上游来源和许可位于 `../../runtime/notices/profile-image/`，不能只复制二进制而遗漏这些通知。

## 构建与打包

使用 CMake 和 C++20 编译器，依赖通过 pkg-config 的 `vips-cpp` 查找。构建目标为 `unimich-profile-image`。当前验证使用 Debian libvips 8.16.1 开发头文件，运行库来自冻结 worker 的 libvips 8.18.7；只在 Linux x86_64 验证，不据此保证其他版本或架构兼容。

`collect-runtime.mjs` 依次接收冻结镜像、已构建二进制的绝对路径、全新私有输出目录。它在无网络临时容器中收集 ELF 依赖、编码模块、字体、ICC、配置和依赖版权，并记录 SHA-256、包信息及来源镜像。收集结果的 `runtime/` 作为仓库外构建上下文的 `profile-image-runtime/`。另将仓库中的来源通知复制到该层的 `/usr/share/doc/unimich/profile-image/upstream/`。

运行层不含 Node。Go 的子进程环境显式设置 `/usr/local/lib` 等动态库搜索路径、字体配置和 `VIPS_CONCURRENCY=1`，不继承数据库或登录凭据。Dockerfile 在 Go 二进制之前复制该目录，后续只改 Go 时可复用工具层；升级原生代码或依赖时重新构建和核验此层。

## 验证边界

`server/test/compatibility/prepare-profile-image-goldens.mjs` 在已归属隔离栈中调用原 MediaRepository 生成合成参照。`run-profile-image-native.mjs` 直接执行候选镜像中的工具，随后用独立冻结 Sharp 解码并比较完整编码 SHA-256、尺寸、像素及 ICC。候选镜像不需要 shell 或 Node。

`run-go-user-images-upload.mjs` 经实际 HTTP 验证上传、当前配置、持久引用、下载字节和原 worker 删除输入/旧头像；`compare-user-image-upload-responses.mjs` 对照双方错误正文及已独立验证的图像结果。动态用户、路径和时间必须先由各自客户端验证，不能无条件归一化。

r200 原生工件 44/44、两端 HTTP 各 26/26 通过。HTTP 当前只覆盖默认 P3/WebP，其他输出配置仅有独立原生工件验证。SVG/HEIF/RAW 等输入、损坏请求、并发、取消及数据库/队列故障仍待扩充；不能将这组结果当作完整头像契约验收。
