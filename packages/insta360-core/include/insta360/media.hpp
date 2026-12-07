#pragma once

#include <chrono>
#include <filesystem>
#include <optional>

#include "insta360/stitch.hpp"

namespace insta360 {

/// 只读提取 INSV 标定并导出流式 GPU 拼接着色器，不解码视频。
/// @param source 原始 INSV，沿用头尾有界标定读取规则。
/// @param destination 必须不存在的 UTF-8 shader 文件。
/// @param output 完整 2:1 全景像素尺寸。@param settings 与 CPU 模板共用的几何参数。
/// @throws std::exception 标定、尺寸或文件写入失败。
void export_insv_shader(const std::filesystem::path &source, const std::filesystem::path &destination, ImageSize output,
                        StitchSettings settings = {});

/// 离线短片导出请求；不读取或修改 Immich 数据库。
struct ExportOptions {
  ImageSize output{1280, 640};
  std::chrono::microseconds duration = std::chrono::seconds(3);
  /// 有值时直接导出指定视角的平面视频，否则导出完整全景。
  std::optional<View> perspective;
  StitchSettings stitch;
};

/// 同步与输出计数；不包含原文件路径、GPS 或其他私人 EXIF。
struct ExportResult {
  std::size_t paired_frames = 0;
  std::size_t dropped_frames = 0;
  std::int64_t maximum_pair_skew_us = 0;
  bool audio_copied = false;
};

/// 使用 FFmpeg 适配层读取双路 INSV，并以 H.264/AAC-compatible MP4 输出短片。
/// @param source 只读源文件，须含两路相同方形尺寸的视频与受支持的 p2 标定。
/// @param destination 必须不存在的 MP4
/// 路径；失败可能留下未完成的输出，由调用方处理。
/// @param options 短片时长、输出尺寸及固定视角；不启用防抖或光流。
/// @return 配对帧数与时间同步计数；源有音轨时复制第一路兼容音轨。
/// @throws std::exception 标定、解码、同步或输出失败；不会改写源文件。
[[nodiscard]] ExportResult export_insv(const std::filesystem::path &source, const std::filesystem::path &destination,
                                       const ExportOptions &options);

/// 解码左右双鱼眼 INSP 并输出 JPEG，可直接输出固定视角平面照片。
/// @param source 只读 JPEG 容器 INSP，需含受支持的 p2 标定。
/// @param destination 必须不存在的 JPEG 路径。
/// @param output 输出尺寸；未指定平面视角时须为 2:1。
/// @param perspective 可选的弧度制平面视角；无值时导出完整全景。
/// @param settings 模板拼接假设，不包含光流或防抖。
/// @throws std::exception 输入不支持、标定缺失、解码或编码失败。
void export_insp(const std::filesystem::path &source, const std::filesystem::path &destination, ImageSize output,
                 const std::optional<View> &perspective = std::nullopt, StitchSettings settings = {});

}  // namespace insta360
