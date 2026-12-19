import SwiftUI

enum AssetViewerDetailState: Equatable {
    case idle
    case loading
    case loaded(AssetDetail)
    case failed(String)
}

enum AssetViewerFullResolutionState: Equatable {
    case available
    case loading
    case failed(String)
    case loaded
}

nonisolated enum AssetViewerRenderedImageSource: Equatable, Sendable {
    case thumbnail
    case preview
    case fullSize
    case original

    /// 当前项可以从预览切换到原片，切换后按新画面重绘。缩略图可能有独立裁剪。
    var supportsLumaMark: Bool {
        self != .thumbnail
    }

    var exportTier: MediaExportTier {
        switch self {
        case .thumbnail: .thumbnail
        case .preview: .preview
        case .fullSize: .full
        case .original: .original
        }
    }

    var title: String {
        switch self {
        case .thumbnail:
            "Thumbnail"
        case .preview:
            "Preview"
        case .fullSize:
            "Full"
        case .original:
            "Original"
        }
    }
}

nonisolated struct AssetViewerRenderedImageMetadata: Equatable, Sendable {
    static let loadingDisplayText = "Loading details…"

    let source: AssetViewerRenderedImageSource
    let pixelSize: MediaPixelSize
    let fileSizeBytes: Int?
    let motionFileSizeBytes: Int?

    init(
        source: AssetViewerRenderedImageSource,
        pixelSize: MediaPixelSize,
        fileSizeBytes: Int?,
        motionFileSizeBytes: Int? = nil
    ) {
        self.source = source
        self.pixelSize = pixelSize
        self.fileSizeBytes = fileSizeBytes
        self.motionFileSizeBytes = motionFileSizeBytes
    }

    var displayText: String {
        let width = pixelSize.width.formatted()
        let height = pixelSize.height.formatted()
        var components = [source.title, "\(width) × \(height) px"]
        if let fileSizeBytes, fileSizeBytes > 0 {
            var totalBytes = fileSizeBytes
            var includesMotion = false
            if source == .original,
               let motionFileSizeBytes,
               motionFileSizeBytes > 0
            {
                totalBytes += motionFileSizeBytes
                includesMotion = true
            }
            var byteDescription = ByteCountFormatter.string(
                fromByteCount: Int64(totalBytes),
                countStyle: .file
            )
            if includesMotion {
                byteDescription += " incl. motion"
            }
            components.append(byteDescription)
        }
        return components.joined(separator: " · ")
    }

    func includingMotion(byteCount: Int?) -> Self {
        .init(
            source: source,
            pixelSize: pixelSize,
            fileSizeBytes: fileSizeBytes,
            motionFileSizeBytes: byteCount
        )
    }
}

nonisolated enum AssetViewerVideoDynamicRange: String, Equatable, Sendable {
    case sdr = "SDR"
    case hdr = "HDR"
    case dolbyVision = "DV"
}

nonisolated struct AssetViewerVideoPlaybackMetadata: Equatable, Sendable {
    let fileSizeBytes: Int?
    let pixelSize: MediaPixelSize
    let frameRate: Double?
    let videoCodec: String?
    let videoBitrate: Double?
    let audioCodec: String?
    let dynamicRange: AssetViewerVideoDynamicRange

    var fileDescription: String {
        guard let fileSizeBytes, fileSizeBytes > 0 else { return "Playback" }
        return "Playback · \(ByteCountFormatter.string(fromByteCount: Int64(fileSizeBytes), countStyle: .file))"
    }

    var displayText: String {
        var components = [
            "\(pixelSize.width.formatted()) × \(pixelSize.height.formatted()) px",
        ]
        if let frameRate, frameRate.isFinite, frameRate > 0 {
            components.append(Self.frameRateDescription(frameRate))
        }
        if let videoCodec, !videoCodec.isEmpty {
            components.append(videoCodec)
        }
        if let videoBitrate, videoBitrate > 0 {
            components.append(Self.bitrateDescription(videoBitrate))
        }
        if let audioCodec, !audioCodec.isEmpty {
            components.append(audioCodec)
        }
        return components.joined(separator: " · ")
    }

    private static func bitrateDescription(_ bitsPerSecond: Double) -> String {
        if bitsPerSecond >= 1_000_000 {
            return String(format: "%.1f Mbps", bitsPerSecond / 1_000_000)
        }
        return String(format: "%.0f kbps", bitsPerSecond / 1000)
    }

    private static func frameRateDescription(_ framesPerSecond: Double) -> String {
        let rounded = framesPerSecond.rounded()
        if abs(framesPerSecond - rounded) < 0.01 {
            return "\(Int(rounded)) fps"
        }
        return "\(framesPerSecond.formatted(.number.precision(.fractionLength(0 ... 2)))) fps"
    }
}

struct AssetViewerInfoView: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.assetLocations) private var locations

    @Binding var review: AssetReviewSession
    let state: AssetViewerDetailState
    let renderedImageMetadata: AssetViewerRenderedImageMetadata?
    let videoPlaybackMetadata: AssetViewerVideoPlaybackMetadata?
    let fullResolutionState: AssetViewerFullResolutionState?
    let media: MediaLibraryController
    let asset: TimelineAssetSummary
    @Binding var expanded: Bool
    let contextRequest: Int
    let canExpand: Bool
    let hideInfo: () -> Void
    let retry: () -> Void
    let loadFullResolution: () -> Void
    /// 当前展示资源的来源，不把Immich缓存命中称为网络传输。
    var storagePresence: AnyView?
    var mediaReadOrigin: MediaReadOrigin?
    var place: PlaceLocation?
    var showsMap = false
    var bottomContentInset: CGFloat = 0
    var mapViewportSize: CGSize?
    var mapIsSelected = false
    var mapInteractionEnabled = false
    var mapInteractionRegionChanged: (CGRect?) -> Void = { _ in }
    var scrollDismissalBlockedChanged: (Bool) -> Void = { _ in }
    @State private var cityAnchor: LibraryMapPoint?
    @State private var scrollAwayFromTop = false
    @State private var scrollInteractionActive = false

    var body: some View {
        GeometryReader { geometry in
            ScrollViewReader { proxy in
                ScrollView {
                    ZStack(alignment: .top) {
                        switch state {
                        case .idle, .loading:
                            Color.clear.frame(minHeight: 220)
                        case let .loaded(detail):
                            details(detail, viewportSize: mapViewportSize ?? geometry.size)
                        case let .failed(message):
                            ContentUnavailableView {
                                Label("Information Unavailable", systemImage: "exclamationmark.circle")
                            } description: {
                                Text(L10n.string(message))
                            } actions: {
                                Button("Try Again", action: retry)
                                    .buttonStyle(.borderedProminent)
                            }
                            .frame(maxWidth: .infinity, minHeight: 260)
                        }
                    }
                    .overlay(alignment: .top) {
                        if isLoading {
                            ViewerLoadingIndicator(label: "Loading asset information")
                                .frame(maxWidth: .infinity, alignment: .trailing)
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.bottom, bottomContentInset)
                    .frame(
                        minHeight: geometry.size.height,
                        alignment: .top
                    )
                    .onGeometryChange(for: Bool.self) { $0.frame(in: .scrollView).minY < -1 } action: { away in
                        scrollAwayFromTop = away
                        if !scrollInteractionActive {
                            scrollDismissalBlockedChanged(away)
                        }
                    }
                }
                .scrollIndicators(.hidden)
                .coordinateSpace(name: "asset-info-scroll")
                .scrollBounceBehavior(.basedOnSize)
                .galleryScrollPhase { phase in
                    if phase == .interacting {
                        scrollInteractionActive = true
                    }
                    if phase == .idle {
                        scrollInteractionActive = false
                    }
                    scrollDismissalBlockedChanged(scrollAwayFromTop)
                }
                .onChange(of: contextRequest) { _, _ in
                    guard mapIsSelected else { return }
                    withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.25)) {
                        proxy.scrollTo("photo-context", anchor: .top)
                    }
                }
            }
        }
        .onChange(of: mapIsSelected) { _, selected in
            if selected {
                scrollDismissalBlockedChanged(scrollAwayFromTop)
            }
        }
        .background(Color(uiColor: .systemBackground))
        .foregroundStyle(.primary)
        .accessibilityIdentifier("asset-viewer-info-panel")
    }

    private var isLoading: Bool {
        switch state {
        case .idle, .loading: true
        case .loaded, .failed: false
        }
    }

    private func heading(_ detail: AssetDetail) -> some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                Text(TimelineCaptureDateFormatting.string(from: detail.capturedAt, dateStyle: .long, timeStyle: .none))
                    .font(.headline)
                HStack(spacing: 6) {
                    Text(TimelineCaptureDateFormatting.string(from: detail.capturedAt, dateStyle: .none, timeStyle: .short))
                    Text("·")
                    Text(typeBadge(for: detail)).fontWeight(.medium)
                    if let city = detail.city, !city.isEmpty {
                        Text("·")
                        Text(city).lineLimit(1)
                    }
                }
                .font(.subheadline).foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            if canExpand {
                Button {
                    expanded.toggle()
                } label: {
                    Image(systemName: expanded ? "arrow.down.right.and.arrow.up.left" : "arrow.up.left.and.arrow.down.right")
                        .frame(width: 44, height: 44)
                }
                .accessibilityLabel(expanded ? studio("缩小详情", "Collapse details") : studio("展开详情", "Expand details"))
                .accessibilityIdentifier("photo-info-expand")
            }
            Button(action: hideInfo) {
                Image(systemName: "xmark").font(.subheadline.bold())
                    .frame(width: 34, height: 34).background(infoSurface, in: Circle())
                    .frame(width: 44, height: 44)
            }
            .accessibilityLabel(L10n.string("Hide Info"))
            .accessibilityIdentifier("photo-info-close")
        }
        .buttonStyle(.plain)
        .padding(.top, 4)
    }

    private func details(_ detail: AssetDetail, viewportSize: CGSize) -> some View {
        let equipment = equipmentSummary(for: detail)
        let hasReview = !isVideo(detail) && (detail.capture != nil || detail.histogram != nil || review.reference != nil
            || equipment.camera != nil || equipment.lens != nil || detail.whiteBalance != nil || !Self.exposureFacts(for: detail).isEmpty)
        return VStack(spacing: 12) {
            heading(detail)
            if asset.mediaKind != .video, media.permitsCloudInfo(asset), UUID(uuidString: asset.id) != nil,
               asset.id == detail.id, media.management.client != nil, media.scope != nil, media.scope == media.management.backupScope {
                PhotoDetailTools(media: media, asset: asset, detail: detail).id(asset.id)
            }
            if hasReview {
                AssetViewerCaptureReview(
                    session: $review,
                    detail: detail,
                    camera: equipment.camera,
                    lens: equipment.lens,
                    source: renderedImageMetadata?.source,
                    isServerImage: mediaReadOrigin == .immichResource,
                    fullResolutionState: fullResolutionState,
                    loadFullResolution: loadFullResolution
                )
                .background(infoSurface)
                .clipShape(.rect(cornerRadius: DesignMetrics.defaultCornerRadius))
            }

            VStack(alignment: .leading, spacing: 12) {
                if mapIsSelected, showsMap, detail.id == asset.id, !detail.people.isEmpty {
                    PhotoPeopleSection(candidates: detail.people, media: media, local: !media.permitsCloudInfo(asset))
                        .id(media.management.generation)
                        .id(detail.people)
                        .id(media.permitsCloudInfo(asset))
                }
                let coordinate = PlaceCoordinate(latitude: detail.latitude, longitude: detail.longitude)
                if let address = locationSummary(for: detail) ?? coordinate.map(AssetMapCoordinateFormatting.string) {
                    VStack(alignment: .leading, spacing: 10) {
                        Button {
                            guard let coordinate else { return }
                            cityAnchor = LibraryMapPoint(id: asset.id, revision: asset.thumbnailRevision, coordinate: coordinate,
                                                         place: TimelinePlace(city: detail.city, country: detail.country))
                        } label: {
                            HStack {
                                Label(address, systemImage: "mappin.and.ellipse")
                                Spacer()
                                if coordinate != nil { Image(systemName: "chevron.right").foregroundStyle(.secondary) }
                            }
                            .contentShape(Rectangle())
                        }
                        .disabled(coordinate == nil)
                        .buttonStyle(.plain)
                        .font(.subheadline.weight(.medium))
                        .accessibilityIdentifier("asset-viewer-location")
                        .sheet(item: $cityAnchor) { anchor in CityJournal(media: media, anchor: anchor) }
                        if showsMap, let coordinate {
                            AssetLocationMapView(coordinate: coordinate, place: place, viewportSize: viewportSize,
                                                 isSelected: mapIsSelected, interactionEnabled: mapInteractionEnabled,
                                                 interactionBottomInset: bottomContentInset,
                                                 interactionRegionChanged: mapInteractionRegionChanged)
                                .environment(\.assetLocations, media.permitsCloudInfo(asset) ? locations : nil)
                                .id(locations?.namespace)
                            if media.permitsCloudInfo(asset) {
                                Link("Place data © OpenStreetMap · Photon", destination: URL(string: "https://www.openstreetmap.org/copyright")!)
                                    .font(.caption2).foregroundStyle(.secondary)
                            }
                        }
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(infoSurface, in: .rect(cornerRadius: DesignMetrics.defaultCornerRadius))
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .id("photo-context")

            if let description = (media.management.albumEdits.entries[asset.id]?.note ?? detail.description)?.trimmingCharacters(in: .whitespacesAndNewlines),
               !description.isEmpty
            {
                Text(description)
                    .font(.body)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(16)
                    .background(infoSurface)
                    .clipShape(.rect(cornerRadius: DesignMetrics.defaultCornerRadius))
                    .accessibilityIdentifier("asset-viewer-description")
            }

            VStack(spacing: 0) {
                HStack(spacing: 12) {
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 8) {
                            Text(detail.originalFileName).textSelection(.enabled)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .layoutPriority(1)
                            if let videoPlaybackMetadata {
                                Text(videoPlaybackMetadata.fileDescription)
                                    .font(.caption2)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                                    .fixedSize(horizontal: true, vertical: false)
                                    .transition(.opacity)
                                    .accessibilityIdentifier("asset-viewer-video-playback-file")
                            }
                        }
                        DisclosureGroup(studio("加载与原片", "Image loading details")) {
                            VStack(alignment: .leading, spacing: 6) {
                                renderedImageMetadataRow
                                if let mediaReadOrigin {
                                    Text("Source: \(mediaReadOrigin.rawValue)")
                                        .accessibilityIdentifier("asset-viewer-media-origin")
                                }
                                if let fullResolutionState {
                                    fullResolutionButton(for: fullResolutionState)
                                }
                                if case let .failed(message)? = fullResolutionState {
                                    Text(L10n.string(message)).foregroundStyle(.red)
                                        .accessibilityIdentifier("asset-viewer-full-resolution-error")
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .tint(.secondary)
                        .accessibilityIdentifier("asset-viewer-loading-details")
                    }
                }
                .padding(16)

                if hasReview ? equipment.photo != nil : equipment.hasContent {
                    Divider().overlay(Color.primary.opacity(0.16))
                    VStack(spacing: 6) {
                        if !hasReview, let camera = equipment.camera {
                            Text(camera)
                                .foregroundStyle(.primary)
                                .accessibilityIdentifier("asset-viewer-camera")
                        }
                        if !hasReview, let lens = equipment.lens {
                            Text(lens)
                                .accessibilityIdentifier("asset-viewer-lens")
                        }
                        if let photo = equipment.photo {
                            Text(photo)
                                .accessibilityIdentifier("asset-viewer-photo-facts")
                        }
                    }
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: .infinity)
                    .padding(16)
                }

                if !hasReview {
                    factRow(Self.exposureFacts(for: detail))
                    if !isVideo(detail), let balance = detail.whiteBalance {
                        factRow(Self.whiteBalanceFacts(balance))
                            .accessibilityIdentifier("asset-viewer-white-balance")
                    }
                }

            }
            .background(infoSurface)
            .clipShape(.rect(cornerRadius: DesignMetrics.defaultCornerRadius))
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("asset-viewer-metadata-card")
            if let storagePresence { storagePresence }
        }
    }

    private var renderedImageMetadataRow: some View {
        let displayText = videoPlaybackMetadata?.displayText
            ?? renderedImageMetadata?.displayText
            ?? AssetViewerRenderedImageMetadata.loadingDisplayText
        return ZStack(alignment: .leading) {
            Text(displayText)
                .id(displayText)
                .font(.caption2)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
                .transition(.opacity)
                .accessibilityLabel(L10n.string(
                    renderedImageMetadata == nil
                        && videoPlaybackMetadata == nil
                        ? "Image details loading"
                        : displayText
                ))
                .accessibilityIdentifier("asset-viewer-rendered-metadata")
        }
        .animation(
            reduceMotion ? nil : .easeInOut(duration: 0.18),
            value: displayText
        )
    }

    private func fullResolutionButton(
        for state: AssetViewerFullResolutionState
    ) -> some View {
        Button(action: loadFullResolution) {
            HStack(spacing: 4) {
                if state == .loading {
                    ProgressView()
                        .controlSize(.mini)
                        .accessibilityHidden(true)
                }
                Text(fullResolutionButtonTitle(for: state))
                    .font(.subheadline.weight(.semibold))
            }
        }
        .adaptiveGlassButton()
        .buttonBorderShape(.capsule)
        .controlSize(.small)
        .foregroundStyle(
            state == .loaded ? Color(uiColor: .tertiaryLabel) : Color.primary
        )
        .frame(minHeight: 44)
        .contentShape(.rect)
        .fixedSize(horizontal: true, vertical: false)
        .disabled(state == .loading || state == .loaded)
        .accessibilityLabel(fullResolutionAccessibilityLabel(for: state))
        .accessibilityIdentifier("asset-viewer-load-original")
    }

    private func fullResolutionButtonTitle(
        for state: AssetViewerFullResolutionState
    ) -> String {
        switch state {
        case .loading:
            "Loading…"
        case .loaded:
            "Original Loaded"
        case .available, .failed:
            "Load Original"
        }
    }

    private func fullResolutionAccessibilityLabel(
        for state: AssetViewerFullResolutionState
    ) -> String {
        switch state {
        case .failed:
            "Retry loading original"
        case .loaded:
            "Original loaded"
        case .available, .loading:
            "Load original"
        }
    }

    private var infoSurface: some ShapeStyle {
        Color(uiColor: .secondarySystemBackground)
    }

    private func typeBadge(for detail: AssetDetail) -> String {
        if isVideo(detail) {
            return videoPlaybackMetadata?.dynamicRange.rawValue ?? "VIDEO"
        }
        if let mime = detail.originalMimeType,
           let subtype = mime.split(separator: "/").last
        {
            return subtype.uppercased()
        }
        let pathExtension = (detail.originalFileName as NSString).pathExtension
        return pathExtension.isEmpty ? "FILE" : pathExtension.uppercased()
    }

    private func equipmentSummary(for detail: AssetDetail) -> AssetViewerEquipmentSummary {
        let camera = [detail.cameraMake, detail.cameraModel]
            .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
            .reduce("") { make, model in
                let brand = make.lowercased().replacingOccurrences(of: " corporation", with: "")
                return brand.isEmpty || model.lowercased().hasPrefix(brand) ? model : make + " " + model
            }
        let lens = detail.lensModel?.trimmingCharacters(in: .whitespacesAndNewlines)
        var photoFacts: [String] = []
        if let width = detail.width, let height = detail.height, width > 0, height > 0 {
            if !isVideo(detail) {
                photoFacts.append(String(format: "%.1f MP", Double(width) * Double(height) / 1_000_000))
            }
            photoFacts.append("\(width.formatted()) × \(height.formatted()) px")
        }
        if let bytes = detail.fileSizeBytes, bytes > 0 {
            photoFacts.append(ByteCountFormatter.string(fromByteCount: Int64(bytes), countStyle: .file))
        }
        return AssetViewerEquipmentSummary(
            camera: camera.isEmpty ? nil : camera,
            lens: lens?.isEmpty == false ? lens : nil,
            photo: photoFacts.isEmpty ? nil : photoFacts.joined(separator: " · ")
        )
    }

    private func isVideo(_ detail: AssetDetail) -> Bool {
        if detail.originalMimeType?.lowercased().hasPrefix("video/") == true {
            return true
        }
        let pathExtension = (detail.originalFileName as NSString).pathExtension.lowercased()
        return ["3gp", "avi", "m4v", "mkv", "mov", "mp4", "webm"].contains(pathExtension)
    }

    static func exposureFacts(for detail: AssetDetail) -> [(String, String)] {
        var values: [(String, String)] = []
        if let iso = detail.iso {
            values.append(("ISO", "\(iso)"))
        }
        if let focalLength = detail.focalLength {
            values.append((L10n.string("Focal"), String(format: "%.0f mm", focalLength)))
        }
        if let aperture = detail.aperture {
            values.append((L10n.string("Aperture"), String(format: "ƒ/%.1f", aperture)))
        }
        if let exposure = detail.exposureTime, !exposure.isEmpty {
            values.append((L10n.string("Shutter"), "\(exposure) s"))
        }
        return values
    }

    /// balance 只包含当前原片的实测值，language 用于测试不同语言。没有有效字段时整行隐藏。
    static func whiteBalanceFacts(_ balance: AssetWhiteBalance, language: AppLanguage? = nil) -> [(String, String)] {
        var values: [(String, String)] = []
        if let mode = balance.mode?.trimmingCharacters(in: .whitespacesAndNewlines), !mode.isEmpty {
            let lower = mode.lowercased()
            let numbered = lower.wholeMatch(of: /(auto|custom|pc set)\s*(\d+)/)
            let key: String? = switch numbered.map({ String($0.1) }) ?? lower {
            case "auto": "Auto"
            case "pc set": "PC Set"
            case "auto (ambience priority)": "Auto (ambience priority)"
            case "natural auto", "natural light auto": "Natural Light Auto"
            case "manual", "manual temperature (kelvin)", "kelvin": "Manual"
            case "sunny", "direct sunlight": "Sunny"
            case "daylight": "Daylight"
            case "cloudy": "Cloudy"
            case "shade": "Shade"
            case "incandescent": "Incandescent"
            case "tungsten": "Tungsten"
            case "fluorescent": "Fluorescent"
            case "daylight fluorescent": "Daylight Fluorescent"
            case "flash": "Flash"
            case "underwater": "Underwater"
            case "black & white": "Black & White"
            case "preset": "Preset"
            case "custom": "Custom"
            default: nil
            }
            let suffix = numbered.map { " \($0.2)" } ?? ""
            let title = key.map { L10n.string($0, language: language) + suffix } ?? mode
            values.append((L10n.string("White Balance Mode", language: language), title))
        }
        if let kelvin = balance.temperature, kelvin > 0 {
            values.append((L10n.string("Color Temperature", language: language), "\(kelvin) K"))
        }
        if let tune = balance.fineTune?.trimmingCharacters(in: .whitespacesAndNewlines), !tune.isEmpty {
            values.append((L10n.string("WB Fine-tune", language: language), tune))
        }
        return values
    }

    /// facts 为有值的拍摄参数。窄屏或大字号放不下时，用独立行保留完整模式和微调文本。
    @ViewBuilder private func factRow(_ facts: [(String, String)]) -> some View {
        if !facts.isEmpty {
            Divider().overlay(Color.primary.opacity(0.16))
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    ForEach(facts.indices, id: \.self) { index in
                        VStack(spacing: 3) {
                            Text(facts[index].0).font(.caption2)
                            Text(facts[index].1).foregroundStyle(.primary)
                        }
                        .fixedSize(horizontal: true, vertical: false)
                        .frame(maxWidth: .infinity)
                        .accessibilityElement(children: .combine)
                        if index < facts.count - 1 {
                            Divider().overlay(Color.primary.opacity(0.16)).frame(height: 28)
                        }
                    }
                }
                VStack(spacing: 8) {
                    ForEach(facts.indices, id: \.self) { index in
                        LabeledContent {
                            Text(facts[index].1).foregroundStyle(.primary).multilineTextAlignment(.trailing)
                        } label: {
                            Text(facts[index].0)
                        }
                    }
                }
                .padding(.horizontal, 8)
            }
            .font(.caption.monospacedDigit())
            .foregroundStyle(.secondary)
            .padding(.vertical, 12)
            .padding(.horizontal, 8)
            .accessibilityElement(children: .contain)
        }
    }

    private func locationSummary(for detail: AssetDetail) -> String? {
        if let place {
            return place.address
        }
        let values = [detail.city, detail.state, detail.country]
            .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        return values.isEmpty ? nil : values.removingDuplicates().joined(separator: ", ")
    }
}

private struct AssetViewerEquipmentSummary {
    let camera: String?
    let lens: String?
    let photo: String?

    var hasContent: Bool {
        camera != nil || lens != nil || photo != nil
    }
}


private extension Array where Element: Hashable {
    func removingDuplicates() -> [Element] {
        var seen = Set<Element>()
        return filter { seen.insert($0).inserted }
    }
}

/// 信息层与缩放/关闭手势共用同一几何，切换照片和加载 EXIF 时保持取景区域稳定。
nonisolated enum AssetInfoLayout {
    static func width(_ available: CGFloat) -> CGFloat { min(available / 2, 440) }

    static func height(_ available: CGFloat, gap: CGFloat, expanded: Bool) -> CGFloat {
        let limit = max(0, available - 220 - gap)
        return min(limit, expanded ? available * 0.72 : available * 0.52)
    }
}

private struct PhotoDetailTools: View {
    let media: MediaLibraryController
    let asset: TimelineAssetSummary
    let detail: AssetDetail
    @State private var composition = false
    @State private var advice = false
    @State private var frame: StudioFrame?

    var body: some View {
        HStack(spacing: 10) {
            Button { composition = true } label: {
                Label(studio("构图分析", "Composition"), systemImage: "viewfinder")
                    .frame(maxWidth: .infinity, minHeight: 32)
            }
            .accessibilityIdentifier("photo-info-composition")
            Button { advice = true } label: {
                Label(studio("编辑建议", "Edit advice"), systemImage: "wand.and.stars")
                    .frame(maxWidth: .infinity, minHeight: 32)
            }
            .accessibilityIdentifier("photo-info-advice")
        }
        .font(.subheadline.weight(.semibold))
        .buttonStyle(.bordered)
        .tint(Color(uiColor: .systemBlue))
        .buttonBorderShape(.roundedRectangle(radius: 14))
        .sheet(isPresented: $advice) {
            NavigationStack {
                AdviceView(media: media, asset: detail.id)
                    .toolbar { Button("Done") { advice = false }.accessibilityIdentifier("photo-advice-close") }
            }
        }
        .fullScreenCover(isPresented: $composition, onDismiss: { frame = nil }) {
            StudioComposition(frame: frame, detail: detail,
                              image: ImmichThumbnail(descriptor: .init(assetID: asset.id, updatedAt: asset.thumbnailRevision,
                                                                     derivative: .preview, targetPixels: nil),
                                                     media: media, contentMode: .fit))
                .task {
                    guard !detail.isEdited, let client = media.management.client else { return }
                    let result = try? await client.studioFrame(id: detail.id)
                    if !Task.isCancelled, media.management.client === client { frame = result }
                }
        }
    }
}

private struct PhotoPeopleSection: View {
    let candidates: [LibraryPerson]
    let media: MediaLibraryController
    let local: Bool
    @Environment(\.browseRepository) private var source
    @State private var visible: [LibraryPerson]?
    @State private var selected: LibraryPerson?
    @State private var failed = false
    @State private var retry = 0

    var body: some View {
        Group {
            if let visible, !visible.isEmpty {
                VStack(alignment: .leading, spacing: 10) {
                    Label(studio("人物", "People") + " · \(visible.count)", systemImage: "person.2")
                        .font(.subheadline.weight(.semibold))
                    ScrollView(.horizontal) {
                        LazyHStack(spacing: 12) {
                            ForEach(visible) { person in
                                Button { selected = person } label: {
                                    VStack(spacing: 6) {
                                        LibraryDirectoryPortrait(entry: .person(person), media: media, size: 54, cachedOnly: true)
                                        Text(person.name.isEmpty ? studio("未命名", "Unnamed") : person.name)
                                            .font(.caption).lineLimit(1)
                                    }
                                    .frame(width: 76)
                                }
                                .buttonStyle(.plain)
                                .disabled(source == nil && media.management.client != nil)
                                .accessibilityIdentifier("photo-person")
                            }
                        }
                    }
                    .scrollIndicators(.hidden)
                }
                .padding(12)
                .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: DesignMetrics.defaultCornerRadius))
            } else if failed {
                Button(studio("重新加载人物", "Reload people")) { retry += 1 }
            } else if visible == nil {
                ProgressView()
            }
        }
        .task(id: retry) {
            failed = false
            if local { visible = candidates; return }
            #if DEBUG
                if ProcessInfo.processInfo.arguments.contains("-ui-testing-search"), media.management.client == nil {
                    visible = candidates
                    return
                }
            #endif
            guard let client = media.management.client, let scope = media.scope, scope == media.management.backupScope else {
                visible = []
                return
            }
            do {
                let people = try await client.visiblePhotoPeople(candidates)
                guard !Task.isCancelled, media.management.client === client, media.scope == scope else { return }
                visible = people
            } catch {
                if !Task.isCancelled { failed = true }
            }
        }
        .sheet(item: $selected) { person in
            PeopleGraphView(start: person, source: source, media: media)
        }
    }
}
