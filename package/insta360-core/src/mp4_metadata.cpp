#include "mp4_metadata.hpp"

#include <algorithm>
#include <array>
#include <fstream>
#include <limits>
#include <optional>
#include <stdexcept>
#include <string>

namespace insta360 {
namespace {
/// 解码已验证长度的 MP4 大端 32 位字段。
/// @param data 至少四字节的只读字段。@return 无符号字段值。
std::uint32_t read32(std::span<const std::uint8_t> data) {
  return (std::uint32_t(data[0]) << 24) | (std::uint32_t(data[1]) << 16) | (std::uint32_t(data[2]) << 8) | data[3];
}
/// 写入大端 box 长度，溢出时拒绝，而非截断已有容器结构。
/// @param data 可修改的至少四字节缓冲区。@param value box 完整长度。
void write32(std::span<std::uint8_t> data, std::uint64_t value) {
  if (value > std::numeric_limits<std::uint32_t>::max()) throw std::runtime_error("MP4 metadata box is too large");
  for (int i = 3; i >= 0; --i) {
    data[static_cast<std::size_t>(i)] = static_cast<std::uint8_t>(value & 255);
    value >>= 8;
  }
}
/// 在本 SDK 输出的标准 32 位父 box 中查找直接子节点。
/// @param parent 完整父 box。@param type 四字节类型。@return 子 box 起始位置，未找到时为空。
std::optional<std::size_t> child(std::span<const std::uint8_t> parent, std::string_view type) {
  for (std::size_t pos = 8; pos + 8 <= parent.size();) {
    const auto length = read32(parent.subspan(pos, 4));
    if (length < 8 || length > parent.size() - pos) throw std::runtime_error("Invalid MP4 child box");
    if (std::string_view(reinterpret_cast<const char*>(parent.data() + pos + 4), 4) == type) return pos;
    pos += length;
  }
  return std::nullopt;
}
}  // namespace

void append_spherical_metadata(const std::filesystem::path& destination, ImageSize size) {
  std::fstream file(destination, std::ios::binary | std::ios::in | std::ios::out | std::ios::ate);
  if (!file) throw std::runtime_error("Open output metadata failed");
  const auto end = file.tellg();
  if (end < 0) throw std::runtime_error("Read output size failed");
  const auto total = static_cast<std::uint64_t>(end);
  std::uint64_t position = 0;
  while (position + 8 <= total) {
    file.seekg(static_cast<std::streamoff>(position));
    std::array<std::uint8_t, 16> header{};
    if (!file.read(reinterpret_cast<char*>(header.data()), 8)) throw std::runtime_error("Read MP4 header failed");
    std::uint64_t length = read32(header);
    if (length == 1) {
      if (!file.read(reinterpret_cast<char*>(header.data() + 8), 8))
        throw std::runtime_error("Read extended MP4 header failed");
      length = (std::uint64_t(read32(std::span(header).subspan(8))) << 32) | read32(std::span(header).subspan(12));
      if (length < 16) throw std::runtime_error("Invalid extended MP4 length");
    } else if (length == 0)
      length = total - position;
    if (length < 8 || length > total - position) throw std::runtime_error("Invalid MP4 length");
    const std::string_view type(reinterpret_cast<const char*>(header.data() + 4), 4);
    if (type == "moov") {
      if (position + length != total || read32(header) == 1 || length > std::numeric_limits<std::size_t>::max()) {
        throw std::runtime_error("Expected trailing standard moov box");
      }
      std::vector<std::uint8_t> moov(static_cast<std::size_t>(length));
      file.seekg(static_cast<std::streamoff>(position));
      if (!file.read(reinterpret_cast<char*>(moov.data()), moov.size())) throw std::runtime_error("Read moov failed");
      const auto track_offset = child(moov, "trak");
      if (!track_offset) throw std::runtime_error("Missing video track");
      const auto track_size = read32(std::span(moov).subspan(*track_offset));
      const auto track = std::span<const std::uint8_t>(moov).subspan(*track_offset, track_size);
      const auto media_offset = child(track, "mdia");
      if (!media_offset) throw std::runtime_error("Missing video media box");
      const auto media = track.subspan(*media_offset, read32(track.subspan(*media_offset)));
      const auto handler = child(media, "hdlr");
      if (!handler || read32(media.subspan(*handler)) < 20 ||
          std::string_view(reinterpret_cast<const char*>(media.data() + *handler + 16), 4) != "vide") {
        throw std::runtime_error("First output track is not video");
      }
      const std::string xml =
          "<rdf:SphericalVideo xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\" "
          "xmlns:GSpherical=\"http://ns.google.com/videos/1.0/spherical/\"><GSpherical:Spherical>true</"
          "GSpherical:Spherical><GSpherical:Stitched>true</"
          "GSpherical:Stitched><GSpherical:StitchingSoftware>insta360-core template "
          "prototype</GSpherical:StitchingSoftware><GSpherical:ProjectionType>equirectangular</"
          "GSpherical:ProjectionType><GSpherical:StereoMode>mono</"
          "GSpherical:StereoMode><GSpherical:FullPanoWidthPixels>" +
          std::to_string(size.width) + "</GSpherical:FullPanoWidthPixels><GSpherical:FullPanoHeightPixels>" +
          std::to_string(size.height) + "</GSpherical:FullPanoHeightPixels></rdf:SphericalVideo>";
      constexpr std::array<std::uint8_t, 16> guid{0xff, 0xcc, 0x82, 0x63, 0xf8, 0x55, 0x4a, 0x93,
                                                  0x88, 0x14, 0x58, 0x7a, 0x02, 0x52, 0x1f, 0xdd};
      std::vector<std::uint8_t> box(24 + xml.size());
      write32(box, box.size());
      std::copy_n("uuid", 4, box.begin() + 4);
      std::copy(guid.begin(), guid.end(), box.begin() + 8);
      std::copy(xml.begin(), xml.end(), box.begin() + 24);
      write32(moov, moov.size() + box.size());
      write32(std::span(moov).subspan(*track_offset), track_size + box.size());
      moov.insert(moov.begin() + static_cast<std::ptrdiff_t>(*track_offset + track_size), box.begin(), box.end());
      // moov 位于 mdat 后面，扩展它不会改变任何媒体 chunk 的既有文件偏移。
      file.seekp(static_cast<std::streamoff>(position));
      file.write(reinterpret_cast<const char*>(moov.data()), moov.size());
      file.flush();
      if (!file) throw std::runtime_error("Write spherical metadata failed");
      return;
    }
    position += length;
  }
  throw std::runtime_error("Missing trailing moov box");
}
}  // namespace insta360
