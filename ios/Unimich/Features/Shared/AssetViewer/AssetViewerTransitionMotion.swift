import SwiftUI

/// Shared motion for timeline asset expansion and its return to the source cell.
nonisolated enum AssetViewerTransitionMotion {
    static let openingDuration: TimeInterval = 0.30
    static let openingBounce = 0.18
    static let returnDuration: TimeInterval = 0.24
    static let returnBounce = 0.0

    static var opening: Animation {
        .spring(duration: openingDuration, bounce: openingBounce)
    }

    static var returning: Animation {
        .spring(duration: returnDuration, bounce: returnBounce)
    }

    static var reducedMotion: Animation {
        .easeOut(duration: 0.15)
    }
}

/// An opening drag owns the hero until both the opening spring and any
/// cancelled drag have settled. A later drag invalidates an earlier cancel.
@Observable
final nonisolated class AssetViewerOpeningDrag {
    private(set) var isActive = false
    private(set) var isCancelling = false
    private(set) var openingHasSettled = false
    var backdropOpacity: CGFloat = 1
    private(set) var translation: CGSize = .zero
    private(set) var generation = 0

    func update(_ translation: CGSize) {
        generation += 1
        isActive = true
        isCancelling = false
        self.translation = CGSize(width: translation.width, height: max(0, translation.height))
    }

    func openingSettled() -> Bool {
        openingHasSettled = true
        return !isActive
    }

    func beginCancellation() -> Int? {
        guard isActive, !isCancelling else { return nil }
        isCancelling = true
        translation = .zero
        return generation
    }

    func finishCancellation(generation: Int) -> Bool {
        guard self.generation == generation, isCancelling else { return false }
        isActive = false
        isCancelling = false
        return openingHasSettled
    }

    func beginReturn() {
        generation += 1
        isCancelling = false
        translation = .zero
    }
}

/// Clamp rendered spring samples, rather than only the model endpoints.
struct AssetViewerTransitionOpacity: AnimatableModifier {
    var value: Double

    var animatableData: Double {
        get { value }
        set { value = newValue }
    }

    func body(content: Content) -> some View {
        content.opacity(min(1, max(0, value)))
    }
}

/// 只有图像、角标和背景消费逐帧位移与透明度，避免每次移动都更新分页器和工具栏。
struct AssetViewerOpeningOffset: ViewModifier {
    let drag: AssetViewerOpeningDrag
    let height: CGFloat
    let reduceMotion: Bool

    func body(content: Content) -> some View {
        let offset = reduceMotion ? .zero : drag.translation
        content.scaleEffect(AssetViewerDismissalGeometry.scale(translationHeight: offset.height, viewportHeight: height))
            .offset(offset)
    }
}

struct AssetViewerOpeningFade: ViewModifier {
    let drag: AssetViewerOpeningDrag
    let isOpening: Bool

    func body(content: Content) -> some View {
        content.modifier(AssetViewerTransitionOpacity(value: isOpening ? drag.backdropOpacity : 1))
    }
}
