import AppKit
import SwiftUI

enum AffinityAction: String, CaseIterable {
  case pick, save, view
  var title: String {
    switch self {
    case .pick: return "从 Unimich 选片"
    case .save: return "保存为 Unimich 新版本"
    case .view: return "在 Unimich 中查看原片"
    }
  }

  func script(root: URL) throws -> String {
    guard let file = Bundle.main.url(forResource: "Unimich", withExtension: "js") else {
      throw PublishError.invalid
    }
    let path = try JSONEncoder().encode(root.resolvingSymlinksInPath().path)
    return try String(contentsOf: file, encoding: .utf8)
      .replacingOccurrences(of: "__UNIMICH_ACTION__", with: rawValue)
      .replacingOccurrences(of: "'__UNIMICH_ROOT__'", with: String(decoding: path, as: UTF8.self))
  }
}

extension ReturnQueue {
  func source(_ working: URL, root: URL) -> URL? {
    let directory = working.deletingLastPathComponent()
    let batch = directory.deletingLastPathComponent().deletingLastPathComponent()
    let id = directory.lastPathComponent
    let original = batch.appendingPathComponent("Media/" + id + "/" + working.lastPathComponent)
    let manifest = batch.appendingPathComponent("selection.tsv")
    guard UUID(uuidString: id) != nil, directory.deletingLastPathComponent().lastPathComponent == "Edits",
      batch.deletingLastPathComponent().deletingLastPathComponent().standardizedFileURL.path == root.resolvingSymlinksInPath().path,
      [working, original, manifest].allSatisfy({ $0.resolvingSymlinksInPath().path == $0.path && Stamp($0) != nil }),
      let text = try? String(contentsOf: manifest, encoding: .utf8),
      text.components(separatedBy: "\n").contains(id + "\tMedia/" + id + "/" + working.lastPathComponent)
    else { return nil }
    return original
  }

  func mark(_ working: URL, root: URL) throws {
    guard files.contains(working.path), source(working, root: root) != nil else { throw PublishError.invalid }
    let marker = working.deletingLastPathComponent().appendingPathComponent(".unimich-source")
    let contents = Data(working.lastPathComponent.utf8)
    if Stamp(marker) != nil, try Data(contentsOf: marker) == contents { return }
    try contents.write(to: marker, options: .withoutOverwriting)
  }

  func originalID(_ command: String) -> String? {
    guard command.hasPrefix("view ") else { return nil }
    let id = String(command.dropFirst(5))
    guard UUID(uuidString: id) != nil,
      files.contains(where: { URL(fileURLWithPath: $0).deletingLastPathComponent().lastPathComponent == id })
    else { return nil }
    return id
  }
}

@MainActor extension Library {
  func receiveAffinityAction() {
    guard !sending, !publishing, !authorizing, let archive else { return }
    let file = archive.appendingPathComponent(".unimich-action")
    guard let stamp = ReturnQueue.Stamp(file), stamp.size <= 64,
      let command = try? String(contentsOf: file, encoding: .utf8),
      (try? FileManager.default.removeItem(at: file)) != nil,
      abs(stamp.modified / 1000 - Int64(Date().timeIntervalSince1970)) < 60 else { return }
    if command == "pick" {
      NotificationCenter.default.post(name: Notification.Name("affinityPicker"), object: nil)
    } else if let id = returns.originalID(command),
      let url = URL(string: origin + "/photos/" + id) {
      NSWorkspace.shared.open(url)
    }
  }

  func copyScript(_ action: AffinityAction) {
    guard let archive, let script = try? action.script(root: archive) else {
      message = "无法载入脚本，请检查素材中心安装。"
      return
    }
    NSPasteboard.general.clearContents()
    message = NSPasteboard.general.setString(script, forType: .string)
      ? "已复制「" + action.title + "」，请粘贴到 Affinity 脚本编辑器并保存到脚本库。"
      : "复制失败，请重试。"
  }

  // 仅在用户明确选择此入口后读取剪贴板，核对预览后才写入登记目录。
  func pasteVersion() {
    guard automaticVersions, !sending, !publishing, let archive,
      let original = selected.first, selected.count == 1, original.Type == "IMAGE",
      let path = returns.files.last(where: {
        URL(fileURLWithPath: $0).deletingLastPathComponent().lastPathComponent == original.id
      }) else { message = "请只勾选一张已发送到 Affinity 的原片。"; return }
    let working = URL(fileURLWithPath: path)
    guard let source = returns.source(working, root: archive),
      let image = NSImage(pasteboard: .general), let tiff = image.tiffRepresentation,
      let bitmap = NSBitmapImageRep(data: tiff),
      let data = bitmap.representation(using: .png, properties: [:])
    else { message = "请在 Affinity 中复制合并的图像，并检查原片是否仍可用。"; return }
    guard data.count <= 32 << 20 else { message = "图片超过 32 MiB。"; return }
    let alert = NSAlert()
    alert.messageText = "将剪贴板图片叠放到这张原片？"
    alert.informativeText = original.OriginalFileName + "　·　左侧原片，右侧新版本"
    let row = NSStackView()
    row.orientation = .horizontal
    for item in [NSImage(contentsOf: source), image] {
      guard let item else { message = "无法预览，请检查工作副本。"; return }
      let view = NSImageView(image: item)
      view.imageScaling = .scaleProportionallyUpOrDown
      view.widthAnchor.constraint(equalToConstant: 210).isActive = true
      view.heightAnchor.constraint(equalToConstant: 158).isActive = true
      row.addArrangedSubview(view)
    }
    row.frame = NSRect(x: 0, y: 0, width: 430, height: 158)
    alert.accessoryView = row
    alert.addButton(withTitle: "保存新版本")
    alert.addButton(withTitle: "取消")
    guard alert.runModal() == .alertFirstButtonReturn else { return }
    let file = working.deletingLastPathComponent().appendingPathComponent("Unimich-" + UUID().uuidString + ".png")
    do {
      try data.write(to: file, options: .withoutOverwriting)
      message = "已交给素材中心，请查看左下角叠放结果。"
    } catch { message = "无法保存成图，请检查空间。" }
  }
}
