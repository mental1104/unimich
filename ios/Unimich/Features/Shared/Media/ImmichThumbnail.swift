import Nuke
import NukeUI
import SwiftUI
import UIKit

@MainActor protocol GridThumbnailTaskCancelling: AnyObject {
    func cancelGridThumbnailTask(clearImage: Bool)
    func resumeGridThumbnailTask()
}

#if DEBUG
    @MainActor enum GridThumbnailReuseDiagnostics {
        static var viewsCreated = 0
    }
#endif

struct ImmichThumbnail: View {
    nonisolated enum LoadingPresentation: Equatable, Sendable { case placeholder, clear }

    let descriptor: MediaRequestDescriptor
    let media: MediaLibraryController
    var contentMode: ContentMode = .fill
    var cacheOnly = false
    var showsBackground = true
    var backgroundOpacity = 1.0
    var imageCornerRadius: CGFloat = 0
    var imageScale: CGFloat = 1
    var priority: ImageRequest.Priority = .normal
    var placeholderImage: UIImage?
    var logoPlaceholderCaption: UnimichCoverPlaceholder.Caption?
    var showsLoadingProgress = true
    var animatesImageLoading = true
    var loadingPresentation: LoadingPresentation = .placeholder
    var didLoad: (ImageResponse) -> Void = { _ in }
    var didFail: () -> Void = {}

    @State private var retryID = 0
    @State private var pendingSourceRetries = 0

    var body: some View {
        if loadingPresentation == .clear && !cacheOnly {
            NativeGridThumbnail(assetID: descriptor.assetID, request: media.imageRequest(for: descriptor, priority: priority),
                                pipeline: media.pipeline ?? .shared, contentMode: contentMode,
                                cornerRadius: imageCornerRadius, imageScale: imageScale,
                                placeholder: placeholderImage,
                                didLoad: { response, scrolling in
                                    media.recordThumbnailUICompletion(.success(response), descriptor: descriptor, deliveredDuringScroll: scrolling)
                                    didLoad(response)
                                }, didFail: { error in
                                    media.recordThumbnailUICompletion(.failure(error), descriptor: descriptor)
                                    didFail()
                                }, engine: media.thumbnailEngine, recovery: (media, descriptor))
        } else {
            lazyBody
        }
    }

    @ViewBuilder private var lazyBody: some View {
        let request: ImageRequest? = {
            var value = media.imageRequest(for: descriptor, priority: priority)
            if cacheOnly { value?.options.insert(.returnCacheDataDontLoad) }
            return value
        }()
        let isCacheOnly = request?.options.contains(.returnCacheDataDontLoad) == true
        LazyImage(
            request: request,
            transaction: .init(animation: animatesPresentation ? .easeOut(duration: 0.18) : nil)
        ) { state in
            let pendingSource = Self.isPendingSource(state.error)
            let showsError = state.error != nil && (loadingPresentation == .placeholder || !pendingSource || pendingSourceRetries >= 3)
            let finalImage: Image? = {
                guard case let .success(response) = state.result, !response.container.isPreview else { return nil }
                return Image(uiImage: response.image)
            }()
            let image = loadingPresentation == .clear ? finalImage : state.image
            ZStack {
                Color.clear
                if showsBackground, loadingPresentation == .placeholder || finalImage != nil || showsError {
                    Rectangle()
                        .fill(.quaternary)
                        .opacity(backgroundOpacity)
                }
                if let image {
                    rendered(image)
                } else if loadingPresentation == .placeholder, let placeholderImage {
                    rendered(Image(uiImage: placeholderImage))
                } else if showsError, !isCacheOnly {
                    Button {
                        pendingSourceRetries = 0
                        retryID += 1
                    } label: {
                        Image(systemName: "arrow.clockwise")
                            .font(.title3.weight(.semibold))
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Retry image")
                } else if showsError, isCacheOnly {
                    Image(systemName: "icloud.slash")
                        .foregroundStyle(.secondary)
                        .accessibilityLabel("Thumbnail unavailable offline")
                } else if loadingPresentation == .placeholder, let logoPlaceholderCaption {
                    UnimichCoverLoadingView(caption: logoPlaceholderCaption)
                        .transition(.opacity)
                } else if loadingPresentation == .placeholder, isCacheOnly {
                    Image(systemName: "icloud.slash")
                        .foregroundStyle(.secondary)
                        .accessibilityLabel("Thumbnail unavailable offline")
                } else if loadingPresentation == .placeholder, showsLoadingProgress, state.isLoading {
                    ProgressView(value: Double(state.progress.fraction))
                        .progressViewStyle(.circular)
                }
            }
            .clipped()
            .task(id: "\(retryID)|\(pendingSource)") {
                guard pendingSource, pendingSourceRetries < 3 else { return }
                do {
                    try await Task.sleep(for: .milliseconds(250 * (1 << pendingSourceRetries)))
                    try Task.checkCancellation()
                    pendingSourceRetries += 1
                    retryID += 1
                } catch { /* A disappearing cell must not schedule another image request. */ }
            }
        }
        .pipeline(media.pipeline ?? .shared)
        .priority(priority)
        .onCompletion { result in
            media.recordThumbnailUICompletion(result, descriptor: descriptor)
            switch result {
            case let .success(response): pendingSourceRetries = 0; didLoad(response)
            case let .failure(error):
                if let pipelineError = error as? ImagePipeline.Error, case .cancelled = pipelineError {
                    return
                }
                if error is CancellationError || (error as NSError).code == NSURLErrorCancelled {
                    return
                }
                didFail()
            }
        }
        .onDisappear(.cancel)
        .id("\(descriptor.assetID)-\(descriptor.updatedAt.timeIntervalSinceReferenceDate)-\(retryID)")
    }

    /// Only transient identity restoration may retry here. HTTP, Photos resource errors and
    /// cancellation retain their existing behavior, so scrolling cannot create a network retry loop.
    private static func isPendingSource(_ error: (any Error)?) -> Bool {
        guard let error else { return false }
        if error is LocalPhotoDisplayEvidencePending {
            return true
        }
        return (error as? ImagePipeline.Error)?.dataLoadingError is LocalPhotoDisplayEvidencePending
    }

    private var animatesPresentation: Bool {
        animatesImageLoading && loadingPresentation == .placeholder
    }

    private func rendered(_ image: Image) -> some View {
        GeometryReader { geometry in
            image
                .resizable()
                .aspectRatio(contentMode: contentMode)
                .clipShape(
                    RoundedRectangle(
                        cornerRadius: imageCornerRadius,
                        style: .continuous
                    )
                )
                .scaleEffect(imageScale)
                .frame(
                    width: geometry.size.width,
                    height: geometry.size.height,
                    alignment: .center
                )
                .clipped()
        }
        .transition(animatesPresentation ? .opacity : .identity)
    }
}

/// Grid pixels are delivered directly to UIKit. A hosted SwiftUI image's published state
/// may wait for the tracking run loop to settle, leaving decoded cells blank during a drag.
/// This view keeps the same authenticated, source-validated Nuke request and cancellation.
struct NativeGridThumbnail: UIViewRepresentable {
    let assetID: String
    var request: ImageRequest?
    let pipeline: ImagePipeline
    let contentMode: ContentMode
    let cornerRadius: CGFloat
    let imageScale: CGFloat
    let placeholder: UIImage?
    let didLoad: (ImageResponse, Bool) -> Void
    let didFail: (any Error) -> Void
    var engine: ThumbnailEngine?
    var thumbhash: String?
    var recovery: (media: MediaLibraryController, descriptor: MediaRequestDescriptor)?

    func makeUIView(context _: Context) -> NativeGridThumbnailView {
        NativeGridThumbnailView()
    }

    func updateUIView(_ view: NativeGridThumbnailView, context _: Context) {
        view.configure(self)
    }

    static func dismantleUIView(_ view: NativeGridThumbnailView, coordinator _: ()) {
        view.cancel()
    }
}

/// 只取 ThumbHash 每通道的均值和两个一阶分量，生成九个色点交给图层插值。
/// 仅用于等待缩略图时的背景，不缓存、不参与交接和加载完成回调。
nonisolated enum TimelineThumbhashPreview {
    static func image(_ encoded: String?) -> CGImage? {
        guard let encoded, encoded.utf8.count <= 48, let bytes = Data(base64Encoded: encoded), bytes.count >= 6 else { return nil }
        let color = Int(bytes[0]) | Int(bytes[1]) << 8 | Int(bytes[2]) << 16
        let shape = Int(bytes[3]) | Int(bytes[4]) << 8
        let hasAlpha = color & 0x800000 != 0
        let long = hasAlpha ? 5 : 7
        let short = shape & 7
        guard short > 0, short <= long else { return nil }
        let landscape = shape & 0x8000 != 0
        let width = landscape ? long : max(3, short)
        let height = landscape ? max(3, short) : long
        // 亮度系数按三角形逐行打包，后面是两个色度通道及可选的透明度。
        var count = -1
        for row in 1 ... height {
            count += (width * row + height - 1) / height
        }
        let start = hasAlpha ? 6 : 5
        let total = count + 10 + (hasAlpha ? 14 : 0)
        guard bytes.count == start + (total + 1) / 2 else { return nil }
        func coefficient(_ index: Int) -> Double {
            let nibble = (bytes[start + index / 2] >> (index % 2 * 4)) & 15
            return (Double(nibble) / 7.5 - 1) * 2
        }
        let l = Double(color & 63) / 63
        let p = Double((color >> 6) & 63) / 31.5 - 1
        let q = Double((color >> 12) & 63) / 31.5 - 1
        let ls = Double((color >> 18) & 31) / 31
        let ps = Double((shape >> 3) & 63) * 1.25 / 63
        let qs = Double((shape >> 9) & 63) * 1.25 / 63
        let lx = coefficient(0) * ls, ly = coefficient(width - 1) * ls
        let px = coefficient(count) * ps, py = coefficient(count + 2) * ps
        let qx = coefficient(count + 5) * qs, qy = coefficient(count + 7) * qs
        let basis = [0.8660254, 0, -0.8660254]
        var pixels = Data(capacity: 36)
        for y in basis {
            for x in basis {
                let light = l + x * lx + y * ly
                let blue = light - (p + x * px + y * py) * 2 / 3
                let difference = q + x * qx + y * qy
                let red = (3 * light - blue + difference) / 2
                pixels.append(UInt8(clamping: Int(red * 255)))
                pixels.append(UInt8(clamping: Int((red - difference) * 255)))
                pixels.append(UInt8(clamping: Int(blue * 255)))
                pixels.append(255)
            }
        }
        guard let provider = CGDataProvider(data: pixels as CFData) else { return nil }
        return CGImage(width: 3, height: 3, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: 12,
                       space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.noneSkipLast.rawValue),
                       provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
    }
}

@MainActor final class NativeGridThumbnailView: UIView, GridThumbnailTaskCancelling {
    private let imageView = UIImageView()
    private let retryButton = UIButton(type: .system)
    private var configuration: NativeGridThumbnail?
    private var identity: String?
    private var task: Task<Void, Never>?
    private var generation = UUID()
    private var retries = 0
    private var finished = false
    private var lastResponse: ImageResponse?
    private var isSuspended = false

    #if DEBUG
        /// 仅供匿名可见窗口计数；直接读取当前像素视图，不以旧回调/缓存记录冒充已显示。
        var diagnosticHasImage: Bool {
            imageView.image != nil
        }

        var diagnosticHasPreview: Bool {
            imageView.image == nil && layer.contents != nil
        }

        var diagnosticShowsRetry: Bool {
            !retryButton.isHidden
        }

        private var diagnosticTaskPhase = "scheduled"

        var diagnosticLoadState: String {
            if imageView.image != nil {
                return "image"
            }
            if isSuspended {
                return "suspended"
            }
            if configuration?.request == nil {
                return "noRequest"
            }
            if let task {
                return task.isCancelled ? "cancelledTask" : "loading." + diagnosticTaskPhase
            }
            if finished {
                return "finishedWithoutImage"
            }
            return canLoad ? "idleWithoutImage" : "notVisible"
        }

        var diagnosticSource: String {
            let id = configuration?.request?.imageID ?? ""
            if id.hasPrefix("device-gallery-v1|") {
                return "deviceGallery"
            }
            if id.contains("|device-current|") {
                return "preferredPhotos"
            }
            return "other"
        }

        var diagnosticEngineCounts: (running: Int, queued: Int, demand: Int)? {
            configuration?.engine.map { ($0.runningCount, $0.queuedCount, $0.demandCount) }
        }
    #endif

    init() {
        super.init(frame: .zero)
        #if DEBUG
            GridThumbnailReuseDiagnostics.viewsCreated += 1
        #endif
        clipsToBounds = true
        isAccessibilityElement = false
        imageView.clipsToBounds = true
        addSubview(imageView)
        retryButton.tintColor = .secondaryLabel
        retryButton.accessibilityLabel = L10n.text("Retry image")
        retryButton.isHidden = true
        retryButton.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            if let media = configuration?.recovery?.media, media.secureRouteFailed {
                Task { await media.retryThumbnailRoute?() }
                return
            }
            retries = 0; finished = false; start()
        }, for: .touchUpInside)
        addSubview(retryButton)
    }

    @available(*, unavailable)
    required init?(coder _: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        imageView.transform = .identity
        imageView.frame = bounds
        let scale = configuration?.imageScale ?? 1
        imageView.transform = CGAffineTransform(scaleX: scale, y: scale)
        retryButton.frame = CGRect(x: bounds.midX - 22, y: bounds.midY - 22, width: 44, height: 44)
        start()
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window == nil {
            cancel()
        } else {
            start()
        }
    }

    func configure(_ value: NativeGridThumbnail) {
        #if DEBUG
            ThumbnailStageDiagnostics.shared?.record(assetID: value.assetID, stage: "view.configure")
        #endif
        let request = value.request
        let next = "\(value.assetID)|\(request?.imageID ?? "missing")|\(request?.options.rawValue ?? 0)|\(String(describing: request?.thumbnail))|\(ObjectIdentifier(value.pipeline))"
        configuration = value
        imageView.contentMode = value.contentMode == .fill ? .scaleAspectFill : .scaleAspectFit
        layer.cornerRadius = value.cornerRadius
        if identity != next {
            cancel(); identity = next; finished = false; retries = 0
            lastResponse = nil
            layer.contents = nil
            imageView.image = value.placeholder
            retryButton.isHidden = true
        }
        setNeedsLayout()
        if canLoad, finished, let response = lastResponse, task == nil {
            // A reused host can already show this image. Refresh the new cell's
            // transition/startup bookkeeping after SwiftUI has installed its root.
            let owner = generation
            task = Task { [weak self] in
                guard !Task.isCancelled, let self, generation == owner else { return }
                task = nil
                guard canLoad else { return }
                configuration?.didLoad(response, isScrolling)
            }
        }
        start()
    }

    func cancel() {
        generation = UUID()
        task?.cancel(); task = nil
    }

    func cancelGridThumbnailTask(clearImage: Bool) {
        isSuspended = true
        cancel()
        if clearImage {
            // Clear synchronously before a reused cell is shown. SwiftUI may
            // install its next request later in the frame.
            configuration = nil
            identity = nil
            layer.contents = nil
            lastResponse = nil
            imageView.image = nil
            retryButton.isHidden = true
        }
        if lastResponse == nil {
            // Revisiting a failed/incomplete item gets the same fresh retry
            // budget it had when offscreen roots were destroyed.
            finished = false
            retries = 0
        }
    }

    func resumeGridThumbnailTask() {
        isSuspended = false
        // UIKit 可先在暂停时配置、再由 willDisplay 恢复；已完成图片仍须回报当前单元格。
        // configure 保留相同请求的像素，并在可见/代际校验后异步回报，不重新加载资源。
        if finished, lastResponse != nil, let configuration {
            configure(configuration)
        }
        // The host can install its new SwiftUI root in the next layout pass.
        // Do not start the outgoing configuration synchronously here.
        setNeedsLayout()
    }

    private var canLoad: Bool {
        guard !isSuspended, window != nil else { return false }
        var ancestor: UIView? = self
        while let view = ancestor {
            if view.isHidden || view.alpha <= 0 {
                return false
            }
            ancestor = view.superview
        }
        return true
    }

    private var isScrolling: Bool {
        var parent = superview
        while let current = parent {
            if let scroll = current as? UIScrollView {
                return scroll.isTracking || scroll.isDragging || scroll.isDecelerating
            }
            parent = current.superview
        }
        return false
    }

    /// 缓存未命中时才订阅。地址若在旧请求执行期间就已就绪，立即用当前策略重建请求。
    private func recoverCacheMiss(owner: UUID) {
        guard generation == owner, canLoad, finished, lastResponse == nil,
              var value = configuration, let (media, descriptor) = value.recovery,
              media.pipeline === value.pipeline else { return }
        let endpoint = withObservationTracking {
            // 有可用预览时保留画面，由列表统一说明 TLS 失败。
            retryButton.isHidden = media.secureRouteFailed && (layer.contents != nil || imageView.image != nil)
            return media.activeAPIURL
        } onChange: { [weak self] in
            Task { @MainActor [weak self] in self?.recoverCacheMiss(owner: owner) }
        }
        guard endpoint != nil, let request = media.imageRequest(for: descriptor, priority: value.request?.priority ?? .high),
              !request.options.contains(.returnCacheDataDontLoad) else { return }
        value.request = request
        configure(value)
    }

    private func start() {
        guard canLoad, task == nil, !finished, let value = configuration, let request = value.request else { return }
        #if DEBUG
            ThumbnailStageDiagnostics.shared?.record(assetID: value.assetID, stage: "view.start")
        #endif
        let owner = UUID(); generation = owner
        retryButton.isHidden = true
        // A prepared memory hit needs no asynchronous image task or placeholder frame.
        // Defer only the bookkeeping callback to avoid publishing during SwiftUI updates.
        if !request.options.contains(.disableMemoryCacheReads),
           let image = value.pipeline.cache.cachedImage(for: request, caches: [.memory]), !image.isPreview
        {
            finished = true
            layer.contents = nil
            imageView.image = image.image
            let response = ImageResponse(container: image, request: request, cacheType: .memory)
            lastResponse = response
            #if DEBUG
                ThumbnailStageDiagnostics.shared?.record(assetID: value.assetID, stage: "view.memory")
            #endif
            task = Task { [weak self] in
                guard !Task.isCancelled, let self, generation == owner else { return }
                task = nil
                guard canLoad else { return }
                value.didLoad(response, isScrolling)
            }
            return
        }
        if imageView.image == nil, layer.contents == nil {
            layer.contents = TimelineThumbhashPreview.image(value.thumbhash)
        }
        #if DEBUG
            diagnosticTaskPhase = "scheduled"
        #endif
        task = Task { [weak self] in
            do {
                #if DEBUG
                    if self?.generation == owner {
                        self?.diagnosticTaskPhase = value.engine == nil ? "pipeline" : "engine"
                    }
                #endif
                let response: ImageResponse = if let engine = value.engine {
                    try await engine.response(for: request, pipeline: value.pipeline, priority: request.priority, diagnosticAssetID: value.assetID)
                } else {
                    try await value.pipeline.imageTask(with: request).response
                }
                try Task.checkCancellation()
                guard let self, generation == owner else { return }
                task = nil
                guard canLoad else { return }
                finished = true
                lastResponse = response
                layer.contents = nil
                imageView.image = response.image
                #if DEBUG
                    ThumbnailStageDiagnostics.shared?.record(assetID: value.assetID, stage: "view.delivered")
                #endif
                value.didLoad(response, isScrolling)
            } catch {
                guard !Task.isCancelled, let self, generation == owner else { return }
                task = nil
                if error is CancellationError {
                    #if DEBUG
                        ThumbnailStageDiagnostics.shared?.record(assetID: value.assetID, stage: "view.sourceCancelled")
                    #endif
                    return
                }
                if let error = error as? ImagePipeline.Error, case .cancelled = error {
                    #if DEBUG
                        ThumbnailStageDiagnostics.shared?.record(assetID: value.assetID, stage: "view.pipelineCancelled")
                    #endif
                    return
                }
                let sourcePending = (error as? LocalPhotoDisplayEvidencePending)
                    ?? ((error as? ImagePipeline.Error)?.dataLoadingError as? LocalPhotoDisplayEvidencePending)
                let pending = sourcePending != nil
                let capacityPending = error is ThumbnailEngine.Failure
                #if DEBUG
                    ThumbnailStageDiagnostics.shared?.record(assetID: value.assetID, stage: capacityPending ? "view.capacityPending" : pending ? "view.pending" : "view.failed")
                #endif
                // 队列满或来源尚在确认都不是终态。仅可见的当前配置继续退避等待，
                // 离屏/复用仍取消任务；冲突身份等拒绝不扩大原有重试预算。
                if capacityPending || sourcePending == .photoSourceNotConfirmed || (pending && retries < 3) {
                    #if DEBUG
                        diagnosticTaskPhase = capacityPending ? "capacityRetry" : "sourceRetry"
                    #endif
                    retries = min(3, retries + 1)
                    let delay = 250 * (1 << retries)
                    task = Task { [weak self] in
                        try? await Task.sleep(for: .milliseconds(delay))
                        guard !Task.isCancelled, let self, generation == owner else { return }
                        task = nil; start()
                    }
                } else {
                    finished = true
                    var offline = request.options.contains(.returnCacheDataDontLoad)
                    var reason: any Error = error
                    // 本机优先请求可能包裹远端 cache-only 失败，不应误画成联网重试。
                    for _ in 0 ..< 4 {
                        guard let failure = reason as? ImagePipeline.Error else { break }
                        if case .dataMissingInCache = failure {
                            offline = true; break
                        }
                        guard let underlying = failure.dataLoadingError else { break }
                        reason = underlying
                    }
                    retryButton.setImage(UIImage(systemName: offline ? "icloud.slash" : "arrow.clockwise"), for: .normal)
                    retryButton.isHidden = false
                    value.didFail(error)
                    if offline {
                        recoverCacheMiss(owner: owner)
                    }
                }
            }
        }
    }
}
