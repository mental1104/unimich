import AppKit
import CryptoKit

struct LightroomFailure: LocalizedError {
  let description: String
  init(_ text: String) { description = text }
  var errorDescription: String? { description }
}

struct AnnualApproval: Decodable {
  let source, edit, jpegSHA256: String

  struct Version: Decodable {
    let source, edit, version, origin, jpegSHA256: String
  }

  static func sha(_ data: Data) -> String {
    SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
  }

  static func read(_ dir: URL) throws -> (AnnualApproval, String) {
    let marker = dir.appendingPathComponent("approved")
    guard let stamp = ReturnQueue.Stamp(marker), stamp.size <= 4096 else { throw PublishError.invalid }
    let bytes = try Data(contentsOf: marker)
    let a = try JSONDecoder().decode(Self.self, from: bytes)
    guard a.edit == dir.lastPathComponent, UUID(uuidString: a.edit) != nil,
      UUID(uuidString: a.source) != nil, a.jpegSHA256.count == 64 else { throw PublishError.invalid }
    return (a, sha(bytes))
  }
}

enum LightroomBridge {
  static func source(_ file: URL, site: String, registered: Set<String>) -> String? {
    let parts = file.deletingPathExtension().lastPathComponent.components(separatedBy: "_")
    guard file.pathExtension == "jpg", parts.count == 3, parts[0] == site,
      UUID(uuidString: parts[1]) != nil, registered.contains(parts[1]),
      UUID(uuidString: parts[2]) != nil else { return nil }
    return parts[1]
  }

  static func leaves(_ paths: [String], root: URL) throws -> [String] {
    let names = try paths.map { path in
      let url = URL(fileURLWithPath: path)
      guard url.deletingLastPathComponent().path == root.path,
        UUID(uuidString: url.deletingPathExtension().lastPathComponent) != nil,
        url.pathExtension.range(of: "^[A-Za-z0-9]+$", options: .regularExpression) != nil
      else { throw LightroomFailure("原片 UUID 或挂载目录不符") }
      return url.lastPathComponent
    }
    guard !names.isEmpty, Set(names).count == names.count else { throw LightroomFailure("请核对所选照片") }
    return names
  }
}

@MainActor extension Library {
  var lightroom: Bool { target == "lightroom" }
  private var lrSite: String {
    SHA256.hash(data: Data(origin.utf8)).map { String(format: "%02x", $0) }.joined()
  }
  private var lrRoot: URL {
    FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Unimich Media/Lightroom")
  }
  private var lrKey: String { "lightroomSources." + lrSite }
  private var registeredPhotos: Set<String> { Set(UserDefaults.standard.stringArray(forKey: lrKey) ?? []) }

  func configureLightroom() throws {
    let root = lrRoot
    guard root.resolvingSymlinksInPath().path == root.path else { throw PublishError.invalid }
    try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    try Data(lrSite.utf8).write(to: root.appendingPathComponent("site"), options: .atomic)
  }

  func lightroomSession() async throws -> String {
    let root = lrRoot
    let active = root.appendingPathComponent("active")
    var session: String?
    for _ in 0..<8 {
      if let stamp = ReturnQueue.Stamp(active), stamp.modified > Int64(Date().timeIntervalSince1970 * 1000) - 6000,
        let value = try? String(contentsOf: active, encoding: .utf8), UUID(uuidString: value) != nil {
        session = value
        break
      }
      try await Task.sleep(for: .milliseconds(250))
    }
    guard let session else {
      throw LightroomFailure("请打开 Lightroom Classic，允许访问网络卷，并确认 Unimich 增效工具已启用")
    }
    return session
  }

  func importLightroom(_ data: Data, name: String, session: String) async throws {
    let root = lrRoot
    try configureLightroom()
    let paths = try JSONDecoder().decode([String].self, from: data)
    let originals = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("NAS/UnimichUUID/Originals")
    let leaves = try LightroomBridge.leaves(paths, root: originals)
    let token = UUID().uuidString
    let reply = root.appendingPathComponent(token + ".reply")
    guard try await lightroomSession() == session else { throw LightroomFailure("Lightroom 目录已切换，请重新导入") }
    let request = root.appendingPathComponent(session + ".request")
    let title = name.components(separatedBy: .controlCharacters).joined(separator: " ")
    let body = ([token, lrSite, title] + leaves).joined(separator: "\n") + "\n"
    let tmp = root.appendingPathComponent(token + ".tmp")
    try Data(body.utf8).write(to: tmp, options: .withoutOverwriting)
    defer { try? FileManager.default.removeItem(at: tmp) }
    try FileManager.default.moveItem(at: tmp, to: request)
    let app = NSRunningApplication.runningApplications(withBundleIdentifier: "com.adobe.LightroomClassicCC7").first
    app?.activate(options: [])
    message = "等待 Lightroom 核对 \(leaves.count) 张照片，请留意网络卷授权"
    for _ in 0..<min(14400, 240 + leaves.count * 12) {
      try await Task.sleep(for: .milliseconds(500))
      guard let result = try? String(contentsOf: reply, encoding: .utf8) else { continue }
      try? FileManager.default.removeItem(at: reply)
      guard result == "OK \(leaves.count)" else {
        if result.contains("dng_error_unsupported_raw") {
          throw LightroomFailure("Lightroom 不支持此 RAW。请升级 Lightroom Classic，或关闭「优先 RAW」后选 JPG 重试。")
        }
        throw LightroomFailure("Lightroom 未确认整批导入 · " + String(result.prefix(180)))
      }
      let ids = leaves.map { String($0.prefix(36)) }
      UserDefaults.standard.set(Array(registeredPhotos.union(ids)), forKey: lrKey)
      let formats = leaves.map { ($0 as NSString).pathExtension.uppercased() }
      let rawCount = formats.filter { Asset.rawFormats.contains($0) }.count
      let format = formats.count == 1 ? formats[0] : "RAW \(rawCount) 张"
      message = "Lightroom 已核对 \(ids.count) 张 · \(format) · \(title)"
      return
    }
    throw LightroomFailure("等待 Lightroom 超时，请检查网络卷授权和收藏夹后重试")
  }

  func scanLightroom() async {
    let root = lrRoot
    guard !sending, !publishing, root.resolvingSymlinksInPath().path == root.path else { return }
    let action = root.appendingPathComponent("action")
    if let stamp = ReturnQueue.Stamp(action), stamp.size < 128,
      let text = try? String(contentsOf: action, encoding: .utf8) {
      try? FileManager.default.removeItem(at: action)
      if text == "pick" {
        NotificationCenter.default.post(name: Notification.Name("lightroomPicker"), object: "lightroom")
      } else if text.hasPrefix(lrSite + "/") {
        let id = String(text.dropFirst(65))
        if registeredPhotos.contains(id), let page = URL(string: origin + "/photos/" + id) {
          NSWorkspace.shared.open(page)
        }
      }
    }
    guard automaticVersions, !authorizing,
      let entries = try? FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: nil)
    else { return }
    let site = lrSite
    let registered = registeredPhotos
    for file in entries where file.pathExtension == "jpg" {
      guard let id = LightroomBridge.source(file, site: site, registered: registered),
        let stamp = ReturnQueue.Stamp(file), returns.finished[file.path] != stamp,
        failedReturns[file.path] != stamp else { continue }
      sending = true
      defer { sending = false }
      versionSource = id
      versionStatus = "正在叠放 · Lightroom"
      do {
        try await Publisher.stack(Output(lightroom: file, source: id), library: self, fromLightroom: true)
        returns.finished[file.path] = stamp
        saveQueue()
        versionStatus = "已叠放 · Lightroom"
        if ReturnQueue.Stamp(file) == stamp {
          try? FileManager.default.removeItem(at: file)
          returns.finished.removeValue(forKey: file.path)
          saveQueue()
        }
      } catch {
        failedReturns[file.path] = stamp
        versionStatus = "待叠放 · Lightroom · " + error.localizedDescription
      }
      return
    }
    await scanApproved(root.appendingPathComponent("annual").resolvingSymlinksInPath())
  }

  private func scanApproved(_ root: URL) async {
    let directories = await Task.detached(priority: .utility) {
      let manager = FileManager.default
      let entries = (try? manager.contentsOfDirectory(at: root, includingPropertiesForKeys: nil)) ?? []
      return entries.filter { dir in
        UUID(uuidString: dir.lastPathComponent) != nil &&
          manager.fileExists(atPath: dir.appendingPathComponent("approved").path) &&
          !manager.fileExists(atPath: dir.appendingPathComponent("receipt.json").path)
      }
    }.value
    guard automaticVersions, !authorizing, !sending, !publishing else { return }
    for dir in directories {
      let marker = dir.appendingPathComponent("approved")
      guard let stamp = ReturnQueue.Stamp(marker), failedReturns[marker.path] != stamp,
        dir.resolvingSymlinksInPath().path == dir.path else { continue }
      sending = true
      defer { sending = false }
      do {
        let (approval, digest) = try AnnualApproval.read(dir)
        let output = Output(lightroom: dir.appendingPathComponent("result.jpg"), source: approval.source)
        versionSource = approval.source
        versionStatus = "正在核对年度成片"
        try await Publisher.stack(output, library: self, fromLightroom: true, approval: digest)
        versionStatus = "已叠放 · Lightroom 年度成片"
      } catch {
        failedReturns[marker.path] = stamp
        versionStatus = "年度成片待处理 · " + error.localizedDescription
      }
      return
    }
  }
}
