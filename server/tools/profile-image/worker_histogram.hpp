#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <limits>
#include <ostream>

namespace {
namespace worker_thumbnails {

/// 在已物化的 8 位未预乘像素上计数。没有持有原图指针，不再次执行 libvips 解码。
class Histogram final {
 public:
  /// @param data 仅在当前 RawBoundary 调用内有效的连续像素，顺序为灰度、灰度及透明度、RGB 或 RGBA。
  /// @param length 实际可用字节数。非法维度、通道数或超出数据库计数上限时跳过统计。
  void Measure(const void* data, std::size_t length, int width, int height, int bands) noexcept {
    if (data == nullptr || width <= 0 || height <= 0 || bands < 1 || bands > 4) return;
    const std::int64_t pixels = static_cast<std::int64_t>(width) * height;
    if (pixels > std::numeric_limits<std::int32_t>::max() ||
        static_cast<std::uint64_t>(pixels * bands) != length) return;
    width_ = width;
    height_ = height;
    const auto* p = static_cast<const unsigned char*>(data);
    for (std::int64_t i = 0; i < pixels; ++i, p += bands) {
      if ((bands == 2 || bands == 4) && p[bands - 1] == 0) continue;
      const unsigned int r = p[0];
      const unsigned int g = bands < 3 ? r : p[1];
      const unsigned int b = bands < 3 ? r : p[2];
      // 版本 1 在输出色彩空间的编码值上应用与调图建议相同的亮度权重，四舍五入到最近一档。
      const unsigned int luma = (2126U * r + 7152U * g + 722U * b + 5000U) / 10000U;
      ++luma_[luma];
      ++red_[r];
      ++green_[g];
      ++blue_[b];
      ++count_;
    }
  }

  /// 全透明或无法安全计数时不提供统计，预览仍可正常生成。
  [[nodiscard]] bool HasPixels() const noexcept { return count_ != 0; }

  /// 只输出原始计数。由 Go 任务根据本次输入判定原片、机内嵌入图或历史预览。
  void Write(std::ostream& output) const {
    output << "{\"width\":" << width_ << ",\"height\":" << height_ << ",\"pixelCount\":" << count_;
    output << ",\"lumaBins\":";
    WriteBins(output, luma_);
    output << ",\"redBins\":";
    WriteBins(output, red_);
    output << ",\"greenBins\":";
    WriteBins(output, green_);
    output << ",\"blueBins\":";
    WriteBins(output, blue_);
    output << '}';
  }

 private:
  using Bins = std::array<std::uint32_t, 256>;
  static void WriteBins(std::ostream& output, const Bins& bins) {
    output << '[' << bins[0];
    for (std::size_t i = 1; i < bins.size(); ++i) output << ',' << bins[i];
    output << ']';
  }

  int width_ = 0;
  int height_ = 0;
  std::uint32_t count_ = 0;
  Bins luma_{};
  Bins red_{};
  Bins green_{};
  Bins blue_{};
};

}  // namespace worker_thumbnails
}  // namespace
