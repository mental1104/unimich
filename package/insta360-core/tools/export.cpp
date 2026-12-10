#include <charconv>
#include <iostream>
#include <limits>
#include <stdexcept>
#include <string_view>

#include "insta360/media.hpp"

namespace {
/// 从命令行读取有限数值，拒绝尾部垃圾字符。
/// @param text ASCII 数值。@return 已解析值；无效时抛异常。
double number(std::string_view text) {
  double value = 0;
  const auto result = std::from_chars(text.data(), text.data() + text.size(), value);
  if (result.ec != std::errc{} || result.ptr != text.data() + text.size() || !std::isfinite(value)) {
    throw std::invalid_argument("Invalid numeric argument");
  }
  return value;
}
}  // namespace

/// 独立 SDK 导出入口；原片只读、输出必须不存在，诊断不输出原片路径或 EXIF。
/// @param argc 参数个数。@param argv 输入、输出、宽、高；视频需先给秒数，可再给 yaw/pitch/FOV（度）。
/// @return 成功为0；参数或导出失败为1。输出格式计数为 ASCII JSON。
int main(int argc, char **argv) {
  try {
    if (argc == 6 && std::string_view(argv[1]) == "--shader") {
      const double width = number(argv[4]), height = number(argv[5]);
      if (width < 1 || height < 1 || width > std::numeric_limits<int>::max() ||
          height > std::numeric_limits<int>::max() || width != std::floor(width) || height != std::floor(height))
        throw std::invalid_argument("Invalid shader dimensions");
      insta360::export_insv_shader(argv[2], argv[3], {static_cast<int>(width), static_cast<int>(height)});
      std::cout << "{\"shader_written\":true}\n";
      return 0;
    }
    const bool photo = argc == 5 || argc == 8;
    if (!photo && argc != 6 && argc != 9)
      throw std::invalid_argument(
          "Usage: insta360-export input output width "
          "height [seconds] [yaw pitch horizontal_fov]");
    const double width = number(argv[3]), height = number(argv[4]), seconds = photo ? 1 : number(argv[5]);
    if (width < 1 || height < 1 || width > std::numeric_limits<int>::max() ||
        height > std::numeric_limits<int>::max() || width != std::floor(width) || height != std::floor(height) ||
        seconds <= 0 || seconds > std::numeric_limits<std::int64_t>::max() / 1000000)
      throw std::invalid_argument("Invalid export bounds");
    insta360::ExportOptions options;
    options.output = {static_cast<int>(width), static_cast<int>(height)};
    options.duration = std::chrono::microseconds(static_cast<std::int64_t>(seconds * 1000000));
    const int angle = photo ? 5 : 6;
    if (argc == 9 || argc == 8)
      options.perspective =
          insta360::View{number(argv[angle]) * std::numbers::pi / 180, number(argv[angle + 1]) * std::numbers::pi / 180,
                         number(argv[angle + 2]) * std::numbers::pi / 180, width / height};
    if (photo) {
      insta360::export_insp(argv[1], argv[2], options.output, options.perspective, options.stitch);
      std::cout << "{\"image_written\":true}\n";
      return 0;
    }
    const auto result = insta360::export_insv(argv[1], argv[2], options);
    std::cout << "{\"paired_frames\":" << result.paired_frames << ",\"dropped_frames\":" << result.dropped_frames
              << ",\"maximum_pair_skew_us\":" << result.maximum_pair_skew_us
              << ",\"audio_copied\":" << (result.audio_copied ? "true" : "false") << "}\n";
    return 0;
  } catch (const std::exception &error) {
    std::cerr << error.what() << '\n';
    return 1;
  }
}
