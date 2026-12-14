import CoreGraphics
import Foundation
import ImageIO

enum Scene {
  case snow, dark, flat, blob, roof, cloudSnow, cloudDark, building, field
}

func fixture(_ scene: Scene, width: Int, height: Int) -> Data {
  let context = CGContext(
    data: nil, width: width, height: height, bitsPerComponent: 8,
    bytesPerRow: width * 4, space: CGColorSpaceCreateDeviceRGB(),
    bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
  context.scaleBy(x: Double(width), y: Double(height))
  context.setFillColor(red: 0.2, green: 0.47, blue: 0.8, alpha: 1)
  context.fill(CGRect(x: 0, y: 0, width: 1, height: 1))
  if scene == .blob {
    context.setFillColor(red: 1, green: 0.6, blue: 0.04, alpha: 1)
    context.fillEllipse(in: CGRect(x: 0.19, y: 0.6, width: 0.22, height: 0.24))
  }
  if [.cloudSnow, .cloudDark, .building, .field].contains(scene) {
    // 水平云带挡住自顶向下的第一条轮廓，验证补充检测及反例。
    context.setFillColor(red: 0.8, green: 0.9, blue: 1, alpha: 1)
    context.fill(CGRect(x: 0, y: 0.86, width: 1, height: 0.04))
  }
  if scene != .flat && scene != .blob {
    for i in 0..<width {
      let x = Double(i) / Double(width)
      let offset = abs(x - 0.37)
      let noise =
        scene == .roof || scene == .building ? 0 : 0.007 * sin(x * 136) + 0.004 * cos(x * 380)
      let edge = scene == .field ? 0.5 : max(0.2, 0.74 - offset * 1.1 + noise)
      let white = scene == .dark || scene == .cloudDark ? 0.17 : 0.98
      context.setFillColor(red: white, green: white, blue: white, alpha: 1)
      context.fill(CGRect(x: x, y: 0, width: 2 / Double(width), height: edge))
      if scene != .roof {
        context.setFillColor(red: 0.12, green: 0.17, blue: 0.24, alpha: 1)
        context.fill(
          CGRect(
            x: x, y: 0, width: 2 / Double(width),
            height: max(0, edge - 0.09 - 0.07 * sin(110 * x))))
      }
    }
  }
  let data = NSMutableData()
  let dest = CGImageDestinationCreateWithData(data, "public.jpeg" as CFString, 1, nil)!
  CGImageDestinationAddImage(dest, context.makeImage()!, nil)
  precondition(CGImageDestinationFinalize(dest))
  return data as Data
}

func framed(_ jpeg: Data) -> Data {
  var length = UInt32(jpeg.count).bigEndian
  var bytes = withUnsafeBytes(of: &length) { Data($0) }
  bytes.append(jpeg)
  return bytes
}

// 测试通过真实管道驱动 CLI，避免复用进程时串图或丢失帧边界。
func verifyProtocol(binary: String, quick: Bool) throws {
  let child = Process()
  let input = Pipe()
  let output = Pipe()
  child.executableURL = URL(fileURLWithPath: binary)
  child.arguments = quick ? ["--quick"] : []
  child.standardInput = input
  child.standardOutput = output
  try child.run()
  let writer = input.fileHandleForWriting
  try writer.write(contentsOf: framed(Data()))
  try writer.write(contentsOf: framed(Data([0xff, 0xd8, 0xff, 0xd9])))
  let scenes: [Scene] = [
    .snow, .dark, .flat, .roof, .blob, .flat, .cloudSnow, .cloudDark, .building, .field,
  ]
  for scene in scenes {
    let packet = framed(fixture(scene, width: 1440, height: 960))
    try writer.write(contentsOf: packet.prefix(2))
    try writer.write(contentsOf: packet.dropFirst(2))
  }
  try writer.write(contentsOf: framed(fixture(.snow, width: 960, height: 1600)))
  try writer.write(contentsOf: Data([0, 0, 0, 3, 1]))
  try writer.close()
  let data = output.fileHandleForReading.readDataToEndOfFile()
  child.waitUntilExit()
  precondition(child.terminationStatus == 0)
  let lines = data.split(separator: 10)
  precondition(lines.count == scenes.count + 4)
  let decoder = JSONDecoder()
  for i in [0, 1, lines.count - 1] {
    let message = try decoder.decode([String: String].self, from: lines[i])
    precondition(message["error"] == (i == lines.count - 1 ? "truncated" : "invalidJPEG"))
  }
  for (i, scene) in (scenes + [.snow]).enumerated() {
    let result = try decoder.decode(Analysis.self, from: lines[i + 2])
    precondition(result.width == (i == scenes.count ? 960 : 1440))
    precondition(result.height == (i == scenes.count ? 1600 : 960))
    precondition(result.points.count <= 24)
    for point in result.points {
      precondition([point.x, point.y, point.confidence].allSatisfy { (0...1).contains($0) })
      if let box = point.box {
        precondition(box.width > 0 && box.height > 0)
        precondition(box.x >= 0 && box.x + box.width <= 1.000001)
        precondition(box.y >= 0 && box.y + box.height <= 1.000001)
      }
    }
    let peak = result.points.first { $0.kind == "peak" }
    if scene == .snow || scene == .cloudSnow {
      precondition(scene != .cloudSnow || (peak?.confidence ?? 1) <= 0.72)
      precondition(abs((peak?.x ?? 0) - 0.37) < 0.025 && abs((peak?.y ?? 0) - 0.26) < 0.025)
    } else {
      precondition(peak == nil, "Unexpected peak for \(scene)")
    }
    if scene == .flat { precondition(result.points.isEmpty) }
    if scene == .blob {
      let saliency = result.points.first { $0.kind == "saliency" }
      precondition((saliency?.x ?? 1) < 0.46 && (saliency?.y ?? 1) < 0.46)
    }
  }
}

func verifyGeometry() {
  let face = CGRect(x: 0.1, y: 0.5, width: 0.4, height: 0.3)
  let eye = [
    CGPoint(x: 0.2, y: 0.5), CGPoint(x: 0.3, y: 0.6),
    CGPoint(x: 0.4, y: 0.5), CGPoint(x: 0.3, y: 0.4),
  ]
  let box = eyeBox(eye, in: face, size: CGSize(width: 800, height: 400))!
  let point = Candidate("eye", box: box, confidence: 0.8)
  precondition(abs(point.x - 0.22) < 0.00001 && abs(point.y - 0.35) < 0.00001)
  precondition(eyeBox(eye, in: face, size: CGSize(width: 40, height: 40)) == nil)
  precondition(Box(CGRect(x: 2, y: 1, width: 1, height: 1)) == nil)
}

@main
struct Tests {
  static func main() throws {
    if ["generate", "generate-ridges"].contains(CommandLine.arguments[1]) {
      let scenes: [Scene] =
        CommandLine.arguments[1] == "generate"
        ? [.snow, .dark, .blob, .flat, .roof] : [.snow, .cloudSnow, .cloudDark, .building, .field]
      let frames = scenes.map { framed(fixture($0, width: 1440, height: 960)) }
      for i in 0..<Int(CommandLine.arguments[2])! {
        try FileHandle.standardOutput.write(contentsOf: frames[i % frames.count])
      }
      return
    }
    verifyGeometry()
    try verifyProtocol(binary: CommandLine.arguments[1], quick: false)
    try verifyProtocol(binary: CommandLine.arguments[1], quick: true)
    print("Framing vision geometry and protocol checks passed (standard, quick)")
  }
}
