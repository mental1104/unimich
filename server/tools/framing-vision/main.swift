import Foundation

if CommandLine.arguments.contains("--body-version") {
  print("1")
  exit(0)
}

// 长度包括 JPEG 内容，不包括四字节前缀。丢弃超大帧时保持下一帧对齐。
let input = FileHandle.standardInput
let output = FileHandle.standardOutput
let encoder = JSONEncoder()
let analyzer = Analyzer(quick: CommandLine.arguments.contains("--quick"))
let maskOnly = CommandLine.arguments.contains("--mask-only")
let bodyOnly = maskOnly || CommandLine.arguments.contains("--body-only")
let peaksOnly = CommandLine.arguments.contains("--peaks-only")

func readExactly(_ count: Int, discard: Bool = false) throws -> Data? {
  var bytes = Data()
  var remaining = count
  while remaining > 0 {
    guard let chunk = try input.read(upToCount: min(remaining, 256 * 1024)), !chunk.isEmpty else {
      if remaining == count { return nil }
      throw Problem.truncated
    }
    if !discard { bytes.append(chunk) }
    remaining -= chunk.count
  }
  return bytes
}

func nextFrame() throws -> Data? {
  guard let header = try readExactly(4) else { return nil }
  let length = header.reduce(0) { $0 << 8 | Int($1) }
  let tooLarge = length > 32 * 1024 * 1024
  guard let bytes = try readExactly(length, discard: tooLarge) else { throw Problem.truncated }
  if tooLarge { throw Problem.oversized }
  return try encoder.encode(
    analyzer.analyze(bytes, peaksOnly: peaksOnly, bodyOnly: bodyOnly, maskOnly: maskOnly))
}

while true {
  let line: Data? = autoreleasepool {
    do {
      return try nextFrame()
    } catch {
      let code = (error as? Problem) ?? .failure
      return Data("{\"error\":\"\(code.rawValue)\"}".utf8)
    }
  }
  guard var line else { break }
  line.append(10)
  do { try output.write(contentsOf: line) } catch { break }
}
