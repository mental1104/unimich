import Nuke
import UIKit

/// Rendering only: immutable photo/chrome values and actions, with no media-controller
/// observation, source discovery, disk access or SwiftUI hosting inside a photo cell.
@MainActor final class TimelineNativePhotoView: UIView, UIGestureRecognizerDelegate {
    let thumbnail = NativeGridThumbnailView()
    let isCompact: Bool
    private var chrome: TimelineNativePhotoChromeView?
    private var scene: UIButton?
    var hasFocusableControl: Bool {
        scene?.isHidden == false
    }

    private var dateLabel: UILabel?
    private var activate: () -> Void = {}
    private var preview: () -> Void = {}
    private var toggleScene: () -> Void = {}

    init(compact: Bool = false) {
        isCompact = compact
        super.init(frame: .zero)
        clipsToBounds = true
        thumbnail.cancelGridThumbnailTask(clearImage: false)
        addSubview(thumbnail)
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
        let needsBadges = asset.isFavorite || downloading || syncState?.showsBadge == true || originalDate != nil
            || asset.livePhotoVideoID != nil || asset.projectionType != nil || (asset.stack?.assetCount ?? 0) > 1
            || (asset.mediaKind == .video && asset.durationMilliseconds != nil)
        if needsBadges, !hiddenImage, !hiddenBadges {
            let badges = badgeView()
            badges.isHidden = false
            badges.configure(asset: asset, saved: saved, downloading: downloading, syncState: syncState)
            if let originalDate {
                showDate(originalDate, in: badges)
            } else {
                dateLabel?.isHidden = true
            }
        } else {
            chrome?.isHidden = true
        }
        if let group, !hiddenImage, !hiddenBadges {
            let scene = sceneButton()
            scene.isHidden = false
            scene.setTitle(String(group.count), for: .normal)
            scene.setImage(UIImage(systemName: group.expanded ? "rectangle.stack.badge.minus" : "rectangle.stack.badge.plus"), for: .normal)
            scene.accessibilityLabel = L10n.string(group.expanded ? "Collapse scene group" : "Expand scene group")
            scene.accessibilityValue = "\(group.count) photos"
        } else {
            scene?.isHidden = true
        }
        setNeedsLayout()
    }

    private func badgeView() -> TimelineNativePhotoChromeView {
        if let chrome { return chrome }
        let view = TimelineNativePhotoChromeView()
        insertSubview(view, aboveSubview: thumbnail)
        chrome = view
        return view
    }

    private func showDate(_ date: Date, in view: UIView) {
        let label = dateLabel ?? UILabel()
        if dateLabel == nil {
            label.font = .preferredFont(forTextStyle: .caption2)
            label.textColor = .white
            label.layer.shadowColor = UIColor.black.cgColor
            label.layer.shadowOpacity = 0.8
            label.layer.shadowRadius = 2
            view.addSubview(label)
            dateLabel = label
        }
        label.isHidden = false
        label.text = TimelineCaptureDateFormatting.string(from: date, dateStyle: .short, timeStyle: .none)
    }

    private func sceneButton() -> UIButton {
        if let scene { return scene }
        let scene = UIButton(type: .system)
        var configuration = UIButton.Configuration.gray()
        configuration.cornerStyle = .capsule
        configuration.contentInsets = .init(top: 3, leading: 5, bottom: 3, trailing: 5)
        configuration.preferredSymbolConfigurationForImage = .init(pointSize: 11, weight: .semibold)
        configuration.imagePadding = 4
        scene.configuration = configuration
        scene.addAction(UIAction { [weak self] _ in self?.toggleScene() }, for: .touchUpInside)
        addSubview(scene)
        self.scene = scene
        return scene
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
        if let chrome, !chrome.isHidden { chrome.frame = bounds }
        dateLabel?.frame = CGRect(x: 3, y: 3, width: max(0, bounds.width - 6), height: 17)
        // 普通照片没有场景按钮；隐藏时不为每个可见单元格计算 UIButton 文字布局。
        if let scene, !scene.isHidden {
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
    private var displayedSyncSymbol: String?
    private var displayedKind: KindKey?
    private var durationSeconds: Int?
    private var durationLayoutFont: UIFont?
    private var durationLayoutSize = CGSize.zero
    private var favorite: UIImageView?
    private var kind: UILabel?
    private var duration: UILabel?
    private var transfer: UIImageView?
    private var sync: UIImageView?

    init() {
        super.init(frame: .zero)
        #if DEBUG
            Self.viewsCreated += 1
        #endif
        isUserInteractionEnabled = false
    }

    private func makeLabel() -> UILabel {
        let label = UILabel()
        label.font = .preferredFont(forTextStyle: .caption2)
        label.adjustsFontForContentSizeCategory = true
        label.textColor = .white
        label.layer.shadowColor = UIColor.black.cgColor
        label.layer.shadowOpacity = 0.8
        label.layer.shadowRadius = 2
        addSubview(label)
        return label
    }

    private func makeIcon(_ symbol: String, background: CGFloat = 0) -> UIImageView {
        let icon = UIImageView(image: UIImage(systemName: symbol))
        icon.tintColor = .white
        icon.contentMode = .scaleAspectFit
        if background > 0 {
            icon.backgroundColor = UIColor.black.withAlphaComponent(background)
            icon.layer.cornerRadius = 11
        }
        addSubview(icon)
        return icon
    }

    @available(*, unavailable)
    required init?(coder _: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(asset: TimelineAssetSummary, saved _: Bool, downloading: Bool,
                   syncState: GallerySyncState?, hiddenLivePhoto: Bool = false)
    {
        if asset.isFavorite, favorite == nil { favorite = makeIcon("heart.fill", background: 0.48) }
        favorite?.isHidden = !asset.isFavorite
        if let syncState, syncState.showsBadge {
            if sync == nil {
                sync = makeIcon(syncState.symbol, background: 0.55)
            } else if displayedSyncSymbol != syncState.symbol {
                sync?.image = UIImage(systemName: syncState.symbol)
            }
            displayedSyncSymbol = syncState.symbol
            sync?.accessibilityLabel = L10n.string(syncState.title)
            sync?.isHidden = false
        } else {
            sync?.isHidden = true
        }
        let key = KindKey(live: asset.livePhotoVideoID != nil && !hiddenLivePhoto,
                          panorama: asset.projectionType != nil, stack: max(1, asset.stack?.assetCount ?? 1))
        if !key.live, !key.panorama, key.stack == 1 {
            kind?.isHidden = true
        } else if displayedKind == key {
            kind?.isHidden = false
        } else {
            let kind = self.kind ?? makeLabel()
            self.kind = kind
            kind.isHidden = false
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
        let seconds = asset.mediaKind == .video ? asset.durationMilliseconds.map { max(0, Int($0 / 1000)) } : nil
        if seconds != durationSeconds {
            durationSeconds = seconds
            if seconds != nil, duration == nil { duration = makeLabel() }
            duration?.text = seconds.map { String(format: "%d:%02d", $0 / 60, $0 % 60) }
            durationLayoutFont = nil
            duration?.isHidden = seconds == nil
        }
        // 本机关联由图库身份处理，不再重复显示“已保存”勾；保留实际下载提示。
        if downloading, transfer == nil {
            transfer = makeIcon("arrow.down.circle")
            transfer?.accessibilityLabel = L10n.string("Download in progress")
        }
        transfer?.isHidden = !downloading
        setNeedsLayout()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        sync?.frame = CGRect(x: 5, y: 5, width: 22, height: 22)
        favorite?.frame = CGRect(x: max(0, bounds.width - 27), y: 5, width: 22, height: 22)
        kind?.frame = CGRect(x: 3, y: max(0, bounds.height - 20), width: max(0, bounds.width - 6), height: 17)
        // 字号/文字不变时只移动角标；照片没有时长，不触发空 UILabel 的文字排版。
        if let duration, durationSeconds != nil {
            if durationLayoutFont !== duration.font {
                duration.sizeToFit()
                durationLayoutFont = duration.font
                durationLayoutSize = duration.bounds.size
            }
            duration.frame = CGRect(origin: CGPoint(x: (bounds.width - durationLayoutSize.width) / 2,
                                                    y: max(0, bounds.height - durationLayoutSize.height - 3)), size: durationLayoutSize)
        }
        transfer?.frame = CGRect(x: max(0, bounds.width - 20), y: max(0, bounds.height - 20), width: 17, height: 17)
    }
}
