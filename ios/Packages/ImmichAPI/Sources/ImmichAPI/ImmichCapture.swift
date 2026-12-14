/// 详情返回的每一类扩展独立解码。旧服务器、缺权限、格式有误均不影响基础 EXIF。
struct ImmichAnalysisField<Value: Codable & Hashable & Sendable>: Codable, Hashable, Sendable {
    let value: Value?

    init(from decoder: Decoder) throws {
        value = try? Value(from: decoder)
    }

    func encode(to encoder: Encoder) throws {
        try value.encode(to: encoder)
    }
}

typealias ImmichCaptureField = ImmichAnalysisField<ImmichCapture>
typealias ImmichHistogramField = ImmichAnalysisField<ImmichHistogram>

public struct ImmichCapture: Codable, Hashable, Sendable {
    public let wbMode: String?
    public let wbVariant: String?
    public let temperatureK: Int?
    public let wbShiftLayout: String?
    public let wbShift1: Double?
    public let wbShift2: Double?
    public let wbFineTuneRaw: String?
    public let wbSource: String?
    public let compensationEv: Double?
    public let compensationSource: String?
    public let meteringMode: String?
    public let autoIso: Bool?
    public let stabilizationMode: String?
    public let pictureProfile: String?
    public let focusMode: String?
    public let afAreaMode: String?
    public let focusAcquired: Bool?
    public let focusResultSource: String?
    public let afStable: Bool?
    public let afStableSource: String?
    public let afConfidence: Int?
    public let focusDistanceM: Double?
    public let focusNearM: Double?
    public let focusFarM: Double?
    public let regions: [ImmichCaptureRegion]?
}

public struct ImmichCaptureRegion: Codable, Hashable, Sendable {
    public let kind: String
    public let ordinal: Int?
    public let source: String?
    public let pointCode: String?
    public let referenceWidth: Int?
    public let referenceHeight: Int?
    public let centerX: Int?
    public let centerY: Int?
    public let width: Int?
    public let height: Int?
    public let diameter: Int?
}

public struct ImmichHistogram: Codable, Hashable, Sendable {
    public let pixelSource: String
    public let colorSpace: String
    public let algorithmVersion: Int
    public let width: Int
    public let height: Int
    public let pixelCount: Int
    public let lumaBins: [Int]
    public let redBins: [Int]
    public let greenBins: [Int]
    public let blueBins: [Int]
    public let luma0Ratio: Double?
    public let luma255Ratio: Double?

    /// 复用生产端的通道总数和尺寸约束，禁止对不完整数组做色阶索引。
    public var isValid: Bool {
        let positive = 1 ... Int(Int32.max)
        guard positive.contains(width), positive.contains(height),
              positive.contains(pixelCount), pixelCount <= width * height,
              algorithmVersion > 0 else { return false }
        return [lumaBins, redBins, greenBins, blueBins].allSatisfy { bins in
            bins.count == 256 && bins.allSatisfy { (0 ... pixelCount).contains($0) } &&
                bins.reduce(0, +) == pixelCount
        }
    }
}
