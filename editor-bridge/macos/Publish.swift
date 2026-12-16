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
  static func query(_ origin: String) -> [String: Any] {
    [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: "Unimich Desktop Publish", kSecAttrAccount as String: origin,
      kSecAttrSynchronizable as String: false,
    ]
  }
  static func read(_ origin: String) throws -> String? {
    var q = query(origin)
    q[kSecReturnData as String] = true
    var value: CFTypeRef?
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
    let filename = source.lastPathComponent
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
    let metadata = try JSONSerialization.data(withJSONObject: [
      [
        "key": "unimich.editor",
        "value": ["editor": output.editor, "selectionAssetIds": output.sources, "version": 1]
          as [String: Any],
      ]
    ])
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
    let task = Process()
    let input = Pipe()
    let response = Pipe()
    task.executableURL = URL(fileURLWithPath: "/usr/bin/curl")
    task.arguments = [
      "-q", "--silent", "--proto", "=https", "--connect-timeout", "15", "--max-time", "7200",
      "--request", "POST", "--upload-file", temp.path, "--header", "@-",
      "--header", "Content-Type: multipart/form-data; boundary=" + boundary,
      "--header", "X-Unimich-SHA256: " + sha,
      "--write-out", "%{http_code}", base.appendingPathComponent("api/assets").absoluteString,
    ]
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
    guard status == 201 || status == 200,
      let result = try? JSONDecoder().decode(PublishedAsset.self, from: body),
      UUID(uuidString: result.id) != nil
    else { throw PublishError.failed }
    return result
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
  func submit() {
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
          : (try UploadKey.read(library.origin) ?? "")
        guard secret.range(of: "^[A-Za-z0-9_+=/-]{32,128}$", options: .regularExpression) != nil
        else { throw PublishError.credential }
        if needsKey {
          try UploadKey.store(secret, origin: library.origin)
          needsKey = false
          key = ""
        }
        let result = try await Publisher.upload(choice, origin: library.origin, key: secret)
        uploaded = choice.file
        library.searchAfterPublish = true
        message = result.status == "duplicate" ? "图库已有相同文件，保留原有关联" : "已入库，原片未改动"

      } catch {
        if error as? PublishError == .denied { needsKey = true }
        message = (error as? PublishError)?.rawValue ?? PublishError.failed.rawValue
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
                Text(item.file.lastPathComponent).lineLimit(1).truncationMode(.middle)
                Spacer()
                Text(item.video ? "Resolve · 导出" : "Affinity · 工作副本").foregroundStyle(.secondary)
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
        Text(choice.file.path).font(.caption).textSelection(.enabled)
        Text("关联选片清单 · " + String(choice.sources.count) + " 项").foregroundStyle(.mint)
      } else {
        Text("其他文件使用当前图库勾选的素材作为来源。照片请只选一张原片。").font(.callout)
      }
      if needsKey { SecureField("专用上传密钥 · 确认上传时保存到登录钥匙串", text: $key).disabled(busy) }
      HStack {
        Text(message)
        Spacer()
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
      needsKey = (try? UploadKey.read(library.origin)) == nil
    }
  }
}
