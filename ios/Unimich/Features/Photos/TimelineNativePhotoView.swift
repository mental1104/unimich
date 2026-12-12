import Nuke
import UIKit

/// Rendering only: immutable photo/chrome values and actions, with no media-controller
/// observation, source discovery, disk access or SwiftUI hosting inside a photo cell.
@MainActor final class TimelineNativePhotoView: UIView, UIGestureRecognizerDelegate {
    let thumbnail = NativeGridThumbnailView()
    let isCompact: Bool
    private lazy var chrome = TimelineNativePhotoChromeView()
    private lazy var scene = UIButton(type: .system)
    var hasFocusableControl: Bool {
        !isCompact && !scene.isHidden
    }

    private lazy var originalDate = UILabel()
    private var activate: () -> Void = {}
    private var preview: () -> Void = {}
    private var toggleScene: () -> Void = {}

    init(compact: Bool = false) {
        isCompact = compact
        super.init(frame: .zero)
        clipsToBounds = true
        thumbnail.cancelGridThumbnailTask(clearImage: false)
        addSubview(thumbnail)
        if !compact {
            addSubview(chrome)
            originalDate.font = .preferredFont(forTextStyle: .caption2)
            originalDate.textColor = .white
            originalDate.layer.shadowColor = UIColor.black.cgColor
            originalDate.layer.shadowOpacity = 0.8; originalDate.layer.shadowRadius = 2
            chrome.addSubview(originalDate)
            var configuration = UIButton.Configuration.gray()
            configuration.cornerStyle = .capsule
            configuration.contentInsets = .init(top: 3, leading: 5, bottom: 3, trailing: 5)
            configuration.preferredSymbolConfigurationForImage = .init(pointSize: 11, weight: .semibold)
            configuration.imagePadding = 4
            scene.configuration = configuration
            scene.addAction(UIAction { [weak self] _ in self?.toggleScene() }, for: .touchUpInside)
            addSubview(scene)
        }
        let tap = UITapGestureRecognizer(target: self, action: #selector(tapped))
        let hold = UILongPressGestureRecognizer(target: self, action: #selector(held(_:)))
        hold.minimumPressDuration = 0.35; hold.allowableMovement = 10
        tap.delegate = self; hold.delegate = self
        tap.require(toFail: hold)
        addGestureRecognizer(tap); addGestureRecognizer(hold)
    }

    @available(*, unavailable)
    required init?(coder _: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(image: NativeGridThumbnail, asset: TimelineAssetSummary, hiddenImage: Bool, hiddenBadges: Bool,
                   saved: Bool, downloading: Bool, syncState: GallerySyncState? = nil, group: ResolvedTimelineScenes.Group?, originalDate: Date?,
                   activate: @escaping () -> Void, preview: @escaping () -> Void, toggleScene: @escaping () -> Void)
    {
        self.activate = activate; self.preview = preview; self.toggleScene = toggleScene
        thumbnail.configure(image)
        thumbnail.alpha = hiddenImage ? 0 : 1
        // 密集格只创建图片与手势，不为数百个小格分配隐藏的角标/按钮/日期视图。
        guard !isCompact else { setNeedsLayout(); return }
        chrome.alpha = hiddenImage || hiddenBadges ? 0 : 1
        chrome.configure(asset: asset, saved: saved, downloading: downloading, syncState: syncState)
        scene.isHidden = group == nil || hiddenImage || hiddenBadges
        if let group {
            scene.setTitle(String(group.count), for: .normal)
            scene.setImage(UIImage(systemName: group.expanded ? "rectangle.stack.badge.minus" : "rectangle.stack.badge.plus"), for: .normal)
            scene.accessibilityLabel = L10n.string(group.expanded ? "Collapse scene group" : "Expand scene group")
            scene.accessibilityValue = "\(group.count) photos"
        }
        self.originalDate.text = originalDate.map { TimelineCaptureDateFormatting.string(from: $0, dateStyle: .short, timeStyle: .none) }
        setNeedsLayout()
    }

    static func label(for asset: TimelineAssetSummary) -> String {
        var values = [TimelineCaptureDateFormatting.string(from: asset.captureLocalDate, dateStyle: .medium, timeStyle: .short),
                      asset.mediaKind == .video ? "Video" : "Photo"]
        if asset.isFavorite {
            values.append("Favorite")
        }
        if asset.livePhotoVideoID != nil {
            values.append("Live Photo")
        }
        if let stack = asset.stack {
            values.append("Stack of \(stack.assetCount)")
        }
        return values.joined(separator: ", ")
    }

    func suspend(clearImage: Bool = false) {
        thumbnail.cancelGridThumbnailTask(clearImage: clearImage)
    }

    func resume() {
        thumbnail.resumeGridThumbnailTask()
    }

    func performActivation() {
        activate()
    }

    func performPreview() {
        preview()
    }

    func performSceneToggle() {
        toggleScene()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        thumbnail.frame = bounds
        guard !isCompact else { return }
        chrome.frame = bounds
        originalDate.frame = CGRect(x: 3, y: 3, width: max(0, bounds.width - 6), height: 17)
        // 普通照片没有场景按钮；隐藏时不为每个可见单元格计算 UIButton 文字布局。
        if !scene.isHidden {
            let size = scene.sizeThatFits(bounds.size)
            scene.frame = CGRect(x: max(0, bounds.width - size.width - 3), y: max(0, bounds.height - size.height - 3), width: size.width, height: size.height)
        }
    }

    func gestureRecognizer(_: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        var view = touch.view
        while let current = view, current !== self {
            if current is UIControl {
                return false
            }
            view = current.superview
        }
        return true
    }

    @objc private func tapped() {
        activate()
    }

    @objc private func held(_ gesture: UILongPressGestureRecognizer) {
        if gesture.state == .began {
            preview()
        }
    }
}

/// 稳态网格与缩放过渡共用原生角标；尺寸变化只移动固定字号的子视图，不重新求解SwiftUI布局。
@MainActor final class TimelineNativePhotoChromeView: UIView {
    #if DEBUG
        private(set) static var viewsCreated = 0
    #endif
    private struct KindKey: Hashable {
        let live: Bool
        let panorama: Bool
        let stack: Int
    }

    // 角标文字和固定白色符号与资产身份无关；有界复用，避免每次可见状态更新重建附件。
    private static var kindCache: [KindKey: NSAttributedString] = [:]
    private var displayedKind: KindKey?
    private var durationLayoutText: String?
    private var durationLayoutFont: UIFont?
    private var durationLayoutSize = CGSize.zero
    private let favorite = UIImageView(image: UIImage(systemName: "heart.fill"))
    private let kind = UILabel()
    private let duration = UILabel()
    private let transfer = UIImageView()
    private let sync = UIImageView()

    init() {
        super.init(frame: .zero)
        #if DEBUG
            Self.viewsCreated += 1
        #endif
        isUserInteractionEnabled = false
        for label in [kind, duration] {
            label.font = .preferredFont(forTextStyle: .caption2)
            label.adjustsFontForContentSizeCategory = true
            label.textColor = .white
            label.layer.shadowColor = UIColor.black.cgColor
            label.layer.shadowOpacity = 0.8; label.layer.shadowRadius = 2
        }
        for image in [favorite, transfer, sync] {
            image.tintColor = .white; image.contentMode = .scaleAspectFit
        }
        favorite.backgroundColor = UIColor.black.withAlphaComponent(0.48)
        favorite.layer.cornerRadius = 11
        for view in [favorite, kind, duration, transfer, sync] {
            addSubview(view)
        }
    }

    @available(*, unavailable)
    required init?(coder _: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(asset: TimelineAssetSummary, saved _: Bool, downloading: Bool,
                   syncState: GallerySyncState?, hiddenLivePhoto: Bool = false)
    {
        favorite.isHidden = !asset.isFavorite
        sync.isHidden = syncState?.showsBadge != true
        sync.image = syncState.map { UIImage(systemName: $0.symbol) } ?? nil
        sync.accessibilityLabel = syncState.map { L10n.string($0.title) }
        sync.backgroundColor = UIColor.black.withAlphaComponent(0.55)
        sync.layer.cornerRadius = 11
        let key = KindKey(live: asset.livePhotoVideoID != nil && !hiddenLivePhoto,
                          panorama: asset.projectionType != nil, stack: max(1, asset.stack?.assetCount ?? 1))
        if displayedKind != key {
            if let cached = Self.kindCache[key] {
                kind.attributedText = cached
            } else {
                let badges = NSMutableAttributedString()
                func badge(_ symbol: String, text: String? = nil) {
                    if badges.length > 0 {
                        badges.append(NSAttributedString(string: "  "))
                    }
                    let attachment = NSTextAttachment()
                    attachment.image = UIImage(systemName: symbol)?.withTintColor(.white, renderingMode: .alwaysOriginal)
                    attachment.bounds = CGRect(x: 0, y: -2, width: 12, height: 12)
                    badges.append(NSAttributedString(attachment: attachment))
                    if let text {
                        badges.append(NSAttributedString(string: " " + text))
                    }
                }
                if key.live {
                    badge("livephoto")
                }
                if key.panorama {
                    badge("view.360")
                }
                if key.stack > 1 {
                    badge("square.stack.3d.up.fill", text: String(key.stack))
                }
                let text = NSAttributedString(attributedString: badges)
                if Self.kindCache.count >= 128 {
                    Self.kindCache.removeAll(keepingCapacity: true)
                }
                Self.kindCache[key] = text
                kind.attributedText = text
            }
            displayedKind = key
        }
        if asset.mediaKind == .video, let milliseconds = asset.durationMilliseconds {
            let seconds = max(0, milliseconds / 1000)
            duration.text = String(format: "%d:%02d", seconds / 60, seconds % 60)
        } else {
            duration.text = nil
        }
        // 本机关联由图库身份处理，不再重复显示“已保存”勾；保留实际下载提示。
        transfer.isHidden = !downloading
        transfer.image = UIImage(systemName: "arrow.down.circle")
        transfer.accessibilityLabel = L10n.string("Download in progress")
        setNeedsLayout()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        sync.frame = CGRect(x: 5, y: 5, width: 22, height: 22)
        favorite.frame = CGRect(x: max(0, bounds.width - 27), y: 5, width: 22, height: 22)
        kind.frame = CGRect(x: 3, y: max(0, bounds.height - 20), width: max(0, bounds.width - 6), height: 17)
        // 字号/文字不变时只移动角标；照片没有时长，不触发空 UILabel 的文字排版。
        if let text = duration.text, !text.isEmpty {
            if durationLayoutText != text || durationLayoutFont !== duration.font {
                duration.sizeToFit()
                durationLayoutText = text; durationLayoutFont = duration.font
                durationLayoutSize = duration.bounds.size
            }
        } else {
            durationLayoutText = nil; durationLayoutSize = .zero
        }
        duration.frame = CGRect(origin: CGPoint(x: (bounds.width - durationLayoutSize.width) / 2,
                                                y: max(0, bounds.height - durationLayoutSize.height - 3)), size: durationLayoutSize)
        transfer.frame = CGRect(x: max(0, bounds.width - 20), y: max(0, bounds.height - 20), width: 17, height: 17)
    }
}
