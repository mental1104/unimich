#include "insta360/stitch.hpp"

#include <algorithm>
#include <array>
#include <charconv>
#include <cmath>
#include <iomanip>
#include <limits>
#include <locale>
#include <optional>
#include <sstream>
#include <stdexcept>

namespace insta360 {
namespace {
constexpr double pi = std::numbers::pi;

/// 检查尺寸与 RGB24 容量；返回像素数，不分配内存。
/// @param size 待处理图像大小。@return 可安全乘以三的像素数。
std::size_t pixel_count(ImageSize size) {
  if (size.width <= 0 || size.height <= 0) throw std::invalid_argument("Invalid image dimensions");
  const auto width = static_cast<std::size_t>(size.width);
  const auto height = static_cast<std::size_t>(size.height);
  if (width > std::numeric_limits<std::size_t>::max() / height / 3) {
    throw std::invalid_argument("Image dimensions overflow");
  }
  return width * height;
}

/// 确认几何参数有意义；p2 三个未确认姿态字段不在此处擅自使用。
/// @param calibration 基础标定。@param source 两路镜头尺寸。@param settings
/// 几何近似设置。
void validate(const DualFisheyeCalibration &calibration, ImageSize source, StitchSettings settings) {
  pixel_count(source);
  if (source.width != source.height) throw std::invalid_argument("Expected square lens tracks");
  if (!std::isfinite(settings.lens_half_fov_degrees) || settings.lens_half_fov_degrees <= 90 ||
      settings.lens_half_fov_degrees >= 180 || !std::isfinite(settings.blend_degrees) || settings.blend_degrees <= 0 ||
      settings.blend_degrees >= settings.lens_half_fov_degrees - 90) {
    throw std::invalid_argument("Invalid fisheye field of view or blend width");
  }
  for (const auto &lens : {calibration.front, calibration.back}) {
    if (!std::isfinite(lens.center_x) || !std::isfinite(lens.center_y) || !std::isfinite(lens.radius) ||
        lens.center_x <= 0 || lens.center_x >= 1 || lens.center_y <= 0 || lens.center_y >= 1 || lens.radius <= 0 ||
        lens.radius > 1)
      throw std::invalid_argument("Invalid lens calibration");
  }
}

/// 验证 RGB 借用视图，不读取超出最后一行的填充。
/// @param view 调用方借用视图。@param expected 建表时的镜头尺寸。
void validate_view(const RgbView &view, ImageSize expected) {
  if (view.size.width != expected.width || view.size.height != expected.height) {
    throw std::invalid_argument("Lens frame size changed");
  }
  const auto row = static_cast<std::size_t>(expected.width) * 3;
  const auto rows = static_cast<std::size_t>(expected.height - 1);
  if (view.stride < row || (rows > 0 && view.stride > (std::numeric_limits<std::size_t>::max() - row) / rows) ||
      view.pixels.size() < view.stride * rows + row)
    throw std::invalid_argument("Invalid RGB buffer");
}

/// 在已验证的镜头内做单通道双线性插值。
/// @param view RGB24 只读图像。@param x 亚像素横坐标。@param y
/// 亚像素纵坐标。@param channel RGB 通道。
/// @return 插值后的浮点通道值。
double sample(const RgbView &view, float x, float y, std::size_t channel) {
  const auto x0 = static_cast<int>(x), y0 = static_cast<int>(y);
  const auto x1 = std::min(x0 + 1, view.size.width - 1), y1 = std::min(y0 + 1, view.size.height - 1);
  const double dx = x - x0, dy = y - y0;
  const auto at = [&](int px, int py) {
    return view.pixels[static_cast<std::size_t>(py) * view.stride + static_cast<std::size_t>(px) * 3 + channel];
  };
  return (at(x0, y0) * (1 - dx) + at(x1, y0) * dx) * (1 - dy) + (at(x0, y1) * (1 - dx) + at(x1, y1) * dx) * dy;
}
}  // namespace

DualFisheyeCalibration parse_p2_calibration(std::string_view metadata) {
  std::optional<std::array<double, 14>> found;
  std::size_t offset = 0;
  while ((offset = metadata.find("p2_", offset)) != std::string_view::npos) {
    std::array<double, 14> values{};
    auto cursor = offset + 3;
    bool valid = true;
    for (auto &value : values) {
      const auto end = metadata.find('_', cursor);
      if (end == std::string_view::npos) {
        valid = false;
        break;
      }
      const auto field = metadata.substr(cursor, end - cursor);
      const auto result = std::from_chars(field.data(), field.data() + field.size(), value);
      if (result.ec != std::errc{} || result.ptr != field.data() + field.size() || !std::isfinite(value)) {
        valid = false;
        break;
      }
      cursor = end + 1;
    }
    offset += 3;
    if (!valid) continue;
    if (found && *found != values) throw std::invalid_argument("Ambiguous p2 calibration");
    found = values;
  }
  if (!found) throw std::invalid_argument("Missing supported p2 calibration");
  const auto &v = *found;
  const double half_width = v[12] / 2, height = v[13];
  if (half_width <= 0 || height <= 0 || std::abs(half_width - height) > 1) {
    throw std::invalid_argument("Unsupported p2 calibration layout");
  }
  const DualFisheyeCalibration result{{v[1] / half_width, v[0] / height, v[2] / height},
                                      {(v[7] - half_width) / half_width, v[6] / height, v[8] / height}};
  validate(result, {2, 2}, {});
  return result;
}

StitchMap::StitchMap(ImageSize source, ImageSize output)
    : source_(source), output_(output), mapping_(pixel_count(output)) {}

StitchMap::Mapping StitchMap::map_direction(const DualFisheyeCalibration &calibration, ImageSize source,
                                            StitchSettings settings, double longitude, double latitude) {
  const double x = std::cos(latitude) * std::sin(longitude), y = std::sin(latitude),
               z = std::cos(latitude) * std::cos(longitude);
  const double half_fov = settings.lens_half_fov_degrees * pi / 180;
  // 相反光轴的后镜头局部 X 翻转，保证两个半球在接缝处方向连续。
  const auto lens_sample = [&](const LensCalibration &lens, double local_x, double local_z) -> Sample {
    const double theta = std::acos(std::clamp(local_z, -1.0, 1.0));
    const double radial = std::hypot(local_x, y);
    const double radius = theta / half_fov * lens.radius;
    const double u = lens.center_x + (radial > 1e-12 ? radius * local_x / radial : 0);
    const double v = lens.center_y - (radial > 1e-12 ? radius * y / radial : 0);
    const bool visible = theta <= half_fov && u >= 0 && u <= 1 && v >= 0 && v <= 1;
    return {static_cast<float>(std::clamp(u * source.width - 0.5, 0.0, static_cast<double>(source.width - 1))),
            static_cast<float>(std::clamp(v * source.height - 0.5, 0.0, static_cast<double>(source.height - 1))),
            visible};
  };
  const auto front = lens_sample(calibration.front, x, z), back = lens_sample(calibration.back, -x, -z);
  const double axis = std::sin(settings.blend_degrees * pi / 180);
  const double blend = std::clamp((z + axis) / (2 * axis), 0.0, 1.0);
  const double weight = front.visible ? (back.visible ? blend * blend * (3 - 2 * blend) : 1) : 0;
  return {front, back, static_cast<float>(weight)};
}

StitchMap StitchMap::panorama(const DualFisheyeCalibration &calibration, ImageSize source, ImageSize output,
                              StitchSettings settings) {
  validate(calibration, source, settings);
  if (static_cast<std::int64_t>(output.width) != static_cast<std::int64_t>(output.height) * 2) {
    throw std::invalid_argument("Expected 2:1 panorama output");
  }
  StitchMap map(source, output);
  for (int y = 0; y < output.height; ++y)
    for (int x = 0; x < output.width; ++x) {
      map.mapping_[static_cast<std::size_t>(y) * output.width + x] =
          map_direction(calibration, source, settings, ((x + 0.5) / output.width - 0.5) * 2 * pi,
                        (0.5 - (y + 0.5) / output.height) * pi);
    }
  return map;
}

StitchMap StitchMap::perspective(const DualFisheyeCalibration &calibration, ImageSize source, ImageSize output,
                                 const View &view, StitchSettings settings) {
  validate(calibration, source, settings);
  pixel_count(output);
  if (std::abs(view.aspect_ratio - static_cast<double>(output.width) / output.height) > 1e-9) {
    throw std::invalid_argument("Perspective aspect ratio does not match output");
  }
  StitchMap map(source, output);
  for (int y = 0; y < output.height; ++y)
    for (int x = 0; x < output.width; ++x) {
      const auto uv = project(view, 2 * (x + 0.5) / output.width - 1, 1 - 2 * (y + 0.5) / output.height);
      map.mapping_[static_cast<std::size_t>(y) * output.width + x] =
          map_direction(calibration, source, settings, (uv.u - 0.5) * 2 * pi, (0.5 - uv.v) * pi);
    }
  return map;
}

std::string make_libplacebo_shader(const DualFisheyeCalibration &calibration, ImageSize output,
                                   StitchSettings settings) {
  validate(calibration, {2, 2}, settings);
  pixel_count(output);
  if (static_cast<std::int64_t>(output.width) != static_cast<std::int64_t>(output.height) * 2)
    throw std::invalid_argument("Expected 2:1 panorama output");
  std::ostringstream text;
  text.imbue(std::locale::classic());
  text << std::setprecision(17) << std::showpoint;
  text << "//!HOOK MAIN\n//!BIND HOOKED\n//!WIDTH " << output.width << "\n//!HEIGHT " << output.height
       << "\n//!DESC Insta360 calibrated template panorama\n";
  text << "const float half_fov = " << settings.lens_half_fov_degrees * pi / 180 << ";\n";
  text << "const float seam_axis = " << std::sin(settings.blend_degrees * pi / 180) << ";\n";
  // 与 CPU 映射一致：输入左右半幅对应独立方形镜头，后镜头的局部 X、Z 翻转。
  text << R"glsl(
// 根据镜头标定采样左右半幅，alpha 只表示几何可见性。
// ray 是镜头局部方向；lens 是圆心与半径；half_offset 为前镜头 0、后镜头 1。
// 返回 RGB 与几何可见性，不能把相邻半幅作为边界插值来源。
vec4 lens_sample(vec3 ray, vec3 lens, float half_offset) {
  float theta = acos(clamp(ray.z, -1.0, 1.0));
  vec2 uv = lens.xy + lens.z * theta / half_fov * vec2(ray.x, -ray.y) / max(length(ray.xy), 0.000000001);
  float visible = theta <= half_fov && all(greaterThanEqual(uv, vec2(0.0))) && all(lessThanEqual(uv, vec2(1.0))) ? 1.0 : 0.0;
  vec2 margin = vec2(HOOKED_pt.x, HOOKED_pt.y * 0.5);
  vec2 bounded = clamp(uv, margin, vec2(1.0) - margin);
  return vec4(HOOKED_tex(vec2((bounded.x + half_offset) * 0.5, bounded.y)).rgb, visible);
}
// 输出完整等距柱状画面，网页仍使用普通透视视口。
vec4 hook() {
  float lon = (HOOKED_pos.x - 0.5) * 6.283185307179586;
  float lat = (0.5 - HOOKED_pos.y) * 3.141592653589793;
  vec3 ray = vec3(cos(lat) * sin(lon), sin(lat), cos(lat) * cos(lon));
)glsl";
  const auto &a = calibration.front;
  const auto &b = calibration.back;
  text << "  vec4 a = lens_sample(ray, vec3(" << a.center_x << ',' << a.center_y << ',' << a.radius << "), 0.0);\n";
  text << "  vec4 b = lens_sample(vec3(-ray.x, ray.y, -ray.z), vec3(" << b.center_x << ',' << b.center_y << ','
       << b.radius << "), 1.0);\n";
  text << R"glsl(
  float weight = smoothstep(-seam_axis, seam_axis, ray.z);
  weight = a.a > 0.0 ? (b.a > 0.0 ? weight : 1.0) : 0.0;
  return vec4(mix(b.rgb * b.a, a.rgb * a.a, weight), 1.0);
}
)glsl";
  return text.str();
}

RgbImage StitchMap::render(const RgbView &front, const RgbView &back) const {
  validate_view(front, source_);
  validate_view(back, source_);
  RgbImage result{output_, std::vector<std::uint8_t>(mapping_.size() * 3)};
  for (std::size_t i = 0; i < mapping_.size(); ++i) {
    const auto &map = mapping_[i];
    for (std::size_t channel = 0; channel < 3; ++channel) {
      const double a = map.front.visible ? sample(front, map.front.x, map.front.y, channel) : 0;
      const double b = map.back.visible ? sample(back, map.back.x, map.back.y, channel) : 0;
      result.pixels[i * 3 + channel] = static_cast<std::uint8_t>(
          std::clamp(std::lround(a * map.front_weight + b * (1 - map.front_weight)), 0L, 255L));
    }
  }
  return result;
}
}  // namespace insta360
