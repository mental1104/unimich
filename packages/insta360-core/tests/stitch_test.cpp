#include "insta360/stitch.hpp"

#include <gtest/gtest.h>

#include <array>

namespace {
constexpr double pi = std::numbers::pi;
// 全部测试标定为人工构造，不使用私人文件内的原始数值。
constexpr auto p2 = "p2_50_50_50_0_0_0_50_150_50_0_0_0_200_100_";

/// p2 记录含两个半幅镜头，后镜头 X 需减去前半幅宽度。
TEST(Calibration, NormalizesTwoSeparateLensFrames) {
  const auto value = insta360::parse_p2_calibration(p2);
  EXPECT_DOUBLE_EQ(value.front.center_x, 0.5);
  EXPECT_DOUBLE_EQ(value.back.center_x, 0.5);
  EXPECT_DOUBLE_EQ(value.front.center_y, 0.5);
  EXPECT_DOUBLE_EQ(value.front.radius, 0.5);
  EXPECT_NO_THROW((void)insta360::parse_p2_calibration(std::string(p2) + "binary" + p2));
}

/// 缺失、非有限、截断及歧义标定不能静默回退成猜测参数。
TEST(Calibration, RejectsUnsupportedOrAmbiguousMetadata) {
  EXPECT_THROW((void)insta360::parse_p2_calibration("p2_1_2_"), std::invalid_argument);
  EXPECT_THROW((void)insta360::parse_p2_calibration("p2_nan_50_50_0_0_0_50_150_50_0_0_0_200_100_"),
               std::invalid_argument);
  EXPECT_THROW((void)insta360::parse_p2_calibration(std::string(p2) + "p2_50_55_50_0_0_0_50_150_50_0_0_0_200_100_"),
               std::invalid_argument);
}

/// 前后与接缝方向具有可独立计算的颜色，直接透视输出不能互换镜头。
TEST(Stitch, CardinalDirectionsAndSeamBlend) {
  const auto calibration = insta360::parse_p2_calibration(p2);
  const std::array<std::uint8_t, 12> red{255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0};
  const std::array<std::uint8_t, 12> blue{0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255};
  const insta360::RgbView a{{2, 2}, 6, red}, b{{2, 2}, 6, blue};
  const auto front = insta360::StitchMap::perspective(calibration, {2, 2}, {1, 1}, {0, 0, pi / 2, 1}).render(a, b);
  const auto back = insta360::StitchMap::perspective(calibration, {2, 2}, {1, 1}, {pi, 0, pi / 2, 1}).render(a, b);
  const auto seam = insta360::StitchMap::perspective(calibration, {2, 2}, {1, 1}, {pi / 2, 0, pi / 2, 1}).render(a, b);
  EXPECT_EQ(front.pixels, (std::vector<std::uint8_t>{255, 0, 0}));
  EXPECT_EQ(back.pixels, (std::vector<std::uint8_t>{0, 0, 255}));
  EXPECT_NEAR(seam.pixels[0], 128, 1);
  EXPECT_NEAR(seam.pixels[2], 128, 1);
}

/// 四个源像素的解析平均值验证双线性采样，行填充不能被当成像素。
TEST(Stitch, BilinearSamplingAndRowPadding) {
  const std::array<std::uint8_t, 16> gradient{0, 0, 0, 100, 100, 100, 99, 99, 200, 200, 200, 252, 252, 252, 99, 99};
  const insta360::RgbView view{{2, 2}, 8, gradient};
  const auto map =
      insta360::StitchMap::perspective(insta360::parse_p2_calibration(p2), {2, 2}, {1, 1}, {0, 0, pi / 2, 1});
  EXPECT_EQ(map.render(view, view).pixels, (std::vector<std::uint8_t>{138, 138, 138}));
  EXPECT_THROW((void)map.render({{2, 2}, 8, std::span(gradient).first(13)}, view), std::invalid_argument);
  EXPECT_THROW((void)map.render({{2, 2}, 5, gradient}, view), std::invalid_argument);
}

/// 全景输出和输入缓冲区在公开边界校验，不把无效数据交给采样器。
TEST(Stitch, ValidatesGeometryAndOutput) {
  const auto calibration = insta360::parse_p2_calibration(p2);
  EXPECT_THROW((void)insta360::StitchMap::panorama(calibration, {2, 3}, {4, 2}), std::invalid_argument);
  EXPECT_THROW((void)insta360::StitchMap::panorama(calibration, {2, 2}, {4, 3}), std::invalid_argument);
  EXPECT_THROW((void)insta360::StitchMap::panorama(calibration, {2, 2}, {4, 2}, {90, 2}), std::invalid_argument);
  EXPECT_THROW((void)insta360::StitchMap::perspective(calibration, {2, 2}, {4, 2}, {0, 0, pi / 2, 1}),
               std::invalid_argument);
}
}  // namespace
