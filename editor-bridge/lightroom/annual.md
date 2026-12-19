# Lightroom Classic 批量编辑

使用同一套 Unimich 选片器、只读 UUID 路径及插件元数据。安装新版插件后重启 Lightroom Classic，打开独立制作目录，先通过选片器发送照片。只允许一位操作者写入制作目录。指定的 Catalog 路径必须与 Lightroom 报告的完整路径相同。

在本目录调用 Python 3，每个编辑版本都要独立 UUID。将示例变量替换为实际值。

```sh
python3 submit.py --catalog "$CATALOG" --asset "$SOURCE" --ext nef \
  --edit "$EDIT" --style '自然' --notes '收回高光并提亮暗部' \
  --settings '{"Highlights2012":-32,"Shadows2012":22}'
python3 submit.py --catalog "$CATALOG" --asset "$SOURCE" --ext nef \
  --edit "$NEW_EDIT" --style '自然' --notes '从已存参数恢复' \
  --restore "$EDIT" --parent "$UNIMICH_VERSION"
```

- `--ext` 按挂载文件实际后缀填写。普通参数叠加在照片当前状态上。每次编辑都先备份调整并在 Lightroom 创建编辑前快照，然后应用参数、创建同名编辑快照、读回实际参数并导出全尺寸 sRGB JPEG。快照不覆盖同名历史。切换风格时要明确处理前一版调整。
- 工程包存于 `~/Unimich Media/Lightroom/annual/<编辑 UUID>/`。可在第一次提交前将 annual 链接到已有的大容量目录。保留整个工程包和原片。manifest.json 记录来源、编辑、风格、说明和导出规格，request 保留原请求，before.json 和 develop.json 保存 SDK 读回值，result.jpg 是成片。done 表示导出完成，仍需检查实际图像、参数和导入回执。
- 恢复读取同图库同资产的 develop.json。在新 Catalog 中先经选片器重新导入。保留对应 Lightroom 版本、相机配置文件、镜头配置文件和外部依赖。SDK 参数无法保证恢复所有 AI 蒙版、生成式编辑或第三方资源。另行备份关闭后的 Catalog 和相关数据。
- 同一编辑 ID 重复提交相同请求可读取已完成结果。超时先查活动会话及 started、done、error。若任务未开始可原样重试。已开始且中断的任务不会自动重放，核查快照、图片状态和错误后用新编辑 ID 重试。不要覆盖或删除原有工程包。
- 两端模拟测试分别在 editor-bridge 目录运行 `lua lightroom/test.lua`，在 lightroom 目录运行 `python3 -m unittest test_submit`。

### 年度选源和成片描述

在匹配好的同一次曝光内调用 `annual_history.preferred`，先取 NEF，再取 DNG，最后取 JPEG。选择后若原文件暂时无法读取，重试同一个来源。不要用另一张连拍代替。重导旧版本继续使用已记录的原片。

调用 `annual_history.history(meta, receipt, passes)` 前，核验已提交成片、哈希、原片关联和 Lightroom 参数读回。按时间提供每次实际运行的编辑 ID、来源、创建时间、调整前的值、已核验的参数和导出设置。一次 SDK 批量应用记为一个步骤。修订稿保留每轮快照与导出，描述只列出本轮变化。

返回结构包含版本 ID、原片 ID、编辑 ID、思路、步骤和可展示的描述。调用方保存结构化记录，并仅对回执中的成片版本更新描述。保留已有个人文字，不写原片。此模块不请求服务端，也不会创建或修改数据库表。
