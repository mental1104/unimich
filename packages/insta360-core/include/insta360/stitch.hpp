#pragma once

#include <cstddef>
#include <cstdint>
#include <span>
#include <string>
#include <string_view>
#include <vector>

#include "insta360/projection.hpp"

namespace insta360 {

/// 图像像素尺寸；实际采样和分配前检查正值及容量溢出。
struct ImageSize {
  int width;
  int height;
};

/// 单路方形鱼眼画面的归一化圆心和半径；不包含未确认的 p2 姿态语义。
struct LensCalibration {
  double center_x;
  double center_y;
  double radius;
};

/// 左右镜头标定，适用于单个文件中两路独立方形镜头流。
struct DualFisheyeCalibration {
  LensCalibration front;
  LensCalibration back;
};

/// 模板拼接假设：等距鱼眼、两镜头背靠背；角度单位为度。
struct StitchSettings {
  double lens_half_fov_degrees = 100;
  double blend_degrees = 2;
};

/// 只读 RGB24 借用视图；数据仅须在 render 调用期间有效，允许行尾填充。
struct RgbView {
  ImageSize size;
  std::size_t stride;
  std::span<const std::uint8_t> pixels;
};

/// 独占连续 RGB24 帧；行步长固定为 width*3，可交给任意平台编码器。
struct RgbImage {
  ImageSize size;
  std::vector<std::uint8_t> pixels;
};

/// 从调用方读取的元数据字节中解析受支持的 p2 标定；不读取文件或保留字符串引用。
/// @param metadata 包含标定串的原始字节；允许重复的相同标定，不允许歧义标定。
/// @return 相对于两个独立方形镜头画面的标定。
/// @throws std::invalid_argument 缺失、损坏、布局不支持或多个候选冲突。
[[nodiscard]] DualFisheyeCalibration parse_p2_calibration(std::string_view metadata);

/// 为 libplacebo 生成与 CPU 模板相同的双镜头采样着色器，不包含原片路径或 EXIF。
/// @param calibration 归一化镜头标定。@param output 完整 2:1 全景像素尺寸。
/// @param settings 与 CPU 核心共用的半视场角和接缝宽度。
/// @return 独占 GLSL/mpv hook 文本，由调用方上传 GPU 并管理其生命周期。
[[nodiscard]] std::string make_libplacebo_shader(const DualFisheyeCalibration &calibration, ImageSize output,
                                                 StitchSettings settings = {});

/// 不可变的双鱼眼查找表，与文件容器、解码器和编码器解耦；构建后可跨线程只读复用。
class StitchMap {
 public:
  /// 构建完整等距柱状全景映射。
  /// @param calibration 当前文件标定；圆心和半径以单路画面尺寸归一化。
  /// @param source 两路解码图像的相同方形尺寸。
  /// @param output 输出尺寸，须为完整 2:1 全景。
  /// @param settings 已明确的几何近似与接缝混合宽度，不推断官方光流参数。
  /// @return 只含采样坐标的独占查找表；无媒体数据引用。
  [[nodiscard]] static StitchMap panorama(const DualFisheyeCalibration &calibration, ImageSize source, ImageSize output,
                                          StitchSettings settings = {});

  /// 直接构建平面透视导出映射，省去中间全景重采样。
  /// @param calibration 当前文件的双镜头标定。
  /// @param source 两路相同方形镜头画面的尺寸。
  /// @param output 平面输出像素尺寸。
  /// @param view 弧度制视角；宽高比须与 output 一致。
  /// @param settings 模板拼接参数。
  /// @return 可重复用于同一视频所有帧的映射。
  [[nodiscard]] static StitchMap perspective(const DualFisheyeCalibration &calibration, ImageSize source,
                                             ImageSize output, const View &view, StitchSettings settings = {});

  /// 对时间戳已由调用方对齐的两路镜头帧进行双线性采样和接缝羽化。
  /// @param front 只读前镜头 RGB24 数据，尺寸须匹配建表时的 source。
  /// @param back 只读后镜头 RGB24 数据，尺寸须匹配建表时的 source。
  /// @return 新分配的输出帧，所有权归调用方；不修改输入。
  /// @throws std::invalid_argument 尺寸、步长或缓冲区长度不匹配。
  [[nodiscard]] RgbImage render(const RgbView &front, const RgbView &back) const;

 private:
  /// 一个镜头中的亚像素坐标；不可见时不采样。
  struct Sample {
    float x;
    float y;
    bool visible;
  };
  /// 一个输出像素对应的双镜头位置及前镜头混合权重。
  struct Mapping {
    Sample front;
    Sample back;
    float front_weight;
  };

  /// 分配查找表并验证容量，映射项随后由工厂逐项填充。
  /// @param source 镜头尺寸。@param output 输出尺寸。
  StitchMap(ImageSize source, ImageSize output);

  /// 为一个世界方向生成鱼眼映射；私有纯函数，不保留外部引用。
  /// @param calibration 双镜头标定。@param source 镜头尺寸。
  /// @param settings 近似投影参数。@param longitude 经度弧度。@param latitude
  /// 纬度弧度。
  /// @return 双镜头采样坐标和混合权重。
  [[nodiscard]] static Mapping map_direction(const DualFisheyeCalibration &calibration, ImageSize source,
                                             StitchSettings settings, double longitude, double latitude);

  ImageSize source_;
  ImageSize output_;
  std::vector<Mapping> mapping_;
};

}  // namespace insta360
