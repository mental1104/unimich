import CoreGraphics
import Foundation
#if canImport(ImmichAPI)
    import ImmichAPI
#endif

// 离线契约检查直接编译同一组纯 Swift 值类型，无需加载 OpenAPI 生成器。
typealias AssetCapture = ImmichCapture
typealias AssetCaptureRegion = ImmichCaptureRegion
typealias AssetHistogram = ImmichHistogram

/// 归一化到查看器正向画幅，以左上角为原点。点编号本身没有坐标。
nonisolated struct AssetCaptureTarget: Equatable, Sendable {
    let isSubject: Bool
    let center: CGPoint
    let size: CGSize
    let circular: Bool

    init?(region: AssetCaptureRegion, orientation: Int, displaySize: CGSize) {
        guard region.kind == "af_box" || region.kind == "subject",
              let width = region.referenceWidth, let height = region.referenceHeight,
              width > 0, height > 0,
              let cx = region.centerX, let cy = region.centerY,
              (0 ..< width).contains(cx), (0 ..< height).contains(cy)
        else { return nil }
        let transposed = orientation >= 5
        let reference = CGSize(width: transposed ? height : width, height: transposed ? width : height)
        guard Self.matches(reference, displaySize) else { return nil }

        let x = CGFloat(cx) / CGFloat(width)
        let y = CGFloat(cy) / CGFloat(height)
        switch orientation {
        case 1: center = CGPoint(x: x, y: y)
        case 2: center = CGPoint(x: 1 - x, y: y)
        case 3: center = CGPoint(x: 1 - x, y: 1 - y)
        case 4: center = CGPoint(x: x, y: 1 - y)
        case 5: center = CGPoint(x: y, y: x)
        case 6: center = CGPoint(x: 1 - y, y: x)
        case 7: center = CGPoint(x: 1 - y, y: 1 - x)
        case 8: center = CGPoint(x: y, y: 1 - x)
        default: return nil
        }

        isSubject = region.kind == "subject"
        if let w = region.width, let h = region.height,
           w > 0, h > 0, w <= width, h <= height, region.diameter == nil
        {
            circular = false
            size = CGSize(width: CGFloat(transposed ? h : w) / reference.width,
                          height: CGFloat(transposed ? w : h) / reference.height)
        } else if isSubject, region.width == nil, region.height == nil {
            circular = true
            if let diameter = region.diameter {
                guard diameter > 0, diameter <= min(width, height) else { return nil }
                size = CGSize(width: CGFloat(diameter) / reference.width, height: CGFloat(diameter) / reference.height)
            } else {
                // EXIF SubjectArea 可以只包含一个点，显示固定大小的点标记。
                size = .zero
            }
        } else {
            return nil
        }
    }

    /// 相机参考画幅和编码尺寸可能有几像素差异。比例明显变化时无法推断裁剪偏移。
    static func matches(_ a: CGSize, _ b: CGSize) -> Bool {
        guard a.width > 0, a.height > 0, b.width > 0, b.height > 0 else { return false }
        return abs((a.width / a.height) / (b.width / b.height) - 1) <= 0.01
    }
}

/// 详情界面只读取已校验的展示值。保留原始 Codable 类型，不改变离线缓存格式。
nonisolated struct CaptureReviewInfo {
    let capture: AssetCapture
    var compensationEv: Double? {
        capture.compensationEv
    }

    var meteringMode: String? {
        capture.meteringMode
    }

    var autoIso: Bool? {
        capture.autoIso
    }

    var stabilizationMode: String? {
        capture.stabilizationMode
    }

    var pictureProfile: String? {
        capture.pictureProfile
    }

    var focusMode: String? {
        capture.focusMode
    }

    var afAreaMode: String? {
        capture.afAreaMode
    }

    var focusAcquired: Bool? {
        capture.focusAcquired
    }

    var afStable: Bool? {
        capture.afStable
    }

    var afConfidence: Int? {
        capture.afConfidence
    }

    var focusDistanceM: Double? {
        capture.focusDistanceM
    }

    var focusNearM: Double? {
        capture.focusNearM
    }

    var focusFarM: Double? {
        capture.focusFarM
    }

    var hasRegions: Bool {
        capture.regions?.isEmpty == false
    }

    var hasSubject: Bool {
        capture.regions?.contains { $0.kind == "subject" } == true
    }

    var pointCodes: [String] {
        (capture.regions ?? []).filter { $0.kind == "af_point" }.compactMap(\.pointCode)
    }
}

nonisolated struct HistogramReviewInfo {
    let histogram: AssetHistogram
    var pixelSource: String {
        histogram.pixelSource
    }

    var colorSpace: String {
        histogram.colorSpace
    }

    var width: Int {
        histogram.width
    }

    var height: Int {
        histogram.height
    }

    var pixelCount: Int {
        histogram.pixelCount
    }

    var lumaBins: [Int] {
        histogram.lumaBins
    }

    var redBins: [Int] {
        histogram.redBins
    }

    var greenBins: [Int] {
        histogram.greenBins
    }

    var blueBins: [Int] {
        histogram.blueBins
    }
}

nonisolated extension AssetDetail {
    var reviewCapture: CaptureReviewInfo? {
        capture.map { CaptureReviewInfo(capture: $0) }
    }

    var reviewHistogram: HistogramReviewInfo? {
        histogram.map { HistogramReviewInfo(histogram: $0) }
    }

    var captureDisplaySize: CGSize {
        CGSize(width: width ?? 0, height: height ?? 0)
    }

    var captureRegion: AssetCaptureTarget? {
        guard !isEdited, let regions = capture?.regions,
              let captureOrientation, let orientation = Int(captureOrientation)
        else { return nil }
        var subject: AssetCaptureTarget?
        for region in regions {
            guard let target = AssetCaptureTarget(region: region, orientation: orientation, displaySize: captureDisplaySize)
            else { continue }
            if !target.isSubject {
                return target
            }
            if subject == nil {
                subject = target
            }
        }
        return subject
    }

    var canMarkLuma: Bool {
        guard !isEdited, let histogram, histogram.algorithmVersion == 1,
              ["preview", "embedded", "original"].contains(histogram.pixelSource),
              histogram.colorSpace == "srgb" || histogram.colorSpace == "p3"
        else { return false }
        return AssetCaptureTarget.matches(captureDisplaySize, CGSize(width: histogram.width, height: histogram.height))
    }
}

/// 只把当前照片需要的显示指令传给缩放层，不将直方图或图片保存在参考状态以外的视图里。
nonisolated struct AssetReviewOverlay: Equatable, Sendable {
    struct LumaMark: Equatable, Sendable {
        let range: ClosedRange<Int>
        let colorSpace: String
    }

    let assetID: String
    let displaySize: CGSize
    let target: AssetCaptureTarget?
    let showsRegion: Bool
    let zoomID: UUID?
    let mark: LumaMark?

    init(detail: AssetDetail, showsRegion: Bool, zoomID: UUID?, lumaRange: ClosedRange<Int>?) {
        assetID = detail.id
        displaySize = detail.captureDisplaySize
        target = detail.captureRegion
        self.showsRegion = showsRegion
        self.zoomID = target == nil ? nil : zoomID
        if let lumaRange, lumaRange.lowerBound >= 0, lumaRange.upperBound <= 255,
           detail.canMarkLuma, let histogram = detail.histogram
        {
            mark = LumaMark(range: lumaRange, colorSpace: histogram.colorSpace)
        } else {
            mark = nil
        }
    }
}
