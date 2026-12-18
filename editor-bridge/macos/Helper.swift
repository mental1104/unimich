import AppKit
import Network
import Security
import LocalAuthentication

// 仅全新安装使用。升级保留原授权助手，凭据只通过匿名管道交给同目录的 Bridge。
struct Share: Codable {
  let Origin, Host: String
  let StartNAS: Bool?
}

let recovering = ProcessInfo.processInfo.environment["UNIMICH_NAS_RECOVERY"] != nil
let application = NSApplication.shared
application.setActivationPolicy(.accessory)
func fail(_ message: String) -> Never {
  if recovering { exit(1) }
  let alert = NSAlert()
  alert.messageText = "Unimich 素材中心"
  alert.informativeText = message
  application.activate(ignoringOtherApps: true)
  alert.runModal()
  exit(1)
}

let folder = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".config/unimich")
let config = folder.appendingPathComponent("resolve.json")
let mode = CommandLine.arguments.last == "affinity" ? "affinity" : "resolve"
func setup() throws -> Share {
  if FileManager.default.fileExists(atPath: config.path) {
    return try JSONDecoder().decode(Share.self, from: Data(contentsOf: config))
  }
  if recovering { exit(1) }
  let alert = NSAlert()
  alert.messageText = "连接 Unimich"
  alert.informativeText = "填写图库 HTTPS 地址与 NAS 的局域网 IPv4。请先在访达连接 NAS 的 home 共享。"
  let origin = NSTextField(), host = NSTextField()
  origin.placeholderString = "https://photos.example.org"
  host.placeholderString = "192.168.1.10"
  let stack = NSStackView(views: [origin, host])
  stack.orientation = .vertical
  stack.alignment = .width
  stack.frame = NSRect(x: 0, y: 0, width: 360, height: 60)
  alert.accessoryView = stack
  alert.addButton(withTitle: "继续")
  alert.addButton(withTitle: "取消")
  application.activate(ignoringOtherApps: true)
  while true {
    guard alert.runModal() == .alertFirstButtonReturn else { exit(0) }
    if let url = URL(string: origin.stringValue), url.scheme == "https", url.host != nil,
      url.user == nil, url.password == nil, url.query == nil, url.fragment == nil,
      url.path.isEmpty || url.path == "/", let ip = IPv4Address(host.stringValue) {
      let b = ip.rawValue
      if b[0] == 10 || (b[0] == 172 && (16...31).contains(b[1])) || (b[0] == 192 && b[1] == 168) {
        return Share(Origin: String(url.absoluteString.dropLast(url.absoluteString.hasSuffix("/") ? 1 : 0)),
                     Host: host.stringValue, StartNAS: false)
      }
    }
    alert.informativeText = "请填写有效的 HTTPS 站点根地址和 NAS 私有 IPv4 地址。"
  }
}

do {
  let share = try setup()
  guard let url = URL(string: share.Origin), url.scheme == "https", url.host != nil,
    url.user == nil, url.password == nil, url.query == nil, url.fragment == nil, url.path.isEmpty
  else { fail("请检查 resolve.json 的图库地址。") }
  var query: [String: Any] = [
    kSecClass as String: kSecClassGenericPassword, kSecAttrAccount as String: share.Origin,
    kSecAttrService as String: "Unimich Bridge", kSecReturnData as String: true,
  ]
  if recovering {
    let context = LAContext()
    context.interactionNotAllowed = true
    query[kSecUseAuthenticationContext as String] = context
  }
  var result: CFTypeRef?
  let status = SecItemCopyMatching(query as CFDictionary, &result)
  let key: Data
  if recovering && status != errSecSuccess { exit(1) }
  if status == errSecItemNotFound {
    let alert = NSAlert()
    alert.messageText = "登录 " + share.Origin
    alert.informativeText = "将 API Key 保存到登录钥匙串。选片需要 asset.read、asset.view、asset.download 和 album.read。"
    let field = NSSecureTextField(frame: NSRect(x: 0, y: 0, width: 360, height: 26))
    alert.accessoryView = field
    alert.addButton(withTitle: "保存并打开")
    alert.addButton(withTitle: "取消")
    application.activate(ignoringOtherApps: true)
    guard alert.runModal() == .alertFirstButtonReturn else { exit(0) }
    key = Data(field.stringValue.trimmingCharacters(in: .whitespacesAndNewlines).utf8)
    field.stringValue = ""
    guard !key.isEmpty && key.count < 4096 else { fail("请重新打开并输入有效密钥。") }
    query.removeValue(forKey: kSecReturnData as String)
    query[kSecValueData as String] = key
    guard SecItemAdd(query as CFDictionary, nil) == errSecSuccess else { fail("无法保存登录钥匙串项目。") }
  } else if status == errSecSuccess, let value = result as? Data {
    key = value
  } else { fail("请检查登录钥匙串是否已解锁。") }
  if !FileManager.default.fileExists(atPath: config.path) {
    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    try JSONEncoder().encode(share).write(to: config, options: .withoutOverwriting)
  }
  let process = Process(), pipe = Pipe()
  let root = Bundle.main.bundleURL.deletingLastPathComponent().deletingLastPathComponent()
  process.executableURL = root.appendingPathComponent("editor-bridge")
  process.arguments = ["-browse", "-server", share.Origin, "-dir", NSHomeDirectory() + "/Unimich Media", "-app", mode]
  process.standardInput = pipe
  try process.run()
  try pipe.fileHandleForWriting.write(contentsOf: key)
  try pipe.fileHandleForWriting.close()
  process.waitUntilExit()
  if process.terminationStatus != 0 { fail("无法启动选片服务，请检查配置与安装。") }
} catch { fail("请检查 ~/.config/unimich/resolve.json 和素材中心安装。") }
