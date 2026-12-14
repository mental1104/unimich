import SwiftUI

/// 保持控件的形状和布局，旧系统使用系统材质及标准按钮外观。
enum AdaptiveGlass {
    case regular
    case responsive

    func interactive() -> Self {
        .responsive
    }
}

extension View {
    @ViewBuilder
    func adaptiveGlassEffect(_ style: AdaptiveGlass, in shape: some Shape) -> some View {
        if #available(iOS 26.0, *) {
            glassEffect(style == .responsive ? .regular.interactive() : .regular, in: shape)
        } else {
            background(.regularMaterial, in: shape)
        }
    }

    @ViewBuilder
    func adaptiveGlassButton(prominent: Bool = false) -> some View {
        if #available(iOS 26.0, *) {
            if prominent {
                buttonStyle(.glassProminent)
            } else {
                buttonStyle(.glass)
            }
        } else if prominent {
            buttonStyle(.borderedProminent)
        } else {
            buttonStyle(.bordered)
        }
    }
}

struct AdaptiveGlassContainer<Content: View>: View {
    let spacing: CGFloat
    @ViewBuilder let content: Content

    var body: some View {
        if #available(iOS 26.0, *) {
            GlassEffectContainer(spacing: spacing) { content }
        } else {
            content
        }
    }
}

typealias TransitionFrameData = AnimatablePair<CGFloat, AnimatablePair<CGPoint.AnimatableData, CGSize.AnimatableData>>

extension View {
    @ViewBuilder
    func adaptiveScrollVisibility(threshold: Double, _ action: @escaping (Bool) -> Void) -> some View {
        if #available(iOS 18.0, *) {
            onScrollVisibilityChange(threshold: threshold, action)
        } else {
            onGeometryChange(for: Bool.self) { proxy in
                guard let viewport = proxy.bounds(of: .scrollView) else { return true }
                let rect = CGRect(origin: .zero, size: proxy.size)
                let visible = rect.intersection(viewport)
                return !visible.isEmpty && visible.width * visible.height >= threshold * rect.width * rect.height
            } action: { action($0) }
                .onDisappear { action(false) }
        }
    }

    @ViewBuilder
    func hideBottomScrollEffect() -> some View {
        if #available(iOS 26.0, *) {
            scrollEdgeEffectHidden(for: .bottom)
        } else {
            self
        }
    }

    @ViewBuilder
    func initialScrollAnchor(_ anchor: UnitPoint, align: Bool = false) -> some View {
        if #available(iOS 18.0, *) {
            defaultScrollAnchor(anchor, for: .initialOffset)
                .defaultScrollAnchor(align ? anchor : nil, for: .alignment)
        } else {
            defaultScrollAnchor(anchor)
        }
    }
}
