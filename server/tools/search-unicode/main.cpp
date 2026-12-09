// Unicode 行为由 ICU 78.3 提供；原 ICU 版权/许可证及源码摘要随稳定运行层保留。
// 本工具不提供 HTTP、模型、数据库或 Node 运行时，stdin 只接受本次待规范化 UTF-8 文本。
#include <unicode/brkiter.h>
#include <unicode/coll.h>
#include <unicode/locdspnm.h>
#include <unicode/normalizer2.h>
#include <unicode/unistr.h>
#include <unicode/uscript.h>

#include <algorithm>
#include <numeric>
#include <cstdint>
#include <iostream>
#include <iterator>
#include <limits>
#include <memory>
#include <stdexcept>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

namespace {

/// 单次 Unicode 结果；词项只包含原 Intl.Segmenter 视为 word-like 且 UTF-16 长度至少二的项。
struct TextPlan {
  std::string query;
  int32_t utf16_length;
  bool short_han;
  std::vector<std::string> words;
};

/// 同一区域的中英文显示名；调用者只把二者作为地点字面别名，不翻译用户原查询。
struct CountryNames {
  std::string chinese;
  std::string english;
};

/// 将 ICU C 边界状态转为统一异常，不把用户输入加入错误。
/// @param status 第三方调用后的状态；成功/警告均允许继续。
void RequireSuccess(UErrorCode status) {
  if (U_FAILURE(status)) {
    throw std::runtime_error(u_errorName(status));
  }
}

/// 将只读 ICU 字符串编码为独立 UTF-8，返回值不借用原字符串缓冲。
/// @param text 有效的 ICU UTF-16 值。
/// @return 具有独立所有权的 UTF-8 文本。
[[nodiscard]] std::string UTF8(const icu::UnicodeString& text) {
  std::string output;
  text.toUTF8String(output);
  return output;
}

/// 原 JavaScript String.trim 的 BMP 空白集合，不把 ICU 额外的 U+0085 当作可裁剪空白。
/// @param code UTF-16 单元；原 trim 集合均位于 BMP。
/// @return 此单元是否属于既有 trim 集合。
[[nodiscard]] bool IsTrimUnit(char16_t code) {
  return code == 0x09 || code == 0x0a || code == 0x0b || code == 0x0c || code == 0x0d ||
         code == 0x20 || code == 0xa0 || code == 0x1680 ||
         (code >= 0x2000 && code <= 0x200a) || code == 0x2028 || code == 0x2029 ||
         code == 0x202f || code == 0x205f || code == 0x3000 || code == 0xfeff;
}

/// 从只读 UTF-8 构造独立 ICU 值，不借用输入缓冲。
/// @param input 完整文本，受原 HTTP 或 PostgreSQL 字段边界限制。
/// @return 独立 UTF-16；超过 ICU 长度表示范围时抛出固定错误。
[[nodiscard]] icu::UnicodeString Decode(std::string_view input) {
  if (input.size() > static_cast<std::size_t>(std::numeric_limits<int32_t>::max())) {
    throw std::length_error("Unicode input is too large");
  }
  return icu::UnicodeString::fromUTF8(icu::StringPiece(input.data(), static_cast<int32_t>(input.size())));
}

/// 依次执行原 NFKC、trim、Unicode 默认小写；返回独立 ICU 值，输入不被修改。
/// @param input 本次 UTF-8 文本，长度由外层 HTTP 正文边界限制。
/// @return 规范化的完整查询；ICU 失败抛出固定错误。
[[nodiscard]] icu::UnicodeString Normalize(std::string_view input) {
  const auto source = Decode(input);
  UErrorCode status = U_ZERO_ERROR;
  // Normalizer2 实例由 ICU 持有，生命周期覆盖本进程，不取得其所有权。
  const auto* normalizer = icu::Normalizer2::getNFKCInstance(status);
  RequireSuccess(status);
  icu::UnicodeString normalized;
  normalizer->normalize(source, normalized, status);
  RequireSuccess(status);
  int32_t first = 0;
  int32_t last = normalized.length();
  while (first < last && IsTrimUnit(normalized.charAt(first))) {
    ++first;
  }
  while (last > first && IsTrimUnit(normalized.charAt(last - 1))) {
    --last;
  }
  // 该构造函数复制单元；不能返回 tempSubStringBetween 的只读临时借用。
  icu::UnicodeString trimmed(normalized.getBuffer() + first, last - first);
  trimmed.toLower(icu::Locale::getRoot());
  return trimmed;
}

/// 复现原一到四个 Han 码点的快速分支，不用 UTF-16 单元数代替 Unicode 码点数。
/// @param text 已规范化的完整查询。
/// @return 整串是否只含一到四个 Script=Han 码点。
[[nodiscard]] bool IsShortHan(const icu::UnicodeString& text) {
  const int32_t count = text.countChar32();
  if (count < 1 || count > 4) {
    return false;
  }
  for (int32_t at = 0; at < text.length(); at = text.moveIndex32(at, 1)) {
    UErrorCode status = U_ZERO_ERROR;
    const auto script = uscript_getScript(text.char32At(at), &status);
    RequireSuccess(status);
    if (script != USCRIPT_HAN) {
      return false;
    }
  }
  return true;
}

/// 为只读 input 生成原中文词边界；不自行改写停用词或生成 SQL。
/// @param input 本次 UTF-8 查询。
/// @return 规范化查询和独立词项；超过原 256 单元边界时不做分词。
[[nodiscard]] TextPlan Plan(std::string_view input) {
  const auto text = Normalize(input);
  TextPlan result{UTF8(text), text.length(), IsShortHan(text), {}};
  if (text.length() > 256) {
    return result;
  }
  UErrorCode status = U_ZERO_ERROR;
  const std::unique_ptr<icu::BreakIterator> iterator(
      icu::BreakIterator::createWordInstance(icu::Locale("zh"), status));
  RequireSuccess(status);
  iterator->setText(text);
  for (int32_t start = iterator->first(), end = iterator->next(); end != icu::BreakIterator::DONE;
       start = end, end = iterator->next()) {
    // ICU 100 以上是 number/letter/kana/ideograph，等价于原 Intl word-like 标记。
    if (iterator->getRuleStatus() >= UBRK_WORD_NUMBER && end - start >= 2) {
      result.words.push_back(UTF8(text.tempSubStringBetween(start, end)));
    }
  }
  return result;
}

/// 获取原区域码空间的中英文别名，不依赖主机默认 locale 或网络翻译。
/// @return 所有原 AA..ZZ 遍历中同时具有中英文显示名的区域；保留原遍历顺序。
[[nodiscard]] std::vector<CountryNames> Countries() {
  const std::unique_ptr<icu::LocaleDisplayNames> chinese(
      icu::LocaleDisplayNames::createInstance(icu::Locale("zh_Hans"), ULDN_DIALECT_NAMES));
  const std::unique_ptr<icu::LocaleDisplayNames> english(
      icu::LocaleDisplayNames::createInstance(icu::Locale("en"), ULDN_DIALECT_NAMES));
  if (!chinese || !english) {
    throw std::runtime_error("Country display names unavailable");
  }
  std::vector<CountryNames> result;
  for (char first = 'A'; first <= 'Z'; ++first) {
    for (char second = 'A'; second <= 'Z'; ++second) {
      const std::string code{first, second};
      icu::UnicodeString zh;
      icu::UnicodeString en;
      chinese->regionDisplayName(code.c_str(), zh);
      english->regionDisplayName(code.c_str(), en);
      if (zh.isEmpty() || en.isEmpty() || UTF8(zh) == code || UTF8(en) == code) {
        continue;
      }
      zh.toLower(icu::Locale::getRoot());
      en.toLower(icu::Locale::getRoot());
      result.push_back({UTF8(zh), UTF8(en)});
    }
  }
  return result;
}

/// 输出固定协议的单个 UTF-8 JSON 字符串，不进行 HTML 或 U+2028/U+2029 特殊转义。
/// @param text 已编码有效 UTF-8，借用只到本次调用结束。
/// @return 完整引号字符串；控制字节使用 JSON 转义，反斜杠不被解释为指令。
[[nodiscard]] std::string JSONString(std::string_view text) {
  constexpr std::string_view hex = "0123456789abcdef";
  std::string result{"\""};
  for (const char raw : text) {
    const auto byte = static_cast<unsigned char>(raw);
    if (byte == '"' || byte == '\\') {
      result.push_back('\\');
      result.push_back(raw);
    } else if (byte < 0x20) {
      result += "\\u00";
      result.push_back(hex[byte >> 4]);
      result.push_back(hex[byte & 0x0f]);
    } else {
      result.push_back(raw);
    }
  }
  result.push_back('"');
  return result;
}

/// 对 NUL 分隔的 PostgreSQL 地名批量执行原默认 Unicode 小写，不做规范化或裁剪。
/// @param input 借用帧，原 PostgreSQL text 本身不允许 NUL，因此字段边界无歧义。
/// @return 独立小写结果，顺序和空项均保留。
[[nodiscard]] std::vector<std::string> LowerNames(std::string_view input) {
  std::vector<std::string> names;
  std::size_t start = 0;
  while (true) {
    const auto end = input.find('\0', start);
    auto value = Decode(input.substr(start, end == std::string_view::npos ? end : end - start));
    value.toLower(icu::Locale::getRoot());
    names.push_back(UTF8(value));
    if (end == std::string_view::npos) {
      return names;
    }
    start = end + 1;
  }
}

/// 使用冻结 Node 默认 en-US/variant 排序，返回稳定的原始下标，不修改输入字符串。
/// @param input 借用 NUL 帧；仅在本次调用中解析为独立 ICU 字符串。
/// @return 按原 localeCompare 顺序排列的完整下标；相等项保留输入顺序，ICU 错误抛出异常。
[[nodiscard]] std::vector<std::size_t> SortedNameIndices(std::string_view input) {
  std::vector<icu::UnicodeString> names;
  std::size_t start = 0;
  while (true) {
    const auto end = input.find('\0', start);
    names.push_back(Decode(input.substr(start, end == std::string_view::npos ? end : end - start)));
    if (end == std::string_view::npos) { break; }
    start = end + 1;
  }
  UErrorCode status = U_ZERO_ERROR;
  const std::unique_ptr<icu::Collator> collator{icu::Collator::createInstance(icu::Locale("en_US"), status)};
  RequireSuccess(status);
  if (!collator) { throw std::runtime_error("Unicode collator unavailable"); }
  collator->setAttribute(UCOL_NORMALIZATION_MODE, UCOL_ON, status);
  RequireSuccess(status);
  std::vector<std::size_t> indices(names.size());
  std::iota(indices.begin(), indices.end(), std::size_t{0});
  // ICU 比较失败时中止排序，不输出可被误用的部分下标结果。
  std::stable_sort(indices.begin(), indices.end(), [&collator, &names](std::size_t left, std::size_t right) {
    UErrorCode comparison_status = U_ZERO_ERROR;
    const auto order = collator->compare(names[left], names[right], comparison_status);
    RequireSuccess(comparison_status);
    return order == UCOL_LESS;
  });
  return indices;
}

/// 读取当前内部协议 stdin 的完整 UTF-8/帧字节，不读取媒体或配置。
/// @return 独立输入缓冲；读取失败抛出固定错误。
[[nodiscard]] std::string ReadInput() {
  const std::string input{std::istreambuf_iterator<char>(std::cin), std::istreambuf_iterator<char>()};
  if (std::cin.bad()) {
    throw std::runtime_error("Unicode input read failed");
  }
  return input;
}

/// 输出已生成的固定 TextPlan，不改变查询、词项或所有权。
/// @param plan 独立规范化结果。
void WritePlan(const TextPlan& plan) {
  std::cout << "{\"query\":" << JSONString(plan.query) << ",\"utf16Length\":" << plan.utf16_length
            << ",\"shortHan\":" << (plan.short_han ? "true" : "false") << ",\"words\":[";
  for (std::size_t index = 0; index < plan.words.size(); ++index) {
    if (index != 0) {
      std::cout << ',';
    }
    std::cout << JSONString(plan.words[index]);
  }
  std::cout << "]}\n";
}

}  // namespace

/// 唯一内部 CLI：无参数时规范化 stdin，countries 输出区域别名，lower 批量小写，sort 返回排序下标；错误只写 ASCII stderr。
/// @param argc 只允许 1 或 2，未定义的别名和模式拒绝。
/// @param argv 借用命令参数，不修改或读取环境中的私有配置。
/// @return 0 表示完整 JSON 已输出；非零表示调用失败，不能使用部分结果。
int main(int argc, char** argv) {
  try {
    if (argc == 2 && std::string_view(argv[1]) == "countries") {
      const auto countries = Countries();
      std::cout << '[';
      for (std::size_t index = 0; index < countries.size(); ++index) {
        if (index != 0) {
          std::cout << ',';
        }
        std::cout << '[' << JSONString(countries[index].chinese) << ','
                  << JSONString(countries[index].english) << ']';
      }
      std::cout << "]\n";
    } else if (argc == 2 && std::string_view(argv[1]) == "lower") {
      const auto values = LowerNames(ReadInput());
      std::cout << '[';
      for (std::size_t index = 0; index < values.size(); ++index) {
        if (index != 0) { std::cout << ','; }
        std::cout << JSONString(values[index]);
      }
      std::cout << "]\n";
    } else if (argc == 2 && std::string_view(argv[1]) == "sort") {
      const auto indices = SortedNameIndices(ReadInput());
      std::cout << '[';
      for (std::size_t index = 0; index < indices.size(); ++index) {
        if (index != 0) { std::cout << ','; }
        std::cout << indices[index];
      }
      std::cout << "]\n";
    } else if (argc == 1) {
      WritePlan(Plan(ReadInput()));
    } else {
      throw std::invalid_argument("Invalid Unicode helper command");
    }
    return std::cout ? 0 : 1;
  } catch (const std::exception& error) {
    std::cerr << "Unicode helper failed: " << error.what() << '\n';
    return 1;
  }
}
