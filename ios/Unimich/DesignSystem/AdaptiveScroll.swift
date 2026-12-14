import SwiftUI

extension ToolbarContent {
    @ToolbarContentBuilder
    func adaptiveSharedBackgroundHidden() -> some ToolbarContent {
        if #available(iOS 26.0, *) {
            sharedBackgroundVisibility(.hidden)
        } else {
            self
        }
    }
}

enum GalleryScrollPhase { case idle, interacting, animating, moving }

extension View {
    @ViewBuilder
    func galleryScrollPhase(_ action: @escaping (GalleryScrollPhase) -> Void) -> some View {
        if #available(iOS 18.0, *) {
            onScrollPhaseChange { _, phase in
                switch phase {
                case .idle: action(.idle)
                case .interacting: action(.interacting)
                case .animating: action(.animating)
                default: action(.moving)
                }
            }
        } else {
            modifier(LegacyScrollInteraction(change: action))
        }
    }

    /// 应用于 ScrollView 的内容。旧系统通过内容坐标读出滚动视口。
    @ViewBuilder
    func legacyViewport(_ action: @escaping (CGRect, CGSize) -> Void) -> some View {
        if #available(iOS 18.0, *) {
            self
        } else {
            onGeometryChange(for: LegacyViewport.self) { proxy in
                LegacyViewport(rect: proxy.bounds(of: .scrollView), size: proxy.size)
            } action: { update in
                if let rect = update.rect {
                    action(rect, update.size)
                }
            }
        }
    }

    func horizontalPan17(enabled: Bool, direction: CGFloat? = nil, _ update: @escaping (UIGestureRecognizer.State, CGPoint, CGPoint) -> Void) -> some View {
        modifier(LegacyHorizontalPan(enabled: enabled, direction: direction, update: update))
    }
}

private nonisolated struct LegacyViewport: Equatable {
    let rect: CGRect?
    let size: CGSize
}

private struct LegacyScrollInteraction: ViewModifier {
    let change: (GalleryScrollPhase) -> Void
    @GestureState private var dragging = false
    func body(content: Content) -> some View {
        content.simultaneousGesture(DragGesture().updating($dragging) { _, state, _ in state = true })
            .onChange(of: dragging) { _, value in change(value ? .interacting : .idle) }
    }
}

/// iOS 17 没有 UIGestureRecognizerRepresentable。竖向拖动继续交给外层滚动视图。
private struct LegacyHorizontalPan: ViewModifier {
    let enabled: Bool
    let direction: CGFloat?
    let update: (UIGestureRecognizer.State, CGPoint, CGPoint) -> Void
    @State private var horizontal: Bool?
    @GestureState private var touching = false

    func body(content: Content) -> some View {
        content.simultaneousGesture(DragGesture(minimumDistance: 12, coordinateSpace: .global)
            .updating($touching) { _, state, _ in state = true }
            .onChanged { value in
                guard enabled else { return }
                if horizontal == nil {
                    if let direction {
                        let velocity = value.velocity
                        horizontal = (value.startLocation.x >= 32 || velocity.width < 0)
                            && HorizontalPageSwipePolicy.canBegin(velocityX: velocity.width, velocityY: velocity.height)
                            && (direction == 0 || velocity.width * direction > 0)
                    } else {
                        horizontal = abs(value.translation.width) > abs(value.translation.height)
                    }
                    if horizontal == true {
                        update(.began, .zero, .zero)
                    }
                }
                if horizontal == true {
                    send(.changed, value)
                }
            }
            .onEnded { value in
                if horizontal == true {
                    send(enabled ? .ended : .cancelled, value)
                }
                horizontal = nil
            })
            .onChange(of: touching) { _, active in
                if !active, horizontal != nil {
                    if horizontal == true {
                        update(.cancelled, .zero, .zero)
                    }
                    horizontal = nil
                }
            }
    }

    private func send(_ state: UIGestureRecognizer.State, _ value: DragGesture.Value) {
        update(state, .init(x: value.translation.width, y: value.translation.height),
               .init(x: value.velocity.width, y: value.velocity.height))
    }
}
