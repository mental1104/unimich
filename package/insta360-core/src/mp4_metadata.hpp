#pragma once
#include <filesystem>

#include "insta360/stitch.hpp"

namespace insta360 {
/// 为本 SDK 刚完成的非 fragmented MP4 添加兼容 ExifTool 的 Google 球面 XML。
/// @param destination 已关闭的独占输出文件，moov 必须在文件末尾；不用于任意原片。
/// @param size 全景画幅，只写几何信息，不复制源 EXIF。
/// @throws std::exception 文件结构不符或写入失败；只修改调用方生成的新文件。
void append_spherical_metadata(const std::filesystem::path& destination, ImageSize size);
}  // namespace insta360
