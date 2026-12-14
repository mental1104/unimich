import CoreGraphics
import CoreVideo
import Foundation
import ImageIO
import Vision

enum Problem: String, Error {
  case truncated, oversized, invalidJPEG, failure
}

struct Analysis: Codable {
  let width: Int
  let height: Int
  let points: [Candidate]
}

struct Box: Codable {
  let x, y, width, height: Double

  // Vision 以左下角为原点，预览和 Web 画布以左上角为原点。
  init?(_ rect: CGRect) {
    let clipped = rect.intersection(CGRect(x: 0, y: 0, width: 1, height: 1))
    guard !clipped.isEmpty else { return nil }
    x = clipped.minX
    y = 1 - clipped.maxY
    width = clipped.width
    height = clipped.height
  }
}

struct Candidate: Codable {
  let kind: String
  let x, y, confidence: Double
  let box: Box?

  init(_ kind: String, x: Double, y: Double, confidence: Double, box: Box? = nil) {
    self.kind = kind
    self.x = x
    self.y = y
    self.confidence = min(1, max(0, confidence))
    self.box = box
  }

  init(_ kind: String, box: Box, confidence: Double) {
    self.init(
      kind, x: box.x + box.width / 2, y: box.y + box.height / 2,
      confidence: confidence, box: box)
  }
}

func eyeBox(_ points: [CGPoint], in face: CGRect, size: CGSize) -> Box? {
  guard points.count >= 4 else { return nil }
  var bound = CGRect.null
  for point in points {
    let x = face.minX + point.x * face.width
    let y = face.minY + point.y * face.height
    guard (0...1).contains(x), (0...1).contains(y) else { return nil }
    bound = bound.union(CGRect(x: x, y: y, width: 0, height: 0))
  }
  guard bound.width * size.width >= 5, bound.height * size.height >= 1,
    bound.width < 0.55 * face.width, bound.height < 0.45 * face.height
  else { return nil }
  return Box(bound)
}

private func portraitPoints(
  _ faces: [VNFaceObservation], _ people: [VNHumanObservation], size: CGSize
) -> [Candidate] {
  var result = [Candidate]()
  func area(_ obj: VNDetectedObjectObservation) -> CGFloat {
    obj.boundingBox.width * obj.boundingBox.height
  }
  for face in faces.sorted(by: { area($0) > area($1) }) where face.confidence >= 0.55 {
    guard let box = Box(face.boundingBox),
      min(box.width * size.width, box.height * size.height) >= 16
    else { continue }
    result.append(Candidate("face", box: box, confidence: Double(face.confidence)))
    guard let landmarks = face.landmarks, landmarks.confidence >= 0.5 else { continue }
    for region in [landmarks.leftEye, landmarks.rightEye] {
      guard let points = region?.normalizedPoints,
        let eye = eyeBox(points, in: face.boundingBox, size: size)
      else { continue }
      result.append(
        Candidate("eye", box: eye, confidence: Double(min(face.confidence, landmarks.confidence))))
    }
  }
  for person in people.sorted(by: { area($0) > area($1) }) where person.confidence >= 0.6 {
    guard let box = Box(person.boundingBox) else { continue }
    result.append(Candidate("person", box: box, confidence: Double(person.confidence)))
  }
  return result
}

// 只在 Vision 找出的显著区域内计算高响应像素的重心，避免多个热点间的空白被误标。
private func attentionPoint(_ heat: VNSaliencyImageObservation) -> Candidate? {
  let buffer = heat.pixelBuffer
  guard CVPixelBufferGetPixelFormatType(buffer) == kCVPixelFormatType_OneComponent32Float,
    CVPixelBufferLockBaseAddress(buffer, .readOnly) == kCVReturnSuccess
  else { return nil }
  defer { CVPixelBufferUnlockBaseAddress(buffer, .readOnly) }
  guard let data = CVPixelBufferGetBaseAddress(buffer)?.assumingMemoryBound(to: Float.self) else {
    return nil
  }
  let w = CVPixelBufferGetWidth(buffer)
  let h = CVPixelBufferGetHeight(buffer)
  let stride = CVPixelBufferGetBytesPerRow(buffer) / MemoryLayout<Float>.stride
  var best: Candidate?
  var bestMass = 0.0
  for region in heat.salientObjects ?? [] {
    guard let box = Box(region.boundingBox), box.width * box.height < 0.8 else { continue }
    let xr = Int(box.x * Double(w))..<min(w, Int(ceil((box.x + box.width) * Double(w))))
    let yr = Int(box.y * Double(h))..<min(h, Int(ceil((box.y + box.height) * Double(h))))
    var sum = 0.0
    var sx = 0.0
    var sy = 0.0
    var peak = 0.0
    for y in yr {
      for x in xr {
        let score = Double(data[y * stride + x])
        guard score.isFinite, score > 0.15 else { continue }
        let weight = score * score
        sum += weight
        sx += (Double(x) + 0.5) * weight
        sy += (Double(y) + 0.5) * weight
        peak = max(peak, score)
      }
    }
    guard peak >= 0.4, sum > max(0.5, bestMass) else { continue }
    bestMass = sum
    best = Candidate(
      "saliency", x: sx / sum / Double(w), y: sy / sum / Double(h),
      confidence: min(0.85, peak), box: box)
  }
  return best
}

final class Analyzer {
  private let faces = VNDetectFaceLandmarksRequest()
  private let people = VNDetectHumanRectanglesRequest()
  private let attention = VNGenerateAttentionBasedSaliencyImageRequest()

  private let quick: Bool

  init(quick: Bool) {
    self.quick = quick
    people.upperBodyOnly = false
  }

  func analyze(
    _ data: Data, peaksOnly: Bool = false, bodyOnly: Bool = false, maskOnly: Bool = false
  ) throws -> Analysis {
    guard data.starts(with: [0xff, 0xd8]),
      let source = CGImageSourceCreateWithData(data as CFData, nil),
      CGImageSourceGetStatus(source) == .statusComplete,
      let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
      let w = props[kCGImagePropertyPixelWidth] as? Int,
      let h = props[kCGImagePropertyPixelHeight] as? Int,
      w > 0, h > 0
    else { throw Problem.invalidJPEG }
    guard max(w, h) <= 32768, w * h <= 120_000_000 else { throw Problem.oversized }
    // 调用端已经转正。禁用内嵌缩略图，避免读取旧裁切或再次应用方向。
    let options: [CFString: Any] = [
      kCGImageSourceCreateThumbnailFromImageAlways: true,
      kCGImageSourceCreateThumbnailWithTransform: false,
      kCGImageSourceThumbnailMaxPixelSize: bodyOnly ? 512 : (quick ? 768 : 1536),
      kCGImageSourceShouldCacheImmediately: true,
    ]
    guard let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary),
      CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete
    else { throw Problem.invalidJPEG }
    var points = [Candidate]()
    if bodyOnly {
      if min(image.width, image.height) >= 64 { points = try bodyPoints(image, maskOnly: maskOnly) }
      return Analysis(width: w, height: h, points: points)
    }
    if min(image.width, image.height) >= 48, let ridge = Ridge(image), ridge.hasContrast {
      if peaksOnly {
        if let peak = ridge.snowPeak() { points.append(peak) }
        return Analysis(width: w, height: h, points: points)
      }
      let handler = VNImageRequestHandler(cgImage: image, orientation: .up, options: [:])
      try handler.perform(quick ? [faces, attention] : [faces, people, attention])
      if let region = attention.results?.first, let point = attentionPoint(region) {
        points.append(point)
      }
      if let peak = ridge.snowPeak() { points.append(peak) }
      let portraits = portraitPoints(
        faces.results ?? [], quick ? [] : people.results ?? [],
        size: CGSize(width: image.width, height: image.height))
      points.append(contentsOf: portraits.prefix(24 - points.count))
    }
    return Analysis(width: w, height: h, points: points)
  }
}
