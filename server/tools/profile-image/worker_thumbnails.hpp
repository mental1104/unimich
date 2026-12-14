#pragma once

#include <array>
#include <cmath>
#include <cstdint>
#include <cstdlib>
#include <fstream>
#include <iomanip>
#include <optional>
#include <span>
#include <variant>
#include <vector>

// 本内部命令在main.cpp的已有颜色/像素/编码实现之后包含，复用同一Sharp/libvips原语；不调用Node或业务服务。
namespace {
namespace worker_thumbnails {
/// 固定渲染操作；原始像素只保存于任务自有中间文件，不承担资产身份或数据库逻辑。
enum class Operation { Decode, Render, HashPixels, Inspect, PreviewHistogram };
/// 原第一个crop与非crop仿射矩阵的独立投影，保留原裁剪后再仿射的顺序。
struct Crop { int x; int y; int width; int height; };
/// 原Sharp调用传入的[a,b,c,d]四系数；平移由libvips默认边界处理，不接受外部变换名。
struct Affine { std::array<double,4> coefficients; };
/// 一次transform的编辑集合；crop为空/affine为空都保持原不执行该阶段的语义。
struct Edits { std::optional<Crop> crop{}; std::optional<Affine> affine{}; };
/// 已解析命令，有限枚举决定哪些参数有效；路径在Go持有的FD有效期内借用。
struct Command {
  Operation operation;
  std::filesystem::path input;
  std::filesystem::path output;
  Colour colour = Colour::Srgb;
  Format format = Format::Jpeg;
  int size = 0;
  int quality = 80;
  int tier = 0;
  bool progressive = false;
  bool process_invalid = false;
  std::optional<int> orientation{};
  Edits edits{};
};
/// 将完整十进制text解析为有限double，不按本地化解释或接收表达式。
/// @param text 本命令的独立数值参数；只读借用。
/// @return 数值，非法格式或非有限值抛invalid_argument。
[[nodiscard]] double Number(std::string_view text) {
  double value = 0;
  const auto parsed=std::from_chars(text.data(),text.data()+text.size(),value);
  if(parsed.ec!=std::errc{}||parsed.ptr!=text.data()+text.size()||!std::isfinite(value))throw std::invalid_argument("Invalid worker image number");
  return value;
}
/// 解析Go已经按原Math.round归一后的crop整数和原仿射系数，不自行新增编辑能力。
/// @param values 零个、crop五项、affine五项或二者十项；span借用本次argv。
/// @return 具名编辑投影；数量或标签错误抛invalid_argument。
[[nodiscard]] Edits ParseEdits(std::span<const std::string_view> values) {
  Edits result;
  for(std::size_t i=0;i<values.size();){
    if(i+5>values.size())throw std::invalid_argument("Incomplete worker image edit");
    if(values[i]=="crop"&&!result.crop){
      result.crop=Crop{ParseInteger(values[i+1],std::numeric_limits<int>::min(),std::numeric_limits<int>::max()),ParseInteger(values[i+2],std::numeric_limits<int>::min(),std::numeric_limits<int>::max()),ParseInteger(values[i+3],std::numeric_limits<int>::min(),std::numeric_limits<int>::max()),ParseInteger(values[i+4],std::numeric_limits<int>::min(),std::numeric_limits<int>::max())};
    }else if(values[i]=="affine"&&!result.affine){result.affine=Affine{{Number(values[i+1]),Number(values[i+2]),Number(values[i+3]),Number(values[i+4])}};}
    else throw std::invalid_argument("Invalid worker image edit");
    i+=5;
  }
  return result;
}
/// 将固定CLI协议转换为具名命令；不读取环境或把任意字符串当作libvips操作。
/// @param values 不含原程序名和worker-thumbnails前缀，从decode/render/hash-pixels/inspect/histogram开始。
/// @return 完整请求；不匹配协议抛invalid_argument。
[[nodiscard]] Command Parse(std::span<const std::string_view> values) {
  if(values.size()==2&&values[0]=="inspect")return {Operation::Inspect,std::filesystem::path(values[1]),{}};
  if(values.size()==2&&values[0]=="histogram")return {Operation::PreviewHistogram,std::filesystem::path(values[1]),{}};
  if(values.size()<3)throw std::invalid_argument("Invalid worker image arguments");
  Command result{Operation::Decode,std::filesystem::path(values[1]),std::filesystem::path(values[2])};
  if(values[0]=="hash-pixels"){result.operation=Operation::HashPixels;result.edits=ParseEdits(values.subspan(3));return result;}
  if(values.size()<4||(values[3]!="srgb"&&values[3]!="p3"))throw std::invalid_argument("Invalid worker image colorspace");
  result.colour=values[3]=="srgb"?Colour::Srgb:Colour::P3;
  if(values[0]=="decode"&&values.size()==7){result.process_invalid=ParseInteger(values[4],0,1)==1;if(values[5]!="auto")result.orientation=ParseInteger(values[5],std::numeric_limits<int>::min(),std::numeric_limits<int>::max());result.size=ParseInteger(values[6],0,std::numeric_limits<int>::max());return result;}
  if(values[0]!="render"||values.size()<9)throw std::invalid_argument("Invalid worker image operation");
  result.operation=Operation::Render;
  if(values[4]!="jpeg"&&values[4]!="webp"&&values[4]!="jxl")throw std::invalid_argument("Invalid worker image format");
  result.format=values[4]=="jpeg"?Format::Jpeg:values[4]=="webp"?Format::Webp:Format::Jxl;
  result.size=ParseInteger(values[5],0,std::numeric_limits<int>::max());result.quality=ParseInteger(values[6],1,100);result.progressive=ParseInteger(values[7],0,1)==1;result.tier=ParseInteger(values[8],0,4);result.edits=ParseEdits(values.subspan(9));return result;
}
/// 通过内容选择真实解码器，使用原unlimited与failOn选项；不根据文件扩展名限制图像。
/// @param input 只读输入FD或本任务文件；process_invalid对应原IMMICH_PROCESS_INVALID_IMAGES。
/// @return 延迟解码图像，输入FD由Go保持至进程退出；失败抛VError。
[[nodiscard]] vips::VImage Open(const std::filesystem::path& input,bool process_invalid) {
  const char* const found=vips_foreign_find_load(input.c_str());if(found==nullptr)throw vips::VError();
  std::string loader(found);std::transform(loader.begin(),loader.end(),loader.begin(),[](unsigned char c){return static_cast<char>(std::tolower(c));});
  auto* options=vips::VImage::option()->set("access",VIPS_ACCESS_SEQUENTIAL)->set("fail_on",process_invalid?VIPS_FAIL_ON_NONE:VIPS_FAIL_ON_ERROR);
  if(loader.find("jpeg")!=std::string::npos||loader.find("png")!=std::string::npos||loader.find("svg")!=std::string::npos||loader.find("tiff")!=std::string::npos||loader.find("heif")!=std::string::npos)options->set("unlimited",true);
  return vips::VImage::new_from_file(input.c_str(),options);
}
/// 还原Sharp raw loader对premultiplied标志的处理，不能因像素已反预乘而跳过该步骤。
/// @param pixels 借用的自持有raw像素及其原info标志。
/// @return 本阶段可读的图像值，原pixels不被修改。
[[nodiscard]] vips::VImage RawInput(const RawPixels& pixels) {return pixels.premultiplied?pixels.image.unpremultiply():pixels.image;}
/// 以固定大端字段保存内部raw协议，避免VIPS文件保存器对FD路径扩展名的依赖。
/// @param stream 本任务拥有的输出流；value为宽/高/通道/标志之一。
void WriteField(std::ostream& stream,std::uint32_t value){const std::array<char,4> bytes{static_cast<char>(value>>24),static_cast<char>(value>>16),static_cast<char>(value>>8),static_cast<char>(value)};stream.write(bytes.data(),4);}
/// 读取一个完整大端字段，截断不得默认为零或继续读取不确定大小。
/// @param stream 只读借用的任务raw流。
/// @return 原字段值；不完整时抛runtime_error。
[[nodiscard]] std::uint32_t ReadField(std::istream& stream){std::array<char,4> bytes{};stream.read(bytes.data(),4);if(!stream)throw std::runtime_error("Incomplete worker pixel header");std::uint32_t value=0;for(const char byte:bytes)value=(value<<8)|static_cast<unsigned char>(byte);return value;}
/// 读取任务自有像素文件；该文件不含资产凭据或原片修改，仅保持raw边界的像素和标志。
/// @param input Go持有的任务临时文件或FD。
/// @return 拥有延迟图像引用的像素快照。
[[nodiscard]] RawPixels LoadRaw(const std::filesystem::path& input) {
  std::ifstream stream(input,std::ios::binary);std::array<char,8> magic{};stream.read(magic.data(),8);if(!stream||std::string_view(magic.data(),8)!="UMICRAW1")throw std::runtime_error("Invalid worker pixel header");
  const auto width=ReadField(stream),height=ReadField(stream),bands=ReadField(stream),premultiplied=ReadField(stream);const auto maximum=static_cast<std::uint32_t>(std::numeric_limits<int>::max());
  if(width==0||height==0||bands==0||width>maximum||height>maximum||bands>maximum||premultiplied>1||static_cast<std::size_t>(width)>std::numeric_limits<std::size_t>::max()/height/bands)throw std::runtime_error("Invalid worker pixel dimensions");
  const std::size_t length=static_cast<std::size_t>(width)*height*bands;const auto bytes=std::make_unique<char[]>(length);stream.read(bytes.get(),static_cast<std::streamsize>(length));if(!stream||stream.peek()!=std::char_traits<char>::eof())throw std::runtime_error("Invalid worker pixel payload");
  VipsImage* const raw=vips_image_new_from_memory_copy(bytes.get(),length,static_cast<int>(width),static_cast<int>(height),static_cast<int>(bands),VIPS_FORMAT_UCHAR);if(raw==nullptr)throw vips::VError();
  const auto image=vips::VImage(raw).copy(vips::VImage::option()->set("interpretation",bands<3?VIPS_INTERPRETATION_B_W:VIPS_INTERPRETATION_sRGB));return {image,premultiplied!=0};
}
/// 保存raw中间值及premultiplied标志；写入由Go创建的目标，绝不删除输入。
/// @param pixels 自持有像素，借用至同步保存结束；output是本任务自有目标。
void SaveRaw(const RawPixels& pixels,const std::filesystem::path& output){std::size_t length=0;const std::unique_ptr<void,VipsMemoryDeleter> bytes(pixels.image.write_to_memory(&length));std::ofstream stream(output,std::ios::binary|std::ios::trunc);if(!stream||!bytes)throw std::runtime_error("Unable to write worker pixels");stream.write("UMICRAW1",8);WriteField(stream,static_cast<std::uint32_t>(pixels.image.width()));WriteField(stream,static_cast<std::uint32_t>(pixels.image.height()));WriteField(stream,static_cast<std::uint32_t>(pixels.image.bands()));WriteField(stream,pixels.premultiplied?1U:0U);stream.write(static_cast<const char*>(bytes.get()),static_cast<std::streamsize>(length));if(!stream)throw std::runtime_error("Unable to write worker pixels");}
/// 输出固定JSON元数据，原始路径、异常和任意元数据不会进入协议正文。
/// @param pixels 已完成本次处理的raw像素，尺寸/通道来自真实解码器。
void PrintInfo(const RawPixels& pixels, const Histogram* histogram = nullptr) {
  std::cout << "{\"width\":" << pixels.image.width() << ",\"height\":" << pixels.image.height()
            << ",\"channels\":" << pixels.image.bands()
            << ",\"premultiplied\":" << (pixels.premultiplied ? "true" : "false");
  if (histogram != nullptr && histogram->HasPixels()) {
    std::cout << ",\"histogram\":";
    histogram->Write(std::cout);
  }
  std::cout << "}\n";
}
/// 在线性光下按原fit=inside缩小并保留alpha标志，outside继续复用已验证头像原语。
/// @param input 当前裁剪/仿射后的图像；size为正整数，inside=false保持原outside语义。
/// @return 断开的uchar raw像素及Sharp原标志。
[[nodiscard]] RawPixels Resize(const vips::VImage& input,int size,bool inside){
  if(!inside)return ResizeLinear(input,size);
  auto image=EnsureColour(input,VIPS_INTERPRETATION_scRGB);const double shrink=std::max(1.0,std::max(static_cast<double>(image.width())/size,static_cast<double>(image.height())/size));const double horizontal=std::min(shrink,static_cast<double>(image.width()));const double vertical=std::min(shrink,static_cast<double>(image.height()));const bool resample=horizontal!=1.0||vertical!=1.0;const auto format=image.format();const bool premultiply=resample&&image.has_alpha();if(premultiply)image=image.premultiply().cast(format);if(resample)image=image.resize(1.0/horizontal,vips::VImage::option()->set("vscale",1.0/vertical)->set("kernel",VIPS_KERNEL_LANCZOS3));if(premultiply)image=image.unpremultiply().cast(format);return {RawBoundary(EnsureColour(image,VIPS_INTERPRETATION_sRGB)),premultiply};
}
/// 执行Sharp实际crop→resize→affine顺序，不能根据JS链式调用顺序把affine提前；空操作原样保留raw info。
/// @param pixels raw输入快照；edits仅包含已解析crop/矩阵，size=0表示原未提供size，inside仅供ThumbHash。
/// @return 下一Sharp raw边界的自持有像素，不修改原输入。
[[nodiscard]] RawPixels Transform(const RawPixels& pixels,const Edits& edits,int size,bool inside){
  if(size==0&&!edits.crop&&!edits.affine)return pixels;
  auto image=EnsureColour(RawInput(pixels),VIPS_INTERPRETATION_scRGB);
  if(edits.crop){const auto& crop=*edits.crop;image=image.extract_area(crop.x,crop.y,crop.width,crop.height);}
  if(!edits.affine){if(size!=0)return Resize(image,size,inside);return {RawBoundary(EnsureColour(image,VIPS_INTERPRETATION_sRGB)),false};}
  double horizontal=1.0,vertical=1.0;
  if(size!=0){const double width=static_cast<double>(image.width())/size,height=static_cast<double>(image.height())/size;const double shrink=std::max(1.0,inside?std::max(width,height):std::min(width,height));horizontal=std::min(shrink,static_cast<double>(image.width()));vertical=std::min(shrink,static_cast<double>(image.height()));}
  const bool resample=horizontal!=1.0||vertical!=1.0;
  const bool premultiply=resample&&image.has_alpha();const auto format=image.format();
  if(premultiply)image=image.premultiply().cast(format);
  if(resample)image=image.resize(1.0/horizontal,vips::VImage::option()->set("vscale",1.0/vertical)->set("kernel",VIPS_KERNEL_LANCZOS3));
  // Sharp在affine之前物化顺序输入；默认背景为不透明黑，不给原RGB额外新增alpha。
  image=image.copy_memory();const std::vector<double> background=image.has_alpha()?std::vector<double>{0,0,0,255}:std::vector<double>{0,0,0};
  const auto& matrix=edits.affine->coefficients;
  image=image.affine(std::vector<double>(matrix.begin(),matrix.end()),vips::VImage::option()->set("background",background)->set("idx",0.0)->set("idy",0.0)->set("odx",0.0)->set("ody",0.0)->set("interpolate",vips::VInterpolate::new_from_name("bicubic")));
  if(premultiply)image=image.unpremultiply().cast(format);
  return {RawBoundary(EnsureColour(image,VIPS_INTERPRETATION_sRGB)),premultiply};
}
/// 解码、方向及可选preview缩放，复用同一ICC/raw顺序，输出可供多个编码操作共享的真实像素。
/// @param request 已解析Decode请求，输出只属于当前Go任务。
void Decode(const Command& request) {
  auto decoded = Open(request.input, request.process_invalid);
  if (request.orientation && *request.orientation >= 1 && *request.orientation <= 8) {
    decoded.set(VIPS_META_ORIENTATION, *request.orientation);
  }
  const auto pipeline = EnsureColour(decoded, PipelineColour(request.colour));
  const auto rotation = vips_image_get_orientation(decoded.get_image()) > 1 ? pipeline.copy_memory() : pipeline;
  const auto oriented = rotation.autorot();
  // 统计发生在颜色变换之后、任何预览缩放之前。历史补提仅读取已有预览，不再生成衍生文件。
  const bool previewOnly = request.operation == Operation::PreviewHistogram;
  const char* const flag = std::getenv("UNIMICH_THUMBNAIL_HISTOGRAM");
  Histogram histogram;
  auto* const measure = previewOnly || (flag != nullptr && std::string_view(flag) == "1") ? &histogram : nullptr;
  RawPixels pixels{RawBoundary(ApplyProfile(oriented, request.colour), measure), false};
  if (previewOnly) {
    if (histogram.HasPixels()) histogram.Write(std::cout);
    else std::cout << "null";
    std::cout << '\n';
    return;
  }
  if (request.size != 0) pixels = Transform(pixels, {}, request.size, false);
  SaveRaw(pixels, request.output);
  PrintInfo(pixels, measure);
}
/// 将原raw像素编辑/缩放后按配置编码，JXL的tier允许preview/fullsize使用原0而thumbnail使用4。
/// @param request 已解析Render请求，输入raw文件和输出由Go保持所有权。
void Render(const Command& request){const auto pixels=Transform(LoadRaw(request.input),request.edits,request.size,false);const auto tagged=ApplyProfile(EnsureColour(RawInput(pixels),PipelineColour(request.colour)),request.colour);const Request encode{request.input,request.output,request.colour,request.format,request.size,request.quality,request.progressive};if(request.format!=Format::Jxl||request.tier==4)Encode(tagged,encode);else{const double q=request.quality;const double distance=q>=30?0.1+(100-q)*0.09:53.0/3000*q*q-23.0/20*q+25;tagged.jxlsave(request.output.c_str(),vips::VImage::option()->set("keep",VIPS_FOREIGN_KEEP_ICC)->set("distance",distance)->set("tier",request.tier)->set("effort",7)->set("lossless",false));}PrintInfo(pixels);}
/// 按原ThumbHash前置操作产生最多100x100 RGBA，哈希算法由Go执行，不引入Node运行时。
/// @param request 已解析HashPixels请求；输出是任务自有原始RGBA文件。
void HashPixels(const Command& request){const auto pixels=Transform(LoadRaw(request.input),request.edits,100,true);auto image=EnsureColour(RawInput(pixels),VIPS_INTERPRETATION_sRGB);if(!image.has_alpha())image=image.bandjoin(255);image=image.cast(VIPS_FORMAT_UCHAR);std::size_t length=0;const std::unique_ptr<void,VipsMemoryDeleter> bytes(image.write_to_memory(&length));std::ofstream output(request.output,std::ios::binary|std::ios::trunc);if(!output||!bytes)throw std::runtime_error("Unable to write worker hash pixels");output.write(static_cast<const char*>(bytes.get()),static_cast<std::streamsize>(length));if(!output)throw std::runtime_error("Unable to write worker hash pixels");PrintInfo({image,false});}
/// worker-thumbnails独立命令入口，共享程序生命周期由main持有，不改变原头像参数协议。
/// @param argc/argv 只读借用，从操作名开始；返回0表示同步保存完成，错误向main传播。
int Run(int argc,char* const argv[]){std::vector<std::string_view> values;for(int i=0;i<argc;++i)values.emplace_back(argv[i]);const auto request=Parse(values);switch(request.operation){case Operation::PreviewHistogram:case Operation::Decode:Decode(request);break;case Operation::Render:Render(request);break;case Operation::HashPixels:HashPixels(request);break;case Operation::Inspect:{const auto image=Open(request.input,true);std::cout<<"{\"width\":"<<image.width()<<",\"height\":"<<image.height()<<",\"isTransparent\":"<<(image.has_alpha()?"true":"false")<<"}\n";break;}}return 0;}
} // namespace worker_thumbnails
} // namespace
