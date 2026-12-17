import Combine
import Nuke
import Observation
import OSLog
import SwiftUI
import UIKit

/// Session-owned bridge. Geometry is read on demand for viewer dismissal and
/// never published through SwiftUI for each pinch/scroll frame.
@MainActor
final class TimelineSemanticRuntime {
    weak var controller: TimelineSemanticCollectionController?
    var preparedOpeningCatalog: TimelineSemanticCatalog?
    var lastVisitedAssetID: String?
    var thumbnailPreheatPlan: TimelineResidencyPlan?
    fileprivate var browsingAnchor: TimelineRootReturnAnchor?

    func dismissalTarget(assetID: String, aspectRatio: Double) -> AssetViewerDismissalTarget? {
        controller?.dismissalTarget(assetID: assetID, aspectRatio: aspectRatio)
    }

    func openingSource(for asset: TimelineAssetSummary) -> (target: AssetViewerDismissalTarget, image: UIImage?)? {
        controller?.openingSource(for: asset)
    }

    func changeScale(coarser: Bool) {
        controller?.changeScale(coarser: coarser)
    }

    func beginViewerPresentation() {
        controller?.beginViewerPresentation()
    }

    func beginGrouping() {
        lastVisitedAssetID = nil
        controller?.captureRootReturnOrigin()
    }

    func prepareRootReturn(assetID: String? = nil) {
        controller?.prepareRootReturn(assetID: assetID ?? lastVisitedAssetID)
        lastVisitedAssetID = nil
    }
}

private struct TimelineRootReturnAnchor {
    let assetID: String
    let viewportFraction: CGFloat
    let atLatest: Bool
    let atTop: Bool
}

struct TimelineSemanticCollectionView: UIViewControllerRepresentable {
    let catalog: TimelineSemanticCatalog
    let revision: UInt64
    let scale: TimelineSemanticScale
    let media: MediaLibraryController
    var presenceRevision: Int = 0
    let namespace: Namespace.ID?
    let bottomClearance: CGFloat
    var alignsShortGridToTop = false
    var topClearance: CGFloat = 0
    var pinnedHeaderTopClearance: CGFloat?
    let runtime: TimelineSemanticRuntime
    let latestRequest: Int
    let isActive: Bool
    var includesDateCardsInPinch = true
    var isOpeningWindow = false
    var tracksStartupPhotos = false
    var openingStore: PhotosTimelineStore?
    var openingTileDisplayed: (() -> Void)?
    var scenePlan: TimelineScenePlan?
    var assetSelectionActive = false
    var selectedAssetIDs: Set<String> = []
    var toggleScene: (String) -> Bool = { _ in false }
    var hiddenThumbnailID: String?
    var hiddenLivePhotoID: String?
    var additionalHiddenThumbnailIDs: Set<String> = []
    var additionalHiddenBadgeIDs: Set<String> = []
    let selectAsset: (TimelineAssetSummary, [TimelineAssetSummary]) -> Void
    var applySelection: ([TimelineAssetSummary], [TimelineAssetSummary]) -> Void = { _, _ in }
    var previewAsset: TimelineAssetPreviewAction?
    let selectGroup: (PhotosRangeRoute, String?) -> Void
    let scaleChanged: (TimelineSemanticScale) -> Void
    var visibleDatesChanged: (TimelineVisiblePhotoDates?) -> Void = { _ in }
    var transitionScaleChanged: (TimelineSemanticScale) -> Void = { _ in }
    let scrolled: (CGFloat, CGFloat, Bool) -> Void
    let visibleAssetsChanged: ([TimelineAssetSummary], MediaPixelSize, TimelineSemanticScale) -> Void
    let refresh: () async -> Void
    var loadOlder: () async -> Void = {}
    var bottomPull: (() -> Void)?
    var focusChanged: (TimelineAssetSummary) -> Void = { _ in }

    /// 任何单张/批量选择模式都恢复原始投影，封面不能被暗中解释为整组资产选择。
    var effectiveScenePlan: TimelineScenePlan? {
        assetSelectionActive || isOpeningWindow || scale.isPhotoDensity ? nil : scenePlan
    }

    func makeUIViewController(context _: Context) -> TimelineSemanticCollectionController {
        let controller = TimelineSemanticCollectionController()
        runtime.controller = controller
        controller.updateFromSwiftUI(self)
        return controller
    }

    func updateUIViewController(_ controller: TimelineSemanticCollectionController, context _: Context) {
        runtime.controller = controller
        controller.updateFromSwiftUI(self)
    }

    static func dismantleUIViewController(_ controller: TimelineSemanticCollectionController, coordinator _: ()) {
        controller.stop()
    }
}

nonisolated enum TimelineLatestScrollPolicy {
    static func startOffset(distance: CGFloat, destination: CGFloat, minimumOffset: CGFloat, viewportHeight: CGFloat, reduceMotion: Bool) -> CGFloat {
        guard !reduceMotion else { return destination }
        let travel = min(max(0, distance), max(0, viewportHeight))
        return max(minimumOffset, destination - travel)
    }
}

nonisolated struct TimelineLatestScrollSpring {
    var position: CGFloat
    var velocity: CGFloat
    var destination: CGFloat

    mutating func advance(by elapsed: TimeInterval) -> Bool {
        // Analytic critically damped motion stays stable across variable refresh
        // rates and retains velocity when the destination changes.
        let frequency: CGFloat = 20
        let time = CGFloat(max(0, elapsed))
        let displacement = position - destination
        let coefficient = velocity + frequency * displacement
        let decay = exp(-frequency * time)
        position = destination + (displacement + coefficient * time) * decay
        velocity = (velocity - frequency * coefficient * time) * decay
        if abs(position - destination) < 0.5, abs(velocity) < 5 {
            position = destination
            velocity = 0
            return true
        }
        return false
    }
}

/// Predict only bounded thumbnail neighborhoods; no image work or full-library scan.
nonisolated enum TimelineThumbnailPreheatGeometry {
    static func regions(viewport: CGRect, velocity: CGFloat, landingY: CGFloat?, contentHeight: CGFloat) -> (nearby: CGRect, landing: CGRect) {
        let height = max(1, viewport.height)
        let speed = velocity.isFinite ? velocity : 0
        let knownLanding = landingY.flatMap { $0.isFinite ? $0 : nil }
        let proposed = knownLanding ?? (viewport.minY + speed * 0.22)
        let bounded = min(max(0, proposed), max(0, contentHeight - height))
        // Two spatial queries stay bounded even when the OS landing is far away.
        let travel = knownLanding == nil ? min(height * 6, max(-height * 6, bounded - viewport.minY)) : bounded - viewport.minY
        let predicted = viewport.offsetBy(dx: 0, dy: travel)
        return (viewport.insetBy(dx: 0, dy: -height * 1.25), predicted.insetBy(dx: 0, dy: -height * 0.35))
    }

    static func orderedIndices(_ candidates: [Int], frames: [CGRect], viewport: CGRect, velocity: CGFloat, landing: CGRect, limit: Int = 144) -> [Int] {
        let height = max(1, viewport.height)
        let direction: CGFloat = velocity == 0 ? 0 : (velocity < 0 ? -1 : 1)
        guard limit > 0 else { return [] }
        let center = viewport.midY
        let destination = landing.midY
        var seen = Set<Int>()
        var ranked: [(index: Int, score: CGFloat)] = []
        ranked.reserveCapacity(candidates.count)
        for index in candidates where frames.indices.contains(index) && seen.insert(index).inserted {
            let y = frames[index].midY
            let delta = y - center
            let nearby = abs(delta) / height + (delta * direction < 0 ? 1 : 0)
            let predicted = abs(y - destination) / height + 0.5
            ranked.append((index, min(nearby, predicted)))
        }
        ranked.sort { $0.score == $1.score ? $0.index < $1.index : $0.score < $1.score }
        return ranked.prefix(limit).map(\.index)
    }
}

private final class TimelineSemanticCollectionLayout: UICollectionViewLayout {
    private(set) var frames: [CGRect] = []
    private var frameIndex = TimelineFrameQueryIndex(frames: [])

    func installFrames(_ frames: [CGRect], preparedIndex: TimelineFrameQueryIndex? = nil) {
        self.frames = frames
        frameIndex = preparedIndex ?? TimelineFrameQueryIndex(frames: frames)
    }

    func intersectingIndices(in rect: CGRect) -> [Int] {
        frameIndex.indices(in: rect)
    }

    func focusedIndex(in viewport: CGRect, at point: CGPoint) -> Int? {
        frameIndex.nearestIndex(in: viewport, to: point, excluding: headerIndexSet)
    }

    var headerIndices: [Int] = [] {
        didSet { headerIndexSet = Set(headerIndices) }
    }

    private var headerIndexSet = Set<Int>()
    var pinnedHeaderTopInset: CGFloat = 0
    var height: CGFloat = 0

    override var collectionViewContentSize: CGSize {
        CGSize(width: collectionView?.bounds.width ?? 0, height: height)
    }

    override func layoutAttributesForElements(in rect: CGRect) -> [UICollectionViewLayoutAttributes]? {
        guard let collectionView, collectionView.numberOfSections > 0 else { return [] }
        let itemCount = collectionView.numberOfItems(inSection: 0)
        let top = collectionView.contentOffset.y + pinnedHeaderTopInset
        let pinned = TimelinePinnedDayHeaderGeometry.activeIndex(frames: frames, headers: headerIndices, top: top)
        var visible = intersectingIndices(in: rect)
        if let pinned, !visible.contains(pinned) {
            visible.append(pinned)
            visible.sort()
        }
        return visible.compactMap { index in
            guard index < itemCount else { return nil }
            let frame = index == pinned
                ? TimelinePinnedDayHeaderGeometry.frame(at: index, frames: frames, headers: headerIndices, top: top)
                : frames[index]
            guard frame.intersects(rect) else { return nil }
            return attributes(at: index, frame: frame)
        }
    }

    override func layoutAttributesForItem(at indexPath: IndexPath) -> UICollectionViewLayoutAttributes? {
        guard indexPath.section == 0, frames.indices.contains(indexPath.item),
              let collectionView, collectionView.numberOfSections > 0,
              indexPath.item < collectionView.numberOfItems(inSection: 0) else { return nil }
        let top = collectionView.contentOffset.y + pinnedHeaderTopInset
        let frame = headerIndexSet.contains(indexPath.item)
            ? TimelinePinnedDayHeaderGeometry.frame(at: indexPath.item, frames: frames, headers: headerIndices, top: top)
            : frames[indexPath.item]
        return attributes(at: indexPath.item, frame: frame)
    }

    override func shouldInvalidateLayout(forBoundsChange _: CGRect) -> Bool {
        !headerIndices.isEmpty
    }

    private func attributes(at index: Int, frame: CGRect) -> UICollectionViewLayoutAttributes {
        let indexPath = IndexPath(item: index, section: 0)
        let attributes = UICollectionViewLayoutAttributes(forCellWith: indexPath)
        attributes.frame = frame
        if headerIndexSet.contains(index) {
            attributes.zIndex = 10
        }
        return attributes
    }
}

@MainActor
final class TimelineSemanticCoverVisibility: ObservableObject {
    @Published private(set) var isVisible: Bool
    private var pendingChange: Task<Void, Never>?

    init(isVisible: Bool) {
        self.isVisible = isVisible
    }

    func setVisible(_ visible: Bool, deferred: Bool = false) {
        pendingChange?.cancel()
        pendingChange = nil
        guard isVisible != visible else { return }
        if deferred {
            pendingChange = Task { @MainActor [weak self] in
                guard !Task.isCancelled, let self else { return }
                pendingChange = nil
                isVisible = visible
            }
            return
        }
        isVisible = visible
    }
}

private struct TimelineSemanticObservedVisibility<Content: View>: View {
    @ObservedObject var visibility: TimelineSemanticCoverVisibility
    @ViewBuilder let content: (Bool) -> Content

    var body: some View {
        content(visibility.isVisible)
    }
}

/// Keep the logo separate from `image`: only decoded asset pixels may enter
/// handoffImages, and late asset deliveries must still see an empty image slot.
final class TimelineSemanticTransitionImageView: UIImageView {
    let placeholderView = UnimichCoverPlaceholderView(frame: .zero)

    override var image: UIImage? {
        didSet {
            placeholderView.isHidden = image != nil
            if image == nil {
                setNeedsLayout()
            }
        }
    }

    override init(image: UIImage?) {
        super.init(image: image)
        contentMode = .scaleAspectFill
        placeholderView.isHidden = image != nil
        addSubview(placeholderView)
    }

    func hidePlaceholderForHandoff() {
        placeholderView.isHidden = true
    }

    @available(*, unavailable)
    required init?(coder _: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        // 已有真实像素时占位图标不可见，不再为每帧变换测量日期/数量文字。
        if !placeholderView.isHidden {
            placeholderView.frame = bounds
            placeholderView.setNeedsLayout()
            placeholderView.layoutIfNeeded()
        }
    }
}

/// Visual effects must retain alpha 1 throughout their ancestor chain. Apply
/// coverage to a mask on the effect itself, which UIKit forwards to its layers.
private final class TimelineHeaderMaterialView: UIVisualEffectView {
    private let coverageMask = UIView()
    private(set) var coverage: CGFloat = 0

    override init(effect: UIVisualEffect?) {
        super.init(effect: effect)
        updateCoverageMask()
    }

    @available(*, unavailable)
    required init?(coder _: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func setCoverage(_ value: CGFloat) {
        let next = min(1, max(0, value))
        guard coverage != next else { return }
        coverage = next
        updateCoverageMask()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        if coverageMask.frame != bounds {
            updateCoverageMask()
        }
    }

    private func updateCoverageMask() {
        coverageMask.frame = bounds
        coverageMask.backgroundColor = UIColor.black.withAlphaComponent(coverage)
        // UIKit copies an effect mask. Reassign it when coverage or size changes.
        mask = coverageMask
    }
}

final class TimelineSemanticCollectionCell: UICollectionViewCell {
    private static let headerHorizontalInset: CGFloat = 16
    private static let headerBackgroundHorizontalPadding: CGFloat = 7
    private static let headerBackgroundVerticalPadding: CGFloat = 3
    private static let headerBackgroundMaximumOpacity: CGFloat = 0.72

    private(set) var coverVisibility: TimelineSemanticCoverVisibility?
    var coverAssetID: String?
    var coverImage: UIImage?
    var coverImageAssetID: String?
    var nodeID: String?
    private var hostingController: UIHostingController<AnyView>?
    private(set) var nativePhotoView: TimelineNativePhotoView?
    var usesNativePhotoContent: Bool {
        nativePhotoView?.isHidden == false
    }

    /// 单格自身负责点按及辅助功能，纯装饰子树没有独立焦点。场景展开按钮仍由 UIKit 枚举。
    override func focusItems(in rect: CGRect) -> [any UIFocusItem] {
        if usesNativePhotoContent, nativePhotoView?.hasFocusableControl == false {
            return []
        }
        return super.focusItems(in: rect)
    }

    private let selectionBadge = UIImageView()
    private let presenceBadge = UIImageView()
    private var displayedPresence: TimelineAssetPresence?
    private var headerTitleMaterialView: TimelineHeaderMaterialView?
    private var headerCountMaterialView: TimelineHeaderMaterialView?
    private let headerTitleLabel = UILabel()
    private let headerCountLabel = UILabel()
    private struct HeaderLabelMeasurement {
        let text: String?
        let font: UIFont?
        let height: CGFloat
        let size: CGSize
    }

    private var headerTitleMeasurement: HeaderLabelMeasurement?
    private var headerCountMeasurement: HeaderLabelMeasurement?
    private var headerNaturalY: CGFloat?
    private(set) var isPinnedHeader = false
    private(set) var hasContent = false
    #if DEBUG
        private(set) static var headerMaterialPairsCreated = 0
        private(set) var hostedRootUpdateCount = 0
        private(set) var photoContentUpdateCount = 0
    #endif

    override init(frame: CGRect) {
        super.init(frame: frame)
        headerTitleLabel.font = .preferredFont(forTextStyle: .headline)
        headerTitleLabel.textColor = .label
        headerTitleLabel.adjustsFontForContentSizeCategory = true
        headerCountLabel.font = .preferredFont(forTextStyle: .subheadline)
        headerCountLabel.textColor = .secondaryLabel
        headerCountLabel.adjustsFontForContentSizeCategory = true
        for label in [headerTitleLabel, headerCountLabel] {
            label.isHidden = true
            label.isUserInteractionEnabled = false
            contentView.addSubview(label)
        }
    }

    @available(*, unavailable)
    required init?(coder _: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func setSelection(active: Bool, selected: Bool) {
        selectionBadge.isHidden = !active
        guard active else {
            presenceBadge.isHidden = true
            accessibilityValue = nil
            return
        }
        selectionBadge.isUserInteractionEnabled = false
        selectionBadge.image = UIImage(systemName: selected ? "checkmark.circle.fill" : "circle",
                                       withConfiguration: UIImage.SymbolConfiguration(pointSize: 24, weight: .semibold))
        selectionBadge.tintColor = selected ? .systemBlue : .white
        selectionBadge.backgroundColor = UIColor.black.withAlphaComponent(0.3)
        selectionBadge.layer.cornerRadius = 14
        selectionBadge.clipsToBounds = true
        if selectionBadge.superview == nil {
            contentView.addSubview(selectionBadge)
        }
        contentView.bringSubviewToFront(selectionBadge)
        selectionBadge.frame = CGRect(x: max(0, contentView.bounds.width - 34), y: max(0, contentView.bounds.height - 34), width: 28, height: 28)
        accessibilityValue = active ? L10n.string(selected ? "Selected" : "Not selected") : nil
    }

    func setPresence(_ presence: TimelineAssetPresence?) {
        guard presence != displayedPresence || (presence != nil && presenceBadge.isHidden) else { return }
        displayedPresence = presence
        guard let presence else { presenceBadge.isHidden = true; return }
        let symbol: String, description: String
        switch presence {
        case .photos:
            symbol = "photo.fill"
            description = L10n.string("Photos library item, including iCloud optimized items")
        case .immichUnlinked:
            symbol = "cloud"
            description = L10n.string("Unimich display confirmed; no verified Photos association")
        case .pending:
            symbol = "ellipsis"
            description = L10n.string("Photo source has not been confirmed")
        }
        presenceBadge.image = UIImage(systemName: symbol,
                                      withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .semibold))
        presenceBadge.contentMode = .center
        presenceBadge.tintColor = presence == .photos ? .systemMint : .white
        presenceBadge.backgroundColor = UIColor.black.withAlphaComponent(0.48)
        presenceBadge.layer.cornerRadius = 11
        presenceBadge.clipsToBounds = true
        presenceBadge.isUserInteractionEnabled = false
        presenceBadge.isHidden = false
        presenceBadge.accessibilityLabel = description
        presenceBadge.isAccessibilityElement = true
        if presenceBadge.superview == nil {
            contentView.addSubview(presenceBadge)
        }
        contentView.bringSubviewToFront(presenceBadge)
        layoutPresenceBadge()
    }

    private func layoutPresenceBadge() {
        guard !presenceBadge.isHidden else { return }
        presenceBadge.frame = CGRect(x: 5, y: 5, width: 22, height: 22)
        contentView.bringSubviewToFront(presenceBadge)
    }

    var photoAccessibilityLabel: (() -> String)?
    var photoActions: (() -> [UIAccessibilityCustomAction])?

    override var accessibilityCustomActions: [UIAccessibilityCustomAction]? {
        get { photoActions?() ?? super.accessibilityCustomActions }
        set { photoActions = nil; super.accessibilityCustomActions = newValue }
    }

    override var accessibilityLabel: String? {
        get { photoAccessibilityLabel?() ?? super.accessibilityLabel }
        set { photoAccessibilityLabel = nil; super.accessibilityLabel = newValue }
    }

    func setNativePhotoContent(compact: Bool = false) -> TimelineNativePhotoView {
        #if DEBUG
            photoContentUpdateCount += 1
        #endif
        if let host = hostingController {
            host.willMove(toParent: nil); host.view.removeFromSuperview(); host.removeFromParent()
            hostingController = nil
        }
        if let photo = nativePhotoView, photo.isCompact != compact {
            photo.suspend(clearImage: true); photo.removeFromSuperview(); nativePhotoView = nil
        }
        if nativePhotoView == nil {
            let photo = TimelineNativePhotoView(compact: compact)
            contentView.insertSubview(photo, at: 0)
            nativePhotoView = photo
        }
        let photo = nativePhotoView!
        photo.isHidden = false; photo.frame = contentView.bounds
        coverVisibility = nil; preservesPhotoHost = false
        headerNaturalY = nil; isPinnedHeader = false
        headerTitleLabel.isHidden = true; headerCountLabel.isHidden = true
        headerTitleMaterialView?.setCoverage(0); headerCountMaterialView?.setCoverage(0)
        hasContent = true
        return photo
    }

    override func accessibilityActivate() -> Bool {
        guard usesNativePhotoContent, let nativePhotoView else { return super.accessibilityActivate() }
        nativePhotoView.performActivation(); return true
    }

    func setHostedContent(_ content: some View, parent: UIViewController,
                          coverVisibility: TimelineSemanticCoverVisibility? = nil,
                          preservesPhotoHost: Bool = false)
    {
        #if DEBUG
            hostedRootUpdateCount += 1
            ViewerOpeningDiagnostics.hostedGridRootChanged()
        #endif
        // The observer belongs to this hosted root, not the reusable UIKit cell.
        // Replacing content must not publish to the outgoing SwiftUI tree while
        // updateUIViewController is synchronously installing a new projection.
        nativePhotoView?.suspend(clearImage: true); nativePhotoView?.isHidden = true
        accessibilityCustomActions = nil
        self.coverVisibility = coverVisibility
        self.preservesPhotoHost = preservesPhotoHost
        headerNaturalY = nil
        headerTitleLabel.isHidden = true
        headerCountLabel.isHidden = true
        headerTitleMaterialView?.setCoverage(0)
        headerCountMaterialView?.setCoverage(0)
        isPinnedHeader = false
        clipsToBounds = true
        contentView.clipsToBounds = true
        let root = AnyView(content)
        if let hostingController {
            hostingController.rootView = root
        } else {
            let controller = UIHostingController(rootView: root)
            controller.safeAreaRegions = []
            controller.view.backgroundColor = .clear
            controller.view.clipsToBounds = true
            controller.view.frame = contentView.bounds
            controller.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            parent.addChild(controller)
            contentView.addSubview(controller.view)
            controller.didMove(toParent: parent)
            hostingController = controller
        }
        hostingController?.view.alpha = 1
        hostingController?.view.isHidden = false
        resumePhotoTasks()
        hasContent = true
    }

    func setHeaderContent(title: String, count: String, naturalY: CGFloat, pinned: Bool) {
        nativePhotoView?.suspend(clearImage: true); nativePhotoView?.isHidden = true
        accessibilityCustomActions = nil
        // Only date headers need backdrop effects. Photo cells outnumber headers
        // and must not allocate two unused blur/mask hierarchies during a fling.
        if headerTitleMaterialView == nil {
            let title = TimelineHeaderMaterialView(effect: UIBlurEffect(style: .systemUltraThinMaterial))
            let count = TimelineHeaderMaterialView(effect: UIBlurEffect(style: .systemUltraThinMaterial))
            for material in [title, count] {
                material.isUserInteractionEnabled = false
                material.clipsToBounds = true
                contentView.insertSubview(material, at: 0)
            }
            headerTitleMaterialView = title
            headerCountMaterialView = count
            #if DEBUG
                Self.headerMaterialPairsCreated += 1
            #endif
        }
        hostingController?.rootView = AnyView(EmptyView())
        hostingController?.view.alpha = 0
        coverVisibility = nil
        clipsToBounds = true
        contentView.clipsToBounds = true
        headerTitleLabel.text = title
        headerTitleLabel.isHidden = false
        headerTitleLabel.alpha = 1
        headerCountLabel.text = count
        headerCountLabel.isHidden = false
        headerCountLabel.alpha = 1
        headerNaturalY = naturalY
        isPinnedHeader = pinned
        hasContent = true
        setNeedsLayout()
    }

    func clearContent() {
        contentView.isHidden = false
        if usesNativePhotoContent, let nativePhotoView {
            nativePhotoView.suspend(); nativePhotoView.isHidden = true
        } else if preservesPhotoHost, let view = hostingController?.view {
            // Keep the bounded reusable photo view graph, but retire its work now.
            // Grouped cards still tear down their slideshow roots as before.
            cancelPhotoTasks(in: view)
            view.isHidden = true
        } else {
            hostingController?.rootView = AnyView(EmptyView())
        }
        coverVisibility = nil
        headerNaturalY = nil
        headerTitleLabel.text = nil
        headerTitleLabel.isHidden = true
        headerTitleLabel.alpha = 1
        headerCountLabel.text = nil
        headerCountLabel.isHidden = true
        headerCountLabel.alpha = 1
        headerTitleMaterialView?.setCoverage(0)
        headerCountMaterialView?.setCoverage(0)
        isPinnedHeader = false
        hasContent = false
    }

    private var preservesPhotoHost = false

    func retirePhotoIdentity() {
        nativePhotoView?.suspend(clearImage: true)
        if preservesPhotoHost, let view = hostingController?.view {
            cancelPhotoTasks(in: view, clearImage: true)
        }
    }

    private func cancelPhotoTasks(in view: UIView, clearImage: Bool = false) {
        if let thumbnail = view as? any GridThumbnailTaskCancelling {
            thumbnail.cancelGridThumbnailTask(clearImage: clearImage)
        }
        for child in view.subviews {
            cancelPhotoTasks(in: child, clearImage: clearImage)
        }
    }

    func resumePhotoTasks() {
        if usesNativePhotoContent {
            nativePhotoView?.resume(); return
        }
        guard preservesPhotoHost, let view = hostingController?.view else { return }
        func resume(_ view: UIView) {
            (view as? any GridThumbnailTaskCancelling)?.resumeGridThumbnailTask()
            for child in view.subviews {
                resume(child)
            }
        }
        resume(view)
    }

    var hostedSafeAreaRegions: SafeAreaRegions? {
        hostingController?.safeAreaRegions
    }

    var hostedViewFrame: CGRect? {
        hostingController?.view.frame
    }

    var hostedViewClipsToBounds: Bool {
        hostingController?.view.clipsToBounds == true
    }

    func setHeaderOpacity(_ opacity: CGFloat) {
        if headerNaturalY != nil {
            headerTitleLabel.alpha = opacity
            headerCountLabel.alpha = opacity
        }
    }

    func setHeaderBackgroundOpacity(_ opacity: CGFloat) {
        guard headerNaturalY != nil else { return }
        let subtleOpacity = opacity * Self.headerBackgroundMaximumOpacity
        headerTitleMaterialView?.setCoverage(subtleOpacity)
        headerCountMaterialView?.setCoverage(subtleOpacity)
    }

    func setPresentationVisible(_ visible: Bool) {
        let wasHidden = alpha <= 0 || contentView.isHidden
        if headerNaturalY != nil {
            // Hiding content preserves alpha 1 for the effect's ancestors.
            alpha = 1
            contentView.isHidden = !visible
        } else {
            contentView.isHidden = false
            alpha = visible ? 1 : 0
        }
        // 缩放退场只恢复透明度不会触发子视图布局；显式恢复当前图片请求。
        // 复用/离屏仍沿用原暂停与代际校验，不启动已退休的请求。
        if visible, wasHidden, window != nil {
            resumePhotoTasks()
        }
    }

    /// Geometry belongs to the deterministic collection layout. SwiftUI's
    /// hosted GeometryReader must not self-size cells during scrolling.
    override func preferredLayoutAttributesFitting(_ layoutAttributes: UICollectionViewLayoutAttributes) -> UICollectionViewLayoutAttributes {
        layoutAttributes
    }

    override func apply(_ layoutAttributes: UICollectionViewLayoutAttributes) {
        super.apply(layoutAttributes)
        guard let headerNaturalY else { return }
        let pinned = layoutAttributes.frame.minY > headerNaturalY + 0.5
        guard pinned != isPinnedHeader else { return }
        isPinnedHeader = pinned
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        if headerNaturalY != nil, let headerTitleMaterialView, let headerCountMaterialView {
            layoutHeaderLabel(headerTitleLabel, materialView: headerTitleMaterialView, trailing: false)
            layoutHeaderLabel(headerCountLabel, materialView: headerCountMaterialView, trailing: true)
        }
        nativePhotoView?.frame = contentView.bounds
        hostingController?.view.frame = contentView.bounds
        layoutPresenceBadge()
        if !selectionBadge.isHidden {
            contentView.bringSubviewToFront(selectionBadge)
            selectionBadge.frame = CGRect(x: max(0, contentView.bounds.width - 34), y: max(0, contentView.bounds.height - 34), width: 28, height: 28)
        }
    }

    private func layoutHeaderLabel(_ label: UILabel, materialView: UIVisualEffectView, trailing: Bool) {
        let cached = trailing ? headerCountMeasurement : headerTitleMeasurement
        let labelSize: CGSize
        if let cached, cached.text == label.text, cached.font === label.font, cached.height == contentView.bounds.height {
            labelSize = cached.size
        } else {
            // 初始字体已启用 Dynamic Type；字体对象或文字改变才重新测量，不在每帧创建 UIFont。
            let fitting = label.sizeThatFits(CGSize(width: .greatestFiniteMagnitude, height: contentView.bounds.height))
            labelSize = CGSize(width: ceil(fitting.width), height: ceil(fitting.height))
            let measurement = HeaderLabelMeasurement(text: label.text, font: label.font, height: contentView.bounds.height, size: labelSize)
            if trailing {
                headerCountMeasurement = measurement
            } else {
                headerTitleMeasurement = measurement
            }
        }
        label.frame = CGRect(
            x: trailing ? contentView.bounds.width - Self.headerHorizontalInset - labelSize.width : Self.headerHorizontalInset,
            y: (contentView.bounds.height - labelSize.height) / 2,
            width: labelSize.width,
            height: labelSize.height
        )
        materialView.frame = label.frame.insetBy(
            dx: -Self.headerBackgroundHorizontalPadding,
            dy: -Self.headerBackgroundVerticalPadding
        )
        materialView.layer.cornerRadius = materialView.bounds.height / 2
    }

    override func prepareForReuse() {
        super.prepareForReuse()
        clearContent()
        setSelection(active: false, selected: false)
        coverAssetID = nil
        coverImage = nil
        coverImageAssetID = nil
        nodeID = nil
        isAccessibilityElement = false
        accessibilityLabel = nil
        accessibilityIdentifier = nil
        accessibilityTraits = []
        accessibilityCustomActions = nil
        alpha = 1
        clipsToBounds = true
        contentView.clipsToBounds = true
    }

    isolated deinit {
        hostingController?.willMove(toParent: nil)
        hostingController?.view.removeFromSuperview()
        hostingController?.removeFromParent()
    }
}

nonisolated enum TimelineSemanticTransitionPolicy {
    static let sourceLimit = 64
    static let sourceOverscan: CGFloat = 0.15
    static let warmLimit = 64

    static func sourceIndexes(
        items: [TimelineSemanticProjection.Item],
        viewport: CGRect,
        focus: CGPoint,
        candidateIndexes: [Int]? = nil
    ) -> [Int] {
        let area = viewport.insetBy(dx: 0, dy: -viewport.height * sourceOverscan)
        let candidates = (candidateIndexes ?? Array(items.indices)).compactMap { index -> (offset: Int, element: TimelineSemanticProjection.Item)? in
            guard items.indices.contains(index), !items[index].isHeader, items[index].frame.intersects(area) else { return nil }
            return (index, items[index])
        }
        let visible = candidates.filter { $0.element.frame.intersects(viewport) }
        let visibleIndexes = Set(visible.map(\.offset))
        let overscan = candidates.filter { !visibleIndexes.contains($0.offset) }.sorted {
            hypot($0.element.frame.midX - focus.x, $0.element.frame.midY - focus.y)
                < hypot($1.element.frame.midX - focus.x, $1.element.frame.midY - focus.y)
        }
        return Array((visible + overscan).prefix(max(sourceLimit, visible.count)).map(\.offset))
    }

    static func warmIndexes(
        items: [TimelineSemanticProjection.Item],
        area: CGRect,
        focus: CGPoint,
        candidateIndexes: [Int]? = nil
    ) -> [Int] {
        (candidateIndexes ?? Array(items.indices)).compactMap { index -> (offset: Int, element: TimelineSemanticProjection.Item)? in
            guard items.indices.contains(index), !items[index].isHeader, items[index].frame.intersects(area) else { return nil }
            return (index, items[index])
        }.sorted {
            hypot($0.element.frame.midX - focus.x, $0.element.frame.midY - focus.y)
                < hypot($1.element.frame.midX - focus.x, $1.element.frame.midY - focus.y)
        }.prefix(warmLimit).map(\.offset)
    }
}

private final class TimelineSemanticCollectionSurface: UICollectionView, NativeTabPageGestureBlocking {
    override func focusItems(in rect: CGRect) -> [any UIFocusItem] {
        guard isUserInteractionEnabled else { return [] }
        let items = super.focusItems(in: rect)
        #if DEBUG
            LiveDeviceAcceptanceProbe.current?.recordFocusQuery(count: items.count)
        #endif
        return items
    }

    var blocksNativeRootPaging = false
}

@MainActor
final class TimelineSemanticCollectionController: UIViewController, UICollectionViewDataSource, UICollectionViewDelegate, UIGestureRecognizerDelegate {
    private static let signposter = OSSignposter(subsystem: "io.github.ender-wang.Remmich", category: "SemanticZoom")
    private var input: TimelineSemanticCollectionView?

    /// 独立目录的短网格从标题下开始。同步布局、缩放预热和后台投影必须使用相同的最小高度。
    private var projectionMinimumHeight: CGFloat {
        input?.alignsShortGridToTop == true ? 0 : max(0, collection.bounds.height - collection.contentInset.bottom)
    }

    /// Keep the installed geometry while a viewer/tab covers the grid.
    private var suspendedProjectionInput: TimelineSemanticCollectionView?
    private var viewerPresentationPending = false
    private var deferredInput: TimelineSemanticCollectionView?
    private var catalog: TimelineSemanticCatalog?
    private var revision: UInt64?
    private var scale: TimelineSemanticScale = .square
    private var projection: TimelineSemanticProjection?
    private var materializedAssetBounds: (minY: CGFloat, maxY: CGFloat)?
    private var completeProjections: [TimelineSemanticScale: CompleteProjection] = [:]
    private nonisolated struct SceneGeometryKey: Equatable, Sendable {
        let revision: UInt64
        let scene: UInt64?
        let scale: TimelineSemanticScale
        let size: CGSize
        let minimumHeight: CGFloat
        let isPhone: Bool
        let dark: Bool
        let owner: UUID
    }

    private var sceneGeometryTask: Task<Void, Never>?
    private var sceneGeometryKey: SceneGeometryKey?
    private var preparedSceneGeometry: (key: SceneGeometryKey, scenes: ResolvedTimelineScenes?, projection: CompleteProjection)?
    private var pendingSceneInput: TimelineSemanticCollectionView?

    private var resolvedScenes: ResolvedTimelineScenes?
    private var pendingSceneAnchor: (assetID: String, viewportY: CGFloat)?
    private var deferredAppearanceRebuild = false

    private nonisolated struct CompleteProjection: Sendable {
        let projection: TimelineSemanticProjection
        let frames: [CGRect]
        let frameIndex: TimelineFrameQueryIndex
        let verticalItems: [Int]
        let nodeItems: [Int]
        let headers: [Int]
        let identifiers: [String]
        let identitySequence: UUID
        let itemIndexes: [String: Int]
        let assetBounds: (minY: CGFloat, maxY: CGFloat)?

        init(_ projection: TimelineSemanticProjection, catalog: TimelineSemanticCatalog, matching source: CompleteProjection? = nil) {
            self.projection = projection
            let identifiers = projection.items.map(\.id)
            self.identifiers = identifiers
            // 只在准备执行器逐项确认身份及顺序；同一 token 证明可复用现有 diffable 快照。
            if let source, source.identifiers == identifiers {
                identitySequence = source.identitySequence
            } else {
                identitySequence = UUID()
            }
            var indexesByID = Dictionary(uniqueKeysWithValues: identifiers.enumerated().map { ($0.element, $0.offset) })
            // API身份与上传前后的稳定UI身份必须仍然定位到同一格。
            for (index, item) in projection.items.enumerated() where !item.isHeader && projection.scale.isAssets {
                indexesByID[catalog.assets[item.assetRange.lowerBound].id] = index
            }
            itemIndexes = indexesByID
            var bounds: (minY: CGFloat, maxY: CGFloat)?
            for item in projection.items where !item.isHeader {
                bounds = (min(bounds?.minY ?? item.frame.minY, item.frame.minY),
                          max(bounds?.maxY ?? item.frame.maxY, item.frame.maxY))
            }
            assetBounds = bounds
            frames = projection.items.map(\.frame)
            frameIndex = TimelineFrameQueryIndex(frames: frames)
            let indexes = projection.items.indices.filter { !projection.items[$0].isHeader }
            headers = projection.items.indices.filter { projection.items[$0].isHeader }
            nodeItems = indexes.sorted {
                let left = projection.items[$0].nodeIndex, right = projection.items[$1].nodeIndex
                return left == right ? $0 < $1 : left < right
            }
            verticalItems = projection.scale.isAssets ? indexes : indexes.sorted {
                projection.items[$0].frame.midY < projection.items[$1].frame.midY
            }
        }

        /// 照片节点按资产顺序排列；已折叠场景仍用所属范围解析焦点。
        func item(containing asset: Int) -> TimelineSemanticProjection.Item? {
            var low = 0, high = nodeItems.count
            while low < high {
                let middle = (low + high) / 2
                if projection.items[nodeItems[middle]].assetRange.upperBound <= asset {
                    low = middle + 1
                } else {
                    high = middle
                }
            }
            guard low < nodeItems.count else { return nil }
            let item = projection.items[nodeItems[low]]
            return item.assetRange.contains(asset) ? item : nil
        }

        /// 只物化窗口内节点；滚动扩窗不能每次遍历八万条完整布局。
        func items(in range: Range<Int>) -> [TimelineSemanticProjection.Item] {
            func boundary(_ node: Int) -> Int {
                var low = 0, high = nodeItems.count
                while low < high {
                    let middle = (low + high) / 2
                    if projection.items[nodeItems[middle]].nodeIndex < node {
                        low = middle + 1
                    } else {
                        high = middle
                    }
                }
                return low
            }
            let matches = nodeItems[boundary(range.lowerBound) ..< boundary(range.upperBound)]
            let visibleHeaders = headers.filter { projection.items[$0].assetRange.overlaps(range) }
            return (Array(matches) + visibleHeaders).sorted().map { projection.items[$0] }
        }

        func nearest(to y: CGFloat) -> TimelineSemanticProjection.Item? {
            guard !verticalItems.isEmpty else { return nil }
            var low = 0
            var high = verticalItems.count
            while low < high {
                let middle = (low + high) / 2
                if projection.items[verticalItems[middle]].frame.midY < y {
                    low = middle + 1
                } else {
                    high = middle
                }
            }
            return [max(0, low - 1), min(low, verticalItems.count - 1)].map {
                projection.items[verticalItems[$0]]
            }.min { abs($0.frame.midY - y) < abs($1.frame.midY - y) }
        }
    }

    private let layout = TimelineSemanticCollectionLayout()
    private var collection: UICollectionView!
    private var dataSource: UICollectionViewDiffableDataSource<Int, String>!
    private var lastSize = CGSize.zero
    private var lastOffset: CGFloat = 0
    private var lastLatestRequest = 0
    private var latestScrollSpring: TimelineLatestScrollSpring?
    private var latestScrollDisplayLink: CADisplayLink?
    private var startupPhotoDisplayLink: CADisplayLink?
    #if DEBUG
        private let scrollPerformanceDiagnostics = TimelineScrollPerformanceDiagnostics()
    #endif
    private var startupPhotoDisplayTicks = 0
    private var latestScrollTimestamp: CFTimeInterval?
    private var scrollSampleTimestamp: CFTimeInterval?
    private var scrollVelocity: CGFloat = 0
    private var scrollLandingY: CGFloat?
    private var lastPrefetchIDs: [String] = []
    private var lastVisibleIDs = Set<String>()
    private lazy var rangeSelectionPan = UIPanGestureRecognizer(target: self, action: #selector(dragSelected(_:)))
    private struct SelectionDrag {
        var plan: TimelineDragSelectionRange
        let baseline: Set<String>
        let selects: Bool
        let revision: UInt64
        let owner: UUID
    }

    private var selectionDrag: SelectionDrag?
    private var selectionDragPoint = CGPoint.zero
    private var selectionDragStartPoint = CGPoint.zero
    private var selectionScrollLink: CADisplayLink?
    private var selectionScrollTime: CFTimeInterval = 0
    private var selectionPresenceTask: Task<Void, Never>?
    private var selectionPresenceIDs = Set<String>()
    private var selectionPresenceOwner: UUID?
    private var gesture: TimelineSemanticZoomGesture?
    private var pinchCentroid = CGPoint.zero
    private var target: TimelineSemanticProjection?
    private var focusAssetIndex = 0
    private var preGroupingAnchor: TimelineRootReturnAnchor?
    private var pendingRootReturn: TimelineRootReturnAnchor?
    private var isUpdatingSwiftUI = false
    private var targetOffset: CGFloat = 0
    private(set) var animator: UIViewPropertyAnimator?
    private var transitionSurface: UIView?
    private var transitionMediaSurface: UIView?
    private var transitionItems: [TransitionItem] = []
    private var transitionHostingControllers: [UIViewController] = []
    private var transitionHostingControllerPool: [UIHostingController<AnyView>] = []
    private var transitionHostingControllerCursor = 0
    private var transitionHeaderPool: [TimelineSemanticCollectionCell] = []
    private var transitionHeaderCursor = 0
    private var transitionBadgePool: [TimelineNativePhotoChromeView] = []
    private var transitionBadgeCursor = 0
    private var transitionChromeControllers: [TransitionChromeKey: UIHostingController<AnyView>] = [:]
    private var transitionChromeKeysInUse = Set<TransitionChromeKey>()
    private var transitionChromeWarmTask: Task<Void, Never>?
    private var transitionChromeWarmGeneration: UInt64 = 0
    private(set) var windowExpansionTask: Task<Void, Never>?
    private var olderExpansionRearmOffset: CGFloat?
    private var newerExpansionRearmOffset: CGFloat?
    private var handoffImages: [String: UIImage] = [:]
    private var representativeAssets: [String: Int] = [:]
    private var isInstalling = false
    private(set) var installationCount = 0
    private(set) var snapshotApplicationCount = 0
    private var installedIdentitySequence: UUID?
    private var isExpanding = false
    private var hiddenThumbnailID: String?
    private var hiddenLivePhotoID: String?
    private var loadOlderTask: Task<Void, Never>?
    private var viewportTask: Task<Void, Never>?
    private var transitionWarmTask: Task<Void, Never>?
    private var transitionWarmGeneration = UUID()
    private var transitionProjectionTask: Task<Void, Never>?
    private var transitionProjectionGeneration = UUID()
    private var pendingPinchCommit: Bool?
    private var itemIndexes: [String: Int] = [:]
    private var lastPublishedTarget: MediaPixelSize?
    private var lastPublishedScale: TimelineSemanticScale?
    private var lastVisiblePhotoDates: TimelineVisiblePhotoDates?
    private var lastVisibleDateOwner: UUID?
    private var localTransitionTasks: [Task<Void, Never>] = []
    private var isPresentationCrossfading = false

    private struct TransitionItem {
        let view: UIView
        let start: CGRect
        var end: CGRect
        let incoming: Bool
        let disappears: Bool
        let startRadius: CGFloat
        let endRadius: CGFloat
        var isChrome = false
        var usesLayerTransform = false
        var relayoutsContent = false
        var startHeaderAppearance: HeaderAppearance?
        var endHeaderAppearance: HeaderAppearance?
    }

    private struct HeaderAppearance {
        let opacity: CGFloat
        let backgroundOpacity: CGFloat
    }

    private struct TransitionChromeKey: Hashable {
        let role: String
        let identity: String
        let signature: String
        let widthPixels: Int
        let heightPixels: Int
        let interfaceStyle: Int
        let contentSizeCategory: String
    }

    private struct TransitionChromePlan {
        let key: TransitionChromeKey
        let content: AnyView
        let size: CGSize
    }

    override func loadView() {
        view = UIView()
        view.backgroundColor = .clear
        collection = TimelineSemanticCollectionSurface(frame: .zero, collectionViewLayout: layout)
        collection.backgroundColor = .clear
        collection.contentInsetAdjustmentBehavior = .never
        collection.automaticallyAdjustsScrollIndicatorInsets = false
        collection.alwaysBounceVertical = true
        collection.delegate = self
        collection.register(TimelineSemanticCollectionCell.self, forCellWithReuseIdentifier: "semantic")
        collection.register(TimelineSemanticCollectionCell.self, forCellWithReuseIdentifier: "semanticHeader")
        dataSource = UICollectionViewDiffableDataSource<Int, String>(collectionView: collection) { [weak self] collection, path, _ in
            self?.collectionView(collection, cellForItemAt: path)
        }
        view.addSubview(collection)
        let pinch = UIPinchGestureRecognizer(target: self, action: #selector(pinched(_:)))
        pinch.delegate = self
        pinch.name = "timeline-semantic-pinch"
        pinch.cancelsTouchesInView = true
        collection.addGestureRecognizer(pinch)
        rangeSelectionPan.minimumNumberOfTouches = 1
        rangeSelectionPan.maximumNumberOfTouches = 1
        rangeSelectionPan.delegate = self
        rangeSelectionPan.cancelsTouchesInView = true
        rangeSelectionPan.isEnabled = false
        collection.addGestureRecognizer(rangeSelectionPan)
        bottomPullPan.maximumNumberOfTouches = 1
        bottomPullPan.cancelsTouchesInView = false
        bottomPullPan.delegate = self
        view.addGestureRecognizer(bottomPullPan)
        // 横向起手归拖选，竖向起手立即失败并交回普通滚动，不同时移动内容和选区。
        collection.panGestureRecognizer.require(toFail: rangeSelectionPan)
        collection.panGestureRecognizer.maximumNumberOfTouches = 1
        let refreshControl = UIRefreshControl()
        refreshControl.addTarget(self, action: #selector(refreshRequested), for: .valueChanged)
        collection.refreshControl = refreshControl
        collection.accessibilityCustomActions = [
            UIAccessibilityCustomAction(name: "Show Fewer Items", target: self, selector: #selector(coarsen)),
            UIAccessibilityCustomAction(name: "Show More Items", target: self, selector: #selector(refine)),
        ]
        registerForTraitChanges([UITraitUserInterfaceStyle.self]) { (controller: TimelineSemanticCollectionController, _: UITraitCollection) in
            controller.rebuildForAppearance()
        }
        NotificationCenter.default.addObserver(self, selector: #selector(interrupted), name: UIApplication.willResignActiveNotification, object: nil)
        NotificationCenter.default.addObserver(self, selector: #selector(restoreDeferredAppearance), name: UIApplication.didBecomeActiveNotification, object: nil)
        NotificationCenter.default.addObserver(self, selector: #selector(receivedMemoryWarning), name: UIApplication.didReceiveMemoryWarningNotification, object: nil)
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        restoreDeferredAppearance()
        scheduleStartupPhotoDisplayCheck()
    }

    #if DEBUG
        override func viewWillDisappear(_ animated: Bool) {
            super.viewWillDisappear(animated)
            scrollPerformanceDiagnostics.stop()
        }
    #endif

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        guard view.bounds.width > 0, view.bounds.height > 0 else { return }
        let changed = lastSize != view.bounds.size
        guard changed else { return }
        // Chrome can change only the viewport height. A tall timeline's item
        // geometry still has the same width/column layout; rebuilding 90k frames
        // here stalls both scrolling and viewer presentation.
        let nextSize = view.bounds.size
        let minimumHeight = max(collection.bounds.height, nextSize.height) - collection.contentInset.bottom
        if lastSize.width == nextSize.width,
           (lastSize.width < lastSize.height) == (nextSize.width < nextSize.height),
           let projection, projection.height > minimumHeight
        {
            let latest = isAtLatest
            let offset = collection.contentOffset.y
            isInstalling = true
            collection.frame = view.bounds
            lastSize = nextSize
            let bottom = max(-collection.contentInset.top, layout.height - nextSize.height + collection.contentInset.bottom)
            collection.contentOffset.y = latest ? bottom : min(bottom, max(-collection.contentInset.top, offset))
            lastOffset = collection.contentOffset.y
            completeProjections = completeProjections.filter { $0.value.projection.height > minimumHeight }
            layout.invalidateLayout()
            isInstalling = false
            updateVisibleHeaderAppearances()
            return
        }
        cancelLatestScroll()
        let focus = focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY))
        let focusY = focus.map { $0.frame.midY - collection.contentOffset.y }
        let sourceHeight = max(1, collection.bounds.height)
        let wasAtLatest = isAtLatest
        let wasAtTop = collection.contentOffset.y <= -collection.contentInset.top + 1
        collection.frame = view.bounds
        gesture = nil
        completePresentationCleanup()
        lastSize = view.bounds.size
        completeProjections.removeAll()
        guard let catalog else { return }
        if let anchor = pendingRootReturn, scale.isAssets, input?.isActive == true,
           let asset = catalog.assetIndexes[anchor.assetID]
        {
            install(makeProjection(scale: scale, focus: asset), focusing: asset,
                    viewportY: anchor.viewportFraction * collection.bounds.height,
                    latest: anchor.atLatest, alignTop: anchor.atTop && !anchor.atLatest)
            pendingRootReturn = nil
            return
        }
        let asset = focus.map(representativeIndex) ?? max(0, catalog.assets.count - 1)
        let next = makeProjection(scale: scale, focus: asset)
        install(next, focusing: asset, viewportY: focusY.map { $0 / sourceHeight * view.bounds.height },
                latest: focus == nil || wasAtLatest, alignTop: wasAtTop && !wasAtLatest)
        if catalog.assets.isEmpty || (input?.isOpeningWindow == true && layout.height <= collection.bounds.height) {
            loadOlderIfNeeded()
        }
    }

    private func rebuildForAppearance() {
        guard UIApplication.shared.applicationState == .active, viewIfLoaded?.window != nil else {
            deferredAppearanceRebuild = true
            return
        }
        deferredAppearanceRebuild = false
        guard catalog != nil, lastSize.width > 0 else { return }
        completeProjections.removeAll()
        interrupted()
        let focus = focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY))
        let asset = focus.map(representativeIndex) ?? max(0, catalog!.assets.count - 1)
        let wasAtTop = collection.contentOffset.y <= -collection.contentInset.top + 1
        install(makeProjection(scale: scale, focus: asset), focusing: asset,
                viewportY: focus.map { $0.frame.midY - collection.contentOffset.y },
                latest: isAtLatest, alignTop: wasAtTop && !isAtLatest)
    }

    @objc private func restoreDeferredAppearance() {
        guard deferredAppearanceRebuild else { return }
        rebuildForAppearance()
    }

    /// State setters during presentation can synchronously re-enter SwiftUI before
    /// isActive becomes false. Freeze geometry before the first setter, not after.
    func beginViewerPresentation() {
        viewerPresentationPending = true
        collection.isUserInteractionEnabled = false
    }

    func updateFromSwiftUI(_ value: TimelineSemanticCollectionView) {
        #if DEBUG
            let workStartedAt = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("GridUpdate", seconds: CACurrentMediaTime() - workStartedAt) }
        #endif
        isUpdatingSwiftUI = true
        defer { isUpdatingSwiftUI = false }
        update(value)
    }

    func update(_ value: TimelineSemanticCollectionView) {
        loadViewIfNeeded()
        defer {
            scheduleNativePhotoObservation()
            if needsVisibleRefresh {
                scheduleVisibleRefresh()
            }
        }
        if !value.isActive || !value.assetSelectionActive || value.revision != revision
            || value.scale != scale || input?.media !== value.media
        {
            finishSelectionDrag()
        }
        rangeSelectionPan.isEnabled = value.isActive && value.assetSelectionActive && value.scale.isAssets
        (collection as? TimelineSemanticCollectionSurface)?.blocksNativeRootPaging = value.isActive && value.assetSelectionActive
        #if DEBUG
            if !value.isActive || (!value.scale.isAssets && animator == nil && gesture == nil && transitionSurface == nil) {
                scrollPerformanceDiagnostics.stop()
            }
        #endif
        if gesture != nil || animator != nil {
            deferredInput = value
            if !value.isActive {
                interrupted()
            }
            return
        }
        let previousVisibility = input
        if !value.isActive || viewerPresentationPending, let installed = suspendedProjectionInput ?? input,
           projection != nil, installed.scale == value.scale, installed.media === value.media
        {
            suspendedProjectionInput = installed
            if !value.isActive {
                viewerPresentationPending = false
            }
            input = value
            cancelSelectionPresence()
            collection.isUserInteractionEnabled = false
            collection.accessibilityElementsHidden = true
            cancelLatestScroll()
            updateSourceVisibility(value, previous: previousVisibility)
            for cell in collection.visibleCells {
                (cell as? TimelineSemanticCollectionCell)?.coverVisibility?.setVisible(false, deferred: isUpdatingSwiftUI)
            }
            return
        }
        // Compare against the projection that is actually installed, not the newest
        // covered-grid input. This applies catalog/scene/inset changes once on return.
        let resumingProjection = suspendedProjectionInput != nil
        let previous = suspendedProjectionInput ?? input
        suspendedProjectionInput = nil
        let sceneChanged = previous?.effectiveScenePlan?.revision != value.effectiveScenePlan?.revision
            || previous?.assetSelectionActive != value.assetSelectionActive
        let geometryNeedsPreparation = (value.catalog.assets.count > 2048
            && (revision != value.revision || (previous?.isOpeningWindow == true && !value.isOpeningWindow)))
            || (value.catalog.count(at: value.scale) > 2048 && completeProjections[value.scale] == nil)
        if sceneChanged || geometryNeedsPreparation, value.isActive, previous?.isActive == true,
           !resumingProjection || (geometryNeedsPreparation && scale == value.scale && previous?.media === value.media),
           previous?.assetSelectionActive == value.assetSelectionActive,
           projection != nil, revision == value.revision || geometryNeedsPreparation,
           scale == value.scale || geometryNeedsPreparation, lastSize.width > 0
        {
            let key = SceneGeometryKey(revision: value.revision, scene: value.effectiveScenePlan?.revision,
                                       scale: value.scale, size: lastSize,
                                       minimumHeight: value.alignsShortGridToTop ? 0 : max(0, collection.bounds.height - value.bottomClearance),
                                       isPhone: traitCollection.userInterfaceIdiom == .phone,
                                       dark: traitCollection.userInterfaceStyle == .dark, owner: value.media.management.generation)
            pendingSceneInput = value
            if preparedSceneGeometry?.key != key {
                // 详情覆盖期间目录可能更新。先恢复仍在屏幕上的旧布局和来源缩略图，
                // 让整库布局走已有后台准备流程，避免松手时在主线程同步计算全部照片。
                if var installed = previous, scale == value.scale, installed.media === value.media {
                    installed.hiddenThumbnailID = value.hiddenThumbnailID
                    installed.hiddenLivePhotoID = value.hiddenLivePhotoID
                    installed.additionalHiddenThumbnailIDs = value.additionalHiddenThumbnailIDs
                    installed.additionalHiddenBadgeIDs = value.additionalHiddenBadgeIDs
                    input = installed
                    if resumingProjection {
                        collection.isUserInteractionEnabled = true
                        collection.accessibilityElementsHidden = false
                        scheduleStartupPhotoDisplayCheck()
                    }
                    updateSourceVisibility(installed, previous: previousVisibility)
                }
                if sceneGeometryKey != key {
                    sceneGeometryTask?.cancel()
                    sceneGeometryKey = key
                    let catalog = value.catalog, plan = value.effectiveScenePlan
                    let sourceProjection = completeProjections[value.scale]
                    sceneGeometryTask = Task { [weak self] in
                        guard let result = try? await Self.prepareSceneGeometry(catalog: catalog, plan: plan, key: key, matching: sourceProjection),
                              !Task.isCancelled, let self, sceneGeometryKey == key,
                              value.media.management.generation == key.owner else { return }
                        preparedSceneGeometry = (key, result.0, result.1)
                        sceneGeometryTask = nil
                        if !collection.isDragging, !collection.isDecelerating, input?.isActive == true,
                           let pendingSceneInput
                        {
                            update(pendingSceneInput)
                        }
                    }
                }
                return
            }
        } else {
            // Visibility/selection/catalog transitions keep their immediate lifecycle
            // contract. An old preparation cannot replace a returning grid's input.
            sceneGeometryTask?.cancel(); sceneGeometryTask = nil
            sceneGeometryKey = nil; preparedSceneGeometry = nil; pendingSceneInput = nil
        }
        let extendingWindow = previous?.isOpeningWindow == true && value.isOpeningWindow && revision != value.revision
        let completesOpeningWindow = previous?.isOpeningWindow == true && !value.isOpeningWindow
        if completesOpeningWindow, value.isActive, collection.isDragging || collection.isDecelerating {
            deferredInput = value
            return
        }
        if completesOpeningWindow {
            deferredInput = nil
        }
        input = value
        // Selection-only changes update UIKit badges, never recreate image roots or projections.
        if previous?.selectedAssetIDs != value.selectedAssetIDs || previous?.assetSelectionActive != value.assetSelectionActive {
            for cell in collection.visibleCells {
                guard let cell = cell as? TimelineSemanticCollectionCell else { continue }
                cell.setSelection(active: value.assetSelectionActive && cell.coverAssetID != nil && scale.isAssets,
                                  selected: cell.coverAssetID.map(value.selectedAssetIDs.contains) ?? false)
            }
        }
        if previous?.presenceRevision != value.presenceRevision {
            selectionPresenceIDs = []
            if previous?.revision == value.revision {
                scheduleVisibleRefresh()
            }
        }
        refreshSelectionPresence()
        if previous == nil, pendingRootReturn == nil {
            pendingRootReturn = value.runtime.browsingAnchor
        }
        if !resumingProjection, pendingRootReturn == nil, pendingSceneAnchor == nil, let previous, revision == value.revision, scale == value.scale,
           previous.isOpeningWindow == value.isOpeningWindow,
           previous.isActive == value.isActive, previous.latestRequest == value.latestRequest,
           previous.hiddenThumbnailID == value.hiddenThumbnailID, previous.hiddenLivePhotoID == value.hiddenLivePhotoID,
           previous.additionalHiddenThumbnailIDs == value.additionalHiddenThumbnailIDs,
           previous.additionalHiddenBadgeIDs == value.additionalHiddenBadgeIDs,
           previous.effectiveScenePlan?.revision == value.effectiveScenePlan?.revision,
           previous.assetSelectionActive == value.assetSelectionActive,
           abs(previous.bottomClearance - value.bottomClearance) < 0.5,
           abs(previous.topClearance - value.topClearance) < 0.5,
           abs((previous.pinnedHeaderTopClearance ?? previous.topClearance)
               - (value.pinnedHeaderTopClearance ?? value.topClearance)) < 0.5,
           previous.media === value.media
        {
            if scale.isPhotoDensity, lastVisibleDateOwner == value.media.management.generation,
               let dates = lastVisiblePhotoDates
            {
                // SwiftUI 的范围状态可能在来源恢复时重置；把已核验视口回传给当前消费者。
                let owner = value.media.management.generation
                Task { @MainActor [weak self] in
                    guard let current = self?.input, current.media.management.generation == owner else { return }
                    current.visibleDatesChanged(dates)
                }
            }
            return
        }
        collection.isUserInteractionEnabled = value.isActive
        collection.accessibilityElementsHidden = !value.isActive
        let oldFocus = focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY))
        let oldFocusAsset = oldFocus.flatMap { item in catalog.map { $0.assets[representativeIndex(item)] } }
        let focusY = oldFocus.map { $0.frame.midY - collection.contentOffset.y }
        let latest = projection == nil || isAtLatest
        let wasAtTop = collection.contentOffset.y <= -collection.contentInset.top + 1
        let needsCatalog = revision != value.revision || completesOpeningWindow
        let needsScenes = previous?.effectiveScenePlan?.revision != value.effectiveScenePlan?.revision
            || previous?.assetSelectionActive != value.assetSelectionActive
        if needsCatalog || needsScenes {
            completeProjections.removeAll()
        }
        catalog = value.catalog
        revision = value.revision
        if needsCatalog || needsScenes {
            if let prepared = preparedSceneGeometry {
                resolvedScenes = prepared.scenes
            } else {
                resolvedScenes = value.effectiveScenePlan.map { ResolvedTimelineScenes(plan: $0, catalog: value.catalog) }
            }
        }
        let needsScale = scale != value.scale
        scale = value.scale
        let bottomInsetChanged = abs(collection.contentInset.bottom - value.bottomClearance) > 0.5
        let largestMinimumHeight = max(0, collection.bounds.height - min(collection.contentInset.bottom, value.bottomClearance))
        let bottomAlignmentChanged = bottomInsetChanged && (projection?.height ?? 0) <= largestMinimumHeight
        if bottomInsetChanged {
            // Only a short, bottom-aligned projection depends on this clearance.
            // Full-library geometry must survive compact-tab-bar changes.
            completeProjections = completeProjections.filter { $0.value.projection.height > largestMinimumHeight }
        }
        if let prepared = preparedSceneGeometry {
            completeProjections[value.scale] = prepared.projection
            preparedSceneGeometry = nil; pendingSceneInput = nil; sceneGeometryKey = nil
        }
        let topInsetChanged = abs(collection.contentInset.top - value.topClearance) > 0.5
        let pinnedInset = value.pinnedHeaderTopClearance ?? value.topClearance
        let pinnedInsetChanged = abs(layout.pinnedHeaderTopInset - pinnedInset) > 0.5
        let latestRequested = value.latestRequest != lastLatestRequest
        lastLatestRequest = value.latestRequest
        let jumpToLatest = latestRequested && value.isActive && (previous != nil || pendingRootReturn == nil)
        if !jumpToLatest, needsCatalog || needsScale || bottomInsetChanged || !value.isActive {
            cancelLatestScroll()
        }
        let oldOffsetY = collection.contentOffset.y
        let oldBottomGap = max(0, layout.height - oldOffsetY - collection.bounds.height + collection.contentInset.bottom)
        isInstalling = true
        collection.contentInset = UIEdgeInsets(top: value.topClearance, left: 0, bottom: value.bottomClearance, right: 0)
        layout.pinnedHeaderTopInset = pinnedInset
        collection.verticalScrollIndicatorInsets = UIEdgeInsets(
            top: value.topClearance + TimelineSemanticProjection.topPadding,
            left: 0,
            bottom: value.bottomClearance + TimelineSemanticProjection.bottomPadding,
            right: 0
        )
        if bottomInsetChanged, !bottomAlignmentChanged {
            let bottom = max(-value.topClearance, layout.height - collection.bounds.height + value.bottomClearance)
            collection.contentOffset.y = latest ? bottom : min(bottom, max(-value.topClearance, oldOffsetY))
            lastOffset = collection.contentOffset.y
        }
        if (topInsetChanged || pinnedInsetChanged) && !bottomInsetChanged {
            let shortDirectory = value.alignsShortGridToTop && layout.height + value.topClearance + value.bottomClearance <= collection.bounds.height
            collection.contentOffset.y = shortDirectory || (wasAtTop && !latest) ? -value.topClearance : oldOffsetY
            lastOffset = collection.contentOffset.y
            layout.invalidateLayout()
        }
        isInstalling = false
        if topInsetChanged || pinnedInsetChanged {
            updateVisibleHeaderAppearances()
        }
        let projectionMissing = projection == nil
        if needsCatalog || needsScale {
            representativeAssets = [:]
        }
        // A latest request can arrive in the same SwiftUI transaction as a new
        // catalog. Build its final destination once instead of installing the
        // old focus and immediately replacing it with the newest window.
        if let anchor = pendingRootReturn, scale.isAssets, value.isActive, !value.catalog.assets.isEmpty,
           value.catalog.assetIndexes[anchor.assetID] == nil
        {
            pendingRootReturn = preGroupingAnchor.flatMap {
                value.catalog.assetIndexes[$0.assetID] != nil ? $0 : nil
            }
        }
        if let anchor = pendingSceneAnchor, scale.isAssets, value.isActive,
           let original = value.catalog.assetIndexes[anchor.assetID], lastSize.width > 0
        {
            let focus = resolvedScenes?.visibleAnchor(for: original) ?? original
            install(makeProjection(scale: scale, focus: focus), focusing: focus, viewportY: anchor.viewportY,
                    latest: false, refreshContents: true)
            pendingSceneAnchor = nil
            pendingRootReturn = nil
        } else if let anchor = pendingRootReturn, scale.isAssets, value.isActive,
                  let focus = value.catalog.assetIndexes[anchor.assetID], lastSize.width > 0
        {
            install(makeProjection(scale: scale, focus: focus), focusing: focus,
                    viewportY: anchor.viewportFraction * collection.bounds.height,
                    latest: anchor.atLatest, refreshContents: needsCatalog,
                    alignTop: anchor.atTop && !anchor.atLatest && !completesOpeningWindow)
            pendingRootReturn = nil
        } else if jumpToLatest {
            pendingRootReturn = nil
            if latestScrollSpring != nil, !needsCatalog, !needsScale {
                // The same running spring already targets latest. Repeated
                // retaps must not reinstall its window or reset its velocity.
            } else if lastSize.width > 0 {
                let velocity = latestScrollSpring?.velocity
                    ?? (scrollSampleTimestamp.map { CACurrentMediaTime() - $0 < 0.15 } == true ? scrollVelocity : 0)
                cancelLatestScroll()
                let focus = max(0, value.catalog.assets.count - 1)
                install(makeProjection(scale: scale, focus: focus), focusing: focus, viewportY: nil, latest: true,
                        refreshContents: needsCatalog)
                if previous != nil {
                    settleLatestScroll(distance: needsCatalog || needsScale ? collection.bounds.height : oldBottomGap, velocity: velocity)
                }
            }
        } else if needsCatalog || needsScale || needsScenes || projectionMissing || bottomAlignmentChanged {
            let focus = oldFocusAsset.flatMap { asset -> Int? in
                if let index = value.catalog.assetIndexes[asset.id] {
                    return index
                }
                // 仅看照片时，原中心视频可能被过滤。沿原排序定位相邻照片，避免跳回最新。
                let assets = value.catalog.assets
                guard asset.mediaKind == .video, !assets.isEmpty else { return nil }
                var lower = 0, upper = assets.count
                while lower < upper {
                    let middle = lower + (upper - lower) / 2
                    if assets[middle].isOrdered(before: asset) {
                        lower = middle + 1
                    } else {
                        upper = middle
                    }
                }
                return min(lower, assets.count - 1)
            } ?? max(0, value.catalog.assets.count - 1)
            if lastSize.width > 0 {
                install(makeProjection(scale: scale, focus: focus, range: needsCatalog || needsScale || needsScenes || projectionMissing ? nil : projection?.nodeRange),
                        focusing: focus, viewportY: focusY, latest: latest && !needsScale,
                        refreshContents: needsCatalog || needsScenes, alignTop: wasAtTop && !latest && !needsScale && !completesOpeningWindow && !extendingWindow)
            }
        }
        updateSourceVisibility(value, previous: previousVisibility)
        let activityChanged = previousVisibility?.isActive != value.isActive
        if activityChanged, value.isActive {
            publishViewport()
            scheduleStartupPhotoDisplayCheck()
        }
        if topInsetChanged, !bottomInsetChanged {
            publishViewport()
        }
        if value.isOpeningWindow, value.isActive, collection.bounds.height > 0, layout.height <= collection.bounds.height {
            loadOlderIfNeeded()
        }
    }

    /// Scene responses may arrive during a fling. Compute immutable full-library
    /// geometry off MainActor; install its bounded window only after scrolling ends.
    @concurrent private static func prepareSceneGeometry(catalog: TimelineSemanticCatalog, plan: TimelineScenePlan?,
                                                         key: SceneGeometryKey, matching source: CompleteProjection? = nil) async throws -> (ResolvedTimelineScenes?, CompleteProjection)
    {
        try Task.checkCancellation()
        let scenes = plan.map { ResolvedTimelineScenes(plan: $0, catalog: catalog) }
        let original = TimelineSemanticProjection.complete(catalog: catalog, scale: key.scale, size: key.size,
                                                           isPhone: key.isPhone, dark: key.dark)
        try Task.checkCancellation()
        let geometry = scenes.map { TimelineSceneGeometry.apply(to: original, scenes: $0, size: key.size,
                                                                isPhone: key.isPhone, dark: key.dark) } ?? original
        let result = CompleteProjection(geometry.bottomAligned(minimumHeight: key.minimumHeight), catalog: catalog, matching: source)
        try Task.checkCancellation()
        return (scenes, result)
    }

    /// A hero needs only its source/badge roots changed, not a new grid snapshot.
    private func updateSourceVisibility(_ value: TimelineSemanticCollectionView, previous: TimelineSemanticCollectionView?) {
        let hiddenChanged = hiddenThumbnailID != value.hiddenThumbnailID || hiddenLivePhotoID != value.hiddenLivePhotoID
            || previous?.additionalHiddenThumbnailIDs != value.additionalHiddenThumbnailIDs
            || previous?.additionalHiddenBadgeIDs != value.additionalHiddenBadgeIDs
        var changedHiddenIDs = (previous?.additionalHiddenThumbnailIDs ?? []).symmetricDifference(value.additionalHiddenThumbnailIDs)
        changedHiddenIDs.formUnion((previous?.additionalHiddenBadgeIDs ?? []).symmetricDifference(value.additionalHiddenBadgeIDs))
        if hiddenThumbnailID != value.hiddenThumbnailID {
            changedHiddenIDs.formUnion([hiddenThumbnailID, value.hiddenThumbnailID].compactMap(\.self))
        }
        if hiddenLivePhotoID != value.hiddenLivePhotoID {
            changedHiddenIDs.formUnion([hiddenLivePhotoID, value.hiddenLivePhotoID].compactMap(\.self))
        }
        hiddenThumbnailID = value.hiddenThumbnailID
        hiddenLivePhotoID = value.hiddenLivePhotoID
        let activityChanged = previous?.isActive != value.isActive
        // Asset roots do not consume isActive. Their UIKit interaction/accessibility was already
        // updated above; only source/badge visibility changes need to replace a hosted root.
        // Grouped covers still receive activity so an obscured slideshow stops immediately.
        if !changedHiddenIDs.isEmpty || (!scale.isAssets && (hiddenChanged || activityChanged)) {
            for path in collection.indexPathsForVisibleItems {
                if scale.isAssets {
                    guard let cell = collection.cellForItem(at: path) as? TimelineSemanticCollectionCell,
                          let id = cell.coverAssetID ?? cell.nodeID, changedHiddenIDs.contains(id) else { continue }
                }
                configure(path)
            }
        }
    }

    private var isAtLatest: Bool {
        guard let projection, let catalog else { return true }
        return projection.nodeRange.upperBound == catalog.count(at: scale)
            && layout.height - collection.contentOffset.y - collection.bounds.height + collection.contentInset.bottom < 24
    }

    private func settleLatestScroll(distance: CGFloat, velocity: CGFloat) {
        let destination = collection.contentOffset
        let start = TimelineLatestScrollPolicy.startOffset(
            distance: distance, destination: destination.y, minimumOffset: -collection.contentInset.top,
            viewportHeight: collection.bounds.height,
            reduceMotion: UIAccessibility.isReduceMotionEnabled
        )
        guard destination.y - start > 1 else { return }
        // Only the destination window is materialized. Settle through its last
        // viewport instead of scrolling through unmaterialized history.
        isInstalling = true
        collection.setContentOffset(CGPoint(x: destination.x, y: start), animated: false)
        collection.layoutIfNeeded()
        lastOffset = start
        scrollSampleTimestamp = nil
        isInstalling = false
        latestScrollSpring = .init(position: start, velocity: velocity, destination: destination.y)
        latestScrollTimestamp = nil
        let link = CADisplayLink(target: self, selector: #selector(advanceLatestScroll(_:)))
        latestScrollDisplayLink = link
        link.add(to: .main, forMode: .common)
    }

    private func cancelLatestScroll() {
        latestScrollDisplayLink?.invalidate()
        latestScrollDisplayLink = nil
        latestScrollSpring = nil
        latestScrollTimestamp = nil
    }

    @objc private func advanceLatestScroll(_ link: CADisplayLink) {
        guard var spring = latestScrollSpring, input?.isActive == true,
              !collection.isTracking, !collection.isDragging else { cancelLatestScroll(); return }
        if UIAccessibility.isReduceMotionEnabled {
            cancelLatestScroll()
            collection.setContentOffset(CGPoint(x: 0, y: spring.destination), animated: false)
            publishScrollGestureBoundary()
            publishViewport()
            return
        }
        let elapsed = latestScrollTimestamp.map { link.timestamp - $0 } ?? link.duration
        latestScrollTimestamp = link.timestamp
        let finished = spring.advance(by: elapsed)
        let bounded = min(max(-collection.contentInset.top, spring.position),
                          max(0, layout.height - collection.bounds.height + collection.contentInset.bottom))
        if bounded != spring.position {
            spring.position = bounded
            spring.velocity = 0
        }
        latestScrollSpring = spring
        collection.setContentOffset(CGPoint(x: 0, y: spring.position), animated: false)
        if finished {
            cancelLatestScroll()
            scrollVelocity = 0
            publishScrollGestureBoundary()
            publishViewport()
        }
    }

    private func makeProjection(scale: TimelineSemanticScale, focus: Int, range: Range<Int>? = nil) -> TimelineSemanticProjection {
        #if DEBUG
            let workStartedAt = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("ProjectionBuild", seconds: CACurrentMediaTime() - workStartedAt) }
        #endif
        let interval = Self.signposter.beginInterval("ProjectionBuild", id: Self.signposter.makeSignpostID())
        defer { Self.signposter.endInterval("ProjectionBuild", interval) }
        let complete = completeProjection(at: scale)
        // UICollectionView already virtualizes cells. Keep asset metadata positions
        // stable across fast scrolling instead of rebasing a 180-item window.
        // No images or hosting controllers are materialized by this metadata array.
        if scale.isAssets {
            return complete
        }
        let indexed = completeProjections[scale]
        return complete.window(
            catalog: catalog!, focusAssetIndex: focus, size: lastSize,
            isPhone: traitCollection.userInterfaceIdiom == .phone, requestedRange: range, scenes: scale.isAssets ? resolvedScenes : nil,
            selectItems: indexed.map { cache in { range in cache.items(in: range) } }
        )
    }

    private func completeProjection(at scale: TimelineSemanticScale) -> TimelineSemanticProjection {
        #if DEBUG
            let workStartedAt = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("CompleteProjection", seconds: CACurrentMediaTime() - workStartedAt) }
        #endif
        if let cached = completeProjections[scale] {
            return cached.projection
        }
        let original = TimelineSemanticProjection.complete(
            catalog: catalog!, scale: scale, size: lastSize,
            isPhone: traitCollection.userInterfaceIdiom == .phone,
            dark: traitCollection.userInterfaceStyle == .dark
        )
        let geometry = resolvedScenes.map {
            TimelineSceneGeometry.apply(to: original, scenes: $0, size: lastSize,
                                        isPhone: traitCollection.userInterfaceIdiom == .phone, dark: traitCollection.userInterfaceStyle == .dark)
        } ?? original
        let complete = geometry.bottomAligned(minimumHeight: projectionMinimumHeight)
        // Keep the active and neighboring scales warm without retaining every
        // full-library asset layout after traversing the zoom ladder.
        if completeProjections.count >= 3,
           let furthest = completeProjections.keys.max(by: {
               abs($0.rawValue - self.scale.rawValue) < abs($1.rawValue - self.scale.rawValue)
           })
        {
            completeProjections.removeValue(forKey: furthest)
        }
        completeProjections[scale] = CompleteProjection(complete, catalog: catalog!, matching: completeProjections[self.scale])
        return complete
    }

    /// Full asset grids reuse their prepared spatial index. Date-card windows
    /// remain bounded, so their fallback never scans the full asset catalog.
    private func projectionIndexes(_ value: TimelineSemanticProjection, in area: CGRect) -> [Int] {
        if value.scale.isAssets, let prepared = completeProjections[value.scale] {
            return prepared.frameIndex.indices(in: area)
        }
        return value.items.indices.filter { value.items[$0].frame.intersects(area) }
    }

    private func offset(for next: TimelineSemanticProjection, focus: Int, viewportY: CGFloat?, latest: Bool) -> CGFloat {
        let height = max(next.height, projectionMinimumHeight)
        let maximum = max(-collection.contentInset.top, height - collection.bounds.height + collection.contentInset.bottom)
        let target = next.scale.isAssets ? resolvedScenes?.visibleAnchor(for: focus) ?? focus : focus
        guard !latest else { return maximum }
        let focused = next.scale.isAssets
            ? completeProjections[next.scale]?.item(containing: target)
            : next.items.first(where: { !$0.isHeader && $0.assetRange.contains(target) })
        guard let item = focused else { return maximum }
        return min(maximum, max(-collection.contentInset.top, item.frame.midY - (viewportY ?? collection.bounds.height / 2)))
    }

    private func install(_ next: TimelineSemanticProjection, focusing focus: Int, viewportY: CGFloat?, latest: Bool,
                         refreshContents: Bool = false, alignTop: Bool = false)
    {
        #if DEBUG
            let workStartedAt = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("CollectionInstall", seconds: CACurrentMediaTime() - workStartedAt) }
        #endif
        if !next.scale.isAssets {
            captureRootReturnOrigin()
        }
        installationCount += 1
        let interval = Self.signposter.beginInterval("CollectionInstall", id: Self.signposter.makeSignpostID())
        defer { Self.signposter.endInterval("CollectionInstall", interval) }
        isInstalling = true
        let oldScale = projection?.scale
        let prepared = next.scale.isAssets ? completeProjections[next.scale] : nil
        // 元数据更新仍逐格重新配置，但同一身份/顺序不重载网格、清掉已显示图片。
        // 大目录的逐项比较在准备执行器完成；小目录仅作有界比较。
        let reusesSnapshot = oldScale?.isAssets == true && next.scale.isAssets
            && ((prepared != nil && prepared?.identitySequence == installedIdentitySequence)
                || (next.items.count <= 2048 && projection?.items.count == next.items.count
                    && projection?.items.map(\.id) == next.items.map(\.id)))
        let replaceScaleBehindTransition = !reusesSnapshot && oldScale != nil && oldScale != next.scale && transitionSurface != nil
        let oldIDs = !replaceScaleBehindTransition && (oldScale != next.scale || refreshContents)
            ? Set(collection.indexPathsForVisibleItems.compactMap { itemIdentity(at: $0) }) : []
        if oldScale != next.scale || refreshContents {
            olderExpansionRearmOffset = nil
            newerExpansionRearmOffset = nil
        }
        projection = next
        // 整库索引随不可变投影复用；松手提交只安装缓存，不重复遍历九万条元数据。
        if let prepared {
            materializedAssetBounds = prepared.assetBounds
            itemIndexes = prepared.itemIndexes
        } else {
            materializedAssetBounds = nil
            for item in next.items where !item.isHeader {
                let previous = materializedAssetBounds
                materializedAssetBounds = (min(previous?.minY ?? item.frame.minY, item.frame.minY),
                                           max(previous?.maxY ?? item.frame.maxY, item.frame.maxY))
            }
            itemIndexes = Dictionary(uniqueKeysWithValues: next.items.enumerated().map { ($0.element.id, $0.offset) })
        }
        scale = next.scale
        layout.installFrames(prepared?.frames ?? next.items.map(\.frame), preparedIndex: prepared?.frameIndex)
        layout.headerIndices = prepared?.headers ?? []
        layout.height = max(next.height, projectionMinimumHeight)
        let y = alignTop ? -collection.contentInset.top : offset(for: next, focus: focus, viewportY: viewportY, latest: latest)
        UIView.performWithoutAnimation {
            let applyInterval = Self.signposter.beginInterval("SnapshotApply", id: Self.signposter.makeSignpostID())
            #if DEBUG
                let applyIntervalStartedAt = CACurrentMediaTime()
            #endif
            if next.scale.isAssets {
                // 照片位置与稳定身份已有完整不可变索引；原生数据源只查询可见单元格，
                // 不在每次日期卡片返回时让 diffable 重新安装九万条身份。
                if collection.dataSource !== self {
                    collection.dataSource = self
                }
                if !reusesSnapshot {
                    collection.reloadData()
                }
            } else {
                let changingDataSource = collection.dataSource === self
                if collection.dataSource !== dataSource {
                    collection.dataSource = dataSource
                }
                var snapshot = NSDiffableDataSourceSnapshot<Int, String>()
                snapshot.appendSections([0])
                snapshot.appendItems(next.items.map(\.id))
                if changingDataSource || replaceScaleBehindTransition || next.items.count > 2048 {
                    // 切换数据源必须完整重载小型卡片窗口，不能对另一数据源的旧计数做 batch diff。
                    dataSource.applySnapshotUsingReloadData(snapshot)
                } else {
                    dataSource.apply(snapshot, animatingDifferences: false)
                }
            }
            if !reusesSnapshot {
                snapshotApplicationCount += 1
                installedIdentitySequence = prepared?.identitySequence
            }
            Self.signposter.endInterval("SnapshotApply", applyInterval)
            #if DEBUG
                scrollPerformanceDiagnostics.recordWork("SnapshotApply", seconds: CACurrentMediaTime() - applyIntervalStartedAt)
            #endif
            let layoutInterval = Self.signposter.beginInterval("CollectionLayout", id: Self.signposter.makeSignpostID())
            #if DEBUG
                let layoutIntervalStartedAt = CACurrentMediaTime()
            #endif
            layout.invalidateLayout()
            collection.contentOffset = CGPoint(x: 0, y: y)
            collection.layoutIfNeeded()
            Self.signposter.endInterval("CollectionLayout", layoutInterval)
            #if DEBUG
                scrollPerformanceDiagnostics.recordWork("CollectionLayout", seconds: CACurrentMediaTime() - layoutIntervalStartedAt)
            #endif
            if !replaceScaleBehindTransition, oldScale != next.scale || refreshContents {
                let configureInterval = Self.signposter.beginInterval("VisibleCellConfigure", id: Self.signposter.makeSignpostID())
                #if DEBUG
                    let configureIntervalStartedAt = CACurrentMediaTime()
                #endif
                for path in collection.indexPathsForVisibleItems {
                    if let id = itemIdentity(at: path), oldIDs.contains(id) {
                        configure(path)
                    }
                }
                Self.signposter.endInterval("VisibleCellConfigure", configureInterval)
                #if DEBUG
                    scrollPerformanceDiagnostics.recordWork("VisibleCellConfigure", seconds: CACurrentMediaTime() - configureIntervalStartedAt)
                #endif
            }
        }
        lastOffset = y
        isInstalling = false
        updateVisibleHeaderAppearances()
        let viewportInterval = Self.signposter.beginInterval("ViewportPublish", id: Self.signposter.makeSignpostID())
        publishViewport()
        Self.signposter.endInterval("ViewportPublish", viewportInterval)
    }

    /// 当前已安装投影的稳定身份；原生和卡片数据源共用同一位置/身份合同。
    func itemIdentity(at path: IndexPath) -> String? {
        guard path.section == 0, let projection, projection.items.indices.contains(path.item) else { return nil }
        return projection.items[path.item].id
    }

    func collectionView(_: UICollectionView, numberOfItemsInSection _: Int) -> Int {
        projection?.items.count ?? 0
    }

    func collectionView(_ collectionView: UICollectionView, cellForItemAt indexPath: IndexPath) -> UICollectionViewCell {
        let isHeader = projection?.items.indices.contains(indexPath.item) == true
            && projection?.items[indexPath.item].isHeader == true
        let cell = collectionView.dequeueReusableCell(withReuseIdentifier: isHeader ? "semanticHeader" : "semantic", for: indexPath)
        configure(indexPath, cell: cell as? TimelineSemanticCollectionCell)
        return cell
    }

    private func configure(_ path: IndexPath, cell supplied: TimelineSemanticCollectionCell? = nil) {
        #if DEBUG
            let workStartedAt = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("CellConfigure", seconds: CACurrentMediaTime() - workStartedAt) }
        #endif
        guard let input, let catalog, let projection, projection.items.indices.contains(path.item),
              let cell = supplied ?? collection.cellForItem(at: path) as? TimelineSemanticCollectionCell else { return }
        let item = projection.items[path.item]
        if cell.nodeID != item.id {
            cell.retirePhotoIdentity()
            cell.coverImage = nil
            cell.coverImageAssetID = nil
        }
        cell.contentView.isUserInteractionEnabled = true
        cell.clipsToBounds = true
        cell.contentView.clipsToBounds = true
        cell.isAccessibilityElement = false
        cell.accessibilityIdentifier = nil
        cell.accessibilityLabel = nil
        cell.accessibilityTraits = []
        cell.nodeID = item.id
        let assetIndex = representativeIndex(item)
        let asset = catalog.assets[assetIndex]
        let coversVisible = input.isActive && gesture == nil && transitionSurface == nil
        if item.isHeader {
            let date = catalog.assets[item.assetRange.lowerBound].timelineLocalDate
            let displayedY = layout.layoutAttributesForItem(at: path)?.frame.minY ?? item.frame.minY
            let initiallyPinned = displayedY > item.frame.minY + 0.5
            cell.setHeaderContent(
                title: dayHeaderTitle(date),
                count: "\(item.assetRange.count.formatted()) items",
                naturalY: item.frame.minY,
                pinned: initiallyPinned
            )
            cell.setHeaderOpacity(headerOpacity(at: path.item))
            cell.setHeaderBackgroundOpacity(headerBackgroundOpacity(at: path.item))
        } else if scale.isAssets {
            #if DEBUG
                ThumbnailStageDiagnostics.shared?.record(assetID: asset.id, stage: "cell.configure")
            #endif
            cell.coverAssetID = asset.id
            configureNativePhoto(cell, asset: asset, assetIndex: assetIndex, item: item, input: input)
        } else {
            let group = catalog.groups[scale]![item.nodeIndex]
            let coverCount = min(TimelineGroupedCatalogEntry.coverLimit, item.assetRange.count)
            var covers = (0 ..< coverCount).map { slot in
                catalog.assets[item.assetRange.lowerBound + slot * (item.assetRange.count - 1) / max(1, coverCount - 1)]
            }
            covers.removeAll { $0.id == asset.id }
            covers.insert(asset, at: 0)
            // 日/月封面优先复用组内已验证本机关联；只看有界候选，不为滚动扫描整库。
            let localCover = item.assetRange.prefix(64).lazy.map { catalog.assets[$0] }.first {
                input.media.localMediaMatches.hasLocalPhotoIdentity(assetID: $0.id, revision: $0.thumbnailRevision)
            } ?? covers.first {
                input.media.localMediaMatches.hasLocalPhotoIdentity(assetID: $0.id, revision: $0.thumbnailRevision)
            }
            if let localCover {
                covers.removeAll { $0.id == localCover.id }
                covers.insert(localCover, at: 0)
            }
            let coverRevisions = Dictionary(uniqueKeysWithValues: covers.map { ($0.id, $0.thumbnailRevision) })
            let motion = TimelineRangeCoverMotion(
                rotates: !(scale == .day && item.isFeatured),
                durationScale: item.isFeatured && scale != .day ? 1.5 : 1,
                initialDelay: Double(TimelineRangeMosaicPlanner.stableSeed(item.id) % 1000) / 1000 * TimelineCoverAnimation.cycleDuration
            )
            cell.coverAssetID = asset.id
            let contentID = "\(item.id):\(revision ?? 0)"
            let placeholderImage = handoffImages[item.id]
            let coverVisibility = TimelineSemanticCoverVisibility(isVisible: coversVisible)
            cell.setHostedContent(
                TimelineSemanticObservedVisibility(visibility: coverVisibility) { [weak self, weak cell] visible in
                    PhotosRangeCard(title: group.route.navigationTitle, count: group.assets.count,
                                    systemImage: "calendar", assets: covers, media: input.media,
                                    motion: motion, externallyVisible: visible,
                                    placeholderImage: placeholderImage,
                                    imageLoaded: { [weak self, weak cell] assetID, image in
                                        guard let self, let cell, let thumbnailRevision = coverRevisions[assetID] else { return }
                                        groupCoverDidLoad(image, assetID: assetID, thumbnailRevision: thumbnailRevision,
                                                          nodeID: item.id, cell: cell)
                                    },
                                    onCoverChanged: { [weak cell] assetID in
                                        guard cell?.nodeID == item.id else { return }
                                        if cell?.coverAssetID != assetID {
                                            cell?.coverImage = nil
                                            cell?.coverImageAssetID = nil
                                        }
                                        cell?.coverAssetID = assetID
                                    })
                                    .id(contentID)
                },
                parent: self, coverVisibility: coverVisibility
            )
            cell.isAccessibilityElement = true
            cell.accessibilityLabel = "\(group.route.navigationTitle), \(group.assets.count) items"
            cell.accessibilityTraits = .button
        }
        cell.setSelection(active: input.assetSelectionActive && !item.isHeader && scale.isAssets,
                          selected: input.selectedAssetIDs.contains(asset.id))
        cell.setPresence(input.assetSelectionActive && !item.isHeader && scale.isAssets ? input.media.selectionPresence(for: asset) : nil)
        cell.setPresentationVisible(transitionSurface == nil || (isPresentationCrossfading && !item.isHeader))
        if scale.isAssets, collection.indexPathsForVisibleItems.contains(path) {
            cell.resumePhotoTasks()
        }
    }

    private func configureNativePhoto(_ cell: TimelineSemanticCollectionCell, asset: TimelineAssetSummary, assetIndex: Int,
                                      item: TimelineSemanticProjection.Item, input: TimelineSemanticCollectionView)
    {
        // 单格异步回调只持有所需媒体服务；不能让每个请求继续保留整份旧输入/大图库。
        let media = input.media
        let descriptor = TimelineAssetThumbnail.thumbnailDescriptor(for: asset, points: max(item.frame.width, item.frame.height), scale: traitCollection.displayScale)
        let photo = cell.setNativePhotoContent(compact: scale.isPhotoDensity && item.frame.width < 54)
        let configuration = NativeGridThumbnail(assetID: asset.id, request: media.imageRequest(for: descriptor, priority: .high),
                                                pipeline: media.pipeline ?? .shared, contentMode: scale.isPhotoDensity ? .fill : .fit, cornerRadius: 0,
                                                imageScale: scale.isPhotoDensity ? 1 : TimelineThumbnailGeometry.imageScale(aspectRatio: asset.aspectRatio,
                                                                                                                            containerAspectRatio: item.frame.width / max(1, item.frame.height), naturalAspectProgress: 0),
                                                placeholder: handoffImages[item.id], didLoad: { [weak self, weak cell] response, scrolling in
                                                    guard let self, let cell, cell.nodeID == item.id, cell.coverAssetID == asset.id else { return }
                                                    media.recordThumbnailUICompletion(.success(response), descriptor: descriptor, deliveredDuringScroll: scrolling)
                                                    media.retainTimelineThumbnail(response.container, descriptor: descriptor, cacheType: response.cacheType)
                                                    cell.coverImage = response.image; cell.coverImageAssetID = asset.id
                                                    scheduleStartupPhotoDisplayCheck()
                                                    #if DEBUG
                                                        LiveDeviceAcceptanceProbe.current?.homeImageDelivered(id: asset.id)
                                                    #endif
                                                }, didFail: { error in
                                                    media.recordThumbnailUICompletion(.failure(error), descriptor: descriptor)
                                                }, engine: media.thumbnailEngine, thumbhash: asset.thumbhash, recovery: (media, descriptor))
        let group = resolvedScenes?.covers[assetIndex]
        let syncState = media.gallerySyncState(for: asset)
        photo.configure(image: configuration, asset: asset,
                        hiddenImage: input.hiddenThumbnailID == asset.id || input.additionalHiddenThumbnailIDs.contains(asset.id),
                        hiddenBadges: input.hiddenLivePhotoID == asset.id || input.additionalHiddenBadgeIDs.contains(asset.id),
                        saved: media.exports.saved(asset), downloading: media.exports.isDownloading(asset),
                        syncState: syncState,
                        group: group, originalDate: sceneMemberDate(at: assetIndex),
                        activate: { [weak self] in self?.activateAsset(asset.id) },
                        preview: { [weak self, weak cell] in
                            guard let self, gesture == nil, animator == nil, let current = self.input,
                                  current.isActive, !current.assetSelectionActive,
                                  let currentCatalog = catalog, let index = currentCatalog.assetIndexes[asset.id],
                                  currentCatalog.assets[index].thumbnailRevision == asset.thumbnailRevision else { return }
                            current.previewAsset?.open(currentCatalog.assets[index], cell?.coverImage,
                                                       Array(currentCatalog.assets[max(0, index - 80) ..< min(currentCatalog.assets.count, index + 81)].reversed()))
                        }, toggleScene: { [weak self] in self?.toggleSceneGroup(at: asset.id) })
        cell.isAccessibilityElement = true
        // VoiceOver读取时才格式化日期；密集网格安装不为每个小格提前创建日期字符串。
        cell.photoAccessibilityLabel = { TimelineNativePhotoView.label(for: asset) + ", " + L10n.string(syncState.title) }
        cell.accessibilityIdentifier = "asset-\(asset.id)"
        cell.accessibilityTraits = .button
        // 与日期标签相同，仅在辅助功能读取时创建当前照片的操作。
        let canPreview = input.previewAsset != nil
        let expanded = group?.expanded
        cell.photoActions = { [weak photo] in
            var actions: [UIAccessibilityCustomAction] = []
            if canPreview {
                actions.append(UIAccessibilityCustomAction(name: L10n.string("Preview")) { [weak photo] _ in photo?.performPreview(); return true })
            }
            if let expanded {
                let title = L10n.string(expanded ? "Collapse scene group" : "Expand scene group")
                actions.append(UIAccessibilityCustomAction(name: title) { [weak photo] _ in photo?.performSceneToggle(); return true })
            }
            return actions
        }
    }

    /// One UIKit adapter observes bounded visible demand; photo views receive values only.
    private struct PhotoObservationKey: Equatable {
        let media: ObjectIdentifier
        let catalog: ObjectIdentifier
        let revision: UInt64
        let visibleIDs: Set<String>
    }

    private var nativePhotoObservationKey: PhotoObservationKey?
    private var nativePhotoObservationOwner = UUID()
    private var nativePhotoObservationScheduled = false

    // 同步检查点与媒体观察会同时失效。合并同一轮刷新，分帧处理当前仍可见的格子。
    private var visibleRefreshTask: Task<Void, Never>?
    private var needsVisibleRefresh = false

    private func scheduleVisibleRefresh() {
        needsVisibleRefresh = true
        guard visibleRefreshTask == nil, input?.isActive == true else { return }
        visibleRefreshTask = Task { @MainActor [weak self] in
            guard let self else { return }
            defer { visibleRefreshTask = nil }
            while needsVisibleRefresh, !Task.isCancelled, input?.isActive == true {
                needsVisibleRefresh = false
                let paths = collection.indexPathsForVisibleItems
                var start = CACurrentMediaTime()
                for path in paths {
                    guard !Task.isCancelled else { return }
                    guard input?.isActive == true else { needsVisibleRefresh = true; return }
                    if collection.cellForItem(at: path) != nil {
                        configure(path)
                    }
                    if CACurrentMediaTime() - start > 0.002 {
                        try? await Task.sleep(for: .milliseconds(8))
                        start = CACurrentMediaTime()
                    }
                }
            }
        }
    }

    private func scheduleNativePhotoObservation() {
        guard !nativePhotoObservationScheduled else { return }
        nativePhotoObservationScheduled = true
        Task { @MainActor [weak self] in
            guard let self else { return }
            nativePhotoObservationScheduled = false
            guard let input, let catalog, let revision, scale.isAssets else {
                nativePhotoObservationKey = nil
                return
            }
            // 查看器遮挡、归位和角标显隐不会改变可见照片的订阅。只在集合变化或观察失效时重新读取备份状态。
            let ids = Set(collection.visibleCells.compactMap { cell -> String? in
                guard let photo = cell as? TimelineSemanticCollectionCell, photo.usesNativePhotoContent else { return nil }
                return photo.coverAssetID
            })
            let key = PhotoObservationKey(media: ObjectIdentifier(input.media), catalog: ObjectIdentifier(catalog),
                                          revision: revision, visibleIDs: ids)
            guard nativePhotoObservationKey != key else { return }
            nativePhotoObservationKey = key
            let owner = UUID(); nativePhotoObservationOwner = owner
            var checking: [TimelineAssetSummary] = []
            withObservationTracking {
                _ = input.media.pipeline; _ = input.media.activeAPIURL; _ = input.media.playbackSessionGeneration
                _ = input.media.management.generation; _ = input.media.thumbnailInventoryRevision
                _ = input.media.localMediaMatches.revision; _ = input.media.localMediaMatches.sourcePolicyReady
                for id in ids {
                    guard let index = catalog.assetIndexes[id] else { continue }
                    let asset = catalog.assets[index]
                    _ = input.media.exports.saved(asset); _ = input.media.exports.isDownloading(asset)
                    let state = input.media.gallerySyncState(for: asset)
                    if !asset.isDeviceOnly, state == .checking {
                        checking.append(asset)
                    }
                }
            } onChange: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, nativePhotoObservationOwner == owner else { return }
                    nativePhotoObservationKey = nil
                    if scale.isAssets {
                        scheduleVisibleRefresh()
                    }
                    scheduleNativePhotoObservation()
                }
            }
            // 重扫会清空内存中的来源决策，已显示的缩略图不会再次发起图片请求。
            // 等视口稳定后复用选择模式的只读查询，避免依赖全库扫描成功才刷新角标。
            guard !checking.isEmpty, input.isActive, input.media.localMediaMatches.sourcePolicyReady else { return }
            try? await Task.sleep(for: .milliseconds(100))
            guard nativePhotoObservationOwner == owner, self.input?.isActive == true else { return }
            await input.media.prepareSelectionPresence(checking)
            guard nativePhotoObservationOwner == owner, self.input?.isActive == true else { return }
            if checking.contains(where: { input.media.gallerySyncState(for: $0) != .checking }) {
                scheduleVisibleRefresh()
            }
        }
    }

    /// assetID来自真实单张点击；折叠封面先展开，其他路径仍传原catalog邻域，不把封面当整组资产选择。
    func activateAsset(_ assetID: String) {
        guard gesture == nil, animator == nil, let input, input.isActive, let catalog,
              let index = catalog.assetIndexes[assetID] else { return }
        if let group = resolvedScenes?.covers[index], !group.expanded, !input.assetSelectionActive, toggleSceneGroup(at: assetID) {
            return
        }
        if input.assetSelectionActive {
            input.selectAsset(catalog.assets[index], []); return
        }
        input.selectAsset(catalog.assets[index], Array(catalog.assets[max(0, index - 80) ..< min(catalog.assets.count, index + 81)].reversed()))
    }

    #if DEBUG
        /// 只操作本App现有网格定位；用于观察真实cell图像，不合成系统触摸或打开详情。
        func liveRevealArrival(assetID: String) -> Bool {
            guard gesture == nil, animator == nil, input?.isActive == true, scale.isAssets,
                  let catalog, let index = catalog.assetIndexes[assetID], lastSize.width > 0 else { return false }
            // 和普通日期跳转一样先物化目标窗口，不能只在当前屏附近的projection里查找。
            install(makeProjection(scale: scale, focus: index), focusing: index,
                    viewportY: collection.bounds.height / 2, latest: false, refreshContents: true)
            collection.layoutIfNeeded()
            return true
        }

        func liveArrivalImages(expectedIDs: Set<String>) -> Set<String> {
            Set(collection.visibleCells.compactMap { cell -> String? in
                guard let cell = cell as? TimelineSemanticCollectionCell, let id = cell.coverAssetID,
                      cell.window != nil, !cell.isHidden, cell.hasContent, cell.contentView.alpha > 0.01,
                      cell.frame.intersects(collection.bounds), expectedIDs.contains(id.lowercased()),
                      cell.coverImage != nil, cell.coverImageAssetID == id else { return nil }
                return id.lowercased()
            })
        }

        /// Calls the same App-owned selection/preview actions as a decoded visible grid cell.
        /// This does not synthesize touches or claim to test recognizer arbitration.
        func liveDetailSelection(preview: Bool) -> Bool {
            guard gesture == nil, animator == nil, let input, input.isActive, let catalog, scale.isAssets else { return false }
            let visible = collection.visibleCells.compactMap { $0 as? TimelineSemanticCollectionCell }.sorted { $0.frame.minY < $1.frame.minY }
            guard let cell = visible.first(where: { cell in
                guard cell.coverImage != nil, let id = cell.coverAssetID, let index = catalog.assetIndexes[id] else { return false }
                let asset = catalog.assets[index]
                return asset.mediaKind == .image && asset.livePhotoVideoID == nil && resolvedScenes?.covers[index] == nil
            }), let id = cell.coverAssetID, let index = catalog.assetIndexes[id] else { return false }
            let assets = Array(catalog.assets[max(0, index - 80) ..< min(catalog.assets.count, index + 81)].reversed())
            if preview {
                input.previewAsset?.open(catalog.assets[index], cell.coverImage, assets)
            } else {
                activateAsset(id)
            }
            return true
        }
    #endif

    /// 跨日成员附注真正拍摄日；只读原catalog，不把封面日期写回成员摘要。
    private func sceneMemberDate(at index: Int) -> Date? {
        guard let catalog, let cover = resolvedScenes?.coverByMember[index], cover != index,
              TimelineCaptureDay(capturedAt: catalog.assets[cover].captureLocalDate) != TimelineCaptureDay(capturedAt: catalog.assets[index].captureLocalDate) else { return nil }
        return catalog.assets[index].captureLocalDate
    }

    /// coverID为已验证封面；先记录其当前屏幕Y再改显示状态，下次SwiftUI更新锚定该真实原asset索引。
    @discardableResult
    func toggleSceneGroup(at coverID: String) -> Bool {
        guard gesture == nil, animator == nil, let input, input.isActive, !input.assetSelectionActive,
              let index = catalog?.assetIndexes[coverID], let group = resolvedScenes?.covers[index],
              let projection, let itemIndex = itemIndexes[coverID], projection.items.indices.contains(itemIndex),
              !projection.items[itemIndex].isHeader else { return false }
        let item = projection.items[itemIndex]
        let anchor = (coverID, item.frame.midY - collection.contentOffset.y)
        guard input.toggleScene(group.id) else { return false }
        pendingSceneAnchor = anchor
        return true
    }

    func groupCoverDidLoad(_ image: UIImage, assetID: String, thumbnailRevision: Date,
                           nodeID: String, cell: TimelineSemanticCollectionCell)
    {
        guard let catalog, let assetIndex = catalog.assetIndexes[assetID],
              catalog.assets[assetIndex].thumbnailRevision == thumbnailRevision,
              cell.nodeID == nodeID, cell.coverAssetID == assetID else { return }
        cell.coverImage = image
        cell.coverImageAssetID = assetID
        // A native card can finish decoding before the transition's local-only
        // request. Share that ready image instead of revealing an empty tile.
        guard let surface = transitionSurface, let target, projection?.scale == target.scale,
              representativeAssets[nodeID] == assetIndex,
              target.items.contains(where: { $0.id == nodeID && $0.assetRange.contains(assetIndex) }),
              let tile = transitionItems.first(where: { $0.view.accessibilityIdentifier == "semantic-zoom-target:\(nodeID)" }),
              let imageView = tile.view as? UIImageView else { return }
        fillTransitionImage(image, into: imageView, destinationID: nodeID, surface: surface)
    }

    func collectionView(_: UICollectionView, didEndDisplaying cell: UICollectionViewCell, forItemAt _: IndexPath) {
        #if DEBUG
            if let id = (cell as? TimelineSemanticCollectionCell)?.coverAssetID {
                ThumbnailStageDiagnostics.shared?.record(assetID: id, stage: "cell.hidden")
            }
        #endif
        // Cancel hosted thumbnail/slideshow tasks immediately when virtualized out.
        (cell as? TimelineSemanticCollectionCell)?.clearContent()
        scheduleNativePhotoObservation()
    }

    func collectionView(_: UICollectionView, willDisplay cell: UICollectionViewCell, forItemAt indexPath: IndexPath) {
        if (cell as? TimelineSemanticCollectionCell)?.hasContent == false {
            configure(indexPath, cell: cell as? TimelineSemanticCollectionCell)
        }
        (cell as? TimelineSemanticCollectionCell)?.resumePhotoTasks()
        scheduleNativePhotoObservation()
        #if DEBUG
            if let id = (cell as? TimelineSemanticCollectionCell)?.coverAssetID {
                ThumbnailStageDiagnostics.shared?.record(assetID: id, stage: "cell.visible")
            }
        #endif
        scheduleStartupPhotoDisplayCheck()
    }

    private func scheduleStartupPhotoDisplayCheck() {
        guard startupPhotoDisplayLink == nil, let input, input.isActive,
              awaitsOpeningDisplay(input),
              scale.isAssets, view.window != nil else { return }
        startupPhotoDisplayTicks = 0
        let link = CADisplayLink(target: self, selector: #selector(checkStartupPhotoDisplay(_:)))
        startupPhotoDisplayLink = link
        link.add(to: .main, forMode: .common)
    }

    @objc private func checkStartupPhotoDisplay(_: CADisplayLink) {
        guard let input, input.isActive, view.window != nil,
              UIApplication.shared.applicationState != .background,
              awaitsOpeningDisplay(input), scale.isAssets
        else {
            stopStartupPhotoDisplayCheck()
            return
        }
        guard !isInstalling else { return }
        let viewport = collection.bounds.inset(by: collection.contentInset)
        let hasPhoto = collection.visibleCells.contains { cell in
            guard let cell = cell as? TimelineSemanticCollectionCell,
                  cell.coverImage != nil, let id = cell.coverImageAssetID,
                  id != input.hiddenThumbnailID, !input.additionalHiddenThumbnailIDs.contains(id) else { return false }
            return cell.frame.intersects(viewport)
        }
        guard hasPhoto else {
            stopStartupPhotoDisplayCheck()
            return
        }
        startupPhotoDisplayTicks += 1
        guard startupPhotoDisplayTicks >= 2 else { return }
        stopStartupPhotoDisplayCheck()
        if input.tracksStartupPhotos {
            input.media.noteVisibleStartupPhoto()
        }
        input.openingStore?.resumeOpeningHistory()
        input.openingTileDisplayed?()
    }

    private func awaitsOpeningDisplay(_ input: TimelineSemanticCollectionView) -> Bool {
        (input.tracksStartupPhotos && input.media.awaitsFirstVisibleStartupPhoto)
            || input.openingStore?.awaitsOpeningDisplay == true
            || input.openingTileDisplayed != nil
    }

    private func stopStartupPhotoDisplayCheck() {
        startupPhotoDisplayLink?.invalidate()
        startupPhotoDisplayLink = nil
    }

    func collectionView(_: UICollectionView, didSelectItemAt indexPath: IndexPath) {
        guard gesture == nil, animator == nil, let input, let catalog, let projection,
              projection.items.indices.contains(indexPath.item), !scale.isAssets else { return }
        let item = projection.items[indexPath.item]
        guard !item.isHeader else { return }
        let cell = collection.cellForItem(at: indexPath) as? TimelineSemanticCollectionCell
        input.selectGroup(catalog.groups[scale]![item.nodeIndex].route, cell?.coverAssetID)
    }

    private func representativeIndex(_ item: TimelineSemanticProjection.Item) -> Int {
        if let catalog, let index = itemIndexes[item.id],
           let cell = collection.cellForItem(at: IndexPath(item: index, section: 0)) as? TimelineSemanticCollectionCell,
           let id = cell.coverAssetID, let assetIndex = catalog.assetIndexes[id], item.assetRange.contains(assetIndex)
        {
            return assetIndex
        }
        if let preferred = representativeAssets[item.id], item.assetRange.contains(preferred) {
            return preferred
        }
        return item.assetRange.upperBound - 1
    }

    private func focusedItem(at point: CGPoint) -> TimelineSemanticProjection.Item? {
        #if DEBUG
            let startedAt = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("FocusLookup", seconds: CACurrentMediaTime() - startedAt) }
        #endif
        guard let projection, let index = layout.focusedIndex(in: collection.bounds, at: point),
              projection.items.indices.contains(index) else { return nil }
        return projection.items[index]
    }

    private func selectionAssetIndex(at point: CGPoint) -> Int? {
        guard let projection else { return nil }
        let location = collection.convert(point, from: view)
        if let path = collection.indexPathForItem(at: location), projection.items.indices.contains(path.item),
           !projection.items[path.item].isHeader
        {
            return projection.items[path.item].assetRange.lowerBound
        }
        // 间隙、日期行或边缘只查当前可见空间窗口，不能扫描八万项catalog。
        return projectionIndexes(projection, in: collection.bounds).map { projection.items[$0] }
            .filter { !$0.isHeader }.min {
                hypot($0.frame.midX - location.x, $0.frame.midY - location.y)
                    < hypot($1.frame.midX - location.x, $1.frame.midY - location.y)
            }?.assetRange.lowerBound
    }

    @objc private func dragSelected(_ pan: UIPanGestureRecognizer) {
        selectionDragPoint = pan.location(in: view)
        switch pan.state {
        case .began:
            guard let input, input.isActive, input.assetSelectionActive, let catalog, let anchor = selectionAssetIndex(at: selectionDragStartPoint), catalog.assets.indices.contains(anchor) else { return }
            collection.setContentOffset(collection.contentOffset, animated: false)
            selectionDrag = SelectionDrag(plan: .init(anchor: anchor), baseline: input.selectedAssetIDs,
                                          selects: !input.selectedAssetIDs.contains(catalog.assets[anchor].id),
                                          revision: input.revision, owner: input.media.management.generation)
            #if DEBUG
                scrollPerformanceDiagnostics.recordSelectionEvent("began")
            #endif
            updateDragSelection()
            selectionScrollTime = 0
            let link = CADisplayLink(target: self, selector: #selector(scrollSelectionEdge(_:)))
            link.preferredFrameRateRange = CAFrameRateRange(minimum: 15, maximum: 30, preferred: 30)
            link.add(to: .main, forMode: .common)
            selectionScrollLink = link
        case .changed:
            updateDragSelection()
        case .ended:
            updateDragSelection(); finishSelectionDrag()
        case .cancelled, .failed:
            finishSelectionDrag()
        default: break
        }
    }

    private func updateDragSelection() {
        guard var drag = selectionDrag, let input, input.isActive, input.assetSelectionActive,
              drag.revision == revision, drag.owner == input.media.management.generation,
              let catalog, let index = selectionAssetIndex(at: selectionDragPoint),
              catalog.assets.indices.contains(index) else { finishSelectionDrag(); return }
        let changes = drag.plan.advance(to: index)
        let count = changes.entered.reduce(0) { $0 + $1.count } + changes.exited.reduce(0) { $0 + $1.count }
        guard count <= 1024 else { finishSelectionDrag(); return }
        selectionDrag = drag
        #if DEBUG
            if count > 0 {
                scrollPerformanceDiagnostics.recordSelectionEvent("applied", delta: count)
            }
        #endif
        guard count > 0 else { return }
        var selected: [TimelineAssetSummary] = [], deselected: [TimelineAssetSummary] = []
        for range in changes.entered {
            for index in range {
                let asset = catalog.assets[index]
                if drag.selects {
                    selected.append(asset)
                } else {
                    deselected.append(asset)
                }
            }
        }
        for range in changes.exited {
            for index in range {
                let asset = catalog.assets[index]
                if drag.baseline.contains(asset.id) {
                    selected.append(asset)
                } else {
                    deselected.append(asset)
                }
            }
        }
        input.applySelection(selected, deselected)
    }

    @objc private func scrollSelectionEdge(_ link: CADisplayLink) {
        guard selectionDrag != nil, let input, input.isActive, input.assetSelectionActive else {
            finishSelectionDrag(); return
        }
        let elapsed = selectionScrollTime == 0 ? 1.0 / 30 : min(0.05, link.timestamp - selectionScrollTime)
        selectionScrollTime = link.timestamp
        let top = max(0, input.topClearance) + 40
        let bottom = max(top + 1, view.bounds.height - input.bottomClearance - 80 - 40)
        let y = selectionDragPoint.y
        let speed: CGFloat = y < top ? -min(600, (top - y) * 6) : y > bottom ? min(600, (y - bottom) * 6) : 0
        guard speed != 0 else { return }
        let minimum = -collection.adjustedContentInset.top
        let maximum = max(minimum, collection.contentSize.height - collection.bounds.height + collection.adjustedContentInset.bottom)
        let next = min(maximum, max(minimum, collection.contentOffset.y + speed * elapsed))
        guard abs(next - collection.contentOffset.y) > 0.1 else { return }
        collection.setContentOffset(CGPoint(x: collection.contentOffset.x, y: next), animated: false)
        updateDragSelection()
    }

    private func finishSelectionDrag() {
        #if DEBUG
            if selectionDrag != nil {
                scrollPerformanceDiagnostics.recordSelectionEvent("finished", flush: true)
            }
        #endif
        selectionScrollLink?.invalidate(); selectionScrollLink = nil
        selectionDrag = nil; selectionScrollTime = 0
    }

    @objc private func pinched(_ recognizer: UIPinchGestureRecognizer) {
        #if DEBUG
            let phaseStarted = CACurrentMediaTime()
            let phase = recognizer.state == .began ? "PinchBegin" : recognizer.state == .changed ? "PinchChange" : "PinchEnd"
            defer { scrollPerformanceDiagnostics.recordWork(phase, seconds: CACurrentMediaTime() - phaseStarted) }
        #endif
        switch recognizer.state {
        case .began:
            cancelTransitionProjection()
            collection.transform = .identity
            cancelLatestScroll()
            retirePresentationForNewInput()
            cancelTransitionWarmup()
            guard input?.isActive == true, let focused = focusedItem(at: recognizer.location(in: collection)) else { return }
            focusAssetIndex = representativeIndex(focused)
            pinchCentroid = recognizer.location(in: view)
            gesture = TimelineSemanticZoomGesture()
            #if DEBUG
                // 有效新手势在旧过渡清理后才开始计时，旧窗口不混入本次输入。
                scrollPerformanceDiagnostics.start(scrollView: collection, eligible: { [weak self] in self?.input?.isActive == true },
                                                   interaction: { [weak self] in self?.gesture != nil || self?.animator != nil || self?.transitionSurface != nil },
                                                   reportName: "pinch-grid-performance-debug.json")
            #endif
            collection.setContentOffset(collection.contentOffset, animated: false)
            collection.panGestureRecognizer.isEnabled = false
        case .changed:
            guard gesture != nil else { return }
            gesture?.update(magnification: recognizer.scale)
            if target == nil, let coarser = gesture?.coarser, let next = nextPinchScale(coarser: coarser) {
                if ensureTransitionProjection(next, ready: { [weak self] in
                    guard let self, gesture != nil, target == nil else { return }
                    collection.transform = .identity
                    prepareTransition(to: next)
                    renderProgress(gesture?.progress ?? 0)
                    if let commit = pendingPinchCommit {
                        pendingPinchCommit = nil
                        settle(commit: commit && target != nil)
                    }
                }) {
                    collection.transform = .identity
                    prepareTransition(to: next)
                } else {
                    // 冷布局在并发执行器准备；当前像素先跟手响应，不让主线程等待整库索引。
                    let amount = min(1.08, max(0.92, recognizer.scale))
                    collection.transform = CGAffineTransform(scaleX: amount, y: amount)
                }
            }
            renderProgress(gesture?.progress ?? 0)
        case .ended:
            guard let gesture else { return }
            let commit = gesture.commits(magnification: recognizer.scale)
            if commit, target == nil, transitionProjectionTask != nil {
                pendingPinchCommit = true
            } else {
                cancelTransitionProjection()
                collection.transform = .identity
                settle(commit: commit && target != nil)
            }
        case .cancelled, .failed:
            cancelTracking()
        default: break
        }
    }

    private func nextPinchScale(coarser: Bool) -> TimelineSemanticScale? {
        if scale.isPhotoDensity {
            return scale.adjacentPhotoDensity(coarser: coarser, size: lastSize, isPhone: traitCollection.userInterfaceIdiom == .phone)
        }
        return scale.adjacent(coarser: coarser, includesDateCards: input?.includesDateCardsInPinch ?? true)
    }

    /// 大图库的冷目标不能在识别器回调内构建；小目录保留有界同步路径。
    private func ensureTransitionProjection(_ next: TimelineSemanticScale, ready: @escaping @MainActor () -> Void) -> Bool {
        guard let catalog, let input else { return false }
        if completeProjections[next] != nil || catalog.count(at: next) <= 2048 {
            return true
        }
        guard transitionProjectionTask == nil else { return false }
        let generation = UUID()
        let sourceScale = scale
        transitionProjectionGeneration = generation
        let key = SceneGeometryKey(revision: input.revision, scene: input.effectiveScenePlan?.revision,
                                   scale: next, size: lastSize,
                                   minimumHeight: projectionMinimumHeight,
                                   isPhone: traitCollection.userInterfaceIdiom == .phone,
                                   dark: traitCollection.userInterfaceStyle == .dark, owner: input.media.management.generation)
        #if DEBUG
            let projectionRequestedAt = CACurrentMediaTime()
        #endif
        let sourceProjection = completeProjections[sourceScale]
        transitionProjectionTask = Task { [weak self] in
            let prepared = try? await Self.prepareSceneGeometry(catalog: catalog, plan: input.effectiveScenePlan, key: key, matching: sourceProjection)
            guard let self, transitionProjectionGeneration == generation else { return }
            transitionProjectionTask = nil
            guard let prepared, !Task.isCancelled, self.catalog === catalog, revision == key.revision, scale == sourceScale,
                  lastSize == key.size, self.input?.isActive == true, self.input?.media === input.media,
                  self.input?.effectiveScenePlan?.revision == key.scene, input.media.management.generation == key.owner,
                  traitCollection.userInterfaceStyle == (key.dark ? .dark : .light),
                  projectionMinimumHeight == key.minimumHeight
            else {
                cancelTracking()
                return
            }
            if completeProjections.count >= 3,
               let furthest = completeProjections.keys.filter({ $0 != scale }).max(by: {
                   abs($0.rawValue - scale.rawValue) < abs($1.rawValue - scale.rawValue)
               })
            {
                completeProjections.removeValue(forKey: furthest)
            }
            completeProjections[next] = prepared.1
            #if DEBUG
                scrollPerformanceDiagnostics.recordWork("PinchProjectionWait", seconds: CACurrentMediaTime() - projectionRequestedAt)
            #endif
            ready()
        }
        return false
    }

    private func cancelTransitionProjection() {
        transitionProjectionGeneration = UUID()
        transitionProjectionTask?.cancel()
        transitionProjectionTask = nil
        pendingPinchCommit = nil
    }

    private func prepareTransition(to nextScale: TimelineSemanticScale) {
        #if DEBUG
            let phaseStarted = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("PinchPrepare", seconds: CACurrentMediaTime() - phaseStarted) }
        #endif
        guard let source = projection, let catalog else { return }
        let next = makeProjection(scale: nextScale, focus: focusAssetIndex)
        guard !next.items.isEmpty else { return }
        target = next
        input?.transitionScaleChanged(nextScale)
        targetOffset = offset(for: next, focus: focusAssetIndex, viewportY: pinchCentroid.y, latest: false)
        collection.panGestureRecognizer.isEnabled = false
        handoffImages = [:]
        cancelTransitionChromeWarmup()
        transitionHostingControllerCursor = 0
        transitionHeaderCursor = 0; transitionBadgeCursor = 0
        transitionChromeKeysInUse = []
        guard !UIAccessibility.isReduceMotionEnabled else { return }
        let surface = UIView(frame: view.bounds)
        surface.isUserInteractionEnabled = false
        surface.clipsToBounds = true
        view.addSubview(surface)
        transitionSurface = surface
        // Headers stay above the media and keep their own opacity while the
        // media alone fades into the installed collection at release.
        let mediaSurface = UIView(frame: surface.bounds)
        mediaSurface.accessibilityIdentifier = "semantic-zoom-media"
        mediaSurface.clipsToBounds = true
        surface.addSubview(mediaSurface)
        transitionMediaSurface = mediaSurface

        // Include a bounded apron around the source, and every tile that can
        // appear in the destination viewport. Target coverage is unconditional:
        // a neighboring period can arrive even without a visible source member.
        let sourceIndexes = TimelineSemanticTransitionPolicy.sourceIndexes(
            items: source.items,
            viewport: collection.bounds,
            focus: CGPoint(x: pinchCentroid.x, y: collection.contentOffset.y + pinchCentroid.y),
            candidateIndexes: layout.intersectingIndices(in: collection.bounds.insetBy(dx: 0, dy: -collection.bounds.height * TimelineSemanticTransitionPolicy.sourceOverscan))
        )
        let sources = sourceIndexes.map { (offset: $0, element: source.items[$0]) }
        let targetArea = CGRect(x: 0, y: targetOffset, width: view.bounds.width, height: view.bounds.height)
            .insetBy(dx: 0, dy: -view.bounds.height * 0.25)
        let targetCandidates = projectionIndexes(next, in: targetArea)
        let destinations = targetCandidates.map { next.items[$0] }.filter { !$0.isHeader }
        var selectedSources: [String: String] = [:]
        var targetRepresentatives: [String: Int] = [:]
        for destination in destinations {
            let selected = sources.filter { $0.element.assetRange.overlaps(destination.assetRange) }.min {
                distance($0.element.frame, offset: collection.contentOffset.y)
                    < distance($1.element.frame, offset: collection.contentOffset.y)
            }
            if let selected {
                selectedSources[destination.id] = selected.element.id
                let representative = representativeIndex(selected.element)
                targetRepresentatives[destination.id] = destination.assetRange.contains(representative)
                    ? representative : destination.assetRange.lowerBound
            } else {
                targetRepresentatives[destination.id] = destination.assetRange.lowerBound
            }
        }

        var represented = Set<String>()
        var snapshotsContainingChrome = Set<String>()
        for (index, item) in sources {
            let representative = representativeIndex(item)
            guard let destination = destinations.first(where: { $0.assetRange.contains(representative) }) else { continue }
            let asset = catalog.assets[representative]
            let start = imageRect(item: item, scale: scale, asset: asset).offsetBy(dx: 0, dy: -collection.contentOffset.y)
            let end = imageRect(item: destination, scale: nextScale, asset: asset).offsetBy(dx: 0, dy: -targetOffset)
            let sourceCell = collection.cellForItem(at: IndexPath(item: index, section: 0)) as? TimelineSemanticCollectionCell
            let image = sourceCell?.coverImageAssetID == asset.id
                ? sourceCell?.coverImage
                : cachedImage(asset: asset, frame: item.frame)
            let snapshot: UIView
            if let image {
                let imageView = UIImageView(image: image)
                imageView.contentMode = .scaleAspectFill
                snapshot = imageView
            } else if !nextScale.isAssets {
                // A captured placeholder would stretch its logo and could not
                // accept a cover that finishes loading before pinch release.
                snapshot = TimelineSemanticTransitionImageView(image: nil)
            } else if let cell = collection.cellForItem(at: IndexPath(item: index, section: 0)),
                      let captured = cell.resizableSnapshotView(
                          from: imageRect(item: item, scale: scale, asset: asset).offsetBy(dx: -item.frame.minX, dy: -item.frame.minY),
                          afterScreenUpdates: false, withCapInsets: .zero
                      )
            {
                snapshot = captured
                if !scale.isAssets {
                    snapshotsContainingChrome.insert(item.id)
                }
            } else {
                continue
            }
            let keepsCover = selectedSources[destination.id] == item.id
                && targetRepresentatives[destination.id] == representative
                && represented.insert(destination.id).inserted
            if let tile = snapshot as? TimelineSemanticTransitionImageView {
                tile.placeholderView.sourceCaption = placeholderCaption(for: item, scale: scale)
                tile.placeholderView.caption = placeholderCaption(for: destination, scale: nextScale)
                tile.placeholderView.progress = 0
            }
            if keepsCover {
                snapshot.accessibilityIdentifier = "semantic-zoom-target:\(destination.id)"
                if let image {
                    handoffImages[destination.id] = image
                }
            }
            addTransition(snapshot, start: start, end: end, incoming: false, disappears: !keepsCover,
                          startRadius: radius(scale), endRadius: radius(nextScale), to: surface)
        }

        for destination in destinations where !represented.contains(destination.id) {
            let representative = targetRepresentatives[destination.id]!
            let asset = catalog.assets[representative]
            let end = imageRect(item: destination, scale: nextScale, asset: asset).offsetBy(dx: 0, dy: -targetOffset)
            let sourceItem = sources.first(where: { $0.element.assetRange.overlaps(destination.assetRange) })?.element
            let start: CGRect
            if let sourceItem {
                start = imageRect(item: sourceItem, scale: scale, asset: asset).offsetBy(dx: 0, dy: -collection.contentOffset.y)
            } else {
                let side = min(end.width, end.height)
                start = CGRect(x: end.midX - side / 2,
                               y: end.midY < view.bounds.midY ? -side : view.bounds.height,
                               width: side, height: side)
            }
            let cached = cachedImage(asset: asset, frame: destination.frame)
            if let cached {
                handoffImages[destination.id] = cached
            }
            let imageView = nextScale.isAssets ? UIImageView(image: cached) : TimelineSemanticTransitionImageView(image: cached)
            imageView.contentMode = .scaleAspectFill
            if let tile = imageView as? TimelineSemanticTransitionImageView {
                tile.placeholderView.sourceCaption = sourceItem.flatMap { placeholderCaption(for: $0, scale: scale) }
                tile.placeholderView.caption = placeholderCaption(for: destination, scale: nextScale)
                tile.placeholderView.progress = 0
            }
            imageView.backgroundColor = nextScale.isAssets ? .tertiarySystemFill : .clear
            imageView.accessibilityIdentifier = "semantic-zoom-target:\(destination.id)"
            if imageView.image == nil {
                loadLocalTransitionImage(into: imageView, destinationID: destination.id, asset: asset,
                                         frame: destination.frame, scale: nextScale, surface: surface)
            }
            addTransition(imageView, start: start, end: end, incoming: true, disappears: false,
                          startRadius: radius(scale), endRadius: radius(nextScale), to: surface)
        }
        representativeAssets.merge(targetRepresentatives, uniquingKeysWith: { _, new in new })
        let assetLayoutOnly = scale.isAssets && nextScale.isAssets
        let sourceFrames = layout.frames
        let sourceHeaders = layout.headerIndices
        let sourceTop = collection.contentOffset.y + layout.pinnedHeaderTopInset
        let sourcePinnedHeader = TimelinePinnedDayHeaderGeometry.activeIndex(
            frames: sourceFrames, headers: sourceHeaders, top: sourceTop
        )
        let preparedTarget = nextScale.isAssets ? completeProjections[nextScale] : nil
        let targetFrames = preparedTarget?.frames ?? next.items.map(\.frame)
        let targetHeaders = preparedTarget?.headers ?? []
        let targetTop = targetOffset + layout.pinnedHeaderTopInset
        let targetPinnedHeader = TimelinePinnedDayHeaderGeometry.activeIndex(
            frames: targetFrames, headers: targetHeaders, top: targetTop
        )
        var carriedHeaderIDs = Set<String>()
        let sourceChromeArea = CGRect(x: 0, y: collection.contentOffset.y,
                                      width: collection.bounds.width, height: collection.bounds.height)
        var sourceChromeIndexes = Set(layout.intersectingIndices(in: sourceChromeArea))
        if let sourcePinnedHeader {
            sourceChromeIndexes.insert(sourcePinnedHeader)
        }
        for sourceIndex in sourceChromeIndexes.sorted() {
            let sourceItem = source.items[sourceIndex]
            guard (sourceItem.frame.intersects(sourceChromeArea) || sourceIndex == sourcePinnedHeader)
                && (sourceItem.isHeader || !scale.isAssets)
                && !snapshotsContainingChrome.contains(sourceItem.id) else { continue }
            let sourceFrame = sourceIndex == sourcePinnedHeader
                ? TimelinePinnedDayHeaderGeometry.frame(at: sourceIndex, frames: sourceFrames, headers: sourceHeaders, top: sourceTop)
                : sourceItem.frame
            let start = sourceFrame.offsetBy(dx: 0, dy: -collection.contentOffset.y)
            let matchingHeaderIndex = assetLayoutOnly && sourceItem.isHeader
                ? targetHeaders.first(where: { next.items[$0].id == sourceItem.id }) : nil
            let matchingHeaderFrame = matchingHeaderIndex.map { index in
                index == targetPinnedHeader
                    ? TimelinePinnedDayHeaderGeometry.frame(at: index, frames: targetFrames,
                                                            headers: targetHeaders, top: targetTop)
                    : next.items[index].frame
            }
            let end = if let matchingHeaderFrame {
                matchingHeaderFrame.offsetBy(dx: 0, dy: -targetOffset)
            } else if assetLayoutOnly, sourceItem.isHeader {
                start
            } else {
                destinations.first(where: { $0.assetRange.overlaps(sourceItem.assetRange) })
                    .map { $0.frame.offsetBy(dx: 0, dy: -targetOffset) } ?? start
            }
            let chrome: UIView
            let sourceAppearance: HeaderAppearance?
            let destinationAppearance: HeaderAppearance?
            if sourceItem.isHeader {
                sourceAppearance = headerAppearance(at: sourceIndex, frames: sourceFrames, headers: sourceHeaders, top: sourceTop)
                destinationAppearance = matchingHeaderIndex.map {
                    headerAppearance(at: $0, frames: targetFrames, headers: targetHeaders, top: targetTop)
                } ?? sourceAppearance
                chrome = transitionHeaderView(for: sourceItem, catalog: catalog, appearance: sourceAppearance!)
                chrome.accessibilityIdentifier = "semantic-zoom-header:\(sourceItem.id)"
            } else {
                guard let plan = transitionChromePlan(for: sourceItem, scale: scale, catalog: catalog) else { continue }
                chrome = transitionChromeView(plan)
                sourceAppearance = nil
                destinationAppearance = nil
            }
            if matchingHeaderIndex != nil {
                carriedHeaderIDs.insert(sourceItem.id)
            }
            addTransition(chrome, start: start, end: end, incoming: false, disappears: matchingHeaderIndex == nil,
                          startRadius: 0, endRadius: 0, to: surface, hosted: !sourceItem.isHeader)
            transitionItems[transitionItems.count - 1].isChrome = true
            transitionItems[transitionItems.count - 1].relayoutsContent = sourceItem.isHeader
            transitionItems[transitionItems.count - 1].startHeaderAppearance = sourceAppearance
            transitionItems[transitionItems.count - 1].endHeaderAppearance = destinationAppearance
        }
        var destinationChromeIndexes = Set(targetCandidates)
        if let targetPinnedHeader {
            destinationChromeIndexes.insert(targetPinnedHeader)
        }
        for destinationIndex in destinationChromeIndexes.sorted() {
            let destination = next.items[destinationIndex]
            guard destination.frame.intersects(targetArea) || destinationIndex == targetPinnedHeader,
                  destination.isHeader || !nextScale.isAssets else { continue }
            if assetLayoutOnly, destination.isHeader, carriedHeaderIDs.contains(destination.id) {
                continue
            }
            let destinationFrame = destinationIndex == targetPinnedHeader
                ? TimelinePinnedDayHeaderGeometry.frame(at: destinationIndex, frames: targetFrames,
                                                        headers: targetHeaders, top: targetTop)
                : destination.frame
            let end = destinationFrame.offsetBy(dx: 0, dy: -targetOffset)
            let chrome: UIView
            let appearance: HeaderAppearance?
            if destination.isHeader {
                appearance = headerAppearance(at: destinationIndex, frames: targetFrames, headers: targetHeaders, top: targetTop)
                chrome = transitionHeaderView(for: destination, catalog: catalog, appearance: appearance!)
                chrome.accessibilityIdentifier = "semantic-zoom-header:\(destination.id)"
            } else {
                guard let plan = transitionChromePlan(for: destination, scale: nextScale, catalog: catalog) else { continue }
                chrome = transitionChromeView(plan)
                appearance = nil
            }
            let start = assetLayoutOnly && destination.isHeader ? end : end.offsetBy(dx: 0, dy: 12)
            addTransition(chrome, start: start, end: end, incoming: true, disappears: false,
                          startRadius: 0, endRadius: 0, to: surface, hosted: !destination.isHeader)
            transitionItems[transitionItems.count - 1].isChrome = true
            transitionItems[transitionItems.count - 1].relayoutsContent = destination.isHeader
            transitionItems[transitionItems.count - 1].startHeaderAppearance = appearance
            transitionItems[transitionItems.count - 1].endHeaderAppearance = appearance
        }
        if nextScale.isAssets {
            for destination in destinations {
                let representative = targetRepresentatives[destination.id]!
                let asset = catalog.assets[representative]
                guard hasAssetOverlay(asset) else { continue }
                let end = imageRect(item: destination, scale: nextScale, asset: asset)
                    .offsetBy(dx: 0, dy: -targetOffset)
                let sourceItem = sources.first { $0.element.assetRange.contains(representative) }?.element
                let start = sourceItem.map {
                    imageRect(item: $0, scale: scale, asset: asset)
                        .offsetBy(dx: 0, dy: -collection.contentOffset.y)
                } ?? end.offsetBy(dx: 0, dy: 12)
                let badge = transitionBadgeView(asset: asset, size: end.size)
                badge.accessibilityIdentifier = "semantic-zoom-overlay:\(asset.id)"
                addTransition(badge, start: start, end: end,
                              incoming: !scale.isAssets || sourceItem == nil, disappears: false,
                              startRadius: 0, endRadius: 0, to: surface)
                transitionItems[transitionItems.count - 1].relayoutsContent = true
            }
        } else if scale.isAssets {
            for (_, sourceItem) in sources {
                let representative = representativeIndex(sourceItem)
                let asset = catalog.assets[representative]
                guard hasAssetOverlay(asset),
                      let destination = destinations.first(where: { $0.assetRange.contains(representative) })
                else { continue }
                let start = imageRect(item: sourceItem, scale: scale, asset: asset)
                    .offsetBy(dx: 0, dy: -collection.contentOffset.y)
                let end = imageRect(item: destination, scale: nextScale, asset: asset)
                    .offsetBy(dx: 0, dy: -targetOffset)
                let badge = transitionBadgeView(asset: asset, size: start.size)
                badge.accessibilityIdentifier = "semantic-zoom-overlay:\(asset.id)"
                addTransition(badge, start: start, end: end, incoming: false, disappears: true,
                              startRadius: 0, endRadius: 0, to: surface)
                transitionItems[transitionItems.count - 1].relayoutsContent = true
            }
        }
        for cell in collection.visibleCells {
            (cell as? TimelineSemanticCollectionCell)?.setPresentationVisible(false)
        }
        if !scale.isAssets {
            for path in collection.indexPathsForVisibleItems {
                configure(path)
            }
        }
    }

    private func cachedImage(asset: TimelineAssetSummary, frame: CGRect) -> UIImage? {
        #if DEBUG
            let started = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("TransitionCacheLookup", seconds: CACurrentMediaTime() - started) }
        #endif
        guard let media = input?.media else { return nil }
        let side = min(2048, max(1, Int((max(frame.width, frame.height) * traitCollection.displayScale).rounded(.up))))
        for pixels in [side, 900] {
            let descriptor = MediaRequestDescriptor(assetID: asset.id, updatedAt: asset.thumbnailRevision,
                                                    derivative: .thumbnail, targetPixels: .init(width: pixels, height: pixels))
            if let request = media.imageRequest(for: descriptor), let image = media.pipeline?.cache.cachedImage(for: request, caches: [.memory])?.image {
                return image
            }
        }
        return nil
    }

    private func loadLocalTransitionImage(into imageView: UIImageView, destinationID: String,
                                          asset: TimelineAssetSummary, frame: CGRect,
                                          scale: TimelineSemanticScale, surface: UIView)
    {
        #if DEBUG
            let started = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("TransitionLocalReadSetup", seconds: CACurrentMediaTime() - started) }
        #endif
        guard let media = input?.media, let pipeline = media.pipeline else { return }
        let descriptor = thumbnailDescriptor(asset: asset, frame: frame, scale: scale)
        guard let pixels = descriptor.targetPixels,
              media.viewerThumbnailFallbackRequest(for: asset, targetPixels: pixels) != nil,
              let request = media.imageRequest(for: descriptor) else { return }
        // Only an already-managed local file may be decoded for the apron.
        // No server request or decode completion gates the gesture or commit.
        let imageTask = pipeline.imageTask(with: request)
        let task = Task { @MainActor [weak self, weak imageView, weak surface] in
            let response = try? await withTaskCancellationHandler { try await imageTask.response } onCancel: { imageTask.cancel() }
            guard !Task.isCancelled, let self, let surface, transitionSurface === surface,
                  let imageView, let response else { return }
            media.retainTimelineThumbnail(response.container, descriptor: descriptor, cacheType: response.cacheType)
            fillTransitionImage(response.image, into: imageView, destinationID: destinationID, surface: surface)
            if let index = itemIndexes[destinationID],
               let cell = collection.cellForItem(at: IndexPath(item: index, section: 0)) as? TimelineSemanticCollectionCell
            {
                configure(IndexPath(item: index, section: 0), cell: cell)
            }
        }
        localTransitionTasks.append(task)
    }

    private func fillTransitionImage(_ image: UIImage, into imageView: UIImageView,
                                     destinationID: String, surface: UIView)
    {
        guard transitionSurface === surface, imageView.image == nil else { return }
        handoffImages[destinationID] = image
        let duration = imageView is TimelineSemanticTransitionImageView ? UnimichCoverPlaceholder.fadeDuration : 0.12
        UIView.transition(with: imageView, duration: UIAccessibility.isReduceMotionEnabled ? 0 : duration,
                          options: [.transitionCrossDissolve, .allowUserInteraction])
        {
            imageView.image = image
        }
    }

    private func imageRect(item: TimelineSemanticProjection.Item, scale _: TimelineSemanticScale, asset _: TimelineAssetSummary) -> CGRect {
        item.frame
    }

    private func radius(_ scale: TimelineSemanticScale) -> CGFloat {
        scale.isAssets ? 0 : DesignMetrics.defaultCornerRadius
    }

    private func placeholderCaption(for item: TimelineSemanticProjection.Item, scale: TimelineSemanticScale) -> UnimichCoverPlaceholder.Caption? {
        guard !scale.isAssets, let group = catalog?.groups[scale]?[item.nodeIndex] else { return nil }
        return .init(title: group.route.navigationTitle, count: group.assets.count, isFeatured: item.isFeatured)
    }

    private func distance(_ frame: CGRect, offset: CGFloat) -> CGFloat {
        hypot(frame.midX - pinchCentroid.x, frame.midY - offset - pinchCentroid.y)
    }

    private func addTransition(_ snapshot: UIView, start: CGRect, end: CGRect, incoming: Bool, disappears: Bool,
                               startRadius: CGFloat, endRadius: CGFloat, to surface: UIView, hosted: Bool = false)
    {
        if hosted {
            snapshot.layer.setAffineTransform(.identity)
        }
        snapshot.frame = hosted ? end : start
        if hosted {
            snapshot.layer.setAffineTransform(Self.transitionTransform(from: end, to: start))
        }
        snapshot.clipsToBounds = true
        snapshot.layer.cornerRadius = startRadius
        if let header = snapshot as? TimelineSemanticCollectionCell {
            header.setPresentationVisible(!incoming)
        } else {
            snapshot.alpha = incoming ? 0 : 1
        }
        let container = snapshot is TimelineSemanticCollectionCell ? surface : transitionMediaSurface ?? surface
        container.addSubview(snapshot)
        if !hosted {
            snapshot.setNeedsLayout()
            snapshot.layoutIfNeeded()
        }
        transitionItems.append(TransitionItem(view: snapshot, start: start, end: end, incoming: incoming,
                                              disappears: disappears, startRadius: startRadius, endRadius: endRadius,
                                              usesLayerTransform: hosted))
        transitionItems[transitionItems.count - 1].relayoutsContent = snapshot is TimelineSemanticTransitionImageView
    }

    static func transitionTransform(from base: CGRect, to target: CGRect) -> CGAffineTransform {
        CGAffineTransform(a: target.width / max(1, base.width), b: 0,
                          c: 0, d: target.height / max(1, base.height),
                          tx: target.midX - base.midX, ty: target.midY - base.midY)
    }

    private func transitionChromeView(_ plan: TransitionChromePlan) -> UIView {
        #if DEBUG
            let started = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("TransitionHostLayout", seconds: CACurrentMediaTime() - started) }
        #endif
        if let controller = transitionChromeControllers[plan.key],
           transitionChromeKeysInUse.insert(plan.key).inserted
        {
            controller.view.layer.setAffineTransform(.identity)
            controller.view.frame = CGRect(origin: .zero, size: plan.size)
            controller.view.accessibilityIdentifier = nil
            transitionHostingControllers.append(controller)
            return controller.view
        }

        let controller: UIHostingController<AnyView>
        if transitionHostingControllerPool.indices.contains(transitionHostingControllerCursor) {
            controller = transitionHostingControllerPool[transitionHostingControllerCursor]
            controller.rootView = plan.content
        } else {
            controller = UIHostingController(rootView: plan.content)
            controller.safeAreaRegions = []
            controller.view.backgroundColor = .clear
            transitionHostingControllerPool.append(controller)
        }
        transitionHostingControllerCursor += 1
        controller.safeAreaRegions = []
        controller.view.backgroundColor = .clear
        controller.view.layer.setAffineTransform(.identity)
        controller.view.frame = CGRect(origin: .zero, size: plan.size)
        controller.view.accessibilityIdentifier = nil
        controller.view.setNeedsLayout()
        controller.view.layoutIfNeeded()
        transitionHostingControllers.append(controller)
        return controller.view
    }

    private func headerAppearance(at index: Int, frames: [CGRect], headers: [Int], top: CGFloat) -> HeaderAppearance {
        .init(
            opacity: TimelinePinnedDayHeaderGeometry.opacity(at: index, frames: frames, headers: headers, top: top),
            backgroundOpacity: TimelinePinnedDayHeaderGeometry.backgroundOpacity(at: index, frames: frames, headers: headers, top: top)
        )
    }

    private func transitionHeaderView(
        for item: TimelineSemanticProjection.Item,
        catalog: TimelineSemanticCatalog,
        appearance: HeaderAppearance
    ) -> TimelineSemanticCollectionCell {
        let cell: TimelineSemanticCollectionCell
        if transitionHeaderPool.indices.contains(transitionHeaderCursor) {
            cell = transitionHeaderPool[transitionHeaderCursor]
            cell.removeFromSuperview()
            cell.clearContent()
        } else {
            cell = TimelineSemanticCollectionCell(frame: .zero)
            if transitionHeaderPool.count < 24 {
                transitionHeaderPool.append(cell)
            }
        }
        transitionHeaderCursor += 1
        cell.layer.setAffineTransform(.identity)
        cell.frame = CGRect(origin: .zero, size: item.frame.size)
        cell.isHidden = false; cell.alpha = 1
        cell.nodeID = item.id
        cell.setHeaderContent(
            title: dayHeaderTitle(catalog.assets[item.assetRange.lowerBound].timelineLocalDate),
            count: "\(item.assetRange.count.formatted()) items",
            naturalY: item.frame.minY, pinned: false
        )
        cell.setHeaderOpacity(appearance.opacity)
        cell.setHeaderBackgroundOpacity(appearance.backgroundOpacity)
        return cell
    }

    private func dayHeaderTitle(_ date: Date) -> String {
        if input?.media.savedPhotosLibrary != nil, date == .distantPast {
            return "Unknown Save Date"
        }
        return TimelineCaptureDateFormatting.string(from: date, dateStyle: .long, timeStyle: .none)
    }

    private func transitionChromePlan(
        for item: TimelineSemanticProjection.Item,
        scale: TimelineSemanticScale,
        catalog: TimelineSemanticCatalog
    ) -> TransitionChromePlan? {
        if item.isHeader {
            return nil // Transition headers reuse the native steady-state renderer.
        }

        if !scale.isAssets {
            guard let groups = catalog.groups[scale], groups.indices.contains(item.nodeIndex) else { return nil }
            let group = groups[item.nodeIndex]
            let title = group.route.navigationTitle
            let count = group.assets.count
            return makeTransitionChromePlan(
                role: "group",
                identity: "\(scale.rawValue):\(item.id)",
                signature: "\(title)|\(count)|\(item.isFeatured)",
                size: item.frame.size,
                content: PhotosRangeCardChrome(title: title, count: count, isFeatured: item.isFeatured)
            )
        }

        return nil // 照片角标由原生UIView绘制，空闲预热也不创建SwiftUI宿主。
    }

    private func hasAssetOverlay(_ asset: TimelineAssetSummary) -> Bool {
        TimelineAssetOverlay.isVisible(for: asset, savedToPhotos: input?.media.exports.saved(asset) ?? false,
                                       isDownloading: input?.media.exports.isDownloading(asset) ?? false,
                                       syncState: input?.media.gallerySyncState(for: asset))
    }

    private func transitionBadgeView(asset: TimelineAssetSummary, size: CGSize) -> UIView {
        let badge: TimelineNativePhotoChromeView
        if transitionBadgePool.indices.contains(transitionBadgeCursor) {
            badge = transitionBadgePool[transitionBadgeCursor]
            badge.removeFromSuperview()
        } else {
            badge = TimelineNativePhotoChromeView()
            if transitionBadgePool.count < 128 {
                transitionBadgePool.append(badge)
            }
        }
        transitionBadgeCursor += 1
        badge.layer.setAffineTransform(.identity)
        badge.isHidden = false; badge.alpha = 1
        badge.frame = CGRect(origin: .zero, size: size)
        badge.configure(asset: asset, saved: input?.media.exports.saved(asset) ?? false,
                        downloading: input?.media.exports.isDownloading(asset) ?? false,
                        syncState: input?.media.gallerySyncState(for: asset), hiddenLivePhoto: input?.hiddenLivePhotoID == asset.id)
        return badge
    }

    private func makeTransitionChromePlan(
        role: String,
        identity: String,
        signature: String,
        size: CGSize,
        content: some View
    ) -> TransitionChromePlan {
        let displayScale = traitCollection.displayScale
        let colorScheme: ColorScheme = traitCollection.userInterfaceStyle == .dark ? .dark : .light
        let key = TransitionChromeKey(
            role: role,
            identity: identity,
            signature: signature,
            widthPixels: max(1, Int((size.width * displayScale).rounded())),
            heightPixels: max(1, Int((size.height * displayScale).rounded())),
            interfaceStyle: traitCollection.userInterfaceStyle.rawValue,
            contentSizeCategory: traitCollection.preferredContentSizeCategory.rawValue
        )
        return TransitionChromePlan(
            key: key,
            content: AnyView(content.environment(\.colorScheme, colorScheme)),
            size: size
        )
    }

    private func renderProgress(_ progress: CGFloat) {
        #if DEBUG
            let phaseStarted = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("PinchRender", seconds: CACurrentMediaTime() - phaseStarted) }
        #endif
        for item in transitionItems {
            if let tile = item.view as? TimelineSemanticTransitionImageView {
                tile.placeholderView.progress = progress
                tile.setNeedsLayout()
            }
            let frame = CGRect(x: mix(item.start.minX, item.end.minX, progress), y: mix(item.start.minY, item.end.minY, progress),
                               width: mix(item.start.width, item.end.width, progress), height: mix(item.start.height, item.end.height, progress))
            if item.usesLayerTransform {
                item.view.layer.setAffineTransform(Self.transitionTransform(from: item.end, to: frame))
            } else {
                let changesSize = item.view.bounds.size != frame.size
                item.view.frame = frame
                if item.relayoutsContent, changesSize || item.view is TimelineSemanticTransitionImageView {
                    item.view.setNeedsLayout()
                    item.view.layoutIfNeeded()
                }
            }
            item.view.layer.cornerRadius = mix(item.startRadius, item.endRadius, progress)
            let opacity: CGFloat = if item.isChrome {
                item.incoming ? progress : item.disappears ? 1 - progress : 1
            } else {
                item.incoming ? min(1, progress * 2) : item.disappears ? max(0, 1 - progress * 1.5) : 1
            }
            if let header = item.view as? TimelineSemanticCollectionCell,
               let start = item.startHeaderAppearance, let end = item.endHeaderAppearance
            {
                header.setPresentationVisible(opacity > 0)
                header.setHeaderOpacity(mix(start.opacity, end.opacity, progress) * opacity)
                header.setHeaderBackgroundOpacity(mix(start.backgroundOpacity, end.backgroundOpacity, progress) * opacity)
            } else {
                item.view.alpha = opacity
            }
        }
    }

    private func mix(_ a: CGFloat, _ b: CGFloat, _ t: CGFloat) -> CGFloat {
        a + (b - a) * t
    }

    private func settle(commit: Bool) {
        let progress = gesture?.progress ?? 0
        gesture = nil
        if commit, let target {
            install(target, focusing: focusAssetIndex, viewportY: pinchCentroid.y, latest: false)
            // UICollectionView rounds installed cell geometry to display
            // pixels. Use those actual endpoints before settling the labels.
            for index in transitionItems.indices {
                guard let header = transitionItems[index].view as? TimelineSemanticCollectionCell,
                      let id = header.nodeID, let itemIndex = itemIndexes[id],
                      let native = collection.cellForItem(at: IndexPath(item: itemIndex, section: 0)) else { continue }
                transitionItems[index].end = collection.convert(native.frame, to: view)
                transitionItems[index].endHeaderAppearance = HeaderAppearance(
                    opacity: headerOpacity(at: itemIndex), backgroundOpacity: headerBackgroundOpacity(at: itemIndex)
                )
            }
            input?.scaleChanged(target.scale)
        }
        guard !UIAccessibility.isReduceMotionEnabled, transitionSurface != nil else { finishPresentation(); return }
        let duration = 0.16 + Double(commit ? 1 - progress : progress) * 0.18
        let animator = UIViewPropertyAnimator(duration: duration, dampingRatio: 1) { [weak self] in
            self?.renderProgress(commit ? 1 : 0)
        }
        self.animator = animator
        animator.addCompletion { [weak self] _ in self?.finishPresentation() }
        animator.startAnimation()
    }

    private func cancelTracking() {
        cancelTransitionProjection()
        collection.transform = .identity
        guard gesture != nil else { return }
        settle(commit: false)
    }

    private func retirePresentationForNewInput() {
        finishPresentation()
        // 手指、键盘和辅助操作采用同一接管边界，旧淡出不能继续持有下次要复用的视图。
        if transitionSurface != nil || animator != nil {
            completePresentationCleanup()
        }
    }

    private func finishPresentation() {
        guard !isPresentationCrossfading else { return }
        // Explicit finish invokes completions while the animator is stopped.
        if animator?.state == .active {
            animator?.stopAnimation(true)
        }
        animator = nil
        guard let surface = transitionSurface else {
            completePresentationCleanup()
            return
        }
        collection?.alpha = 1
        for path in collection.indexPathsForVisibleItems {
            guard let projection, projection.items.indices.contains(path.item),
                  let cell = collection.cellForItem(at: path) else { continue }
            (cell as? TimelineSemanticCollectionCell)?.setPresentationVisible(!projection.items[path.item].isHeader)
        }
        if !scale.isAssets {
            // Swap identical logos in one frame. Compositing two translucent
            // copies during the media fade would briefly darken the placeholder.
            for item in transitionItems {
                (item.view as? TimelineSemanticTransitionImageView)?.hidePlaceholderForHandoff()
            }
        }
        guard !UIAccessibility.isReduceMotionEnabled else {
            completePresentationCleanup(surface: surface)
            return
        }
        isPresentationCrossfading = true
        let mediaSurface = transitionMediaSurface
        let fade = UIViewPropertyAnimator(duration: 0.18, curve: .easeOut) {
            mediaSurface?.alpha = 0
        }
        animator = fade
        fade.addCompletion { [weak self, weak surface] _ in
            guard let self, let surface, transitionSurface === surface else { return }
            completePresentationCleanup(surface: surface)
        }
        fade.startAnimation()
    }

    private func completePresentationCleanup(surface: UIView? = nil) {
        if let surface, transitionSurface !== surface {
            return
        }
        if animator?.state == .active {
            animator?.stopAnimation(true)
        }
        animator = nil
        isPresentationCrossfading = false
        localTransitionTasks.forEach { $0.cancel() }
        localTransitionTasks = []
        transitionSurface?.removeFromSuperview()
        transitionSurface = nil
        transitionMediaSurface = nil
        if collection != nil, !scale.isAssets {
            for cell in collection.visibleCells.compactMap({ $0 as? TimelineSemanticCollectionCell }) {
                let isVisible = deferredInput?.isActive ?? input?.isActive ?? false
                cell.coverVisibility?.setVisible(isVisible, deferred: isUpdatingSwiftUI)
            }
        }
        transitionItems = []
        transitionHostingControllers = []
        transitionChromeKeysInUse = []
        target = nil
        input?.transitionScaleChanged(scale)
        collection?.alpha = 1
        collection?.panGestureRecognizer.isEnabled = true
        collection?.visibleCells.forEach { ($0 as? TimelineSemanticCollectionCell)?.setPresentationVisible(true) }
        handoffImages = [:]
        if let deferred = deferredInput {
            deferredInput = nil
            update(deferred)
        }
        publishViewport()
    }

    @objc private func interrupted() {
        cancelTransitionProjection()
        collection?.transform = .identity
        finishSelectionDrag()
        #if DEBUG
            scrollPerformanceDiagnostics.stop()
        #endif
        cancelLatestScroll()
        collection?.setContentOffset(collection.contentOffset, animated: false)
        gesture = nil
        cancelTransitionWarmup()
        windowExpansionTask?.cancel()
        windowExpansionTask = nil
        completePresentationCleanup()
    }

    func stop() {
        visibleRefreshTask?.cancel()
        visibleRefreshTask = nil
        needsVisibleRefresh = false
        nativePhotoObservationKey = nil
        nativePhotoObservationOwner = UUID()
        cancelSelectionPresence()
        sceneGeometryTask?.cancel(); sceneGeometryTask = nil
        preparedSceneGeometry = nil; pendingSceneInput = nil; sceneGeometryKey = nil
        stopStartupPhotoDisplayCheck()
        if let runtime = input?.runtime {
            runtime.browsingAnchor = currentBrowsingAnchor() ?? preGroupingAnchor ?? runtime.browsingAnchor
        }
        interrupted()
        windowExpansionTask?.cancel()
        windowExpansionTask = nil
        loadOlderTask?.cancel()
        loadOlderTask = nil
        viewportTask?.cancel()
        viewportTask = nil
        cancelTransitionChromeWarmup(resetCache: true)
        input?.media.updateTransitionThumbnailWarmup([])
        transitionHostingControllers = []
        transitionHostingControllerPool = []
        transitionHostingControllerCursor = 0
        transitionHeaderPool = []; transitionBadgePool = []
        transitionHeaderCursor = 0; transitionBadgeCursor = 0
        deferredInput = nil
        input = nil
        preGroupingAnchor = nil
        pendingRootReturn = nil
        completeProjections.removeAll()
        collection?.visibleCells.forEach { ($0 as? TimelineSemanticCollectionCell)?.clearContent() }
    }

    func captureRootReturnOrigin() {
        if let anchor = currentBrowsingAnchor() {
            preGroupingAnchor = anchor
        }
    }

    private func currentBrowsingAnchor() -> TimelineRootReturnAnchor? {
        guard projection?.scale.isAssets == true,
              let item = focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY)), let catalog else { return nil }
        // update() may already hold the destination scale. Measure the
        // bookmark's edge against the still-installed asset projection.
        let atLatest = projection.map { $0.nodeRange.upperBound == catalog.count(at: $0.scale) } == true
            && layout.height - collection.contentOffset.y - collection.bounds.height + collection.contentInset.bottom < 24
        return TimelineRootReturnAnchor(
            assetID: catalog.assets[representativeIndex(item)].id,
            viewportFraction: (item.frame.midY - collection.contentOffset.y) / max(1, collection.bounds.height),
            atLatest: atLatest, atTop: collection.contentOffset.y <= -collection.contentInset.top + 1
        )
    }

    func prepareRootReturn(assetID: String?) {
        finishPresentation()
        if let assetID, catalog?.assetIndexes[assetID] != nil {
            pendingRootReturn = .init(assetID: assetID, viewportFraction: 0.5, atLatest: false, atTop: false)
        } else if let anchor = preGroupingAnchor, catalog?.assetIndexes[anchor.assetID] != nil {
            pendingRootReturn = anchor
        } else {
            pendingRootReturn = nil
        }
    }

    #if DEBUG
        var liveDensityColumns: Int? {
            scale.photoColumns
        }

        func liveDensityInspection() -> [String: Any] {
            let photos = projection?.items.filter { !$0.isHeader } ?? []
            let visible = collection.visibleCells.compactMap { $0 as? TimelineSemanticCollectionCell }
            return ["baseColumns": scale.photoColumns ?? 0,
                    "availableBaseColumns": TimelineSemanticScale.photoDensities(size: lastSize, isPhone: traitCollection.userInterfaceIdiom == .phone).compactMap(\.photoColumns),
                    "actualColumns": scale.photoColumnCount(size: lastSize, isPhone: traitCollection.userInterfaceIdiom == .phone) ?? 0,
                    "catalogCount": catalog?.assets.count ?? 0, "photoItemCount": photos.count,
                    "headerCount": projection?.items.count(where: \.isHeader) ?? 0,
                    "visibleCells": visible.count, "decodedCells": visible.count { $0.nativePhotoView?.thumbnail.diagnosticHasImage == true },
                    "retryCells": visible.count { $0.nativePhotoView?.thumbnail.diagnosticShowsRetry == true },
                    "loadStates": Dictionary(visible.compactMap { $0.nativePhotoView?.thumbnail.diagnosticLoadState }.map { ($0, 1) }, uniquingKeysWith: +),
                    "hasVisibleDateRange": lastVisiblePhotoDates != nil,
                    "usesNativeDataSource": collection.dataSource === self]
        }

        func prepareLivePinch() -> Bool {
            guard input?.isActive == true, collection.window != nil, animator == nil, transitionSurface == nil,
                  projection?.items.isEmpty == false else { return false }
            if !scale.isAssets {
                changeScale(coarser: false)
                return false
            }
            return true
        }

        func livePinchChangeScale(coarser: Bool) -> Bool {
            guard input?.isActive == true, collection.window != nil, animator == nil, transitionSurface == nil,
                  nextPinchScale(coarser: coarser) != nil,
                  focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY)) != nil,
                  let next = nextPinchScale(coarser: coarser), ensureTransitionProjection(next, ready: {}) else { return false }
            changeScale(coarser: coarser)
            return true
        }
    #endif

    func changeScale(coarser: Bool) {
        guard gesture == nil, let next = nextPinchScale(coarser: coarser),
              let focused = focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY)),
              ensureTransitionProjection(next, ready: { [weak self] in self?.changeScale(coarser: coarser) }) else { return }
        retirePresentationForNewInput()
        focusAssetIndex = representativeIndex(focused)
        pinchCentroid = CGPoint(x: collection.bounds.width / 2, y: focused.frame.midY - collection.contentOffset.y)
        #if DEBUG
            scrollPerformanceDiagnostics.start(scrollView: collection, eligible: { [weak self] in self?.input?.isActive == true },
                                               interaction: { [weak self] in self?.animator != nil || self?.transitionSurface != nil },
                                               reportName: "pinch-grid-performance-debug.json")
        #endif
        prepareTransition(to: next)
        settle(commit: true)
        if UIAccessibility.isVoiceOverRunning {
            let index = projection?.items.firstIndex { !$0.isHeader && $0.assetRange.contains(focusAssetIndex) }
            let cell = index.flatMap { collection.cellForItem(at: IndexPath(item: $0, section: 0)) }
            UIAccessibility.post(notification: .layoutChanged, argument: cell ?? collection)
        }
    }

    @objc private func coarsen() -> Bool {
        changeScale(coarser: true); return true
    }

    @objc private func refine() -> Bool {
        changeScale(coarser: false); return true
    }

    @objc private func refreshRequested() {
        guard let input else { return }
        Task { [weak self] in
            await input.refresh()
            self?.collection.refreshControl?.endRefreshing()
        }
    }

    private lazy var bottomPullPan = UIPanGestureRecognizer(target: self, action: #selector(pulledFromBottom(_:)))
    private var bottomPullStart = CGPoint.zero

    @objc private func pulledFromBottom(_ pan: UIPanGestureRecognizer) {
        guard pan.state == .ended, let input, input.isActive, !input.assetSelectionActive,
              gesture == nil, animator == nil else { return }
        let end = pan.location(in: view)
        if PhotosBottomPullPolicy.opensSearch(start: bottomPullStart.y, bottom: view.bounds.maxY - collection.contentInset.bottom,
                                              dx: end.x - bottomPullStart.x, dy: end.y - bottomPullStart.y)
        {
            input.bottomPull?()
        }
    }

    func scrollViewWillBeginDragging(_: UIScrollView) {
        scrollLandingY = nil
        scrollSampleTimestamp = nil
        scrollVelocity = 0
        cancelLatestScroll()
        guard input?.isActive == true, gesture == nil, animator == nil else { return }
        #if DEBUG
            scrollPerformanceDiagnostics.start(scrollView: collection) { [weak self] in
                guard let self else { return false }
                return input?.isActive == true && scale.isAssets && gesture == nil && animator == nil
            }
        #endif
        publishScrollGestureBoundary()
        cancelTransitionWarmup()
        olderExpansionRearmOffset = nil
        newerExpansionRearmOffset = nil
    }

    func scrollViewWillEndDragging(_: UIScrollView, withVelocity _: CGPoint, targetContentOffset: UnsafeMutablePointer<CGPoint>) {
        scrollLandingY = targetContentOffset.pointee.y
        if input?.isOpeningWindow == true, targetContentOffset.pointee.y < collection.contentOffset.y {
            loadOlderIfNeeded(approaching: targetContentOffset.pointee.y)
        }
        // Publish the OS-predicted landing region before deceleration begins.
        viewportTask?.cancel()
        viewportTask = nil
        publishViewport()
    }

    func scrollViewDidScroll(_ scrollView: UIScrollView) {
        #if DEBUG
            let workStartedAt = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("ScrollCallback", seconds: CACurrentMediaTime() - workStartedAt) }
        #endif
        guard !isInstalling, gesture == nil, animator == nil, input?.isActive == true else { return }
        let now = CACurrentMediaTime()
        if scrollView.contentOffset.y != lastOffset {
            input?.media.noteTimelineMovement(at: now)
        }
        if let previous = scrollSampleTimestamp, now > previous {
            scrollVelocity = (scrollView.contentOffset.y - lastOffset) / (now - previous)
        }
        scrollSampleTimestamp = now
        updateVisibleHeaderAppearances()
        let gap = bottomGap(for: scrollView)
        input?.scrolled(scrollView.contentOffset.y - lastOffset, gap, scrollView.isDragging || scrollView.isDecelerating)
        lastOffset = scrollView.contentOffset.y
        scheduleViewportPublication()
        scheduleWindowExpansion()
        if input?.isOpeningWindow == true, scrollVelocity < 0, scrollView.isDragging || scrollView.isDecelerating {
            loadOlderIfNeeded(approaching: scrollView.contentOffset.y)
        }
    }

    private func bottomGap(for scrollView: UIScrollView) -> CGFloat {
        isAtLatest ? 0 : max(25, layout.height - scrollView.contentOffset.y - scrollView.bounds.height + scrollView.contentInset.bottom)
    }

    private func publishScrollGestureBoundary() {
        guard let collection, input?.isActive == true else { return }
        input?.scrolled(0, bottomGap(for: collection), false)
    }

    private func headerOpacity(at index: Int) -> CGFloat {
        TimelinePinnedDayHeaderGeometry.opacity(
            at: index,
            frames: layout.frames,
            headers: layout.headerIndices,
            top: collection.contentOffset.y + layout.pinnedHeaderTopInset
        )
    }

    private func headerBackgroundOpacity(at index: Int) -> CGFloat {
        TimelinePinnedDayHeaderGeometry.backgroundOpacity(
            at: index,
            frames: layout.frames,
            headers: layout.headerIndices,
            top: collection.contentOffset.y + layout.pinnedHeaderTopInset
        )
    }

    private func updateVisibleHeaderAppearances() {
        guard scale.isAssets, !layout.headerIndices.isEmpty, let projection else { return }
        for path in collection.indexPathsForVisibleItems
            where projection.items.indices.contains(path.item) && projection.items[path.item].isHeader
        {
            guard let cell = collection.cellForItem(at: path) as? TimelineSemanticCollectionCell else { continue }
            cell.setHeaderOpacity(headerOpacity(at: path.item))
            cell.setHeaderBackgroundOpacity(headerBackgroundOpacity(at: path.item))
        }
    }

    func scrollViewDidEndScrollingAnimation(_: UIScrollView) {
        if input?.isOpeningWindow == true {
            loadOlderIfNeeded()
        }
    }

    func scrollViewDidEndDecelerating(_: UIScrollView) {
        scrollLandingY = nil
        scrollVelocity = 0
        #if DEBUG
            scrollPerformanceDiagnostics.stop()
        #endif
        applyOpeningHistoryAfterScroll()
        publishScrollGestureBoundary()
        viewportTask?.cancel()
        viewportTask = nil
        publishViewport()
        loadOlderIfNeeded()
    }

    func scrollViewDidEndDragging(_: UIScrollView, willDecelerate decelerate: Bool) {
        if !decelerate {
            scrollLandingY = nil
            scrollVelocity = 0
            #if DEBUG
                scrollPerformanceDiagnostics.stop()
            #endif
            applyOpeningHistoryAfterScroll()
            publishScrollGestureBoundary()
            viewportTask?.cancel()
            viewportTask = nil
            publishViewport(); loadOlderIfNeeded()
        }
    }

    private func applyOpeningHistoryAfterScroll() {
        if preparedSceneGeometry != nil, let pendingSceneInput, input?.isActive == true {
            update(pendingSceneInput)
        }
        guard gesture == nil, animator == nil, input?.isOpeningWindow == true,
              let deferredInput, !deferredInput.isOpeningWindow else { return }
        update(deferredInput)
    }

    private func loadOlderIfNeeded(approaching offset: CGFloat? = nil) {
        guard loadOlderTask == nil, gesture == nil, animator == nil,
              projection?.nodeRange.lowerBound == 0,
              (offset ?? collection.contentOffset.y) < collection.bounds.height * (offset == nil ? 1 : 2),
              let input, input.isActive else { return }
        loadOlderTask = Task { [weak self] in
            await input.loadOlder()
            self?.loadOlderTask = nil
        }
    }

    private func publishViewport() {
        #if DEBUG
            let workStartedAt = CACurrentMediaTime()
            defer { scrollPerformanceDiagnostics.recordWork("ViewportPublish", seconds: CACurrentMediaTime() - workStartedAt) }
        #endif
        guard let input, input.isActive, let catalog, let projection, collection != nil,
              gesture == nil, animator == nil, transitionSurface == nil, !isInstalling else { return }
        refreshSelectionPresence()
        let visibleItems = collection.indexPathsForVisibleItems.compactMap { path -> TimelineSemanticProjection.Item? in
            guard projection.items.indices.contains(path.item) else { return nil }
            let item = projection.items[path.item]
            return item.isHeader ? nil : item
        }
        if scale.isPhotoDensity {
            let viewport = CGRect(x: collection.bounds.minX, y: collection.bounds.minY + collection.adjustedContentInset.top,
                                  width: collection.bounds.width, height: max(0, collection.bounds.height - collection.adjustedContentInset.top - collection.adjustedContentInset.bottom))
            let dates = visibleItems.filter { $0.frame.intersects(viewport) }.map { catalog.assets[representativeIndex($0)].timelineLocalDate }
            let range = TimelineVisiblePhotoDates(dates: dates)
            if range != lastVisiblePhotoDates || lastVisibleDateOwner != input.media.management.generation {
                lastVisiblePhotoDates = range
                lastVisibleDateOwner = input.media.management.generation
                let owner = input.media.management.generation
                Task { @MainActor [weak self] in
                    guard let current = self?.input, current.media.management.generation == owner else { return }
                    current.visibleDatesChanged(range)
                }
            }
        }
        let indexes = visibleItems.map(representativeIndex)
        let assets = indexes.map { catalog.assets[$0] }
        let ids = Set(assets.map(\.id))
        if !collection.isDragging, !collection.isDecelerating,
           let item = focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY))
        {
            input.focusChanged(catalog.assets[representativeIndex(item)])
        }
        let side = scale.isAssets
            ? visibleItems.map { max($0.frame.width, $0.frame.height) }.max().map { min(2048, max(1, Int(($0 * traitCollection.displayScale).rounded(.up)))) } ?? 1
            : 900
        let target = MediaPixelSize(width: side, height: side)
        if !collection.isDragging, !collection.isDecelerating {
            scheduleTransitionWarmup()
        }
        var prefetch: [TimelineAssetSummary] = []
        if scale.isAssets {
            let regions = TimelineThumbnailPreheatGeometry.regions(viewport: collection.bounds, velocity: scrollVelocity,
                                                                   landingY: scrollLandingY, contentHeight: layout.height)
            let candidates = (layout.intersectingIndices(in: regions.nearby) + layout.intersectingIndices(in: regions.landing)).filter {
                !projection.items[$0].isHeader && !ids.contains(projection.items[$0].id)
            }
            let ordered = TimelineThumbnailPreheatGeometry.orderedIndices(candidates, frames: layout.frames,
                                                                          viewport: collection.bounds, velocity: scrollVelocity, landing: regions.landing)
            prefetch = ordered.map { catalog.assets[representativeIndex(projection.items[$0])] }
            #if DEBUG
                scrollPerformanceDiagnostics.recordPreheat(prefetchCount: prefetch.count,
                                                           lookaheadScreens: Double((regions.landing.midY - collection.bounds.midY) / max(1, collection.bounds.height)))
            #endif
        }
        let prefetchIDs = prefetch.map(\.id)
        let newest = scale.isAssets ? Array(catalog.assets.suffix(48).reversed()) : []
        guard ids != lastVisibleIDs || target != lastPublishedTarget || scale != lastPublishedScale || prefetchIDs != lastPrefetchIDs
            || (scale.isAssets && input.runtime.thumbnailPreheatPlan?.newestAssets != newest) else { return }
        lastVisibleIDs = ids
        lastPrefetchIDs = prefetchIDs
        lastPublishedTarget = target
        lastPublishedScale = scale
        input.runtime.thumbnailPreheatPlan = scale.isAssets
            ? .init(newestAssets: newest, viewportAssets: assets, prefetchAssets: prefetch)
            : nil
        input.visibleAssetsChanged(assets, target, scale)
    }

    private func cancelSelectionPresence() {
        selectionPresenceTask?.cancel(); selectionPresenceTask = nil
        selectionPresenceIDs = []; selectionPresenceOwner = nil
    }

    private func selectionVisibleAssets() -> [(TimelineSemanticCollectionCell, TimelineAssetSummary)] {
        guard let catalog, let projection else { return [] }
        return collection.indexPathsForVisibleItems.compactMap { path in
            guard projection.items.indices.contains(path.item), !projection.items[path.item].isHeader,
                  let cell = collection.cellForItem(at: path) as? TimelineSemanticCollectionCell else { return nil }
            return (cell, catalog.assets[representativeIndex(projection.items[path.item])])
        }
    }

    private func refreshSelectionPresence() {
        guard let input, input.isActive, input.assetSelectionActive, scale.isAssets, collection != nil else {
            cancelSelectionPresence(); return
        }
        let visible = selectionVisibleAssets()
        for (cell, asset) in visible {
            cell.setPresence(input.media.selectionPresence(for: asset))
        }
        let assets = visible.map(\.1), ids = Set(assets.map(\.id)), owner = input.media.management.generation
        guard ids != selectionPresenceIDs || owner != selectionPresenceOwner else { return }
        selectionPresenceIDs = ids; selectionPresenceOwner = owner
        selectionPresenceTask?.cancel()
        let media = input.media
        selectionPresenceTask = Task { @MainActor [weak self] in
            await media.prepareSelectionPresence(assets)
            guard !Task.isCancelled, let self, let current = self.input, current.isActive,
                  current.assetSelectionActive, current.media === media, media.management.generation == owner else { return }
            for (cell, asset) in selectionVisibleAssets() {
                cell.setPresence(media.selectionPresence(for: asset))
            }
        }
    }

    private func scheduleTransitionWarmup() {
        guard transitionWarmTask == nil else { return }
        let generation = UUID()
        transitionWarmGeneration = generation
        transitionWarmTask = Task { @MainActor [weak self] in
            do {
                try await Task.sleep(for: .milliseconds(350))
            } catch {
                return
            }
            guard let self else { return }
            defer {
                if transitionWarmGeneration == generation {
                    transitionWarmTask = nil
                }
            }
            guard !Task.isCancelled, gesture == nil, animator == nil, transitionSurface == nil,
                  !collection.isDragging, !collection.isDecelerating, input?.isActive == true else { return }
            await warmAdjacentProjections()
            guard !Task.isCancelled, gesture == nil, animator == nil, transitionSurface == nil,
                  !collection.isDragging, !collection.isDecelerating, input?.isActive == true else { return }
            let interval = Self.signposter.beginInterval("TransitionWarmup", id: Self.signposter.makeSignpostID())
            warmTransitionNeighborhood()
            Self.signposter.endInterval("TransitionWarmup", interval)
        }
    }

    /// 空闲时在并发执行器构建相邻层级，手势不再承担首次整库布局的预热工作。
    private func warmAdjacentProjections() async {
        guard let sourceCatalog = catalog, let input, lastSize.width > 0 else { return }
        let currentScale = scale
        for coarser in [false, true] {
            guard !Task.isCancelled, let next = currentScale.adjacent(coarser: coarser, includesDateCards: input.includesDateCardsInPinch),
                  completeProjections[next] == nil else { continue }
            let key = SceneGeometryKey(revision: input.revision, scene: input.effectiveScenePlan?.revision,
                                       scale: next, size: lastSize,
                                       minimumHeight: projectionMinimumHeight,
                                       isPhone: traitCollection.userInterfaceIdiom == .phone,
                                       dark: traitCollection.userInterfaceStyle == .dark, owner: input.media.management.generation)
            guard let prepared = try? await Self.prepareSceneGeometry(catalog: sourceCatalog, plan: input.effectiveScenePlan, key: key, matching: completeProjections[currentScale]),
                  !Task.isCancelled, catalog === sourceCatalog, revision == key.revision, scale == currentScale,
                  lastSize == key.size, self.input?.isActive == true, self.input?.media === input.media,
                  self.input?.effectiveScenePlan?.revision == key.scene,
                  input.media.management.generation == key.owner,
                  traitCollection.userInterfaceStyle == (key.dark ? .dark : .light),
                  projectionMinimumHeight == key.minimumHeight else { return }
            if completeProjections[next] == nil {
                if completeProjections.count >= 3,
                   let furthest = completeProjections.keys.filter({ $0 != currentScale }).max(by: {
                       abs($0.rawValue - currentScale.rawValue) < abs($1.rawValue - currentScale.rawValue)
                   })
                {
                    completeProjections.removeValue(forKey: furthest)
                }
                completeProjections[next] = prepared.1
            }
        }
    }

    private func cancelTransitionWarmup() {
        transitionWarmGeneration = UUID()
        transitionWarmTask?.cancel()
        transitionWarmTask = nil
    }

    private func warmTransitionNeighborhood() {
        guard let input, let catalog, let projection, input.media.pipeline != nil,
              let focused = focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY)) else { return }
        var descriptors: [MediaRequestDescriptor] = []
        var chromePlans = layout.intersectingIndices(in: collection.bounds).map { projection.items[$0] }.compactMap {
            transitionChromePlan(for: $0, scale: scale, catalog: catalog)
        }
        let adjacentDirections = scale.isAssets ? [true, false] : [false, true]
        for coarser in adjacentDirections {
            // 相邻投影由并发任务准备；缩略图和角标预热只消费已缓存的布局。
            guard let nextScale = nextPinchScale(coarser: coarser), completeProjections[nextScale] != nil else { continue }
            let focus = representativeIndex(focused)
            let next = makeProjection(scale: nextScale, focus: focus)
            let y = offset(for: next, focus: focus, viewportY: focused.frame.midY - collection.contentOffset.y, latest: false)
            let rect = CGRect(origin: CGPoint(x: 0, y: y), size: collection.bounds.size)
            let area = rect.insetBy(dx: 0, dy: -rect.height * 0.25)
            let candidateIndexes = projectionIndexes(next, in: area)
            chromePlans += candidateIndexes.map { next.items[$0] }.compactMap {
                transitionChromePlan(for: $0, scale: nextScale, catalog: catalog)
            }
            let warmIndexes = TimelineSemanticTransitionPolicy.warmIndexes(
                items: next.items,
                area: area,
                focus: CGPoint(x: area.midX, y: rect.midY), candidateIndexes: candidateIndexes
            )
            descriptors += warmIndexes.map { index in
                let item = next.items[index]
                let asset = catalog.assets[item.assetRange.contains(focus) ? focus : item.assetRange.lowerBound]
                return thumbnailDescriptor(asset: asset, frame: item.frame, scale: nextScale)
            }
        }
        let sourceArea = collection.bounds.insetBy(dx: 0, dy: -collection.bounds.height)
        descriptors += layout.intersectingIndices(in: sourceArea).map { projection.items[$0] }.filter { !$0.isHeader }
            .sorted { abs($0.frame.midY - collection.bounds.midY) < abs($1.frame.midY - collection.bounds.midY) }
            .prefix(24).map { item -> MediaRequestDescriptor in
                let asset = catalog.assets[representativeIndex(item)]
                return thumbnailDescriptor(asset: asset, frame: item.frame, scale: scale)
            }
        var seenDescriptors = Set<MediaRequestDescriptor>()
        let orderedDescriptors = descriptors.filter { seenDescriptors.insert($0).inserted }
        input.media.updateTransitionThumbnailWarmup(orderedDescriptors)
        scheduleTransitionChromeWarmup(plans: chromePlans)
    }

    private func scheduleTransitionChromeWarmup(plans: [TransitionChromePlan]) {
        var seen = Set<TransitionChromeKey>()
        let desiredPlans = plans.filter { seen.insert($0.key).inserted }
        let boundedPlans = Array(desiredPlans.prefix(TimelineSemanticTransitionPolicy.warmLimit))
        let desiredKeys = Set(boundedPlans.map(\.key))
        transitionChromeControllers = transitionChromeControllers.filter { desiredKeys.contains($0.key) }

        cancelTransitionChromeWarmup()
        let missingPlans = boundedPlans.filter { transitionChromeControllers[$0.key] == nil }
        guard !missingPlans.isEmpty, gesture == nil, transitionSurface == nil else { return }

        transitionChromeWarmGeneration &+= 1
        let generation = transitionChromeWarmGeneration
        transitionChromeWarmTask = Task { @MainActor [weak self] in
            guard let self else { return }
            for plan in missingPlans {
                guard !Task.isCancelled, gesture == nil, transitionSurface == nil else { break }
                let controller = UIHostingController(rootView: plan.content)
                controller.safeAreaRegions = []
                controller.view.backgroundColor = .clear
                controller.view.frame = CGRect(origin: .zero, size: plan.size)
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                transitionChromeControllers[plan.key] = controller
                try? await Task.sleep(for: .milliseconds(4))
            }
            if transitionChromeWarmGeneration == generation {
                transitionChromeWarmTask = nil
            }
        }
    }

    private func cancelTransitionChromeWarmup(resetCache: Bool = false) {
        transitionChromeWarmGeneration &+= 1
        transitionChromeWarmTask?.cancel()
        transitionChromeWarmTask = nil
        if resetCache {
            transitionChromeControllers = [:]
            transitionChromeKeysInUse = []
        }
    }

    @objc private func receivedMemoryWarning() {
        interrupted()
        completeProjections.removeAll()
        cancelTransitionChromeWarmup(resetCache: true)
        transitionHostingControllers = []
        transitionHostingControllerPool = []
        transitionHostingControllerCursor = 0
    }

    private func thumbnailDescriptor(asset: TimelineAssetSummary, frame: CGRect, scale: TimelineSemanticScale) -> MediaRequestDescriptor {
        let side = scale.isAssets ? min(2048, max(1, Int((max(frame.width, frame.height) * traitCollection.displayScale).rounded(.up)))) : 900
        return MediaRequestDescriptor(assetID: asset.id, updatedAt: asset.thumbnailRevision, derivative: .thumbnail,
                                      targetPixels: .init(width: side, height: side))
    }

    private func scheduleViewportPublication() {
        guard viewportTask == nil else { return }
        let fast = scale.isAssets && abs(scrollVelocity) > collection.bounds.height * 2
        viewportTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(fast ? 50 : 120))
            guard !Task.isCancelled, let self else { return }
            viewportTask = nil
            publishViewport()
        }
    }

    private func scheduleWindowExpansion() {
        guard !scale.isAssets, windowExpansionTask == nil else { return }
        windowExpansionTask = Task { @MainActor [weak self] in
            await Task.yield()
            guard !Task.isCancelled, let self else { return }
            windowExpansionTask = nil
            guard gesture == nil, animator == nil, input?.isActive == true else { return }
            expandWindowIfNeeded()
        }
    }

    private func expandWindowIfNeeded() {
        guard !isExpanding, let projection, let catalog, let bounds = materializedAssetBounds else { return }
        let firstY = bounds.minY, lastY = bounds.maxY
        let viewport = collection.bounds
        let older = viewport.minY - firstY < viewport.height
        let newer = lastY - viewport.maxY < viewport.height
        // Native indicator dragging can jump beyond the materialized window.
        // Rebuild around the destination using metadata, preserving that offset.
        if !layout.intersectingIndices(in: viewport).contains(where: { !projection.items[$0].isHeader }) {
            let maximum = max(0, layout.height - viewport.height + collection.contentInset.bottom)
            guard viewport.minY >= -collection.contentInset.top, viewport.minY <= maximum else { return }
            _ = completeProjection(at: scale)
            guard let focus = completeProjections[scale]?.nearest(to: viewport.midY) else { return }
            isExpanding = true
            let asset = representativeIndex(focus)
            install(makeProjection(scale: scale, focus: asset), focusing: asset,
                    viewportY: focus.frame.midY - collection.contentOffset.y, latest: false)
            olderExpansionRearmOffset = nil
            newerExpansionRearmOffset = nil
            isExpanding = false
            return
        }
        let expandOlder = older && projection.nodeRange.lowerBound > 0
            && olderExpansionRearmOffset.map { collection.contentOffset.y <= $0 } != false
        let expandNewer = newer && projection.nodeRange.upperBound < catalog.count(at: scale)
            && newerExpansionRearmOffset.map { collection.contentOffset.y >= $0 } != false
        guard expandOlder || expandNewer,
              let focus = focusedItem(at: CGPoint(x: collection.bounds.midX, y: collection.bounds.midY)) else { return }
        var lower = expandOlder ? max(0, projection.nodeRange.lowerBound - (scale.isAssets ? 180 : 26)) : projection.nodeRange.lowerBound
        var upper = expandNewer ? min(catalog.count(at: scale), projection.nodeRange.upperBound + (scale.isAssets ? 180 : 26)) : projection.nodeRange.upperBound
        guard lower != projection.nodeRange.lowerBound || upper != projection.nodeRange.upperBound else { return }
        let limit = scale.isAssets ? 1080 : 156
        if upper - lower > limit {
            if expandOlder {
                upper = lower + limit
            } else {
                lower = upper - limit
            }
        }
        isExpanding = true
        let representative = representativeIndex(focus)
        let viewportY = focus.frame.midY - collection.contentOffset.y
        let next = makeProjection(scale: scale, focus: representative, range: lower ..< upper)
        install(next, focusing: representative, viewportY: viewportY, latest: false)
        let rearmDistance = collection.bounds.height * 0.5
        if expandOlder {
            olderExpansionRearmOffset = collection.contentOffset.y - rearmDistance
        }
        if expandNewer {
            newerExpansionRearmOffset = collection.contentOffset.y + rearmDistance
        }
        isExpanding = false
    }

    func openingSource(for asset: TimelineAssetSummary) -> (target: AssetViewerDismissalTarget, image: UIImage?)? {
        guard gesture == nil, animator == nil, scale.isAssets, let projection,
              let index = itemIndexes[asset.id], projection.items.indices.contains(index), !projection.items[index].isHeader,
              let target = dismissalTarget(assetID: asset.id, aspectRatio: asset.aspectRatio),
              let cell = collection.cellForItem(at: IndexPath(item: index, section: 0)) as? TimelineSemanticCollectionCell,
              cell.nodeID == asset.presentationID, cell.coverAssetID == asset.id, !cell.isHidden
        else { return nil }
        // Retain the displayed pixels before presentation changes timeline ownership.
        // A valid frame is useful even when its thumbnail has not finished loading.
        let image = cell.coverImageAssetID == asset.id ? cell.coverImage : nil
        return (target, image ?? cachedImage(asset: asset, frame: projection.items[index].frame))
    }

    func dismissalTarget(assetID: String, aspectRatio _: Double) -> AssetViewerDismissalTarget? {
        guard scale.isAssets, let projection, let index = itemIndexes[assetID],
              projection.items.indices.contains(index), !projection.items[index].isHeader else { return nil }
        let item = projection.items[index]
        guard item.frame.intersects(collection.bounds) else { return nil }
        let frame = collection.convert(item.frame, to: nil)
        return AssetViewerDismissalTarget(imageFrame: frame, cornerRadius: radius(scale), fillsFrame: true)
    }

    func gestureRecognizer(_ recognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        if recognizer === bottomPullPan {
            // UIScrollView 会重置滚动平移量，直接记录按下点。只监听最后 44pt，不覆盖缩略图。
            guard let input, input.bottomPull != nil, input.isActive, !input.assetSelectionActive else { return false }
            bottomPullStart = touch.location(in: view)
            return (0 ... 44).contains(view.bounds.maxY - collection.contentInset.bottom - bottomPullStart.y)
        }
        if recognizer === rangeSelectionPan {
            // 起点来自touch-down，不能用首次合并move事件的位置或速度反推。
            selectionDragStartPoint = touch.location(in: view)
            #if DEBUG
                scrollPerformanceDiagnostics.recordSelectionEvent("touch")
            #endif
        }
        return true
    }

    func gestureRecognizerShouldBegin(_ recognizer: UIGestureRecognizer) -> Bool {
        if recognizer === bottomPullPan {
            let delta = bottomPullPan.translation(in: view)
            return -delta.y > abs(delta.x)
        }
        if recognizer === rangeSelectionPan {
            guard input?.isActive == true, input?.assetSelectionActive == true, scale.isAssets,
                  gesture == nil, animator == nil else { return false }
            let position = rangeSelectionPan.location(in: view)
            let delta = CGPoint(x: position.x - selectionDragStartPoint.x, y: position.y - selectionDragStartPoint.y)
            let accepted = abs(delta.x) > max(4, abs(delta.y) * 1.15)
                && selectionAssetIndex(at: selectionDragStartPoint) != nil
            #if DEBUG
                scrollPerformanceDiagnostics.recordSelectionEvent(accepted ? "horizontalAccepted" : "verticalRejected", flush: true)
            #endif
            return accepted
        }
        guard selectionDrag == nil else { return false }
        let active = input?.isActive == true
        let hasFocus = focusedItem(at: recognizer.location(in: collection)) != nil
        return active && hasFocus
    }

    func gestureRecognizer(_ recognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
        if recognizer === rangeSelectionPan || other === rangeSelectionPan {
            return false
        }
        // UIKit/SwiftUI ancestor recognizers must not veto the two-finger path.
        // Our one-finger pan is explicitly suspended once the pinch begins.
        return true
    }
}
