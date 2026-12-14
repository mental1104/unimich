import CoreGraphics

// 仅用于提取构图候选。先找天际线，再看峰顶两侧的落差、雪色和山脊纹理。
struct Ridge {
  let w, h: Int
  private let pixels: [UInt8]

  init?(_ image: CGImage) {
    let scale = min(1, 280 / Double(max(image.width, image.height)))
    let width = Int((Double(image.width) * scale).rounded())
    let height = Int((Double(image.height) * scale).rounded())
    guard min(width, height) >= 8 else { return nil }
    var rgb = [UInt8](repeating: 0, count: width * height * 4)
    let drawn = rgb.withUnsafeMutableBytes { raw -> Bool in
      guard
        let context = CGContext(
          data: raw.baseAddress, width: width, height: height,
          bitsPerComponent: 8, bytesPerRow: width * 4,
          space: CGColorSpaceCreateDeviceRGB(),
          bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
      else { return false }
      context.interpolationQuality = .medium
      context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
      return true
    }
    guard drawn else { return nil }
    w = width
    h = height
    pixels = rgb
  }

  // 均匀墙面或纯色图片也可能产生热图，先排除缺少局部反差的输入。
  var hasContrast: Bool {
    for i in stride(from: 0, to: pixels.count, by: 4) {
      if difference(i, 0) > 28 { return true }
    }
    return false
  }

  private func difference(_ a: Int, _ b: Int) -> Int {
    max(
      abs(Int(pixels[a]) - Int(pixels[b])),
      abs(Int(pixels[a + 1]) - Int(pixels[b + 1])),
      abs(Int(pixels[a + 2]) - Int(pixels[b + 2])))
  }

  private func boundary(_ x: Int) -> Int? {
    let step = 4 * w
    let start = x * 4
    let r = Int(pixels[start])
    let g = Int(pixels[start + 1])
    let b = Int(pixels[start + 2])
    // 只接受蓝天、浅色或低饱和的天空，树冠、室内边缘和暗角不补线。
    guard
      (b > 70 && b >= r + 12 && b >= g) || (min(r, g, b) >= 100 && max(r, g, b) - min(r, g, b) < 65)
    else { return nil }
    for y in 2..<(h * 3 / 4) {
      let p = start + y * step
      if difference(p, p - step) >= 20 && difference(p + step, p - step * 2) >= 32 {
        return y >= max(3, h / 24) ? y : nil
      }
    }
    return nil
  }

  func snowPeak() -> Candidate? {
    guard min(w, h) >= 72 else { return nil }
    let line = (0..<w).map(boundary)
    let span = max(10, min(w / 7, h / 5))
    let maxStep = max(4, Int((3.5 * Double(h) / Double(w)).rounded(.up)))
    var best: Candidate?
    for x in span..<(w - span) {
      guard let y = line[x], let left = line[x - span], let right = line[x + span],
        min(left, right) - y >= max(5, h / 25)
      else { continue }
      var steps = 0
      var valid = 0
      var snow = 0
      var rock = 0
      var texture = 0
      var previous = y
      for col in (x - span)...(x + span) {
        guard let edge = line[col] else { continue }
        if edge < y {
          valid = 0
          break
        }
        if col > x - span && abs(edge - previous) > maxStep { steps += 1 }
        previous = edge
        valid += 1
        for row in (edge + 1)...(edge + h / 10) {
          let p = (row * w + col) * 4
          let r = Int(pixels[p])
          let g = Int(pixels[p + 1])
          let b = Int(pixels[p + 2])
          if min(r, g, b) > 145 && max(r, g, b) - min(r, g, b) < 64 { snow += 1 }
          if max(r, g, b) < 145 { rock += 1 }
          if difference(p, p + 4) > 22 { texture += 1 }
        }
      }
      let area = valid * (h / 10)
      guard valid * 10 >= 8 * (2 * span + 1), steps <= max(1, span / 14),
        snow * 5 >= area, rock * 20 >= area, texture * 32 >= area
      else { continue }
      let relief = Double(min(left, right) - y) / Double(h)
      let confidence = 0.5 + min(0.25, relief * 2) + min(0.15, Double(snow) / Double(area) * 0.25)
      if confidence > (best?.confidence ?? 0) {
        best = Candidate(
          "peak", x: (Double(x) + 0.5) / Double(w),
          y: (Double(y) + 0.5) / Double(h), confidence: confidence)
      }
    }
    return best ?? secondaryPeak()
  }

  // 天空有薄云时，顶部第一条边界往往是云边。只保留上方平缓、下方有雪色和纹理的过渡。
  private func skyline(_ x: Int) -> Int? {
    let step = w * 4
    let depth = max(7, h / 9)
    for y in max(7, h / 25)..<(h * 3 / 4) {
      let p = (y * w + x) * 4
      let sky = p - 3 * step
      guard difference(sky, p + step) >= 20,
        difference(sky, sky - 3 * step) < 18,
        difference(sky, sky + 4) < 20
      else { continue }
      let r = Int(pixels[sky])
      let g = Int(pixels[sky + 1])
      let b = Int(pixels[sky + 2])
      guard
        (b > 70 && b >= r && b >= g - 8) || (min(r, g, b) > 110 && max(r, g, b) - min(r, g, b) < 74)
      else { continue }
      var snow = 0
      var texture = 0
      for row in 1...depth {
        let q = p + row * step
        let red = Int(pixels[q])
        let green = Int(pixels[q + 1])
        let blue = Int(pixels[q + 2])
        if min(red, green, blue) > 145 && max(red, green, blue) - min(red, green, blue) < 65 {
          snow += 1
        }
        // 横向纹理排除仅在上下缘有对比度的水平云带。
        if difference(q, q + 4) > 12 { texture += 1 }
      }
      let slopedEdge = x >= 3 && x + 3 < w && difference(p + step - 12, p + step + 12) > 35
      if snow * 5 >= depth && (texture >= 2 || slopedEdge) { return y }
    }
    return nil
  }

  private func secondaryPeak() -> Candidate? {
    let raw = (0..<(w - 1)).map(skyline)
    // 邻近列可抵消碎云、雪槽产生的孤立尖点，缺测较多时不补线。
    let line: [Int?] = (0..<w).map { x in
      let neighbors = raw[max(0, x - 3)...min(w - 2, x + 3)].compactMap { $0 }.sorted()
      return neighbors.count >= 3 ? neighbors[neighbors.count / 2] : nil
    }
    var best: Candidate?
    for span in [max(10, w / 10), w / 5] {
      for x in span..<(w - span) {
        guard let y = line[x], let l = line[x - span], let r = line[x + span],
          min(l, r) - y >= max(5, h / 26)
        else { continue }
        var valid = 0
        var rough = 0
        var jumps = 0
        var previous = y
        var snow = 0
        var dark = 0
        for col in (x - span)...(x + span) {
          guard let edge = line[col] else { continue }
          if edge < y - 1 {
            valid = 0
            break
          }
          if valid > 0 && abs(edge - previous) > max(4, h / 35) { jumps += 1 }
          previous = edge
          valid += 1
          // 单独检查两侧的局部曲率，忽略顶点自身的折角，防止屋脊因像素取整误中。
          if abs(col - x) > 8, abs(col - x) + 4 <= span,
            let a = line[col - 4], let b = line[col + 4], abs(a + b - 2 * edge) >= 2
          {
            rough += 1
          }
          for row in 1...(h / 9) {
            let p = ((edge + row) * w + col) * 4
            let lo = min(pixels[p], pixels[p + 1], pixels[p + 2])
            let hi = max(pixels[p], pixels[p + 1], pixels[p + 2])
            if lo > 155 && hi - lo < 62 { snow += 1 }
            if hi < 150 { dark += 1 }
          }
        }
        // 平台、陡直台阶、过于笔直的屋面、单一雪色云团都不作补充候选。
        let count = valid * (h / 9)
        guard valid * 10 >= 7 * (2 * span + 1), jumps <= max(1, span / 12),
          rough >= max(3, valid / 10), snow * 5 >= count, dark * 32 >= count,
          let leftMid = line[x - span / 2], let rightMid = line[x + span / 2],
          min(leftMid, rightMid) - y >= max(2, h / 70),
          leftMid < l - 1, rightMid < r - 1
        else { continue }
        let relief = Double(min(l, r) - y) / Double(h)
        let score = min(0.72, 0.46 + 1.3 * relief + Double(snow) / Double(count) * 0.12)
        if score > best?.confidence ?? 0 {
          best = Candidate(
            "peak", x: (Double(x) + 0.5) / Double(w), y: (Double(y) + 0.5) / Double(h),
            confidence: score)
        }
      }
    }
    return best
  }
}
