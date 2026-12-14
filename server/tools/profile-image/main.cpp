// 部分 libvips 操作顺序依据冻结 Sharp 0.35.5 的 pipeline.cc/common.cc，原作者 Lovell Fuller and others，Apache-2.0。
// 本工具处理单张头像及worker内部像素操作，不提供HTTP、数据库、鉴权或Node运行时；来源与许可证随运行层保留。
#include <vips/vips8>

#include <algorithm>
#include <charconv>
#include <cctype>
#include <filesystem>
#include <iostream>
#include <limits>
#include <memory>
#include <stdexcept>
#include <string>
#include <string_view>

#include "worker_histogram.hpp"

namespace {

/// 原服务仅允许的 ICC 颜色配置，不接受任意 profile 文件路径。
enum class Colour { Srgb, P3 };
/// 原 thumbnail.format 的三种编码器；JXL 的 decoding tier 固定沿用原头像流程的 4。
enum class Format { Jpeg, Webp, Jxl };

/// 单次头像转换的已解析输入；路径来自 Go 的自有暂存文件，输出必须是新建目标。
struct Request {
  std::filesystem::path input;
  std::filesystem::path output;
  Colour colour;
  Format format;
  int size;
  int quality;
  bool progressive;
};

/// 对齐 Sharp raw 输出的像素与 info.premultiplied，后者影响下一次 raw loader，不能从已反预乘像素自行推断。
struct RawPixels {
  vips::VImage image;
  bool premultiplied;
};

/// 管理单次进程 libvips 生命周期，VImage 必须在本对象析构之前释放。
class VipsRuntime final {
 public:
  /// 初始化 libvips；失败抛出 VError，运行时错误只由 main 转为 ASCII 退出信息。
  VipsRuntime() {
    if (vips_init("unimich-profile-image") != 0) {
      throw vips::VError();
    }
    vips_cache_set_max_files(0);
  }
  /// 关闭线程和全局缓存；调用方保证全部图片值已离开作用域。
  ~VipsRuntime() { vips_shutdown(); }
  /// 全局初始化不转移给另一个对象，禁止复制。
  VipsRuntime(const VipsRuntime&) = delete;
  /// 全局初始化不允许被另一个持有者覆盖，禁止赋值。
  VipsRuntime& operator=(const VipsRuntime&) = delete;
};

/// libvips 返回的内存只能交由 g_free 释放，不与 C++ delete 混用。
struct VipsMemoryDeleter {
  /// 释放 libvips 分配的 data，可为空；无所有权回传，不抛异常。
  /// @param data 本对象独占的 libvips 原始缓冲区。
  void operator()(void* data) const noexcept { g_free(data); }
};

/// 从内部 CLI 标量 text 解析整数，仅落实 size/quality 的已知边界。
/// @param text 完整十进制值，不读取外部配置或环境。
/// @param minimum 原 schema 的最小值。
/// @param maximum 编码器接受的最大值。
/// @return 完整解析的整数；输入不符合约定时抛出 invalid_argument。
[[nodiscard]] int ParseInteger(std::string_view text, int minimum, int maximum) {
  int value = 0;
  const auto parsed = std::from_chars(text.data(), text.data() + text.size(), value);
  if (parsed.ec != std::errc{} || parsed.ptr != text.data() + text.size() ||
      value < minimum || value > maximum) {
    throw std::invalid_argument("Invalid image option");
  }
  return value;
}

/// 解析唯一内部调用协议，不增加用户可见 alias 或自动兼容输入。
/// @param argc 必须是程序名加七个参数。
/// @param argv 借用到 main 返回的参数，只读取不修改。
/// @return 具名转换请求；不接受的参数抛出 invalid_argument。
[[nodiscard]] Request ParseRequest(int argc, char* const argv[]) {
  if (argc != 8) {
    throw std::invalid_argument("Expected input output colorspace format size quality progressive");
  }
  const std::string_view colour(argv[3]);
  const std::string_view format(argv[4]);
  if (colour != "srgb" && colour != "p3") {
    throw std::invalid_argument("Invalid colorspace");
  }
  if (format != "jpeg" && format != "webp" && format != "jxl") {
    throw std::invalid_argument("Invalid format");
  }
  return {argv[1], argv[2], colour == "srgb" ? Colour::Srgb : Colour::P3,
          format == "jpeg" ? Format::Jpeg : format == "webp" ? Format::Webp : Format::Jxl,
          ParseInteger(argv[5], 1, std::numeric_limits<int>::max()), ParseInteger(argv[6], 1, 100),
          ParseInteger(argv[7], 0, 1) == 1};
}

/// 返回 colour 的原 ICC 名称，静态字符串的生命周期覆盖全部 libvips 调用。
/// @param colour 已解析枚举，不接受路径。
/// @return libvips 内置的 srgb 或 p3 profile 名称。
[[nodiscard]] const char* Profile(Colour colour) {
  return colour == Colour::Srgb ? "srgb" : "p3";
}

/// 映射原 pipelineColorspace：P3 用 RGB16 处理，最终原始字节边界仍为 uchar。
/// @param colour 原服务图像配置。
/// @return libvips 的具体解释类型。
[[nodiscard]] VipsInterpretation PipelineColour(Colour colour) {
  return colour == Colour::Srgb ? VIPS_INTERPRETATION_sRGB : VIPS_INTERPRETATION_RGB16;
}

/// 判断原 Sharp 的 16 位颜色解释，以决定 ICC depth 和输出 cast。
/// @param image 只读借用的 libvips 图像。
/// @return RGB16/GREY16 为 true，其余为 false。
[[nodiscard]] bool Is16Bit(const vips::VImage& image) {
  return image.interpretation() == VIPS_INTERPRETATION_RGB16 ||
         image.interpretation() == VIPS_INTERPRETATION_GREY16;
}

/// 沿用 Sharp 的显式 source_space 转换，返回新图像值，不修改借用输入。
/// @param image 输入图像的只读借用，底层引用由 VImage 管理。
/// @param target 目标解释类型。
/// @return 转换后的独立管线值；libvips 失败抛 VError。
[[nodiscard]] vips::VImage EnsureColour(const vips::VImage& image, VipsInterpretation target) {
  if (image.interpretation() == target) {
    return image;
  }
  return image.colourspace(target, vips::VImage::option()->set("source_space", image.interpretation()));
}

/// 应用原 withIccProfile 阶段，包括输入嵌入 profile、默认 CMYK 和输出 ICC；异常 profile 沿用原继续处理策略。
/// @param input 输入图像，只读借用。
/// @param colour 输出配置的内置 ICC 名称。
/// @return 与 Sharp 输出默认 sRGB 解释及 ICC 操作顺序一致的管线值。
[[nodiscard]] vips::VImage ApplyProfile(const vips::VImage& input, Colour colour) {
  auto image = input;
  const char* processing = image.interpretation() == VIPS_INTERPRETATION_RGB16 ? "p3" : "srgb";
  if (image.get_typeof(VIPS_META_ICC_NAME) == VIPS_TYPE_BLOB &&
      image.interpretation() != VIPS_INTERPRETATION_LABS &&
      image.interpretation() != VIPS_INTERPRETATION_GREY16) {
    try {
      image = image.icc_transform(processing, vips::VImage::option()->set("embedded", true)
          ->set("depth", Is16Bit(image) ? 16 : 8)->set("intent", VIPS_INTENT_PERCEPTUAL));
    } catch (const vips::VError&) {
      vips_error_clear();
    }
  } else if (image.interpretation() == VIPS_INTERPRETATION_CMYK) {
    image = image.icc_transform(processing, vips::VImage::option()->set("input_profile", "cmyk")
        ->set("intent", VIPS_INTENT_PERCEPTUAL));
  }
  if (Is16Bit(image)) {
    image = image.cast(VIPS_FORMAT_USHORT);
  }
  image = EnsureColour(image, VIPS_INTERPRETATION_sRGB);
  try {
    return image.icc_transform(Profile(colour), vips::VImage::option()->set("input_profile", processing)
        ->set("embedded", true)->set("depth", Is16Bit(image) ? 16 : 8)
        ->set("intent", VIPS_INTENT_PERCEPTUAL));
  } catch (const vips::VError&) {
    vips_error_clear();
    return image;
  }
}

/// 落实 Sharp raw().toBuffer() 的 uchar 与元数据断开边界，不能直接串联全部延迟图像操作。
/// @param image 已完成当前 Sharp 阶段的图像，借用到本函数返回。
/// @return 自持有像素副本的新图像，原缓冲区通过 RAII 释放，无借用悬空。
[[nodiscard]] vips::VImage RawBoundary(const vips::VImage& image, worker_thumbnails::Histogram* histogram = nullptr) {
  const auto pixels = image.cast(VIPS_FORMAT_UCHAR);
  std::size_t length = 0;
  const std::unique_ptr<void, VipsMemoryDeleter> bytes(pixels.write_to_memory(&length));
  if (!bytes) {
    throw std::runtime_error("Unable to materialize image pixels");
  }
  if (histogram != nullptr) {
    histogram->Measure(bytes.get(), length, pixels.width(), pixels.height(), pixels.bands());
  }
  VipsImage* const raw = vips_image_new_from_memory_copy(bytes.get(), length, pixels.width(),
      pixels.height(), pixels.bands(), VIPS_FORMAT_UCHAR);
  if (raw == nullptr) {
    throw vips::VError();
  }
  // Sharp raw loader 按通道数重新指定解释；libvips 的默认 MULTIBAND 不能当作下阶段 sRGB。
  return vips::VImage(raw).copy(vips::VImage::option()->set("interpretation",
      pixels.bands() < 3 ? VIPS_INTERPRETATION_B_W : VIPS_INTERPRETATION_sRGB));
}

/// 在线性 scRGB 中按原 fit=outside/withoutEnlargement 缩放并处理 alpha，然后输出原 sRGB raw 边界。
/// @param input 已断开编码元数据的像素图像，只读借用。
/// @param size 原 thumbnail.size，正整数。
/// @return 自持有的 uchar 图像及原 info.premultiplied 标记，不会放大不足尺寸的输入。
[[nodiscard]] RawPixels ResizeLinear(const vips::VImage& input, int size) {
  auto image = EnsureColour(input, VIPS_INTERPRETATION_scRGB);
  const double shrink = std::max(1.0, std::min(static_cast<double>(input.width()) / size,
                                            static_cast<double>(input.height()) / size));
  const double horizontal = std::min(shrink, static_cast<double>(input.width()));
  const double vertical = std::min(shrink, static_cast<double>(input.height()));
  const bool resize = horizontal != 1.0 || vertical != 1.0;
  const auto format = image.format();
  const bool premultiply = resize && image.has_alpha();
  if (premultiply) {
    image = image.premultiply().cast(format);
  }
  if (resize) {
    image = image.resize(1.0 / horizontal, vips::VImage::option()->set("vscale", 1.0 / vertical)
        ->set("kernel", VIPS_KERNEL_LANCZOS3));
  }
  if (premultiply) {
    image = image.unpremultiply().cast(format);
  }
  return {RawBoundary(EnsureColour(image, VIPS_INTERPRETATION_sRGB)), premultiply};
}

/// 使用原 Sharp 编码参数写入新文件，仅保留最终 ICC，不恢复已丢弃的 EXIF/XMP。
/// @param image 最终颜色/ICC 管线的只读借用。
/// @param request 已解析的输出路径和编码选项，文件写入是本函数的显式副作用。
void Encode(const vips::VImage& image, const Request& request) {
  const auto output = request.output.string();
  switch (request.format) {
    case Format::Jpeg:
      image.jpegsave(output.c_str(), vips::VImage::option()->set("keep", VIPS_FOREIGN_KEEP_ICC)
          ->set("Q", request.quality)->set("interlace", request.progressive)
          ->set("subsample_mode", request.quality >= 80 ? VIPS_FOREIGN_SUBSAMPLE_OFF : VIPS_FOREIGN_SUBSAMPLE_ON)
          ->set("trellis_quant", false)->set("quant_table", 0)->set("overshoot_deringing", false)
          ->set("optimize_scans", false)->set("optimize_coding", true));
      return;
    case Format::Webp:
      image.webpsave(output.c_str(), vips::VImage::option()->set("keep", VIPS_FOREIGN_KEEP_ICC)
          ->set("Q", request.quality)->set("lossless", false)->set("near_lossless", false)
          ->set("smart_subsample", false)->set("smart_deblock", false)->set("effort", 4)
          ->set("min_size", false)->set("mixed", false)->set("exact", false)->set("alpha_q", 100));
      return;
    case Format::Jxl: {
      const double q = request.quality;
      const double distance = q >= 30 ? 0.1 + (100 - q) * 0.09 :
          53.0 / 3000 * q * q - 23.0 / 20 * q + 25;
      image.jxlsave(output.c_str(), vips::VImage::option()->set("keep", VIPS_FOREIGN_KEEP_ICC)
          ->set("distance", distance)->set("tier", 4)->set("effort", 7)->set("lossless", false));
      return;
    }
  }
}

/// 完成单张头像转换；不接触数据库、不删除输入、不借助 Node 或网络服务。
/// @param request 完整已解析输入，文件/格式错误由 VError 向 CLI 边界传播。
void Generate(const Request& request) {
  const auto input = request.input.string();
  const char* const found = vips_foreign_find_load(input.c_str());
  if (found == nullptr) {
    throw vips::VError();
  }
  std::string loader(found);
  std::transform(loader.begin(), loader.end(), loader.begin(),
      [](unsigned char c) { return static_cast<char>(std::tolower(c)); });
  // 与原 ImageTypeSupportsUnlimited 同一组格式；VOption 的所有权由 new_from_file 消费。
  auto* options = vips::VImage::option()->set("fail_on", VIPS_FAIL_ON_ERROR)
      ->set("access", VIPS_ACCESS_SEQUENTIAL);
  if (loader.find("jpeg") != std::string::npos || loader.find("png") != std::string::npos ||
      loader.find("svg") != std::string::npos || loader.find("tiff") != std::string::npos ||
      loader.find("heif") != std::string::npos) {
    options->set("unlimited", true);
  }
  const auto decoded = vips::VImage::new_from_file(input.c_str(), options);
  const auto pipeline = EnsureColour(decoded, PipelineColour(request.colour));
  // 原 StaySequential 在需要旋转时先物化像素；否则 JPEG 顺序读取不能支持后续反向/跨行访问。
  const auto rotationInput = vips_image_get_orientation(decoded.get_image()) > 1
      ? pipeline.copy_memory() : pipeline;
  const auto oriented = rotationInput.autorot();
  const auto pixels = RawBoundary(ApplyProfile(oriented, request.colour));
  const auto resized = ResizeLinear(pixels, request.size);
  // Sharp 再次 raw(info) 时会消费 premultiplied 标记，即使前一阶段已做过 unpremultiply；保留原实际行为。
  const auto tagInput = resized.premultiplied ? resized.image.unpremultiply() : resized.image;
  const auto tagged = ApplyProfile(EnsureColour(tagInput, PipelineColour(request.colour)), request.colour);
  Encode(tagged, request);
}
}  // namespace

#include "worker_thumbnails.hpp"

/// 原生转换进程入口；失败不宣称成功，不向 HTTP 客户端回显路径或底层异常。
/// @param argc 程序名与唯一内部协议参数个数。
/// @param argv 借用的参数，只在当前进程生命周期内有效。
/// @return 0 表示输出已写完，2 表示配置、解码或编码失败。
int main(int argc, char* argv[]) {
  try {
    if(argc>1&&std::string_view(argv[1])=="worker-thumbnails"){
      const VipsRuntime runtime;
      return worker_thumbnails::Run(argc-2,argv+2);
    }
    const auto request = ParseRequest(argc, argv);
    const VipsRuntime runtime;
    Generate(request);
    return 0;
  } catch (const std::exception& error) {
    std::cerr << "Profile image conversion failed: " << error.what() << '\n';
    return 2;
  }
}
