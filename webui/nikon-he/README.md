# Nikon HE / HE* 本机构建

传统 NEF 由浏览器 Worker 直接调用 LibRaw。高效率格式需要额外的 `ticoraw` 解码器。仓库只保存 Rust 桥接源码及版本锁，普通 Web 构建无需 Rust。部署前请阅读 [ticoraw 上游的专利说明](https://github.com/lukaj99/ticoraw#patent-notice)。私有构建的二进制不放入 Git、公共静态目录或通用发行包。

1. 在内置 SSD 上安装 Rust、Cargo 和 `wasm32-unknown-unknown` 标准库。使用 rustup 时可运行 `rustup target add wasm32-unknown-unknown`。本次验证使用 Rust 1.100.1。
2. 在仓库根目录执行 `./webui/nikon-he/build.sh`。Cargo 按 `Cargo.lock` 校验依赖，单线程构建并限制 WASM 线性内存为 512 MiB，产物为 `.cache/web/nikon-he/he-v1.wasm`。
3. 生成私有部署包时，在 Web 构建完成后将产物放到服务端 Web 根目录下的 `.nikon/he-v1.wasm`。须使用支持私有目录的 Unimich Go 服务端，禁止直接使用公共文件服务器发布该目录。确认登录后 `GET /api/fork/nikon/he-v1.wasm` 返回 WebAssembly，匿名访问和直接请求静态路径不可下载。
4. 停用 HE 支持时，从私有部署包移除该文件即可。浏览器只在识别到高效率 NEF 条带时请求它。缺少组件或格式不受支持时解码失败，不切换到内嵌预览。

Worker 将 HE 压缩条带解码为 Bayer 数据，在内存中传递为无压缩 DNG，应用 MakerNote 记录的有效画幅、白平衡和方向。LibRaw 使用 AHD 去马赛克后输出 8 位 sRGB，供滤镜预览和导出。该过程不写原片，也不复制尼康相机内部色调曲线。第三方组件版本、源码链接和许可见 [NOTICE.txt](../static/nikon/NOTICE.txt)。
