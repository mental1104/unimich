import SwiftUI
import UIKit

/// 开场只合成少量图层，不逐帧执行 SwiftUI/Canvas，也不人为延长首屏等待。
struct AlbumStartupAnimationView: UIViewRepresentable {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var scenePhase
    let isAnimating: Bool

    func makeUIView(context _: Context) -> AnimationView {
        AnimationView()
    }

    func updateUIView(_ view: AnimationView, context _: Context) {
        view.setAnimating(isAnimating && !reduceMotion && scenePhase == .active)
    }

    final class AnimationView: UIView {
        private let symbol = UIImageView(image: UIImage(systemName: "photo.stack.fill"))
        private var animating = false

        override init(frame: CGRect) {
            super.init(frame: frame)
            isUserInteractionEnabled = false
            symbol.contentMode = .scaleAspectFit
            symbol.tintColor = UIColor(named: "AccentColor") ?? .systemTeal
            addSubview(symbol)
        }

        @available(*, unavailable)
        required init?(coder _: NSCoder) {
            fatalError("init(coder:) has not been implemented")
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            symbol.frame = bounds.insetBy(dx: bounds.width * 0.18, dy: bounds.height * 0.18)
        }

        func setAnimating(_ active: Bool) {
            guard active != animating else { return }
            animating = active
            let pose = symbol.layer.presentation()
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            symbol.layer.transform = active ? CATransform3DIdentity : pose?.transform ?? CATransform3DIdentity
            symbol.layer.opacity = active ? 1 : pose?.opacity ?? 1
            symbol.layer.removeAllAnimations()
            CATransaction.commit()
            guard active else { return }
            let sway = CAKeyframeAnimation(keyPath: "transform.rotation.z")
            sway.values = [-0.07, 0.05, -0.07]
            sway.duration = 1.8
            sway.repeatCount = .infinity
            sway.timingFunctions = [.init(name: .easeInEaseOut), .init(name: .easeInEaseOut)]
            symbol.layer.add(sway, forKey: "albumStartupSway")
            let pulse = CAKeyframeAnimation(keyPath: "opacity")
            pulse.values = [0.55, 1, 0.55]
            pulse.duration = 1.8
            pulse.repeatCount = .infinity
            symbol.layer.add(pulse, forKey: "albumStartupPulse")
        }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            if window == nil {
                setAnimating(false)
            }
            #if DEBUG
                if window != nil, ProcessInfo.processInfo.arguments.contains("-remmich-startup-animation-capture") {
                    captureStartupFrame(after: 350)
                    captureStartupFrame(after: 850)
                }
            #endif
        }

        #if DEBUG
            /// 单独的视觉验收开关；绘制截图会增加开销，不用于启动耗时基准。
            private func captureStartupFrame(after milliseconds: Int) {
                Task { @MainActor [weak self] in
                    try? await Task.sleep(for: .milliseconds(milliseconds))
                    guard let self, let window else { return }
                    let args = ProcessInfo.processInfo.arguments
                    let index = args.firstIndex(of: "-remmich-live-run")
                    let run = index.flatMap { args.indices.contains($0 + 1) ? args[$0 + 1] : nil } ?? "manual"
                    let values: [String: Any] = ["run": run, "recordedAt": Date().timeIntervalSince1970,
                                                 "animating": animating, "animations": symbol.layer.animationKeys() ?? [],
                                                 "presentationM12": Double(symbol.layer.presentation()?.transform.m12 ?? 0)]
                    let base = URL.cachesDirectory.appendingPathComponent("startup-animation-\(milliseconds)")
                    try? JSONSerialization.data(withJSONObject: values).write(to: base.appendingPathExtension("json"), options: .atomic)
                    let format = UIGraphicsImageRendererFormat(); format.scale = 1
                    let image = UIGraphicsImageRenderer(bounds: window.bounds, format: format).image { _ in
                        window.drawHierarchy(in: window.bounds, afterScreenUpdates: false)
                    }
                    try? image.pngData()?.write(to: base.appendingPathExtension("png"), options: .atomic)
                }
            }
        #endif
    }
}
