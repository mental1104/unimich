#include "insta360/media.hpp"

#include "mp4_metadata.hpp"

extern "C" {
#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <libavutil/opt.h>
#include <libavutil/spherical.h>
#include <libswscale/swscale.h>
}

#include <algorithm>
#include <array>
#include <cctype>
#include <cmath>
#include <deque>
#include <fstream>
#include <memory>
#include <stdexcept>
#include <string>

namespace insta360 {
namespace {
/// 将 FFmpeg 错误转成不含私人媒体路径的异常。
/// @param status FFmpeg 返回值。@param operation 固定 ASCII 动作说明。
void check(int status, const char *operation) {
  if (status >= 0) return;
  std::array<char, AV_ERROR_MAX_STRING_SIZE> message{};
  av_strerror(status, message.data(), message.size());
  throw std::runtime_error(std::string(operation) + ": " + message.data());
}

/// FFmpeg 各资源的独占释放器，兼容其二级指针释放协议。
struct FrameDeleter {
  /// 释放帧及其像素引用。@param value 可为空的独占帧。
  void operator()(AVFrame *value) const { av_frame_free(&value); }
};
/// 独占编码器或解码器上下文的释放器。
struct CodecDeleter {
  /// 关闭 codec 并释放缓冲区。@param value 可为空的独占上下文。
  void operator()(AVCodecContext *value) const { avcodec_free_context(&value); }
};
/// 独占压缩包引用的释放器。
struct PacketDeleter {
  /// 释放压缩包引用。@param value 可为空的独占包。
  void operator()(AVPacket *value) const { av_packet_free(&value); }
};
/// 独占像素格式转换器的释放器。
struct ScaleDeleter {
  /// 释放转换缓存。@param value 可为空的独占 scaler。
  void operator()(SwsContext *value) const { sws_freeContext(value); }
};
using Frame = std::unique_ptr<AVFrame, FrameDeleter>;
using Codec = std::unique_ptr<AVCodecContext, CodecDeleter>;
using Packet = std::unique_ptr<AVPacket, PacketDeleter>;
using Scale = std::unique_ptr<SwsContext, ScaleDeleter>;

/// 分配独占 AVFrame；内存不足立即失败。
/// @return 空但有效的 AVFrame，由调用方设置格式。
Frame frame() {
  Frame result(av_frame_alloc());
  if (!result) throw std::bad_alloc();
  return result;
}
/// 分配独占压缩包。
/// @return 空压缩包，随后由 demuxer 或 encoder 填充。
Packet packet() {
  Packet result(av_packet_alloc());
  if (!result) throw std::bad_alloc();
  return result;
}

/// 分块扫描 INSP 内嵌标定，或有界读取 INSV 头尾，不复制完整原片。
/// @param source 只读路径。@return 候选标定字节；不同区域用空字节分隔。
std::string read_calibration_bytes(const std::filesystem::path &source) {
  std::ifstream input(source, std::ios::binary | std::ios::ate);
  if (!input) throw std::runtime_error("Unable to open source metadata");
  const auto size = input.tellg();
  if (size < 0) throw std::runtime_error("Unable to seek source metadata");
  auto extension = source.extension().string();
  // INSP 的标定可位于主 JPEG
  // 与大预览之间，不能只取头尾；视频仍保持有界头尾读取。
  std::transform(extension.begin(), extension.end(), extension.begin(),
                 [](unsigned char value) { return static_cast<char>(std::tolower(value)); });
  if (extension == ".insp") {
    input.seekg(0);
    std::array<char, 65536> buffer{};
    std::string previous, result;
    while (input.read(buffer.data(), buffer.size()) || input.gcount() > 0) {
      const auto chunk = previous + std::string(buffer.data(), static_cast<std::size_t>(input.gcount()));
      std::size_t cursor = 0;
      while ((cursor = chunk.find("p2_", cursor)) != std::string::npos) {
        result += chunk.substr(cursor, 1024);
        result += '\0';
        cursor += 3;
        if (result.size() > 1024 * 1024) throw std::runtime_error("Too many calibration candidates");
      }
      previous = chunk.substr(chunk.size() > 1024 ? chunk.size() - 1024 : 0);
    }
    if (!input.eof()) throw std::runtime_error("Read image metadata failed");
    return result;
  }
  const auto prefix = std::min<std::streamoff>(size, 64 * 1024);
  std::string result(static_cast<std::size_t>(prefix), '\0');
  input.seekg(0);
  if (!input.read(result.data(), prefix)) throw std::runtime_error("Unable to read metadata prefix");
  const auto length = std::min<std::streamoff>(size - prefix, 2 * 1024 * 1024);
  const auto offset = result.size() + 1;
  result.resize(offset + static_cast<std::size_t>(length), '\0');
  input.seekg(size - length);
  if (!input.read(result.data() + offset, length)) throw std::runtime_error("Unable to read source metadata");
  return result;
}

/// 只读 demuxer，析构时关闭文件和所有输入索引。
class Input {
 public:
  /// @param source 只读源文件；不启用写入协议。
  explicit Input(const std::filesystem::path &source) {
    check(avformat_open_input(&context_, source.c_str(), nullptr, nullptr), "Open input");
    try {
      check(avformat_find_stream_info(context_, nullptr), "Read stream information");
    } catch (...) {
      avformat_close_input(&context_);
      throw;
    }
  }
  /// 关闭只读输入，不能抛异常。
  ~Input() { avformat_close_input(&context_); }
  Input(const Input &) = delete;
  Input &operator=(const Input &) = delete;
  /// @return 非拥有指针，在当前 Input 生命周期内有效。
  AVFormatContext *get() const { return context_; }

 private:
  AVFormatContext *context_ = nullptr;
};

/// 带源时间戳的独占 RGB24 解码帧。
struct TimedFrame {
  std::int64_t time_us;
  RgbImage image;
};

/// 单路镜头解码器，始终按帧实际尺寸与像素格式建立转换器。
class Decoder {
 public:
  /// @param stream 借用输入视频流；调用方保证流与解码器共同有效。
  explicit Decoder(const AVStream &stream) : time_base_(stream.time_base), codec_(avcodec_alloc_context3(nullptr)) {
    if (!codec_) throw std::bad_alloc();
    check(avcodec_parameters_to_context(codec_.get(), stream.codecpar), "Copy decoder parameters");
    const auto *implementation = avcodec_find_decoder(stream.codecpar->codec_id);
    if (!implementation) throw std::runtime_error("Video decoder is unavailable");
    codec_->thread_count = 2;
    check(avcodec_open2(codec_.get(), implementation, nullptr), "Open decoder");
  }

  /// 送入一个压缩包，并排空本次可用帧；空指针表示文件结束。
  /// @param value 借用压缩包或 nullptr；不会修改包。
  /// @param origin_us 整个媒体共用的时间原点，单位微秒。
  /// @return 本批新解码帧，按 decoder 输出顺序持有像素。
  std::vector<TimedFrame> decode(const AVPacket *value, std::int64_t origin_us) {
    check(avcodec_send_packet(codec_.get(), value), "Send compressed frame");
    std::vector<TimedFrame> result;
    auto decoded = frame();
    while (true) {
      const int status = avcodec_receive_frame(codec_.get(), decoded.get());
      if (status == AVERROR(EAGAIN) || status == AVERROR_EOF) break;
      check(status, "Decode frame");
      if (decoded->best_effort_timestamp == AV_NOPTS_VALUE) throw std::runtime_error("Missing video timestamp");
      const ImageSize size{decoded->width, decoded->height};
      if (size.width <= 0 || size.height <= 0) throw std::runtime_error("Unsupported lens dimensions");
      Scale scaler(sws_getContext(size.width, size.height, static_cast<AVPixelFormat>(decoded->format), size.width,
                                  size.height, AV_PIX_FMT_RGB24, SWS_BILINEAR, nullptr, nullptr, nullptr));
      if (!scaler) throw std::runtime_error("Unable to create RGB converter");
      RgbImage rgb{size, std::vector<std::uint8_t>(static_cast<std::size_t>(size.width) * size.height * 3)};
      std::array<std::uint8_t *, 4> planes{rgb.pixels.data(), nullptr, nullptr, nullptr};
      std::array<int, 4> strides{size.width * 3, 0, 0, 0};
      check(sws_scale(scaler.get(), decoded->data, decoded->linesize, 0, size.height, planes.data(), strides.data()),
            "Convert RGB frame");
      result.push_back(
          {av_rescale_q(decoded->best_effort_timestamp, time_base_, AV_TIME_BASE_Q) - origin_us, std::move(rgb)});
      av_frame_unref(decoded.get());
    }
    return result;
  }

 private:
  AVRational time_base_;
  Codec codec_;
};

/// MP4 输出所有权释放器；成功或异常退出均关闭文件，不擅自删除不完整输出。
struct OutputDeleter {
  /// @param value 独占输出上下文；允许 nullptr。
  void operator()(AVFormatContext *value) const {
    if (!value) return;
    if (value->pb) avio_closep(&value->pb);
    avformat_free_context(value);
  }
};

/// H.264 视频编码与第一路音轨复制；完成时由 finish 显式写入 trailer。
class Writer {
 public:
  /// @param destination 不存在的输出路径。@param options 输出几何和时长。
  /// @param fps 源视频名义帧率。@param audio
  /// 可选借用音轨，不复制其时间线之外的数据。
  Writer(const std::filesystem::path &destination, const ExportOptions &options, AVRational fps, const AVStream *audio)
      : encoded_(packet()),
        output_frame_(frame()),
        size_(options.output),
        destination_(destination),
        panorama_(!options.perspective) {
    AVFormatContext *raw = nullptr;
    check(avformat_alloc_output_context2(&raw, nullptr, "mp4", destination.c_str()), "Create MP4 output");
    output_.reset(raw);
    // sv3d/equi 是通用播放器使用的扩展，MOV muxer 要求显式允许非 ISO 标签。
    if (!options.perspective) output_->strict_std_compliance = FF_COMPLIANCE_UNOFFICIAL;
    const auto *implementation = avcodec_find_encoder_by_name("libx264");
    if (!implementation) throw std::runtime_error("libx264 encoder is unavailable");
    codec_.reset(avcodec_alloc_context3(implementation));
    if (!codec_) throw std::bad_alloc();
    codec_->width = size_.width;
    codec_->height = size_.height;
    codec_->pix_fmt = AV_PIX_FMT_YUV420P;
    codec_->time_base = AV_TIME_BASE_Q;
    codec_->framerate = fps;
    codec_->max_b_frames = 0;
    codec_->thread_count = 2;
    codec_->flags |= AV_CODEC_FLAG_GLOBAL_HEADER;
    check(av_opt_set(codec_->priv_data, "preset", "veryfast", 0), "Set encoder preset");
    check(av_opt_set(codec_->priv_data, "crf", "20", 0), "Set encoder quality");
    check(avcodec_open2(codec_.get(), implementation, nullptr), "Open encoder");
    video_ = avformat_new_stream(output_.get(), nullptr);
    if (!video_) throw std::bad_alloc();
    video_->time_base = codec_->time_base;
    video_->avg_frame_rate = fps;
    check(avcodec_parameters_from_context(video_->codecpar, codec_.get()), "Copy encoder parameters");
    if (!options.perspective) {
      std::size_t bytes = 0;
      auto *spherical = av_spherical_alloc(&bytes);
      if (!spherical) throw std::bad_alloc();
      spherical->projection = AV_SPHERICAL_EQUIRECTANGULAR;
      const auto *side_data =
          av_packet_side_data_add(&video_->codecpar->coded_side_data, &video_->codecpar->nb_coded_side_data,
                                  AV_PKT_DATA_SPHERICAL, spherical, bytes, 0);
      if (!side_data) {
        av_free(spherical);
        throw std::bad_alloc();
      }
    }
    if (audio) {
      audio_ = avformat_new_stream(output_.get(), nullptr);
      if (!audio_) throw std::bad_alloc();
      check(avcodec_parameters_copy(audio_->codecpar, audio->codecpar), "Copy audio parameters");
      audio_->codecpar->codec_tag = 0;
      audio_->time_base = audio->time_base;
    }
    output_frame_->format = codec_->pix_fmt;
    output_frame_->width = size_.width;
    output_frame_->height = size_.height;
    check(av_frame_get_buffer(output_frame_.get(), 32), "Allocate encoder frame");
    scaler_.reset(sws_getContext(size_.width, size_.height, AV_PIX_FMT_RGB24, size_.width, size_.height,
                                 codec_->pix_fmt, SWS_BILINEAR, nullptr, nullptr, nullptr));
    if (!scaler_) throw std::runtime_error("Unable to create encoder converter");
    check(avio_open(&output_->pb, destination.c_str(), AVIO_FLAG_WRITE), "Open output file");
    check(avformat_write_header(output_.get(), nullptr), "Write MP4 header");
  }

  /// 将独占 RGB 帧复制进编码器；保留实际源时间戳，不按帧序号猜时间。
  /// @param rgb 已验证尺寸的连续 RGB24 图像。@param time_us
  /// 共用时间原点后的微秒 PTS。
  void write_video(const RgbImage &rgb, std::int64_t time_us) {
    check(av_frame_make_writable(output_frame_.get()), "Make encoder frame writable");
    const std::array<const std::uint8_t *, 4> planes{rgb.pixels.data(), nullptr, nullptr, nullptr};
    const std::array<int, 4> strides{size_.width * 3, 0, 0, 0};
    check(sws_scale(scaler_.get(), planes.data(), strides.data(), 0, size_.height, output_frame_->data,
                    output_frame_->linesize),
          "Convert encoder frame");
    output_frame_->pts = time_us;
    check(avcodec_send_frame(codec_.get(), output_frame_.get()), "Encode frame");
    drain();
  }

  /// 复制音轨压缩包，保留音视频共用的时间原点。
  /// @param value 可修改压缩包；成功后其引用被 muxer 消费。
  /// @param time_base 源音轨的单位。@param origin_us 共用时间原点。
  void write_audio(AVPacket &value, AVRational time_base, std::int64_t origin_us) {
    const auto origin = av_rescale_q(origin_us, AV_TIME_BASE_Q, time_base);
    if (value.pts != AV_NOPTS_VALUE) value.pts -= origin;
    if (value.dts != AV_NOPTS_VALUE) value.dts -= origin;
    av_packet_rescale_ts(&value, time_base, audio_->time_base);
    value.stream_index = audio_->index;
    value.pos = -1;
    check(av_interleaved_write_frame(output_.get(), &value), "Mux audio packet");
  }

  /// 排空编码器并写入 MP4 索引；失败不报告导出完成。
  void finish() {
    check(avcodec_send_frame(codec_.get(), nullptr), "Flush encoder");
    drain();
    check(av_write_trailer(output_.get()), "Write MP4 trailer");
    check(avio_closep(&output_->pb), "Close MP4 output");
    if (panorama_) append_spherical_metadata(destination_, size_);
  }

 private:
  /// 取出所有已编码视频包；只在 EAGAIN 或 EOF 时停止。
  void drain() {
    while (true) {
      const int status = avcodec_receive_packet(codec_.get(), encoded_.get());
      if (status == AVERROR(EAGAIN) || status == AVERROR_EOF) return;
      check(status, "Receive encoded packet");
      if (encoded_->duration <= 0) encoded_->duration = av_rescale_q(1, av_inv_q(codec_->framerate), codec_->time_base);
      av_packet_rescale_ts(encoded_.get(), codec_->time_base, video_->time_base);
      encoded_->stream_index = video_->index;
      check(av_interleaved_write_frame(output_.get(), encoded_.get()), "Mux video packet");
    }
  }
  std::unique_ptr<AVFormatContext, OutputDeleter> output_;
  Codec codec_;
  Packet encoded_;
  Frame output_frame_;
  Scale scaler_;
  ImageSize size_;
  std::filesystem::path destination_;
  bool panorama_;
  AVStream *video_ = nullptr;
  AVStream *audio_ = nullptr;
};
}  // namespace

void export_insv_shader(const std::filesystem::path &source, const std::filesystem::path &destination, ImageSize output,
                        StitchSettings settings) {
  if (std::filesystem::exists(destination)) throw std::invalid_argument("Output file already exists");
  const auto shader = make_libplacebo_shader(parse_p2_calibration(read_calibration_bytes(source)), output, settings);
  std::ofstream file(destination, std::ios::binary);
  if (!file || !file.write(shader.data(), static_cast<std::streamsize>(shader.size())))
    throw std::runtime_error("Unable to write stitch shader");
}

ExportResult export_insv(const std::filesystem::path &source, const std::filesystem::path &destination,
                         const ExportOptions &options) {
  if (options.duration.count() <= 0 || options.output.width <= 0 || options.output.height <= 0 ||
      options.output.width % 2 || options.output.height % 2)
    throw std::invalid_argument("Invalid export dimensions or duration");
  if (std::filesystem::exists(destination)) throw std::invalid_argument("Output file already exists");
  const auto calibration = parse_p2_calibration(read_calibration_bytes(source));
  Input input(source);
  auto *format = input.get();
  std::array<int, 2> video_indices{-1, -1};
  int audio_index = -1, video_count = 0;
  for (unsigned i = 0; i < format->nb_streams; ++i) {
    const auto type = format->streams[i]->codecpar->codec_type;
    if (type == AVMEDIA_TYPE_VIDEO) {
      if (video_count == 2) throw std::runtime_error("Expected exactly two video tracks");
      video_indices[video_count++] = static_cast<int>(i);
    } else if (type == AVMEDIA_TYPE_AUDIO && audio_index < 0)
      audio_index = static_cast<int>(i);
  }
  if (video_count != 2) throw std::runtime_error("Expected two video tracks");
  const auto *front = format->streams[video_indices[0]];
  const auto *back = format->streams[video_indices[1]];
  const ImageSize size{front->codecpar->width, front->codecpar->height};
  if (size.width != back->codecpar->width || size.height != back->codecpar->height) {
    throw std::runtime_error("Lens dimensions differ");
  }
  const auto fps = av_guess_frame_rate(format, const_cast<AVStream *>(front), nullptr);
  if (fps.num <= 0 || fps.den <= 0) throw std::runtime_error("Missing video frame rate");
  const auto map = options.perspective
                       ? StitchMap::perspective(calibration, size, options.output, *options.perspective, options.stitch)
                       : StitchMap::panorama(calibration, size, options.output, options.stitch);
  std::array<Decoder, 2> decoders{Decoder(*front), Decoder(*back)};
  Writer writer(destination, options, fps, audio_index >= 0 ? format->streams[audio_index] : nullptr);
  std::array<std::deque<TimedFrame>, 2> pending;
  ExportResult result;
  const auto origin = format->start_time == AV_NOPTS_VALUE ? 0 : format->start_time;
  const auto tolerance = std::max<std::int64_t>(1, av_rescale_q(1, av_inv_q(fps), AV_TIME_BASE_Q) / 4);
  std::int64_t last_time = -1;
  /// 排空已对齐帧；只丢弃确定早于另一镜头的帧，记录全部丢弃。
  const auto pair = [&] {
    while (!pending[0].empty() && !pending[1].empty()) {
      const auto delta = pending[0].front().time_us - pending[1].front().time_us;
      if (std::abs(delta) > tolerance) {
        pending[delta < 0 ? 0 : 1].pop_front();
        ++result.dropped_frames;
        continue;
      }
      const auto time = (pending[0].front().time_us + pending[1].front().time_us) / 2;
      if (time >= 0 && time < options.duration.count()) {
        if (time <= last_time) throw std::runtime_error("Non-monotonic paired timestamps");
        const auto &a = pending[0].front().image;
        const auto &b = pending[1].front().image;
        writer.write_video(map.render({a.size, static_cast<std::size_t>(a.size.width) * 3, a.pixels},
                                      {b.size, static_cast<std::size_t>(b.size.width) * 3, b.pixels}),
                           time);
        last_time = time;
        ++result.paired_frames;
        result.maximum_pair_skew_us = std::max(result.maximum_pair_skew_us, std::abs(delta));
      }
      pending[0].pop_front();
      pending[1].pop_front();
    }
    if (pending[0].size() > 8 || pending[1].size() > 8)
      throw std::runtime_error("Lens tracks are not interleaved or synchronized");
  };
  std::array<bool, 3> crossed{false, false, audio_index < 0};
  auto compressed = packet();
  while (true) {
    const int status = av_read_frame(format, compressed.get());
    if (status == AVERROR_EOF) break;
    check(status, "Read input packet");
    const int index = compressed->stream_index;
    const auto *stream = format->streams[index];
    const auto stamp = compressed->dts == AV_NOPTS_VALUE ? compressed->pts : compressed->dts;
    const auto time =
        stamp == AV_NOPTS_VALUE ? AV_NOPTS_VALUE : av_rescale_q(stamp, stream->time_base, AV_TIME_BASE_Q) - origin;
    for (std::size_t lens = 0; lens < 2; ++lens)
      if (index == video_indices[lens]) {
        // 额外喂入半秒压缩包，让 B 帧重排能够完整输出短片末尾。
        if (time != AV_NOPTS_VALUE && time >= options.duration.count() + 500000) crossed[lens] = true;
        if (!crossed[lens]) {
          for (auto &decoded : decoders[lens].decode(compressed.get(), origin))
            pending[lens].push_back(std::move(decoded));
          pair();
        }
      }
    if (index == audio_index && time != AV_NOPTS_VALUE) {
      if (time >= options.duration.count())
        crossed[2] = true;
      else {
        writer.write_audio(*compressed, stream->time_base, origin);
        result.audio_copied = true;
      }
    }
    av_packet_unref(compressed.get());
    if (crossed[0] && crossed[1] && crossed[2]) break;
  }
  for (std::size_t lens = 0; lens < 2; ++lens) {
    for (auto &decoded : decoders[lens].decode(nullptr, origin)) pending[lens].push_back(std::move(decoded));
  }
  pair();
  result.dropped_frames += pending[0].size() + pending[1].size();
  if (result.paired_frames == 0) throw std::runtime_error("No synchronized video frames");
  writer.finish();
  return result;
}
void export_insp(const std::filesystem::path &source, const std::filesystem::path &destination, ImageSize output,
                 const std::optional<View> &perspective, StitchSettings settings) {
  if (std::filesystem::exists(destination)) throw std::invalid_argument("Output file already exists");
  const auto calibration = parse_p2_calibration(read_calibration_bytes(source));
  Input input(source);
  const auto index = av_find_best_stream(input.get(), AVMEDIA_TYPE_VIDEO, -1, -1, nullptr, 0);
  check(index, "Find image stream");
  Decoder decoder(*input.get()->streams[index]);
  std::optional<RgbImage> source_image;
  auto compressed = packet();
  while (!source_image) {
    const int status = av_read_frame(input.get(), compressed.get());
    if (status == AVERROR_EOF) break;
    check(status, "Read image packet");
    if (compressed->stream_index == index) {
      auto frames = decoder.decode(compressed.get(), 0);
      if (!frames.empty()) source_image = std::move(frames.front().image);
    }
    av_packet_unref(compressed.get());
  }
  if (!source_image) {
    auto frames = decoder.decode(nullptr, 0);
    if (!frames.empty()) source_image = std::move(frames.front().image);
  }
  if (!source_image || source_image->size.width != source_image->size.height * 2) {
    throw std::runtime_error("Expected side-by-side INSP lens image");
  }
  const auto &image = *source_image;
  const ImageSize lens{image.size.width / 2, image.size.height};
  const auto map = perspective ? StitchMap::perspective(calibration, lens, output, *perspective, settings)
                               : StitchMap::panorama(calibration, lens, output, settings);
  const auto stride = static_cast<std::size_t>(image.size.width) * 3;
  const std::span<const std::uint8_t> pixels = image.pixels;
  const auto rendered =
      map.render({lens, stride, pixels}, {lens, stride, pixels.subspan(static_cast<std::size_t>(lens.width) * 3)});
  const auto *implementation = avcodec_find_encoder(AV_CODEC_ID_MJPEG);
  if (!implementation) throw std::runtime_error("JPEG encoder is unavailable");
  Codec encoder(avcodec_alloc_context3(implementation));
  if (!encoder) throw std::bad_alloc();
  encoder->width = output.width;
  encoder->height = output.height;
  encoder->time_base = {1, 1};
  encoder->pix_fmt = AV_PIX_FMT_YUVJ444P;
  encoder->color_range = AVCOL_RANGE_JPEG;
  encoder->thread_count = 2;
  encoder->flags |= AV_CODEC_FLAG_QSCALE;
  encoder->global_quality = 2 * FF_QP2LAMBDA;
  check(avcodec_open2(encoder.get(), implementation, nullptr), "Open JPEG encoder");
  auto encoded_frame = frame();
  encoded_frame->width = output.width;
  encoded_frame->height = output.height;
  encoded_frame->format = encoder->pix_fmt;
  encoded_frame->quality = encoder->global_quality;
  check(av_frame_get_buffer(encoded_frame.get(), 32), "Allocate JPEG frame");
  Scale scaler(sws_getContext(output.width, output.height, AV_PIX_FMT_RGB24, output.width, output.height,
                              encoder->pix_fmt, SWS_BILINEAR, nullptr, nullptr, nullptr));
  if (!scaler) throw std::runtime_error("Unable to create JPEG converter");
  const std::array<const std::uint8_t *, 4> planes{rendered.pixels.data(), nullptr, nullptr, nullptr};
  const std::array<int, 4> strides{output.width * 3, 0, 0, 0};
  check(sws_scale(scaler.get(), planes.data(), strides.data(), 0, output.height, encoded_frame->data,
                  encoded_frame->linesize),
        "Convert JPEG frame");
  check(avcodec_send_frame(encoder.get(), encoded_frame.get()), "Encode JPEG");
  auto encoded = packet();
  int status = avcodec_receive_packet(encoder.get(), encoded.get());
  // 多线程 JPEG 编码器可以暂存首帧，单图导出也必须完成 flush 协议。
  if (status == AVERROR(EAGAIN)) {
    check(avcodec_send_frame(encoder.get(), nullptr), "Flush JPEG encoder");
    status = avcodec_receive_packet(encoder.get(), encoded.get());
  }
  check(status, "Receive JPEG");
  std::ofstream file(destination, std::ios::binary);
  if (encoded->size < 2 || encoded->data[0] != 0xff || encoded->data[1] != 0xd8)
    throw std::runtime_error("Invalid JPEG encoder output");
  file.write(reinterpret_cast<const char *>(encoded->data), 2);
  if (!perspective) {
    // 只写输出几何信息，不将源文件的私人 EXIF 或标定复制到导出文件。
    std::string xmp = "http://ns.adobe.com/xap/1.0/";
    xmp += '\0';
    xmp +=
        "<x:xmpmeta xmlns:x=\"adobe:ns:meta/\"><rdf:RDF "
        "xmlns:rdf=\"http://www.w3.org/1999/02/"
        "22-rdf-syntax-ns#\"><rdf:Description "
        "xmlns:GPano=\"http://ns.google.com/photos/1.0/panorama/\" "
        "GPano:ProjectionType=\"equirectangular\" "
        "GPano:UsePanoramaViewer=\"True\" GPano:FullPanoWidthPixels=\"" +
        std::to_string(output.width) + "\" GPano:FullPanoHeightPixels=\"" + std::to_string(output.height) +
        "\" GPano:CroppedAreaImageWidthPixels=\"" + std::to_string(output.width) +
        "\" GPano:CroppedAreaImageHeightPixels=\"" + std::to_string(output.height) +
        "\" GPano:CroppedAreaLeftPixels=\"0\" "
        "GPano:CroppedAreaTopPixels=\"0\"/></rdf:RDF></x:xmpmeta>";
    const auto length = xmp.size() + 2;
    const std::array<char, 4> marker{static_cast<char>(0xff), static_cast<char>(0xe1), static_cast<char>(length >> 8),
                                     static_cast<char>(length & 255)};
    file.write(marker.data(), marker.size());
    file.write(xmp.data(), xmp.size());
  }
  file.write(reinterpret_cast<const char *>(encoded->data + 2), encoded->size - 2);
  file.flush();
  if (!file) throw std::runtime_error("Write JPEG failed");
}
}  // namespace insta360
