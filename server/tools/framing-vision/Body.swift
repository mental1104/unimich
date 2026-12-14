import CoreGraphics
import CoreVideo
import Vision

// 掩码行首即画面顶部，按像素覆盖权重求重心。只统计最大的四邻域连通块。
func silhouette(_ pixels: UnsafeBufferPointer<UInt8>, w: Int, h: Int, stride: Int) -> Candidate? {
  guard w >= 8, h >= 8, stride >= w, pixels.count >= stride * h else { return nil }
  var visited = [Bool](repeating: false, count: w * h)
  var queue = [Int]()
  var dominant = [Int]()
  var foreground = 0
  var possible = 0
  func enqueue(_ i: Int) {
    if !visited[i] && pixels[(i / w) * stride + i % w] >= 128 {
      visited[i] = true
      queue.append(i)
    }
  }
  for y in 0..<h {
    for x in 0..<w {
      let value = pixels[y * stride + x]
      if value >= 64 { possible += 1 }
      guard value >= 128 else { continue }
      foreground += 1
      let first = y * w + x
      guard !visited[first] else { continue }
      queue.removeAll(keepingCapacity: true)
      enqueue(first)
      var index = 0
      while index < queue.count {
        let i = queue[index]
        index += 1
        if i % w > 0 { enqueue(i - 1) }
        if i % w < w - 1 { enqueue(i + 1) }
        if i >= w { enqueue(i - w) }
        if i < w * (h - 1) { enqueue(i + w) }
      }
      if queue.count > dominant.count { swap(&dominant, &queue) }
    }
  }
  let n = dominant.count
  let area = Double(n) / Double(w * h)
  guard n >= 32, (0.007...0.82).contains(area),
    n * 10 >= foreground * 9, n * 3 >= possible * 2
  else { return nil }
  var left = w
  var top = h
  var right = 0
  var bottom = 0
  var mass = 0.0
  var sx = 0.0
  var sy = 0.0
  for i in dominant {
    let x = i % w
    let y = i / w
    let weight = Double(pixels[y * stride + x]) / 255
    left = min(left, x)
    top = min(top, y)
    right = max(right, x + 1)
    bottom = max(bottom, y + 1)
    mass += weight
    sx += weight * (Double(x) + 0.5)
    sy += weight * (Double(y) + 0.5)
  }
  // 主块平均掩码强度 × 掩码阈值稳定性，刻画当前轮廓可靠性，非身份概率。
  let quality = mass / Double(possible)
  guard quality >= 0.6, n * 6 >= (right - left) * (bottom - top),
    bottom - top >= max(6, h / 12), right - left >= max(3, w / 30),
    let box = Box(
      CGRect(
        x: Double(left) / Double(w), y: Double(h - bottom) / Double(h),
        width: Double(right - left) / Double(w), height: Double(bottom - top) / Double(h)))
  else { return nil }
  return Candidate(
    "silhouette", x: sx / mass / Double(w), y: sy / mass / Double(h), confidence: quality, box: box)
}

private func outline(_ mask: CVPixelBuffer) -> Candidate? {
  guard CVPixelBufferGetPixelFormatType(mask) == kCVPixelFormatType_OneComponent8,
    CVPixelBufferLockBaseAddress(mask, .readOnly) == kCVReturnSuccess
  else { return nil }
  defer { CVPixelBufferUnlockBaseAddress(mask, .readOnly) }
  guard let bytes = CVPixelBufferGetBaseAddress(mask)?.assumingMemoryBound(to: UInt8.self) else {
    return nil
  }
  let stride = CVPixelBufferGetBytesPerRow(mask)
  let h = CVPixelBufferGetHeight(mask)
  return silhouette(
    UnsafeBufferPointer(start: bytes, count: stride * h), w: CVPixelBufferGetWidth(mask), h: h,
    stride: stride)
}

func jointCenter(_ kind: String, left: CGPoint, right: CGPoint, confidence: Double) -> Candidate? {
  guard confidence >= 0.5, [left.x, left.y, right.x, right.y].allSatisfy({ (0...1).contains($0) })
  else { return nil }
  // 姿态关键点使用 Vision 左下角原点，与掩码不同。
  return Candidate(
    kind, x: (left.x + right.x) / 2, y: 1 - (left.y + right.y) / 2, confidence: confidence)
}

func bodyPoints(_ image: CGImage, maskOnly: Bool) throws -> [Candidate] {
  // 分割请求可能跨帧平滑，每张独立照片使用自己的请求。
  let segment = VNGeneratePersonSegmentationRequest()
  segment.qualityLevel = .fast
  segment.outputPixelFormat = kCVPixelFormatType_OneComponent8
  let pose = VNDetectHumanBodyPoseRequest()
  let handler = VNImageRequestHandler(cgImage: image, orientation: .up, options: [:])
  try handler.perform(maskOnly ? [segment] : [segment, pose])
  guard (pose.results?.count ?? 0) <= 1 else { return [] }
  var points = [Candidate]()
  if let mask = segment.results?.first?.pixelBuffer, let point = outline(mask) {
    points.append(point)
  }
  guard let skeleton = pose.results?.first else { return points }
  typealias Joint = VNHumanBodyPoseObservation.JointName
  let pairs: [(String, Joint, Joint)] = [
    ("shoulders", .leftShoulder, .rightShoulder), ("hips", .leftHip, .rightHip),
    ("knees", .leftKnee, .rightKnee), ("ankles", .leftAnkle, .rightAnkle),
  ]
  for (kind, l, r) in pairs {
    guard let a = try? skeleton.recognizedPoint(l), let b = try? skeleton.recognizedPoint(r),
      let center = jointCenter(
        kind, left: a.location, right: b.location,
        confidence: Double(min(a.confidence, b.confidence)))
    else { continue }
    points.append(center)
  }
  return points
}
