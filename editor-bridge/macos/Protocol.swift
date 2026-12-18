import AppKit

// 链接只允许预选编辑器，不能指定图库、密钥、文件或触发发送。
final class ProtocolDelegate: NSObject, NSApplicationDelegate {
  var target = ""
  func application(_ application: NSApplication, open urls: [URL]) {
    guard urls.count == 1,
      let editor = ["resolve", "lightroom", "affinity"].first(where: {
        urls[0].absoluteString == "unimich://picker/" + $0
      })
    else { exit(1) }
    target = editor
    let center = DistributedNotificationCenter.default()
    center.addObserver(self, selector: #selector(show), name: Notification.Name("local.unimich.ready"), object: nil)
    if !NSRunningApplication.runningApplications(withBundleIdentifier: "local.unimich.editor-picker").isEmpty {
      show()
    }
    let launcher = Bundle.main.bundleURL.deletingLastPathComponent().appendingPathComponent("Unimich 素材中心.app")
    NSWorkspace.shared.openApplication(at: launcher, configuration: NSWorkspace.OpenConfiguration()) { _, error in
      if error != nil { exit(1) }
    }
  }
  @objc func show() {
    DistributedNotificationCenter.default().postNotificationName(
      Notification.Name("local.unimich.show"), object: target, userInfo: nil, deliverImmediately: true)
    exit(0)
  }
}
let delegate = ProtocolDelegate()
let application = NSApplication.shared
application.delegate = delegate
DispatchQueue.main.asyncAfter(deadline: .now() + 60) { exit(1) }
application.run()
