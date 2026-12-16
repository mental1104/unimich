import AppKit
import ApplicationServices
import SwiftUI

// Resolve 免费版使用内置脚本菜单。只操作已在前台的 Resolve，绝不发送全局按键。
@MainActor enum ResolveMenu {
  static let bundleID = "com.blackmagic-design.DaVinciResolve"
  static let path = [["工作区", "Workspace"], ["脚本", "Scripts"], ["Unimich"]]

  static func matches(_ title: String, level: Int) -> Bool {
    path.indices.contains(level) && path[level].contains(title)
  }

  static func value(_ item: AXUIElement, _ attribute: String) -> CFTypeRef? {
    var result: CFTypeRef?
    guard AXUIElementCopyAttributeValue(item, attribute as CFString, &result) == .success
    else { return nil }
    return result
  }

  static func children(_ element: AXUIElement) -> [AXUIElement] {
    value(element, kAXChildrenAttribute) as? [AXUIElement] ?? []
  }

  static func requestAccess() {
    _ = AXIsProcessTrustedWithOptions(["AXTrustedCheckOptionPrompt": true] as CFDictionary)
    if let settings = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility") {
      NSWorkspace.shared.open(settings)
    }
  }

  static func invoke() async -> Bool {
    // open -a 返回时，前台应用切换可能仍在进行。
    for _ in 0..<10 {
      if NSWorkspace.shared.frontmostApplication?.bundleIdentifier == bundleID { break }
      try? await Task.sleep(for: .milliseconds(80))
    }
    guard AXIsProcessTrusted(),
      let app = NSWorkspace.shared.frontmostApplication, app.bundleIdentifier == bundleID
    else { return false }
    let element = AXUIElementCreateApplication(app.processIdentifier)
    AXUIElementSetMessagingTimeout(element, 1)
    guard let bar = value(element, kAXMenuBarAttribute),
      CFGetTypeID(bar) == AXUIElementGetTypeID()
    else { return false }
    var parent = bar as! AXUIElement
    for level in path.indices {
      guard let entry = children(parent).first(where: {
        matches(value($0, kAXTitleAttribute) as? String ?? "", level: level)
      }) else { return false }
      if level == path.count - 1 {
        guard value(entry, kAXEnabledAttribute) as? Bool == true,
          NSWorkspace.shared.frontmostApplication?.processIdentifier == app.processIdentifier
        else { return false }
        return AXUIElementPerformAction(entry, kAXPressAction as CFString) == .success
      }
      if level == 0 {
        // Resolve 按需填充脚本子菜单。
        guard AXUIElementPerformAction(entry, kAXPressAction as CFString) == .success else { return false }
        try? await Task.sleep(for: .milliseconds(120))
      }
      guard let menu = children(entry).first(where: {
        value($0, kAXRoleAttribute) as? String == kAXMenuRole
      }) else { return false }
      parent = menu
    }
    return false
  }
}

@MainActor final class ResolveNotice {
  static let shared = ResolveNotice()
  private var panel: NSPanel?
  private var timeout: Task<Void, Never>?

  func close() {
    timeout?.cancel()
    panel?.orderOut(nil)
    panel = nil
  }

  func show(count: Int, triggered: Bool) {
    close()
    let notice = NSPanel(
      contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel],
      backing: .buffered, defer: false)
    notice.level = .floating
    notice.isFloatingPanel = true
    notice.hidesOnDeactivate = false
    notice.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
    notice.backgroundColor = .clear
    notice.isOpaque = false
    notice.isReleasedWhenClosed = false
    let view = NSHostingView(rootView: ResolveHint(count: count, triggered: triggered))
    notice.contentView = view
    notice.setContentSize(view.fittingSize)
    if let frame = (NSScreen.main ?? NSScreen.screens.first)?.visibleFrame {
      notice.setFrameTopLeftPoint(NSPoint(x: frame.maxX - notice.frame.width - 24, y: frame.maxY - 60))
    }
    panel = notice
    notice.orderFrontRegardless()
    timeout = Task {
      try? await Task.sleep(for: .seconds(triggered ? 5 : 25))
      if !Task.isCancelled { close() }
    }
  }
}

struct ResolveHint: View {
  let count: Int
  let triggered: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: 10) {
      HStack {
        Image(systemName: "square.stack.3d.up.fill").foregroundStyle(.mint)
        Text(triggered ? "已请求 Resolve 导入 \(count) 项" : "还差一步 · \(count) 项待导入").font(.headline)
        Spacer()
        Button { ResolveNotice.shared.close() } label: {
          Image(systemName: "xmark.circle.fill")
        }.buttonStyle(.plain).accessibilityLabel("关闭导入提示")
      }
      if triggered {
        Text("请在当前素材箱查看，重复素材会跳过或重连。")
      } else {
        Text("选好 Resolve 工程和素材箱，点击顶部菜单")
        Text("工作区  →  脚本  →  Unimich").font(.title3.bold()).foregroundStyle(.mint)
        if !AXIsProcessTrusted() {
          Button("设置一键导入…") {
            ResolveNotice.shared.close()
            ResolveMenu.requestAccess()
          }.help("允许素材中心通过 macOS 辅助功能点击 Resolve 的导入菜单，下次发送时生效")
        }
      }
    }
    .padding(18).frame(width: 355, alignment: .leading)
    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 15))
    .preferredColorScheme(.dark)
  }
}
