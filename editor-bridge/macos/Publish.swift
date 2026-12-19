import LocalAuthentication
import AVFoundation
import CryptoKit
import ImageIO
import Security
import SwiftUI
import UniformTypeIdentifiers

struct Output: Identifiable {
  let file: URL
  let sources: [String]
  let video: Bool
  var id: URL { file }
  var editor: String { video ? "Resolve" : "Affinity" }

  // 只识别选片批次中的 Resolve 导出，普通视频保持原有上传路径。
  var resolveIDs: [String: String]? {
    guard video, file.deletingLastPathComponent().lastPathComponent == "Exports" else { return nil }
    let stem = file.deletingPathExtension().lastPathComponent
    let suffix = String(stem.suffix(78))
    guard suffix.count == 78, suffix.hasPrefix("--um-"),
      suffix.dropFirst(41).first == "-",
      let project = UUID(uuidString: String(suffix.dropFirst(5).prefix(36))),
      let timeline = UUID(uuidString: String(suffix.suffix(36))),
      String(stem.dropLast(78)).range(of: "-v[0-9]{3,}$", options: .regularExpression) != nil
    else { return nil }
    return ["project": project.uuidString.lowercased(), "timeline": timeline.uuidString.lowercased()]
  }

  var uploadName: String {
    guard resolveIDs != nil else { return file.lastPathComponent }
    return String(file.deletingPathExtension().lastPathComponent.dropLast(78)) + "." + file.pathExtension
  }

  static func batchIDs(_ root: URL) -> [String] {
    guard
      let text = try? String(
        contentsOf: root.appendingPathComponent("selection.tsv"), encoding: .utf8)
    else { return [] }
    return text.split(separator: "\n").compactMap { line in
      let parts = line.split(separator: "\t")
      guard parts.count == 2, UUID(uuidString: String(parts[0])) != nil,
        parts[1].hasPrefix("Media/" + parts[0] + "/")
      else { return nil }
      return String(parts[0])
    }
  }
  init(lightroom file: URL, source: String) {
    self.file = file
    sources = [source]
    video = false
  }
  init?(_ url: URL, selected: [Asset]) {
    let videos = ["mp4", "mov", "m4v"]
    let ext = url.pathExtension.lowercased()
    guard
      videos.contains(ext) || ["jpg", "jpeg", "png", "tif", "tiff", "heic", "webp"].contains(ext),
      let values = try? url.resourceValues(forKeys: [
        .isRegularFileKey, .isSymbolicLinkKey, .fileSizeKey,
      ]),
      values.isRegularFile == true, values.isSymbolicLink != true, (values.fileSize ?? 0) > 0
    else { return nil }
    file = url
    video = videos.contains(ext)
    let dir = url.deletingLastPathComponent()
    let parent = dir.deletingLastPathComponent()
    if dir.lastPathComponent == "Exports" && video {
      sources = Self.batchIDs(parent)
    } else if parent.lastPathComponent == "Edits" && !video {
      let asset = dir.lastPathComponent
      guard Self.batchIDs(parent.deletingLastPathComponent()).contains(asset) else { return nil }
      sources = [asset]
    } else {
      guard parent.lastPathComponent != "Media",
        video || (selected.count == 1 && selected.first?.Type == "IMAGE")
      else { return nil }
      sources = selected.map(\.id)
    }
    guard !sources.isEmpty, sources.count <= 500,
      sources.allSatisfy({ UUID(uuidString: $0) != nil })
    else { return nil }
  }
  static func recent(_ root: URL) -> [Output] {
    func children(_ dir: URL) -> [URL] {
      (try? FileManager.default.contentsOfDirectory(
        at: dir, includingPropertiesForKeys: nil, options: .skipsHiddenFiles)) ?? []
    }
    var result = [Output]()
    for day in children(root).filter({
      $0.lastPathComponent.range(of: "^[0-9]{4}-[0-9]{2}-[0-9]{2}$", options: .regularExpression)
        != nil
    }).sorted(by: { $0.path > $1.path }).prefix(14) {
      for batch in children(day).sorted(by: { $0.path > $1.path }).prefix(60) {
        let movies = children(batch.appendingPathComponent("Exports"))
        let edits = children(batch.appendingPathComponent("Edits")).flatMap { children($0) }
        result += (movies + edits).compactMap { Output($0, selected: []) }
        if result.count >= 40 { return Array(result.prefix(40)) }
      }
    }
    return result
  }
}

enum PublishError: String, LocalizedError {
  case credential = "无法读取上传密钥，请检查登录钥匙串。"
  case invalid = "文件不可用，请等待导出完成后重新选择。"
  case denied = "上传被拒绝，请检查上传密钥和服务器权限。"
  case paused = "服务器暂时不可用或已暂停上传。"
  case tooLarge = "文件超过服务器上传大小限制。"
  case failed = "未确认入库，请检查网络后重试。"
  var errorDescription: String? { rawValue }
}

enum UploadKey {
  static func valid(_ key: String) -> Bool {
    key.range(of: "^[A-Za-z0-9_+=/-]{32,128}$", options: .regularExpression) != nil
  }

  static func query(_ origin: String) -> [String: Any] {
    [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: "Unimich Desktop Publish", kSecAttrAccount as String: origin,
      kSecAttrSynchronizable as String: false,
    ]
  }
  static func read(_ origin: String, interactive: Bool = true) throws -> String? {
    var q = query(origin)
    if !interactive {
      let context = LAContext()
      context.interactionNotAllowed = true
      q[kSecUseAuthenticationContext as String] = context
    }
    q[kSecReturnData as String] = true
    var value: CFTypeRef?
    // 旧版登录钥匙串可能忽略 LAContext，后台任务禁止弹出交互验证。
    var previous: DarwinBoolean = true
    if !interactive {
      guard SecKeychainGetUserInteractionAllowed(&previous) == errSecSuccess,
        SecKeychainSetUserInteractionAllowed(false) == errSecSuccess else { throw PublishError.credential }
    }
    defer { if !interactive { SecKeychainSetUserInteractionAllowed(previous.boolValue) } }
    let code = SecItemCopyMatching(q as CFDictionary, &value)
    if code == errSecItemNotFound { return nil }
    guard code == errSecSuccess, let data = value as? Data,
      let key = String(data: data, encoding: .utf8)
    else { throw PublishError.credential }
    return key
  }
  static func store(_ key: String, origin: String) throws {
    var q = query(origin)
    q[kSecValueData as String] = Data(key.utf8)
    let code = SecItemAdd(q as CFDictionary, nil)
    if code == errSecDuplicateItem {
      let change = [kSecValueData as String: Data(key.utf8)]
      guard SecItemUpdate(query(origin) as CFDictionary, change as CFDictionary) == errSecSuccess
      else { throw PublishError.credential }
    } else if code != errSecSuccess {
      throw PublishError.credential
    }
  }
}

struct PublishedAsset: Codable {
  let id: String
  let status: String
}

enum Publisher {
  static func upload(_ output: Output, origin: String, key: String) async throws -> PublishedAsset {
    guard let base = URL(string: origin), base.scheme == "https", base.host != nil,
      base.user == nil, base.password == nil, base.path.isEmpty, base.query == nil,
      base.fragment == nil
    else { throw PublishError.invalid }
    let source = output.file
    let filename = output.uploadName
    guard filename.rangeOfCharacter(from: .controlCharacters) == nil, !filename.contains("\""),
      !filename.contains("\\")
    else { throw PublishError.invalid }
    if output.video {
      let asset = AVURLAsset(url: source)
      guard try await asset.load(.duration).seconds > 0,
        try await !asset.loadTracks(withMediaType: .video).isEmpty
      else { throw PublishError.invalid }
    } else {
      guard let img = CGImageSourceCreateWithURL(source as CFURL, nil),
        CGImageSourceGetStatus(img) == .statusComplete
      else { throw PublishError.invalid }
    }
    let before = try source.resourceValues(forKeys: [.fileSizeKey, .contentModificationDateKey])
    // 在私有临时文件中固定本次上传内容，避免编辑器同时写入导致校验对象变化。
    let temp = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    guard
      FileManager.default.createFile(
        atPath: temp.path, contents: nil, attributes: [.posixPermissions: 0o600])
    else { throw PublishError.invalid }
    defer { try? FileManager.default.removeItem(at: temp) }
    let boundary = UUID().uuidString
    let writer = try FileHandle(forWritingTo: temp)
    defer { try? writer.close() }
    func write(_ value: String) throws { try writer.write(contentsOf: Data(value.utf8)) }
    let date = ISO8601DateFormatter().string(from: before.contentModificationDate ?? Date())
    var editor: [String: Any] = [
      "editor": output.editor, "selectionAssetIds": output.sources, "version": 1,
    ]
    if let ids = output.resolveIDs { editor["resolve"] = ids }
    let metadata = try JSONSerialization.data(withJSONObject: [["key": "unimich.editor", "value": editor]])
    for (name, value) in [
      "fileCreatedAt": date, "fileModifiedAt": date,
      "metadata": String(decoding: metadata, as: UTF8.self),
    ] {
      try write(
        "--\(boundary)\r\nContent-Disposition: form-data; name=\"\(name)\"\r\n\r\n\(value)\r\n")
    }
    try write(
      "--\(boundary)\r\nContent-Disposition: form-data; name=\"assetData\"; filename=\"\(filename)\"\r\nContent-Type: application/octet-stream\r\n\r\n"
    )
    let reader = try FileHandle(forReadingFrom: source)
    defer { try? reader.close() }
    var digest = SHA256()
    var size = 0
    while let data = try reader.read(upToCount: 1024 * 1024), !data.isEmpty {
      try writer.write(contentsOf: data)
      digest.update(data: data)
      size += data.count
    }
    let after = try URL(fileURLWithPath: source.path).resourceValues(forKeys: [
      .fileSizeKey, .contentModificationDateKey,
    ])
    guard size > 0, size == before.fileSize, size == after.fileSize,
      before.contentModificationDate == after.contentModificationDate
    else { throw PublishError.invalid }
    try write("\r\n--\(boundary)--\r\n")
    try writer.close()
    // 通过匿名管道传入密钥。系统 curl 忽略用户配置，不跟随重定向，仅向绑定的 HTTPS 站点发送。
    let sha = digest.finalize().map { String(format: "%02x", $0) }.joined()
    let (status, body) = try post(base.appendingPathComponent("api/assets"), key: key, arguments: [
      "--upload-file", temp.path, "--header", "Content-Type: multipart/form-data; boundary=" + boundary,
      "--header", "X-Unimich-SHA256: " + sha,
    ])
    guard status == 201 || status == 200,
      let result = try? JSONDecoder().decode(PublishedAsset.self, from: body),
      UUID(uuidString: result.id) != nil
    else { throw PublishError.failed }
    return result
  }

  static func post(_ url: URL, key: String, arguments: [String]) throws -> (Int?, Data) {
    guard url.scheme == "https", url.user == nil, url.password == nil else { throw PublishError.invalid }
    let task = Process()
    let input = Pipe()
    let response = Pipe()
    task.executableURL = URL(fileURLWithPath: "/usr/bin/curl")
    task.arguments = [
      "-q", "--silent", "--proto", "=https", "--connect-timeout", "15", "--max-time", "7200",
      "--request", "POST", "--header", "@-", "--write-out", "%{http_code}",
    ] + arguments + [url.absoluteString]
    task.environment = [:]
    task.standardInput = input
    task.standardOutput = response
    try task.run()
    try input.fileHandleForWriting.write(contentsOf: Data(("x-api-key: " + key + "\n").utf8))
    try input.fileHandleForWriting.close()
    let bytes = try response.fileHandleForReading.readToEnd() ?? Data()
    task.waitUntilExit()
    guard task.terminationStatus == 0, bytes.count >= 3 else { throw PublishError.failed }
    let status = Int(String(decoding: bytes.suffix(3), as: UTF8.self))
    let body = bytes.dropLast(3)
    if status == 413 { throw PublishError.tooLarge }
    if status == 503 { throw PublishError.paused }
    if status == 401 || status == 403 { throw PublishError.denied }
    return (status, body)
  }

  static func commit(_ origin: String, source: String, version: String, key: String) async throws {
    struct Receipt: Decodable { let id, assetId: String; let committedAt: String? }
    guard UUID(uuidString: source) != nil, UUID(uuidString: version) != nil,
      let base = URL(string: origin), base.host != nil, base.path.isEmpty, base.query == nil, base.fragment == nil
    else { throw PublishError.invalid }
    let url = base.appendingPathComponent("api/fork/photo-edit-advice/assets/\(source)/versions/\(version)/commit")
    let (status, body) = try post(url, key: key, arguments: ["--data", ""])
    guard status == 201, let row = try? JSONDecoder().decode(Receipt.self, from: body),
      row.id == version, row.assetId == source, row.committedAt != nil else { throw PublishError.failed }
  }

  @MainActor static func stack(_ choice: Output, library: Library, key: String? = nil, fromLightroom: Bool = false, approval: String? = nil) async throws {
    guard !choice.video, choice.sources.count == 1, let source = choice.sources.first,
      let size = try choice.file.resourceValues(forKeys: [.fileSizeKey]).fileSize,
      size > 0, size <= 32 << 20 else { throw PublishError.tooLarge }
    let data = try Data(contentsOf: choice.file)
    guard data.count == size, let image = CGImageSourceCreateWithData(data as CFData, nil),
      CGImageSourceGetCount(image) == 1, CGImageSourceGetStatus(image) == .statusComplete
    else { throw PublishError.invalid }
    // 断网重试同一份导出时只重试提交，避免多次创建版本。
    let digest = SHA256.hash(data: Data((library.origin + "/" + source).utf8) + data)
    let cache = "editVersion." + digest.map { String(format: "%02x", $0) }.joined()
    let version: String
    let dir = choice.file.deletingLastPathComponent()
    let site = library.origin
    func annual(_ marker: String, confirm: String) async throws -> String {
      let body = try JSONEncoder().encode(["approval": marker, "confirm": confirm])
      let response = try await library.request("annual/" + dir.lastPathComponent, body)
      let result = try JSONDecoder().decode(AnnualApproval.Version.self, from: response)
      guard result.source == source, result.origin == site, result.edit == dir.lastPathComponent,
        UUID(uuidString: result.version) != nil, result.jpegSHA256 == AnnualApproval.sha(data),
        confirm.isEmpty || result.version == confirm else { throw PublishError.invalid }
      return result.version
    }
    if let approval {
      guard fromLightroom else { throw PublishError.invalid }
      version = try await annual(approval, confirm: "")
      if FileManager.default.fileExists(atPath: dir.appendingPathComponent("receipt.json").path) { return }
    } else if let saved = UserDefaults.standard.string(forKey: cache) {
      version = saved
      guard UUID(uuidString: saved) != nil else { throw PublishError.invalid }
      let status = try await library.request("version/" + source + "/" + saved)
      if String(decoding: status, as: UTF8.self) == "true" { return }
    } else {
      let path = "draft/" + source + "/" + choice.file.lastPathComponent
      version = String(decoding: try await library.request(path, data, fromLightroom: fromLightroom), as: UTF8.self)
      guard UUID(uuidString: version) != nil else { throw PublishError.failed }
      UserDefaults.standard.set(version, forKey: cache)
    }
    let credential: String?
    if let key { credential = key }
    else if let session = library.uploadSession, session.site == site { credential = session.key }
    else {
      credential = try await Task.detached { try UploadKey.read(site, interactive: false) }.value
    }
    guard let credential, UploadKey.valid(credential) else { throw PublishError.credential }
    do {
      if let approval {
        guard library.automaticVersions, site == library.origin, try AnnualApproval.read(dir).1 == approval
        else { throw PublishError.invalid }
      }
      try await commit(site, source: source, version: version, key: credential)
      if let approval { _ = try await annual(approval, confirm: version) }
    } catch PublishError.denied {
      library.uploadSession = nil
      throw PublishError.denied
    }
  }
}

struct PublishPane: View {
  @ObservedObject var library: Library
  @Environment(\.dismiss) var dismiss
  @State var recent: [Output] = []
  @State var choice: Output?
  @State var message = ""
  @State var key = ""
  @State var needsKey = false
  @State var busy = false
  @State var uploaded: URL?
  func choose(_ url: URL) {
    choice = Output(url, selected: library.selected)
    message = choice == nil ? "请先在图库选择对应原片，再选择完成的图片或视频。" : ""
    uploaded = nil
  }
  func submit(stack: Bool = false) {
    guard let choice, !busy else { return }
    library.sending = true
    busy = true
    message = "正在校验并上传…"
    Task {
      defer {
        busy = false
        library.sending = false
      }
      do {
        let secret =
          needsKey
          ? key.trimmingCharacters(in: .whitespacesAndNewlines)
          : (try await Task.detached { [site = library.origin] in try UploadKey.read(site) }.value ?? "")
        guard secret.range(of: "^[A-Za-z0-9_+=/-]{32,128}$", options: .regularExpression) != nil
        else { throw PublishError.credential }
        if needsKey {
          try UploadKey.store(secret, origin: library.origin)
          library.uploadSession = nil
          needsKey = false
          key = ""
        }
        if stack {
          try await Publisher.stack(choice, library: library, key: secret)
          uploaded = choice.file
          library.searchAfterPublish = true
          library.returns.finished[choice.file.path] = ReturnQueue.Stamp(choice.file)
          library.saveQueue()
          library.failedReturns.removeValue(forKey: choice.file.path)
          library.versionSource = choice.sources.first
          library.versionStatus = "已叠放 · " + choice.file.lastPathComponent
          message = "已叠放到原图，原片保留"
          return
        }
        let result = try await Publisher.upload(choice, origin: library.origin, key: secret)
        uploaded = choice.file
        library.searchAfterPublish = true
        message = result.status == "duplicate" ? "图库已有相同文件，保留原有关联" : "已入库，原片未改动"

      } catch {
        if error as? PublishError == .denied { needsKey = true }
        message = (error as? PublishError)?.rawValue ?? error.localizedDescription
      }
    }
  }
  var body: some View {
    VStack(alignment: .leading, spacing: 14) {
      HStack {
        Text("成片入库").font(.title.bold())
        Spacer()
        Button("完成") { dismiss() }.keyboardShortcut(.cancelAction).disabled(busy)
      }
      Text("只上传选中的文件至 " + library.origin + "，不上传工程或覆盖原片。").foregroundStyle(.secondary)
      ScrollView {
        VStack(spacing: 6) {
          ForEach(recent) { item in
            Button {
              choose(item.file)
            } label: {
              HStack {
                Image(systemName: item.video ? "film" : "photo")
                Text(item.uploadName).lineLimit(1).truncationMode(.middle)
                Spacer()
                Text(item.resolveIDs != nil ? "Resolve · 工程版本" : (item.video ? "Resolve · 导出" : "Affinity · 工作副本")).foregroundStyle(.secondary)
                if choice?.id == item.id {
                  Image(systemName: "checkmark.circle.fill").foregroundStyle(.mint)
                }
              }.padding(10).background(.white.opacity(0.06), in: RoundedRectangle(cornerRadius: 7))
            }.buttonStyle(.plain)
          }
        }
      }.frame(height: 170).disabled(busy)
      Button("选择其他导出文件…") {
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.image, .movie]
        panel.directoryURL = library.archive
        if panel.runModal() == .OK, let url = panel.url { choose(url) }
      }.disabled(busy)
      if let choice {
        if choice.resolveIDs != nil {
          Text("同一工程自动叠放，继续编辑旧时间线会保留分支。").foregroundStyle(.mint)
        }
        Text(choice.file.path).font(.caption).textSelection(.enabled)
        Text("关联选片清单 · " + String(choice.sources.count) + " 项").foregroundStyle(.mint)
      } else {
        Text("其他文件使用当前图库勾选的素材作为来源。照片请只选一张原片。").font(.callout)
      }
      if needsKey { SecureField("专用上传密钥 · 确认上传时保存到登录钥匙串", text: $key).disabled(busy) }
      HStack {
        Text(message)
        Spacer()
        if let choice, !choice.video {
          Button("作为新版本叠放") { submit(stack: true) }
            .disabled(busy || uploaded != nil || (needsKey && key.isEmpty))
            .help("保留原图，将导出图加入原图版本组，最大 32 MiB")
        }
        Button("上传到 Unimich") { submit() }.buttonStyle(.borderedProminent).controlSize(.large)
          .disabled(choice == nil || busy || uploaded != nil || (needsKey && key.isEmpty))
      }
    }.padding(24).frame(width: 625).interactiveDismissDisabled(busy).onDisappear {
      if library.searchAfterPublish {
        library.searchAfterPublish = false
        library.search()
      }
    }
    .task {
      if let root = library.archive { recent = await Task.detached { Output.recent(root) }.value }
      let site = library.origin
      needsKey = await Task.detached { (try? UploadKey.read(site, interactive: false)) == nil }.value
    }
  }
}
