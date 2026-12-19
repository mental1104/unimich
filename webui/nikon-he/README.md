# Nikon HE / HE* 本机构建

传统 NEF 由浏览器 Worker 直接调用 LibRaw。高效率格式需要额外的 `ticoraw` 解码器。仓库只保存 Rust 桥接源码及版本锁，普通 Web 构建无需 Rust。部署前请阅读 [ticoraw 上游的专利说明](https://github.com/lukaj99/ticoraw#patent-notice)。私有构建的二进制不放入 Git、公共静态目录或通用发行包。

1. 在内置 SSD 上安装 Rust、Cargo 和 `wasm32-unknown-unknown` 标准库。使用 rustup 时可运行 `rustup target add wasm32-unknown-unknown`。本次验证使用 Rust 1.100.1。
2. 在仓库根目录执行 `./webui/nikon-he/build.sh`。Cargo 按 `Cargo.lock` 校验依赖，单线程构建并限制 WASM 线性内存为 512 MiB，产物为 `.cache/web/nikon-he/he-v1.wasm`。
3. 生成私有部署包时，在 Web 构建完成后将产物放到服务端 Web 根目录下的 `.nikon/he-v1.wasm`。须使用支持私有目录的 Unimich Go 服务端，禁止直接使用公共文件服务器发布该目录。确认登录后 `GET /api/fork/nikon/he-v1.wasm` 返回 WebAssembly，匿名访问和直接请求静态路径不可下载。
4. 停用 HE 支持时，从私有部署包移除该文件即可。浏览器只在识别到高效率 NEF 条带时请求它。缺少组件或格式不受支持时解码失败，不切换到内嵌预览。

Worker 将 HE 压缩条带解码为 Bayer 数据，在内存中传递为无压缩 DNG，应用 MakerNote 记录的有效画幅、白平衡和方向。LibRaw 使用 AHD 去马赛克后输出 8 位 sRGB，供滤镜预览和导出。该过程不写原片，也不复制尼康相机内部色调曲线。第三方组件版本、源码链接和许可见 [NOTICE.txt](../static/nikon/NOTICE.txt)。

## 云端配方

在部署机用 Node 26 读取 [Nikon-Recipes](https://github.com/shouryan01/Nikon-Recipes/tree/e3b71fb9f34437fdf7a4ac7a080303003217f9f2) 的固定提交。需已安装 Web 依赖，克隆应含该版本的 Git 对象。示例中输出路径应为站点外的私有暂存目录。

```sh
git -C "$checkout" fsck --full
node webui/nikon-he/pack-recipes.mjs "$checkout" > "$private/recipes-v1.json.tmp" &&
  mv "$private/recipes-v1.json.tmp" "$private/recipes-v1.json"
```

校验摘要后把文件放到同一私有目录 `.nikon/recipes-v1.json`，保留原作者说明和使用条件。不要把第三方配方或打包文件提交到仓库或公共静态目录。更新版本时同步核对打包脚本和 Web 的 revision、目录分组、数量及单元测试。当前快照包含 112 款 Nikon Creators、30 款 Color Grading、135 款独立创作者作品和 5 款 NikonPC，其中 3 个 NCP 没有扩展名。通过登录会话一次读取完整包，任意条目异常则退回本机与内置配方。各设备共享云端目录，收藏和手动导入保存在各自浏览器。

新显影默认使用 NEF 内嵌 JPEG 的亮度统计匹配明暗，实际像素仍来自 RAW。可关闭该选项，旧版已保存的参数保持原先的亮度。分享照片时请遵守配方作者的署名要求。
