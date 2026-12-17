import SwiftUI

/// 仅在本次详情会话保留偏好和参考照片。翻页时选择身份可能先于 onChange 更新，
/// 新照片在第一帧也不能沿用上一张的放大位置和亮度范围。
struct AssetReviewSession {
    enum Pane: String {
        case parameters, focus, histogram
    }

    var pane: Pane = .parameters
    var reference: AssetDetail?
    var showsFocus = true
    var showsSubject = false
    var showsMore = false
    var rgb = false
    var selectionID: String?
    var zoomID: UUID?
    var band: ClosedRange<Int>?
    var showsCodes = false

    mutating func clearSelection() {
        selectionID = nil
        zoomID = nil
        band = nil
        showsCodes = false
    }

    mutating func select(_ pane: Pane) {
        guard self.pane != pane else { return }
        clearSelection()
        self.pane = pane
    }

    func overlay(for detail: AssetDetail, source: AssetViewerRenderedImageSource?) -> AssetReviewOverlay? {
        let region = detail.captureRegion
        let active = selectionID == detail.id
        let range = active && pane == .histogram && !rgb && source?.supportsLumaMark == true && detail.canMarkLuma ? band : nil
        guard region != nil || range != nil else { return nil }
        return AssetReviewOverlay(
            detail: detail,
            showsRegion: region?.isSubject == true ? showsSubject : showsFocus,
            zoomID: active && pane == .focus ? zoomID : nil,
            lumaRange: range
        )
    }
}

struct AssetViewerCaptureReview: View {
    @Binding var session: AssetReviewSession
    let detail: AssetDetail
    let camera: String?
    let lens: String?
    let source: AssetViewerRenderedImageSource?
    let isServerImage: Bool
    let fullResolutionState: AssetViewerFullResolutionState?
    let loadFullResolution: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize

    private var hasFocus: Bool {
        guard let capture = detail.reviewCapture else { return false }
        return capture.focusMode != nil || capture.afAreaMode != nil || capture.focusAcquired != nil
            || capture.afStable != nil || capture.afConfidence != nil || capture.focusDistanceM != nil
            || capture.focusNearM != nil || capture.focusFarM != nil || capture.hasRegions
    }

    private var isSubject: Bool {
        detail.captureRegion?.isSubject ?? (detail.reviewCapture?.hasSubject == true)
    }

    private var hasParameters: Bool {
        detail.iso != nil || detail.aperture != nil || detail.focalLength != nil
            || detail.exposureTime != nil || detail.reviewCapture?.compensationEv != nil || detail.whiteBalance != nil
    }

    private var pane: AssetReviewSession.Pane {
        switch session.pane {
        case .focus where hasFocus: .focus
        case .histogram where detail.reviewHistogram != nil: .histogram
        default: .parameters
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                if hasFocus || detail.reviewHistogram != nil {
                    HStack(spacing: 2) {
                        tab(.parameters, "Shooting")
                        if hasFocus {
                            tab(.focus, isSubject ? "Subject area" : "Focus")
                        }
                        if detail.reviewHistogram != nil {
                            tab(.histogram, "Histogram")
                        }
                    }
                    .padding(3)
                    .background(Color.primary.opacity(0.055), in: .capsule)
                } else {
                    equipment
                    Spacer(minLength: 0)
                }

                if hasParameters || session.reference != nil {
                    pin
                }
            }
            switch pane {
            case .parameters:
                parameters
            case .focus:
                if let capture = detail.reviewCapture {
                    focus(capture)
                }
            case .histogram:
                if let histogram = detail.reviewHistogram {
                    AssetReviewHistogram(
                        session: $session, assetID: detail.id, histogram: histogram,
                        allowsMarking: isServerImage && source?.supportsLumaMark == true && detail.canMarkLuma
                    )
                }
            }
        }
        .padding(12)
        .font(.subheadline)
    }

    private func tab(_ section: AssetReviewSession.Pane, _ title: String) -> some View {
        let selected = pane == section
        return Button {
            session.select(section)
        } label: {
            Text(L10n.string(title))
                .font(.subheadline.weight(selected ? .semibold : .regular))
                .foregroundStyle(selected ? Color.primary : .secondary)
                .minimumScaleFactor(0.8)
                .frame(maxWidth: .infinity, minHeight: 36)
                .background(selected ? Color(uiColor: .systemBackground) : .clear, in: .capsule)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("asset-review-\(section.rawValue)")
    }

    private var pin: some View {
        let pinned = session.reference != nil
        return Button {
            session.reference = pinned ? nil : detail
            if !pinned {
                session.select(.parameters)
            }
        } label: {
            Image(systemName: pinned ? "pin.fill" : "pin")
                .font(.body)
                .frame(width: 44, height: 44)
                .background(pinned ? Color.accentColor.opacity(0.12) : .clear, in: .circle)
                .contentShape(.circle)
        }
        .accessibilityLabel(L10n.string(pinned ? "Unpin reference" : "Set as reference"))
        .accessibilityIdentifier("asset-review-pin")
    }

    @ViewBuilder private var equipment: some View {
        if camera != nil || lens != nil {
            HStack(spacing: 10) {
                Image(systemName: "camera.fill")
                    .foregroundStyle(.secondary)
                    .frame(width: 36, height: 36)
                    .background(Color(uiColor: .systemBackground), in: .circle)
                VStack(alignment: .leading, spacing: 3) {
                    if let camera {
                        Text(camera).font(.subheadline.bold())
                            .accessibilityIdentifier("asset-viewer-camera")
                    }
                    if let lens {
                        Text(lens).font(.caption).foregroundStyle(.secondary)
                            .accessibilityIdentifier("asset-viewer-lens")
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private var parameters: some View {
        let current = facts(for: detail)
        let comparing: [String: String]? = session.reference.flatMap { $0.id == detail.id ? nil : facts(for: $0) }
        let extras = extraFacts
        return VStack(spacing: 10) {
            if hasFocus || detail.reviewHistogram != nil { equipment }

            if let reference = session.reference {
                Label {
                    if comparing == nil {
                        Text("Swipe the photo to compare")
                    } else {
                        Text(L10n.text("Reference below · \(reference.originalFileName)"))
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                } icon: {
                    Image(systemName: "pin.fill")
                }
                .foregroundStyle(.tint)
                .font(.caption.weight(.medium))
                .accessibilityIdentifier("asset-review-reference")
            }

            parameterRow(["ISO", "Focal", "Aperture", "Shutter"], current: current, comparing: comparing)
            parameterRow(["Exposure comp.", "White Balance Mode", "Color Temperature", "WB Fine-tune"],
                         current: current, comparing: comparing)
                .accessibilityIdentifier("asset-viewer-white-balance")

            if !extras.isEmpty {
                Divider()
                DisclosureGroup(isExpanded: $session.showsMore) {
                    VStack(spacing: 8) {
                        ForEach(extras.indices, id: \.self) { index in
                            LabeledContent {
                                Text(extras[index].1).multilineTextAlignment(.trailing)
                            } label: {
                                Text(L10n.string(extras[index].0)).foregroundStyle(.secondary)
                            }
                        }
                    }
                    .font(.footnote.monospacedDigit())
                    .padding(.top, 6)
                } label: {
                    Text("More shooting details").font(.footnote.weight(.medium))
                }
                .accessibilityIdentifier("asset-review-more")
            }
        }
        .frame(maxWidth: .infinity)
    }

    private func facts(for asset: AssetDetail) -> [String: String] {
        var facts = AssetViewerInfoView.exposureFacts(for: asset)
        if let value = asset.reviewCapture?.compensationEv, value.isFinite {
            let ev = value.formatted(.number.precision(.fractionLength(0 ... 2)).sign(strategy: .always(includingZero: false)))
            facts.append((L10n.string("Exposure comp."), "\(ev) EV"))
        }
        if let balance = asset.whiteBalance {
            facts += AssetViewerInfoView.whiteBalanceFacts(balance)
        }
        return Dictionary(facts, uniquingKeysWith: { first, _ in first })
    }

    @ViewBuilder
    private func parameterRow(_ keys: [String], current: [String: String], comparing: [String: String]?) -> some View {
        let titles = keys.map { L10n.string($0) }.filter { current[$0] != nil || comparing?[$0] != nil }
        if !titles.isEmpty {
            Divider()
            let count = typeSize.isAccessibilitySize ? 1 : titles.count
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 4, alignment: .top), count: count), spacing: 8) {
                ForEach(titles, id: \.self) { title in
                    let changed = comparing != nil && current[title] != comparing?[title]
                    VStack(spacing: 4) {
                        Text(title)
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                        Text(current[title] ?? "—")
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(changed ? Color.accentColor : .primary)
                        if let comparing {
                            Text(changed ? comparing[title] ?? "—" : L10n.string("Same value"))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .minimumScaleFactor(0.82)
                    .multilineTextAlignment(.center)
                    .monospacedDigit()
                    .accessibilityElement(children: .combine)
                }
            }
        }
    }

    private var extraFacts: [(String, String)] {
        var values: [(String, String)] = []
        if let capture = detail.reviewCapture {
            if let meter = capture.meteringMode {
                values.append(("Metering mode", Self.label(meter)))
            }
            if let auto = capture.autoIso {
                values.append(("Auto ISO", L10n.string(auto ? "On" : "Off")))
            }
            if let stabilization = capture.stabilizationMode {
                values.append(("Stabilization", Self.label(stabilization)))
            }
            if let profile = capture.pictureProfile {
                values.append(("Picture profile", Self.label(profile)))
            }
        }
        if let histogram = detail.reviewHistogram {
            values.append(("Histogram source", AssetReviewHistogram.sourceName(histogram)))
            values.append(("Sample size", "\(histogram.width) × \(histogram.height) px"))
        }
        return values
    }

    private func focus(_ capture: CaptureReviewInfo) -> some View {
        let codes = capture.pointCodes
        let zoomed = session.selectionID == detail.id && session.zoomID != nil
        let summary = focusSummary(capture)
        return VStack(alignment: .leading, spacing: 10) {
            if !summary.isEmpty {
                Text(summary).font(.subheadline.weight(.semibold)).monospacedDigit()
            }
            if let acquired = capture.focusAcquired {
                Label(L10n.string(acquired ? "Camera reported focus" : "Camera reported no focus"),
                      systemImage: acquired ? "checkmark.circle" : "exclamationmark.circle")
                    .foregroundStyle(acquired ? Color.secondary : .orange)
            }
            if let stable = capture.afStable {
                Label(L10n.string(stable ? "Autofocus stable" : "Autofocus unstable"), systemImage: "scope")
                    .foregroundStyle(.secondary)
            }
            if let confidence = capture.afConfidence {
                LabeledContent("AF confidence", value: String(confidence)).foregroundStyle(.secondary)
            }
            if detail.captureRegion != nil {
                Divider()
                Toggle(isOn: isSubject ? $session.showsSubject : $session.showsFocus) {
                    Label(L10n.string(isSubject ? "Show subject area" : "Show focus frame"),
                          systemImage: isSubject ? "rectangle.dashed" : "viewfinder")
                }
                .accessibilityIdentifier("asset-review-overlay")
                HStack(spacing: 8) {
                    Button {
                        session.selectionID = detail.id
                        session.zoomID = zoomed ? nil : UUID()
                    } label: {
                        Label(L10n.string(zoomed ? "Fit to screen" : isSubject ? "Zoom to subject" : "Zoom to focus"),
                              systemImage: zoomed ? "arrow.down.right.and.arrow.up.left" : "plus.magnifyingglass")
                            .frame(maxWidth: .infinity, minHeight: 30)
                    }
                    .buttonStyle(.borderedProminent)
                    .accessibilityIdentifier("asset-review-zoom")
                    if let fullResolutionState, fullResolutionState != .loaded {
                        Button(action: loadFullResolution) {
                            if fullResolutionState == .loading {
                                ProgressView().controlSize(.small).frame(maxWidth: .infinity, minHeight: 30)
                            } else {
                                Text("Load Original")
                                    .frame(maxWidth: .infinity, minHeight: 30)
                            }
                        }
                        .buttonStyle(.bordered)
                        .disabled(fullResolutionState == .loading)
                        .accessibilityIdentifier("asset-review-original")
                    }
                }
                .font(.footnote.weight(.medium))
                if case let .failed(message)? = fullResolutionState {
                    Text(L10n.string(message)).font(.caption).foregroundStyle(.red)
                }
                if let source {
                    Text(L10n.string(source.title))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .center)
                }
            } else if capture.hasRegions, codes.isEmpty {
                Text("The recorded position cannot be mapped to this image.")
                    .font(.caption).foregroundStyle(.secondary)
            }
            if !codes.isEmpty {
                Divider()
                DisclosureGroup(isExpanded: $session.showsCodes) {
                    Text(codes.joined(separator: "  "))
                        .font(.footnote.monospaced())
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.top, 6)
                } label: {
                    Text(L10n.text("Focus point IDs (\(codes.count))"))
                }
                .accessibilityIdentifier("asset-review-codes")
                if detail.captureRegion == nil {
                    Text("Point IDs do not specify image coordinates.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            }
        }
    }

    private func focusSummary(_ capture: CaptureReviewInfo) -> String {
        var facts = [capture.focusMode, capture.afAreaMode].compactMap(\.self).map { Self.label($0) }
        if let distance = capture.focusDistanceM {
            facts.append(distance.formatted(.number.precision(.fractionLength(0 ... 2))) + " m")
        }
        if let near = capture.focusNearM, let far = capture.focusFarM {
            let lower = near.formatted(.number.precision(.fractionLength(0 ... 2)))
            let upper = far.formatted(.number.precision(.fractionLength(0 ... 2)))
            facts.append("\(lower)–\(upper) m")
        }
        return facts.joined(separator: " · ")
    }

    private static func label(_ code: String) -> String {
        guard let key = labels[code] else { return code.replacingOccurrences(of: "_", with: " ") }
        return L10n.string(key)
    }

    private static let labels = [
        "average": "Average", "center_weighted_average": "Center-weighted", "spot": "Spot",
        "multi_spot": "Multi-spot", "multi_segment": "Multi-segment", "partial": "Partial",
        "af": "AF", "af_a": "AF-A", "af_s": "AF-S", "af_c": "AF-C", "af_f": "AF-F", "mf": "MF",
        "one_shot": "One-Shot AF", "ai_servo": "AI Servo AF", "ai_focus": "AI Focus AF",
        "auto": "Auto", "pinpoint": "Pinpoint", "single": "Single point",
        "wide_s": "Wide (S)", "wide_l": "Wide (L)", "wide_custom": "Wide (C1/C2)",
        "dynamic_area_s": "Dynamic (S)", "dynamic_area_m": "Dynamic (M)", "dynamic_area_l": "Dynamic (L)",
        "tracking_3d": "3D tracking", "on": "On", "off": "Off", "normal": "Normal",
        "sport": "Sport", "active": "Active", "continuous": "Continuous", "shooting": "During shooting",
        "panning": "Panning", "standard": "Standard", "neutral": "Neutral", "vivid": "Vivid",
        "monochrome": "Monochrome", "portrait": "Portrait profile", "landscape": "Landscape profile",
        "flat": "Flat", "faithful": "Faithful", "fine_detail": "Fine detail",
        "rich_tone_portrait": "Rich tone portrait", "flat_monochrome": "Flat monochrome",
        "deep_tone_monochrome": "Deep tone monochrome",
    ]
}

private struct AssetReviewHistogram: View {
    @Binding var session: AssetReviewSession
    let assetID: String
    let histogram: HistogramReviewInfo
    let allowsMarking: Bool

    /// round(i × 256/6) 分隔六段。显示百分比、图表选区和画面遮罩共用相同的闭区间。
    private static let ranges = [0 ... 42, 43 ... 84, 85 ... 127, 128 ... 170, 171 ... 212, 213 ... 255]

    private var selection: ClosedRange<Int>? {
        session.selectionID == assetID && !session.rgb ? session.band : nil
    }

    static func sourceName(_ histogram: HistogramReviewInfo) -> String {
        let source = switch histogram.pixelSource {
        case "original": L10n.string("Decoded original")
        case "embedded": L10n.string("Embedded image")
        case "preview": L10n.string("Preview")
        default: histogram.pixelSource
        }
        let colorSpace = switch histogram.colorSpace {
        case "srgb": "sRGB"
        case "p3": "Display P3"
        default: histogram.colorSpace
        }
        return [colorSpace, source].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(Self.sourceName(histogram)).foregroundStyle(.secondary)
                Spacer(minLength: 4)
                HStack(spacing: 2) {
                    channel(false)
                    channel(true)
                }
                .background(Color.primary.opacity(0.055), in: .capsule)
            }
            .font(.caption.weight(.medium))

            ZStack {
                chart
                if !session.rgb {
                    HStack(spacing: 0) {
                        ForEach(Self.ranges.indices, id: \.self) { index in
                            bandButton(index)
                        }
                    }
                }
            }
            .frame(height: 92)
            .background(Color.primary.opacity(0.045))
            .clipShape(.rect(cornerRadius: 8))
            .overlay(alignment: .bottom) {
                LinearGradient(colors: [.black, .white], startPoint: .leading, endPoint: .trailing)
                    .frame(height: 4)
                    .clipShape(.capsule)
                    .allowsHitTesting(false)
            }

            if session.rgb {
                HStack(spacing: 12) {
                    legend("Red", .red)
                    legend("Green", .green)
                    legend("Blue", .blue)
                }
                .frame(maxWidth: .infinity, minHeight: 32)
            } else {
                HStack {
                    if let selection {
                        Text(rangeDescription(selection))
                            .fontWeight(.medium)
                            .monospacedDigit()
                            .accessibilityIdentifier("asset-review-share")
                        Spacer(minLength: 4)
                        Button("Clear") { session.band = nil }
                            .accessibilityIdentifier("asset-review-clear")
                    } else {
                        Text("Tap a brightness range")
                            .foregroundStyle(.secondary)
                        Spacer(minLength: 4)
                        Button("Highlights") { choose(Self.ranges[5]) }
                            .accessibilityIdentifier("asset-review-highlights")
                    }
                }
                .frame(minHeight: 32)
                if !allowsMarking {
                    Text("Only the percentage is available for this view.")
                        .foregroundStyle(.secondary)
                } else if selection != nil || histogram.pixelSource != "preview" {
                    Text("Approximate marks on the displayed image. Percentages use the histogram source.")
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("asset-review-approximate")
                }
            }
        }
        .font(.footnote)
    }

    private func channel(_ rgb: Bool) -> some View {
        let selected = rgb == session.rgb
        return Button {
            session.band = nil
            session.rgb = rgb
        } label: {
            Text(rgb ? "RGB" : L10n.string("Brightness"))
                .padding(.horizontal, 10)
                .frame(minHeight: 32)
                .foregroundStyle(selected ? Color.white : .secondary)
                .background(selected ? Color.accentColor : .clear, in: .capsule)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier(rgb ? "asset-review-rgb" : "asset-review-luma")
    }

    private func legend(_ title: String, _ color: Color) -> some View {
        HStack(spacing: 4) {
            Circle().fill(color).frame(width: 8, height: 8)
            Text(L10n.string(title))
        }
    }

    private func choose(_ range: ClosedRange<Int>) {
        let next = selection == range ? nil : range
        session.selectionID = assetID
        session.band = next
    }

    private func rangeDescription(_ range: ClosedRange<Int>) -> String {
        let count = histogram.lumaBins[range].reduce(0, +)
        let ratio = Double(count) / Double(histogram.pixelCount)
        let percent = ratio.formatted(.percent.precision(.fractionLength(0 ... 2)))
        return "\(L10n.string("Brightness")) \(range.lowerBound)–\(range.upperBound) · \(percent)"
    }

    private func bandButton(_ index: Int) -> some View {
        let range = Self.ranges[index]
        let selected = selection == range
        return Button {
            choose(range)
        } label: {
            Rectangle()
                .fill(selected ? Color.accentColor.opacity(0.2) : .clear)
                .overlay {
                    if selected {
                        Rectangle().strokeBorder(Color.accentColor, lineWidth: 2)
                    }
                }
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(rangeDescription(range))
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("asset-review-band-\(index)")
    }

    private var chart: some View {
        let rgb = session.rgb
        let channels: [([Int], Color)] = rgb
            ? [(histogram.redBins, .red), (histogram.greenBins, .green), (histogram.blueBins, .blue)]
            : [(histogram.lumaBins, .primary)]
        let peak = CGFloat(max(1, channels.compactMap { $0.0.max() }.max() ?? 0))
        return Canvas { context, size in
            let baseline = size.height - 4
            var grid = Path()
            for column in 1 ..< 6 {
                let x = size.width * CGFloat(column) / 6
                grid.move(to: CGPoint(x: x, y: 0))
                grid.addLine(to: CGPoint(x: x, y: baseline))
            }
            for row in 1 ..< 3 {
                let y = baseline * CGFloat(row) / 3
                grid.move(to: CGPoint(x: 0, y: y))
                grid.addLine(to: CGPoint(x: size.width, y: y))
            }
            context.stroke(grid, with: .color(.primary.opacity(0.15)), lineWidth: 0.6)
            for (bins, color) in channels {
                var curve = Path()
                curve.move(to: CGPoint(x: 0, y: baseline))
                for (index, count) in bins.enumerated() {
                    let x = size.width * (CGFloat(index) + 0.5) / 256
                    let y = baseline - (baseline - 5) * CGFloat(count) / peak
                    curve.addLine(to: CGPoint(x: x, y: y))
                }
                curve.addLine(to: CGPoint(x: size.width, y: baseline))
                context.fill(curve, with: .color(color.opacity(rgb ? 0.22 : 0.7)))
                context.stroke(curve, with: .color(color.opacity(0.9)), lineWidth: 1)
            }
        }
        .accessibilityHidden(!rgb)
        .accessibilityLabel("RGB histogram")
    }
}
