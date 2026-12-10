#pragma once

#include <cmath>
#include <numbers>
#include <stdexcept>

namespace insta360 {

/// 平面视口的相机姿态，角度均为弧度；yaw=0、pitch=0 指向全景中心。
struct View {
  double yaw;
  double pitch;
  double horizontal_fov;
  double aspect_ratio;
};

/// 等距柱状全景的归一化纹理坐标；u 环绕，v 从顶部向底部增长。
struct PanoramaUv {
  double u;
  double v;
};

/// 将平面视口中的采样点映射到完整 360×180 度等距柱状全景。
/// @param view 只读相机参数，FOV 必须在 (0, pi)，宽高比必须为正，所有值必须有限。
/// @param x 平面横坐标，范围 [-1, 1]，从左到右。
/// @param y 平面纵坐标，范围 [-1, 1]，从底到顶。
/// @return 源全景纹理坐标；不分配帧内存，不解码媒体。
/// @throws std::invalid_argument 参数非有限值或超出上述范围。
[[nodiscard]] inline PanoramaUv project(const View& view, double x, double y) {
  constexpr double pi = std::numbers::pi;
  if (!std::isfinite(view.yaw) || !std::isfinite(view.pitch) ||
      !std::isfinite(view.horizontal_fov) || !std::isfinite(view.aspect_ratio) ||
      !std::isfinite(x) || !std::isfinite(y) || view.horizontal_fov <= 0 ||
      view.horizontal_fov >= pi || view.aspect_ratio <= 0 ||
      std::abs(x) > 1 || std::abs(y) > 1) {
    throw std::invalid_argument("Invalid perspective view");
  }

  const double scale = std::tan(view.horizontal_fov / 2);
  const double ray_x = x * scale;
  const double ray_y = y * scale / view.aspect_ratio;
  // 先俯仰再水平旋转；坐标与媒体解码、平台图形 API 无关。
  const double pitched_y = ray_y * std::cos(view.pitch) + std::sin(view.pitch);
  const double pitched_z = std::cos(view.pitch) - ray_y * std::sin(view.pitch);
  const double world_x = ray_x * std::cos(view.yaw) + pitched_z * std::sin(view.yaw);
  const double world_z = pitched_z * std::cos(view.yaw) - ray_x * std::sin(view.yaw);
  const double longitude = std::atan2(world_x, world_z);
  const double latitude = std::atan2(pitched_y, std::hypot(world_x, world_z));
  const double u = longitude / (2 * pi) + 0.5;
  return {u - std::floor(u), 0.5 - latitude / pi};
}

}  // namespace insta360
