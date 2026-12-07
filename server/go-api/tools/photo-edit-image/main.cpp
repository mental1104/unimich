// 缩放、ICC 与编码顺序依据 Sharp 0.35.5 pipeline.cc/common.cc，Lovell Fuller and others，Apache-2.0。
// 来源与许可证复用 runtime/notices/profile-image；本工具不执行 HTTP、模型或数据库业务。
#include <vips/vips8>

#include <algorithm>
#include <charconv>
#include <cmath>
#include <cstdint>
#include <filesystem>
#include <fstream>
#include <iomanip>
#include <iostream>
#include <iterator>
#include <memory>
#include <optional>
#include <stdexcept>
#include <string>
#include <string_view>
#include <variant>
#include <vector>

namespace {
/// 解码器识别结果；Other 允许检查已解码但不属于原上传格式白名单的图片。
enum class Format { Jpeg, Png, Webp, Tiff, Heif, Gif, Magick, Other };
/// HEIF 容器的实际编码，不根据客户端文件名猜测 HEIC。
enum class HeifCompression { Hevc, Av1, Other };
/// 三种独立内部操作，路径借用由 Go 打开的文件描述符，不接收业务身份。
struct Inspect { std::filesystem::path input; };
/// 工作台预览与HEIC/内嵌RAW模型输入的固定编码约定，不接受任意质量或大小参数。
enum class PreviewPurpose { Workbench, ModelInput };
/// 预览输出位置必须由调用方预先创建并拥有；purpose决定原2400/Q93或4096/Q90流程。
struct Preview { std::filesystem::path input; std::filesystem::path output; PreviewPurpose purpose; };
/// 亮度统计读取实际模型输入，不修改图片或应用数据库。
struct Histogram { std::filesystem::path input; };
/// 标注只叠加Go按固定模板生成的SVG，不接收或执行模型生成的XML/代码。
struct Annotation { std::filesystem::path input; std::filesystem::path output; std::filesystem::path svg; };
/// 四边裁剪百分比，分别限制0..30，保留至少原图40%的轴长。
struct Crop { double left; double top; double right; double bottom; };
/// 实际曝光选区形状；target/kind只用于上层建议与标注，不影响像素公式。
enum class Shape { Ellipse, Rectangle };
/// 原片百分比坐标及局部EV，坐标框在应用时裁到原片边界。
struct Region { Shape shape; double x; double y; double width; double height; double exposure; };
/// 模型Schema已经约束的成片参数；原生边界再次检查同一范围，不接受命令或任意配置。
struct Render {
  std::filesystem::path input;
  std::filesystem::path output;
  Crop crop;
  double exposure;
  double warmth;
  double contrast;
  double saturation;
  std::vector<Region> regions;
};
/// 内部 CLI 解析后即转换为互斥请求，不把字符串命令带入图像流程。
using Request = std::variant<Inspect, Preview, Histogram, Render, Annotation>;
/// 只持有一个解码阶段的图像及其实际格式，像素生命周期由 VImage 管理。
struct Input { vips::VImage image; Format format; };
/// 固定元数据协议；上传许可由原格式、页数与 HEIF 编码共同决定。
struct Metadata {
  Format format;
  int width;
  int height;
  int pages;
  std::optional<HeifCompression> compression;
};
/// 两个轴的独立缩小倍率，保留单像素长图的原 libvips 舍入行为。
struct Shrink { double horizontal; double vertical; };
/// EXIF 镜像操作必须在缩放和旋转之后，不能用任意 autorot 改写顺序。
struct Orientation { VipsAngle rotation; bool horizontalMirror; };
/// 原工作台报告使用的百分比，字段顺序与 measurePhotoEditImage 一致。
struct Measurement {
  double darkPercent;
  double middlePercent;
  double brightPercent;
  double blackClippedPercent;
  double whiteClippedPercent;
};

/// 在所有 VImage 析构后关闭全局 libvips；进程仅执行一个请求。
class Runtime final {
 public:
  /// 初始化解码库并关闭文件缓存；失败抛 VError，不进行图片写入。
  Runtime() {
    if (vips_init("unimich-photo-edit-image") != 0) throw vips::VError();
    vips_cache_set_max_files(0);
  }
  /// 关闭 libvips；调用方必须先释放图像和像素内存。
  ~Runtime() { vips_shutdown(); }
  /// 禁止复制全局库生命周期所有权。
  Runtime(const Runtime&) = delete;
  /// 禁止覆盖另一个生命周期持有者。
  Runtime& operator=(const Runtime&) = delete;
};
/// libvips 分配的原始像素由 g_free 释放，不能使用 delete[]。
struct MemoryDeleter {
  /// @param data 可空的独占 libvips 缓冲区；释放后不再可用。
  void operator()(void* data) const noexcept { g_free(data); }
};

/// 将内部ASCII数值text解析为有限double，只落实原Schema的闭区间minimum..maximum。
/// @param text 完整十进制数值，不读取环境或配置。
/// @param minimum Schema最小值。
/// @param maximum Schema最大值。
/// @return 已解析数值；格式或范围错误抛invalid_argument。
[[nodiscard]] double Number(std::string_view text, double minimum, double maximum) {
  double value = 0;
  const auto result = std::from_chars(text.data(), text.data() + text.size(), value);
  if (result.ec != std::errc{} || result.ptr != text.data() + text.size() ||
      !std::isfinite(value) || value < minimum || value > maximum) {
    throw std::invalid_argument("Invalid photo edit adjustment");
  }
  return value;
}

/// 解析固定成片协议，附加选区每组为shape/x/y/width/height/EV，不扩展用户可见输入形式。
/// @param argc 至少12个参数，附加选区不超过四组。
/// @param argv 借用到main返回的只读参数。
/// @return 具名成片请求；违反原Schema时抛invalid_argument。
[[nodiscard]] Render ParseRender(int argc, char* const argv[]) {
  if (argc < 12 || argc > 36 || (argc - 12) % 6 != 0) throw std::invalid_argument("Invalid render arguments");
  Render result{argv[2], argv[3],
      {Number(argv[4], 0, 30), Number(argv[5], 0, 30), Number(argv[6], 0, 30), Number(argv[7], 0, 30)},
      Number(argv[8], -1, 1), Number(argv[9], -0.15, 0.15), Number(argv[10], -0.3, 0.3),
      Number(argv[11], 0.6, 1.4), {}};
  for (int index = 12; index < argc; index += 6) {
    const std::string_view shape(argv[index]);
    if (shape != "ellipse" && shape != "rectangle") throw std::invalid_argument("Invalid region shape");
    result.regions.push_back({shape == "ellipse" ? Shape::Ellipse : Shape::Rectangle,
        Number(argv[index + 1], 0, 97), Number(argv[index + 2], 0, 97), Number(argv[index + 3], 3, 100),
        Number(argv[index + 4], 3, 100), Number(argv[index + 5], -1, 1)});
  }
  return result;
}

/// 将内部参数解析成固定请求，不添加旧命令或默认操作。
/// @param argc 参数总数，包括程序名。
/// @param argv 借用到 main 返回的只读参数序列。
/// @return 已解析的互斥请求；数量或命令不符抛 invalid_argument。
[[nodiscard]] Request Parse(int argc, char* const argv[]) {
  if (argc >= 2 && std::string_view(argv[1]) == "render") return ParseRender(argc, argv);
  if (argc == 5 && std::string_view(argv[1]) == "annotation") return Annotation{argv[2], argv[3], argv[4]};
  if (argc == 3 && std::string_view(argv[1]) == "inspect") return Inspect{argv[2]};
  if (argc == 3 && std::string_view(argv[1]) == "histogram") return Histogram{argv[2]};
  if (argc == 4 && std::string_view(argv[1]) == "preview") return Preview{argv[2], argv[3], PreviewPurpose::Workbench};
  if (argc == 4 && std::string_view(argv[1]) == "model-input") return Preview{argv[2], argv[3], PreviewPurpose::ModelInput};
  throw std::invalid_argument("Expected inspect, histogram, preview, model-input, render or annotation arguments");
}

/// 原始像素及借用它的VImage共同拥有一次局部调整；成员顺序保证图像先于缓冲区析构。
struct RegionPixels { std::unique_ptr<void, MemoryDeleter> bytes; vips::VImage image; };

/// 在原片坐标应用原sRGB/gamma近似的羽化曝光，不修改输入文件或原图像引用。
/// @param source 已定向的工作台原片，只读借用。
/// @param regions 已校验选区，按输入顺序叠加，零曝光跳过。
/// @return 独占像素及其图像视图，必须保留到编码完成；解码/分配失败抛异常。
[[nodiscard]] RegionPixels ApplyRegions(const vips::VImage& source, const std::vector<Region>& regions) {
  auto image = source;
  if (image.has_alpha()) image = image.extract_band(0, vips::VImage::option()->set("n", image.bands() - 1));
  if (image.interpretation() != VIPS_INTERPRETATION_sRGB) image = image.colourspace(VIPS_INTERPRETATION_sRGB);
  image = image.cast(VIPS_FORMAT_UCHAR);
  std::size_t length = 0;
  std::unique_ptr<void, MemoryDeleter> memory(image.write_to_memory(&length));
  if (image.bands() != 3 || length != static_cast<std::size_t>(image.width()) * static_cast<std::size_t>(image.height()) * 3) {
    throw std::runtime_error("Invalid region RGB pixels");
  }
  auto* pixels = static_cast<unsigned char*>(memory.get());
  for (const auto& region : regions) {
    if (region.exposure == 0) continue;
    const double x = image.width() * region.x / 100;
    const double y = image.height() * region.y / 100;
    const double width = image.width() * std::min(region.width, 100 - region.x) / 100;
    const double height = image.height() * std::min(region.height, 100 - region.y) / 100;
    for (int row = static_cast<int>(std::floor(y)); row < static_cast<int>(std::ceil(y + height)) && row < image.height(); ++row) {
      for (int column = static_cast<int>(std::floor(x)); column < static_cast<int>(std::ceil(x + width)) && column < image.width(); ++column) {
        const double dx = std::abs(2 * (column + 0.5 - x) / width - 1);
        const double dy = std::abs(2 * (row + 0.5 - y) / height - 1);
        const double distance = region.shape == Shape::Ellipse ? std::hypot(dx, dy) : std::max(dx, dy);
        if (distance >= 1) continue;
        const double feather = std::min(1.0, (1 - distance) / 0.35);
        const double gain = std::pow(2.0, region.exposure * feather * feather * (3 - 2 * feather) / 2.2);
        const auto offset = (static_cast<std::size_t>(row) * static_cast<std::size_t>(image.width()) + static_cast<std::size_t>(column)) * 3;
        for (std::size_t channel = 0; channel < 3; ++channel) {
          pixels[offset + channel] = static_cast<unsigned char>(std::min(255.0, std::floor(pixels[offset + channel] * gain + 0.5)));
        }
      }
    }
  }
  const auto result = vips::VImage::new_from_memory(memory.get(), length, image.width(), image.height(), 3, VIPS_FORMAT_UCHAR)
      .copy(vips::VImage::option()->set("interpretation", VIPS_INTERPRETATION_sRGB));
  return {std::move(memory), result};
}

/// 将 libvips 的有限解码器名称映射为原 Sharp 的业务格式，不使用文件扩展名。
/// @param loader 非空的 libvips loader 名称，只读借用。
/// @return 对应格式，其他已支持解码器归入 Other。
[[nodiscard]] Format DetectFormat(std::string_view loader) {
  if (loader.find("Jpeg") != loader.npos) return Format::Jpeg;
  if (loader.find("Png") != loader.npos) return Format::Png;
  if (loader.find("Webp") != loader.npos) return Format::Webp;
  if (loader.find("Tiff") != loader.npos) return Format::Tiff;
  if (loader.find("Heif") != loader.npos) return Format::Heif;
  if (loader.find("Nsgif") != loader.npos) return Format::Gif;
  if (loader.find("Magick") != loader.npos) return Format::Magick;
  return Format::Other;
}

/// 构造每次独占的 loader 选项；默认只读第一页，HEIF 主图另行处理。
/// @param format 已识别的解码格式。
/// @return 所有权交给下一个 VImage 调用的 VOption。
[[nodiscard]] vips::VOption* LoadOptions(Format format) {
  auto* options = vips::VImage::option()->set("access", VIPS_ACCESS_SEQUENTIAL)
      ->set("fail_on", VIPS_FAIL_ON_WARNING);
  if (format == Format::Webp || format == Format::Tiff || format == Format::Heif || format == Format::Gif || format == Format::Magick) {
    options->set("n", 1)->set("page", 0);
  }
  if (format == Format::Magick) options->set("density", "72");
  return options;
}

/// 解码并应用原上传的 100M 像素、5 通道限制；不根据尺寸预读私人目录。
/// @param path Go 持有的输入文件或合成工件绝对位置，只读。
/// @return 持有图像引用的输入；损坏、超限或不支持格式抛异常。
[[nodiscard]] Input Open(const std::filesystem::path& path) {
  const char* loader = vips_foreign_find_load(path.c_str());
  if (loader == nullptr) throw std::runtime_error("Unsupported image format");
  const auto format = DetectFormat(loader);
  auto image = vips::VImage::new_from_file(path.c_str(), LoadOptions(format));
  if (format == Format::Heif && image.get_typeof("n-pages") != 0 &&
      image.get_typeof("heif-primary") != 0 && image.get_int("n-pages") > 1 &&
      image.get_int("heif-primary") != 0) {
    image = vips::VImage::new_from_file(path.c_str(),
        LoadOptions(format)->set("page", image.get_int("heif-primary")));
  }
  if (static_cast<std::uint64_t>(image.width()) * static_cast<std::uint64_t>(image.height()) > 100000000) {
    throw std::runtime_error("Input image exceeds pixel limit");
  }
  if (image.bands() > 5) throw std::runtime_error("Input image exceeds channel limit");
  return {image, format};
}

/// 按原上传 Buffer 语义检查元数据，避免 Magick 将/proc/self/fd当作无扩展名路径而拒绝真实内容。
/// @param path 调用方持有的输入FD或合成文件位置；完整字节只在本次检查内持有。
/// @return 独立元数据值；读取/解码失败抛异常，VImage在输入缓冲区释放前析构。
[[nodiscard]] Metadata InspectMemory(const std::filesystem::path& path) {
  std::ifstream stream(path, std::ios::binary);
  if (!stream) throw std::runtime_error("Cannot read image input");
  const std::string bytes{std::istreambuf_iterator<char>(stream), std::istreambuf_iterator<char>()};
  if (stream.bad()) throw std::runtime_error("Cannot read image input");
  const char* loader = vips_foreign_find_load_buffer(bytes.data(), bytes.size());
  if (loader == nullptr) throw std::runtime_error("Unsupported image format");
  const auto format = DetectFormat(loader);
  auto image = vips::VImage::new_from_buffer(bytes.data(), bytes.size(), "", LoadOptions(format));
  if (format == Format::Heif && image.get_typeof("n-pages") != 0 &&
      image.get_typeof("heif-primary") != 0 && image.get_int("n-pages") > 1 &&
      image.get_int("heif-primary") != 0) {
    image = vips::VImage::new_from_buffer(bytes.data(), bytes.size(), "",
        LoadOptions(format)->set("page", image.get_int("heif-primary")));
  }
  if (static_cast<std::uint64_t>(image.width()) * static_cast<std::uint64_t>(image.height()) > 100000000) {
    throw std::runtime_error("Input image exceeds pixel limit");
  }
  if (image.bands() > 5) throw std::runtime_error("Input image exceeds channel limit");
  // 仅metadata阶段使用完整内存加载；预览文件管线和解码阶段缩小保持原有实现。
  std::optional<HeifCompression> compression;
  if (format == Format::Heif) {
    const auto name = image.get_typeof("heif-compression") == 0 ?
        std::string{} : std::string(image.get_string("heif-compression"));
    compression = name == "hevc" ? HeifCompression::Hevc :
        name == "av1" ? HeifCompression::Av1 : HeifCompression::Other;
  }
  return {format, image.width(), image.height(),
      image.get_typeof("n-pages") == 0 ? 1 : image.get_int("n-pages"), compression};
}

/// 将格式转成固定 JSON 字面量，不把外部 loader 字符串写入 JSON。
/// @param format 已解析格式。
/// @return 静态只读名称，生命周期覆盖整个进程。
[[nodiscard]] std::string_view Name(Format format) {
  switch (format) {
    case Format::Jpeg: return "jpeg";
    case Format::Png: return "png";
    case Format::Webp: return "webp";
    case Format::Tiff: return "tiff";
    case Format::Heif: return "heif";
    case Format::Gif: return "gif";
    case Format::Magick: return "magick";
    case Format::Other: return "other";
  }
  throw std::logic_error("Unknown image format");
}

/// 输出稳定 metadata JSON；白名单规则来自现有 uploadVersion，不扩大接受范围。
/// @param metadata 单次只读元数据值。
void WriteMetadata(const Metadata& metadata) {
  const bool accepted = metadata.pages == 1 &&
      (metadata.format == Format::Jpeg || metadata.format == Format::Png ||
       metadata.format == Format::Webp || metadata.format == Format::Tiff ||
       (metadata.format == Format::Heif && metadata.compression == HeifCompression::Hevc));
  std::cout << "{\"format\":\"" << Name(metadata.format) << "\",\"width\":" << metadata.width
      << ",\"height\":" << metadata.height << ",\"pages\":" << metadata.pages
      << ",\"compression\":";
  if (!metadata.compression) std::cout << "null";
  else std::cout << '"' << (*metadata.compression == HeifCompression::Hevc ? "hevc" :
      *metadata.compression == HeifCompression::Av1 ? "av1" : "other") << '"';
  std::cout << ",\"uploadAccepted\":" << (accepted ? "true" : "false") << "}\n";
}

/// 计算 inside/withoutEnlargement 的两个轴倍率；保留 Sharp 的单轴像素下限。
/// @param image 只读图像，必须有正宽高。
/// @param limit 当前固定流程的长边像素上限。
/// @return 不小于 1 且不会把任意轴缩至零的倍率。
[[nodiscard]] Shrink ResolveShrink(const vips::VImage& image, int limit) {
  const double common = std::max({static_cast<double>(image.width()) / limit,
      static_cast<double>(image.height()) / limit, 1.0});
  return {std::min(common, static_cast<double>(image.width())),
      std::min(common, static_cast<double>(image.height()))};
}

/// 读取原 EXIF 方向，不立即改变像素，保证缩放先于旋转。
/// @param image 只读输入图像。
/// @return 旋转角度与水平镜像操作；无 EXIF 时为恒等变换。
[[nodiscard]] Orientation ReadOrientation(const vips::VImage& image) {
  const int orientation = image.get_typeof(VIPS_META_ORIENTATION) == 0 ? 1 : image.get_int(VIPS_META_ORIENTATION);
  switch (orientation) {
    case 2: return {VIPS_ANGLE_D0, true};
    case 3: return {VIPS_ANGLE_D180, false};
    case 4: return {VIPS_ANGLE_D180, true};
    case 5: return {VIPS_ANGLE_D90, true};
    case 6: return {VIPS_ANGLE_D90, false};
    case 7: return {VIPS_ANGLE_D270, true};
    case 8: return {VIPS_ANGLE_D270, false};
    default: return {VIPS_ANGLE_D0, false};
  }
}

/// 与原 Sharp 一致地处理嵌入 ICC；仅无效嵌入配置可继续使用原色彩空间。
/// @param image 借用待处理图像，不修改调用方引用。
/// @return 新图像引用；CMYK 默认配置缺失等真实转换错误仍向外传播。
[[nodiscard]] vips::VImage ApplyColour(const vips::VImage& image) {
  const auto interpretation = image.interpretation();
  const bool sixteen = interpretation == VIPS_INTERPRETATION_RGB16 || interpretation == VIPS_INTERPRETATION_GREY16;
  const char* profile = interpretation == VIPS_INTERPRETATION_RGB16 ? "p3" : "srgb";
  if (image.get_typeof(VIPS_META_ICC_NAME) != 0 && interpretation != VIPS_INTERPRETATION_LABS &&
      interpretation != VIPS_INTERPRETATION_GREY16) {
    try {
      return image.icc_transform(profile, vips::VImage::option()->set("embedded", true)
          ->set("depth", sixteen ? 16 : 8)->set("intent", VIPS_INTENT_PERCEPTUAL));
    } catch (const vips::VError&) {
      // Sharp 对损坏的嵌入 ICC 仅发出警告；其他流水线异常不在这里吞掉。
      vips_error_clear();
      return image;
    }
  }
  if (interpretation == VIPS_INTERPRETATION_CMYK) {
    return image.icc_transform(profile, vips::VImage::option()->set("input_profile", "cmyk")
        ->set("intent", VIPS_INTENT_PERCEPTUAL));
  }
  return image;
}

/// 按原工作台固定JPEG编码器保存image，质量由预览/成片流程选择，不附带ICC/EXIF。
/// @param image 编码完成前有效的只读图像引用。
/// @param output 调用方已拥有的目标文件或FD位置。
/// @param quality 固定质量值，预览93、模型输入90、成片92。
void SaveJpeg(const vips::VImage& image, const std::filesystem::path& output, int quality) {
  image.jpegsave(output.c_str(), vips::VImage::option()->set("keep", 0)->set("Q", quality)
      ->set("interlace", false)->set("subsample_mode", VIPS_FOREIGN_SUBSAMPLE_ON)
      ->set("trellis_quant", false)->set("quant_table", 0)->set("overshoot_deringing", false)
      ->set("optimize_scans", false)->set("optimize_coding", true));
}

/// 按冻结预览流水线保存单张 JPEG，不复用头像的线性光缩放与编码选项。
/// @param input 自有解码结果，值传递允许局部重载解码器。
/// @param request 输出及原输入位置，仅写调用方拥有的目标文件。
void MakePreview(Input input, const Preview& request) {
  const auto orientation = ReadOrientation(input.image);
  const int limit = request.purpose == PreviewPurpose::Workbench ? 2400 : 4096;
  const auto originalShrink = ResolveShrink(input.image, limit);
  const double shrink = std::min(originalShrink.horizontal, originalShrink.vertical);
  int jpegShrink = shrink >= 8 ? 8 : shrink >= 4 ? 4 : shrink >= 2 ? 2 : 1;
  if (jpegShrink > 1 && static_cast<int>(shrink) == jpegShrink) jpegShrink /= 2;
  if (input.format == Format::Jpeg && jpegShrink > 1) {
    input.image = vips::VImage::new_from_file(request.input.c_str(), LoadOptions(input.format)->set("shrink", jpegShrink));
  } else if (input.format == Format::Webp && shrink > 1) {
    input.image = vips::VImage::new_from_file(request.input.c_str(), LoadOptions(input.format)->set("scale", 1.0 / shrink));
  }
  const auto targetShrink = ResolveShrink(input.image, limit);
  auto image = ApplyColour(input.image);
  if (image.has_alpha()) {
    const double white = image.interpretation() == VIPS_INTERPRETATION_RGB16 ||
        image.interpretation() == VIPS_INTERPRETATION_GREY16 ? 65280.0 : 255.0;
    const double background = request.purpose == PreviewPurpose::Workbench ? white : 0.0;
    image = image.flatten(vips::VImage::option()->set("background", std::vector<double>{background, background, background}));
  }
  if (targetShrink.horizontal != 1.0 || targetShrink.vertical != 1.0) {
    image = image.resize(1.0 / targetShrink.horizontal, vips::VImage::option()
        ->set("vscale", 1.0 / targetShrink.vertical)->set("kernel", VIPS_KERNEL_LANCZOS3));
  }
  // 顺序解码不能直接回读旋转像素；先物化并清除 sequential 标志，与 StaySequential 一致。
  if (orientation.rotation != VIPS_ANGLE_D0) {
    if (vips_image_is_sequential(image.get_image())) {
      image = image.copy_memory().copy();
      image.remove(VIPS_META_SEQUENTIAL);
    }
    image = image.rot(orientation.rotation);
  }
  if (orientation.horizontalMirror) image = image.flip(VIPS_DIRECTION_HORIZONTAL);
  if (image.interpretation() == VIPS_INTERPRETATION_RGB16 || image.interpretation() == VIPS_INTERPRETATION_GREY16) {
    image = image.cast(VIPS_FORMAT_USHORT);
  }
  if (image.interpretation() != VIPS_INTERPRETATION_sRGB) {
    image = image.colourspace(VIPS_INTERPRETATION_sRGB,
        vips::VImage::option()->set("source_space", image.interpretation()));
  }
  SaveJpeg(image, request.output, request.purpose == PreviewPurpose::Workbench ? 93 : 90);
}

/// 将原片预览按原Sharp实际流水线生成成片，局部曝光坐标始终位于裁剪之前的完整原片。
/// @param input 已解码的模型输入，只读借用，不旋转或改写原片。
/// @param request 已约束的成片参数与调用方拥有的输出路径。
void MakeRender(const Input& input, const Render& request) {
  // raw像素拥有者先构造、后析构，保证返回图像的惰性求值不会引用已释放缓冲区。
  std::optional<RegionPixels> pixels;
  auto image = ApplyColour(input.image);
  if (std::any_of(request.regions.begin(), request.regions.end(), [](const Region& region) {
        // 零曝光仅供标注，不应触发raw往返导致无意义的像素变化。
        return region.exposure != 0;
      })) {
    pixels.emplace(ApplyRegions(image, request.regions));
    image = pixels->image;
  }
  const int left = static_cast<int>(std::floor(image.width() * request.crop.left / 100));
  const int top = static_cast<int>(std::floor(image.height() * request.crop.top / 100));
  const int width = image.width() - left - static_cast<int>(std::floor(image.width() * request.crop.right / 100));
  const int height = image.height() - top - static_cast<int>(std::floor(image.height() * request.crop.bottom / 100));
  image = image.extract_area(left, top, width, height);
  // Sharp虽按.linear().modulate()书写，固定pipeline实际先Modulate再Linear，不能按链条书写顺序移植。
  if (request.saturation != 1.0) {
    const auto before = image.interpretation();
    image = image.colourspace(VIPS_INTERPRETATION_LCH)
        .linear({1.0, request.saturation, 1.0}, {0.0, 0.0, 0.0}).colourspace(before);
  }
  const double gain = std::pow(2.0, request.exposure) * (1 + request.contrast);
  const double offset = -128 * request.contrast;
  image = image.linear({gain * (1 + request.warmth), gain, gain * (1 - request.warmth)},
      {offset, offset, offset}, vips::VImage::option()->set("uchar", true));
  if (image.interpretation() != VIPS_INTERPRETATION_sRGB) image = image.colourspace(VIPS_INTERPRETATION_sRGB);
  SaveJpeg(image, request.output, 92);
}

/// 复用冻结SVG解码器及字体叠加标注，保留原完整画幅和默认PNG参数。
/// @param input 已定向sRGB原片预览，只读借用。
/// @param request 调用方拥有的SVG与输出文件位置；SVG由固定模板生成。
void MakeAnnotation(const Input& input, const Annotation& request) {
  std::ifstream stream(request.svg, std::ios::binary);
  if (!stream) throw std::runtime_error("Cannot read annotation SVG");
  const std::string bytes{std::istreambuf_iterator<char>(stream), std::istreambuf_iterator<char>()};
  if (stream.bad()) throw std::runtime_error("Cannot read annotation SVG");
  auto image = ApplyColour(input.image);
  if (!image.has_alpha()) image = image.bandjoin_const({255.0});
  // 输入缓冲区保持到pngsave结束，避免SVG惰性解码借用失效。
  const auto overlay = vips::VImage::new_from_buffer(bytes.data(), bytes.size(), "",
      vips::VImage::option()->set("access", VIPS_ACCESS_SEQUENTIAL)->set("fail_on", VIPS_FAIL_ON_WARNING)->set("dpi", 72.0));
  image = vips::VImage::composite({image, overlay}, {VIPS_BLEND_MODE_OVER},
      vips::VImage::option()->set("compositing_space", VIPS_INTERPRETATION_sRGB)
          ->set("x", std::vector<int>{0})->set("y", std::vector<int>{0}));
  image.pngsave(request.output.c_str(), vips::VImage::option()->set("keep", 0)->set("interlace", false)
      ->set("compression", 6)->set("filter", VIPS_FOREIGN_PNG_FILTER_NONE)->set("palette", false)
      ->set("Q", 100)->set("bitdepth", 8)->set("effort", 7)->set("dither", 1.0));
}

/// 对真实图像进行 removeAlpha→sRGB→8 位 raw 统计，与 JS 双精度算术顺序一致。
/// @param input 已解码的只读图像输入。
/// @return 五项百分比；像素解码或内存分配失败抛异常，不产生报告文件。
[[nodiscard]] Measurement Measure(const Input& input) {
  auto image = ApplyColour(input.image);
  if (image.has_alpha()) image = image.extract_band(0, vips::VImage::option()->set("n", image.bands() - 1));
  if (image.interpretation() != VIPS_INTERPRETATION_sRGB) image = image.colourspace(VIPS_INTERPRETATION_sRGB);
  image = image.cast(VIPS_FORMAT_UCHAR);
  std::size_t length = 0;
  const std::unique_ptr<void, MemoryDeleter> memory(image.write_to_memory(&length));
  if (image.bands() != 3 || length % 3 != 0 || length == 0) throw std::runtime_error("Invalid RGB pixels");
  const auto* pixels = static_cast<const unsigned char*>(memory.get());
  std::uint64_t dark = 0, middle = 0, bright = 0, black = 0, white = 0;
  for (std::size_t index = 0; index < length; index += 3) {
    const auto r = pixels[index], g = pixels[index + 1], b = pixels[index + 2];
    const double value = 0.2126 * r + 0.7152 * g + 0.0722 * b;
    if (value < 85) ++dark;
    else if (value < 170) ++middle;
    else ++bright;
    if (r <= 2 && g <= 2 && b <= 2) ++black;
    if (r >= 253 && g >= 253 && b >= 253) ++white;
  }
  const double total = static_cast<double>(length / 3);
  return {static_cast<double>(dark) * 100 / total, static_cast<double>(middle) * 100 / total,
      static_cast<double>(bright) * 100 / total, static_cast<double>(black) * 100 / total,
      static_cast<double>(white) * 100 / total};
}

/// 输出固定统计 schema，17 位有效数字保留 double 的可逆 JSON 表示。
/// @param result 只读亮度统计结果。
void WriteMeasurement(const Measurement& result) {
  std::cout << std::setprecision(17) << "{\"darkPercent\":" << result.darkPercent
      << ",\"middlePercent\":" << result.middlePercent << ",\"brightPercent\":" << result.brightPercent
      << ",\"blackClippedPercent\":" << result.blackClippedPercent
      << ",\"whiteClippedPercent\":" << result.whiteClippedPercent << "}\n";
}
}  // namespace

/// 单次图像操作入口，失败仅返回非零和 ASCII 诊断，不向 stdout 混入日志。
/// @param argc CLI 参数总数。
/// @param argv 在整个请求期间有效的借用参数。
/// @return 0 表示成功，1 表示解码、编码或参数错误；输出撤销由 Go 调用方负责。
int main(int argc, char* argv[]) {
  try {
    const Runtime runtime;
    const auto request = Parse(argc, argv);
    if (const auto* inspect = std::get_if<Inspect>(&request)) WriteMetadata(InspectMemory(inspect->input));
    else if (const auto* preview = std::get_if<Preview>(&request)) MakePreview(Open(preview->input), *preview);
    else if (const auto* render = std::get_if<Render>(&request)) MakeRender(Open(render->input), *render);
    else if (const auto* annotation = std::get_if<Annotation>(&request)) MakeAnnotation(Open(annotation->input), *annotation);
    else WriteMeasurement(Measure(Open(std::get<Histogram>(request).input)));
    return 0;
  } catch (const std::exception& error) {
    // stderr 仅供内部诊断；Go 必须映射为原 HTTP 错误，不能向客户端回传库路径。
    std::cerr << "Photo edit image operation failed: " << error.what() << '\n';
    return 1;
  }
}
