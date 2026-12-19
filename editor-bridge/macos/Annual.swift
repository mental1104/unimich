import CoreServices
import ImageIO
import SwiftUI

// 只把 FSEvents 当作变化提示，提交前仍由选片器逐张重新核对批准文件和线上身份。
@MainActor final class AnnualQueue {
  static let shared = AnnualQueue()
  private var watch: FSEventStreamRef?
  private var root: URL?
  private var refresh = Date.distantPast
  private var changed = Set<URL>()
  private var pending = Set<URL>()

  func retry(_ marker: URL) { changed.insert(marker.deletingLastPathComponent()) }

  func notify(_ path: String, dropped: Bool) {
    guard let root else { return }
    if dropped { refresh = .distantPast }
    let prefix = root.path.hasPrefix("/var/") && path.hasPrefix("/private/var/") ? "/private" + root.path : root.path
    guard path.hasPrefix(prefix + "/"),
      let id = path.dropFirst(prefix.count + 1).split(separator: "/").first,
      UUID(uuidString: String(id)) != nil else { return }
    changed.insert(root.appendingPathComponent(String(id), isDirectory: true))
  }

  private func start(_ directory: URL) {
    if let watch {
      FSEventStreamStop(watch)
      FSEventStreamInvalidate(watch)
      FSEventStreamRelease(watch)
    }
    root = directory
    refresh = .distantPast
    pending.removeAll()
    changed.removeAll()
    watch = FSEventStreamCreate(nil, { _, _, count, paths, flags, _ in
      let items = paths.assumingMemoryBound(to: UnsafePointer<CChar>.self)
      for index in 0..<count {
        let path = String(cString: items[index])
        let dropped = flags[index] & UInt32(kFSEventStreamEventFlagMustScanSubDirs) != 0
        MainActor.assumeIsolated { AnnualQueue.shared.notify(path, dropped: dropped) }
      }
    }, nil, [directory.path] as CFArray, FSEventStreamEventId(kFSEventStreamEventIdSinceNow), 0.5,
      FSEventStreamCreateFlags(kFSEventStreamCreateFlagFileEvents))
    if let watch {
      FSEventStreamSetDispatchQueue(watch, .main)
      if !FSEventStreamStart(watch) {
        FSEventStreamInvalidate(watch)
        FSEventStreamRelease(watch)
        self.watch = nil
      }
    }
  }

  func update(_ directory: URL) async {
    guard FileManager.default.fileExists(atPath: directory.path) else { return }
    if root != directory { start(directory) }
    let full = Date() >= refresh
    guard full || !changed.isEmpty else { return }
    if full { refresh = Date().addingTimeInterval(watch == nil ? 60 : 1800) }
    let edits = changed
    changed.removeAll()
    let ready = await Task.detached(priority: .utility) {
      let fm = FileManager.default
      let candidates = full ? (try? fm.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil)) ?? [] : Array(edits)
      return candidates.filter { dir in
        UUID(uuidString: dir.lastPathComponent) != nil &&
        fm.fileExists(atPath: dir.appendingPathComponent("approved").path) &&
        !fm.fileExists(atPath: dir.appendingPathComponent("receipt.json").path)
      }
    }.value
    if full { pending.removeAll() } else { pending.subtract(edits) }
    pending.formUnion(ready.map { directory.appendingPathComponent($0.lastPathComponent, isDirectory: true) })
  }

  func pop() -> URL? { pending.popFirst() }
}

struct AnnualDecision: Codable {
  let source, edit, at, action, reason: String
}

struct AnnualEdit: Identifiable {
  struct Manifest: Decodable {
    let source, edit, site, style, notes, createdAt: String
    let restoredFrom: String?
  }
  let dir: URL
  let meta: Manifest
  let rendered, approved: Bool
  let version, problem: String?
  let events: [AnnualDecision]
  var id: String { meta.edit }
  var baseline: Bool { meta.style == "原始基准" }
  var image: URL { dir.appendingPathComponent("result.jpg") }
  var rejected: String? {
    let last = events.last { ["reject", "restore"].contains($0.action) }
    return last?.action == "reject" ? last?.reason : nil
  }
  var status: String {
    if rejected != nil { return "已淘汰" }
    if problem != nil { return "需检查" }
    if version != nil { return "已入库" }
    if approved { return "待叠放" }
    if !rendered { return "未完成" }
    if meta.restoredFrom != nil { return "恢复验证" }
    return baseline ? "基准" : "已渲染"
  }

  static func read(_ dir: URL, origin: String, site: String) -> AnnualEdit? {
    let fm = FileManager.default
    func file(_ name: String) -> URL { dir.appendingPathComponent(name) }
    func text(_ name: String) -> String? { try? String(contentsOf: file(name), encoding: .utf8) }
    guard (try? dir.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink) == false,
      let data = try? Data(contentsOf: file("manifest.json")),
      let m = try? JSONDecoder().decode(Manifest.self, from: data), m.site == site,
      UUID(uuidString: m.source) != nil, m.edit == dir.lastPathComponent, UUID(uuidString: m.edit) != nil else { return nil }
    let rendered = text("done") == m.edit && ReturnQueue.Stamp(file("result.jpg")) != nil
    var issue = text("error")
    var version: String?
    if fm.fileExists(atPath: file("receipt.json").path) {
      if let b = try? Data(contentsOf: file("receipt.json")),
        let r = try? JSONDecoder().decode(AnnualApproval.Version.self, from: b),
        r.source == m.source, r.edit == m.edit, r.origin == origin, UUID(uuidString: r.version) != nil {
        version = r.version
        if !rendered { issue = "本地渲染文件缺失" }
      } else { issue = "入库回执与原片或编辑版本不符" }
    }
    let reviews = (try? fm.contentsOfDirectory(at: file("reviews"), includingPropertiesForKeys: nil)) ?? []
    let events = reviews.filter { $0.pathExtension == "json" }.compactMap { url -> AnnualDecision? in
      guard let d = try? Data(contentsOf: url), let event = try? JSONDecoder().decode(AnnualDecision.self, from: d),
        event.source == m.source, event.edit == m.edit else { return nil }
      return event
    }.sorted { $0.at < $1.at }
    return AnnualEdit(dir: dir, meta: m, rendered: rendered, approved: ReturnQueue.Stamp(file("approved")) != nil,
      version: version, problem: issue, events: events)
  }

  func record(_ action: String, reason: String = "") throws {
    let clean = reason.trimmingCharacters(in: .whitespacesAndNewlines)
    guard action != "reject" || !clean.isEmpty else { throw LightroomFailure("请填写淘汰原因") }
    let now = Date()
    let seconds = now.ISO8601Format().dropLast()
    let at = String(seconds) + String(format: ".%06dZ", Int(now.timeIntervalSince1970 * 1_000_000) % 1_000_000)
    let event = AnnualDecision(source: meta.source, edit: id, at: at, action: action, reason: clean)
    let root = dir.appendingPathComponent("reviews")
    guard try dir.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink == false else { throw PublishError.invalid }
    try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
    guard try root.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink == false else { throw PublishError.invalid }
    let name = at.replacingOccurrences(of: ":", with: "-") + "-" + UUID().uuidString + ".json"
    try JSONEncoder().encode(event).write(to: root.appendingPathComponent(name), options: .withoutOverwriting)
  }
}

struct AnnualGroup: Identifiable {
  let id: String
  let edits: [AnnualEdit]
  var preferred: String? {
    let last = edits.flatMap(\.events).filter { $0.action == "recommend" }.max { $0.at < $1.at }
    guard let last, let chosen = edits.first(where: { $0.id == last.edit }), chosen.rejected == nil else { return nil }
    return last.edit
  }
  static func load(_ root: URL, origin: String) throws -> [AnnualGroup] {
    let site = AnnualApproval.sha(Data(origin.utf8))
    let entries = try FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: nil)
    let edits = entries.compactMap { AnnualEdit.read($0, origin: origin, site: site) }
    return Dictionary(grouping: edits, by: { $0.meta.source }).map { source, versions in
      AnnualGroup(id: source, edits: versions.sorted {
        if $0.baseline != $1.baseline { return $0.baseline }
        return $0.meta.createdAt < $1.meta.createdAt
      })
    }.sorted { ($0.edits.last?.meta.createdAt ?? "") > ($1.edits.last?.meta.createdAt ?? "") }
  }
}

private struct AnnualImage: View {
  let url: URL
  @State private var picture: CGImage?
  @State private var loading = true
  var body: some View {
    ZStack {
      Color.black
      if let picture {
        Image(decorative: picture, scale: 1).resizable().scaledToFit()
      } else if loading { ProgressView() }
      else { Text("暂无渲染").foregroundStyle(.secondary) }
    }
    .task(id: url) {
      picture = nil
      loading = true
      let file = url
      let value = await Task.detached(priority: .userInitiated) { () -> CGImage? in
        guard let source = CGImageSourceCreateWithURL(file as CFURL, nil) else { return nil }
        return CGImageSourceCreateThumbnailAtIndex(source, 0, [
          kCGImageSourceCreateThumbnailFromImageAlways: true,
          kCGImageSourceCreateThumbnailWithTransform: true,
          kCGImageSourceThumbnailMaxPixelSize: 1600,
        ] as CFDictionary)
      }.value
      guard !Task.isCancelled else { return }
      picture = value
      loading = false
    }
  }
}

private struct OriginalPreview: View {
  @ObservedObject var library: Library
  let source: String
  let manifest: URL
  @State private var picture: NSImage?
  @State private var fallback: URL?
  @State private var loading = true
  var body: some View {
    VStack(alignment: .leading, spacing: 9) {
      Text("Unimich 原片预览").font(.headline)
      ZStack {
        Color.black
        if let picture { Image(nsImage: picture).resizable().scaledToFit() }
        else if let fallback { AnnualImage(url: fallback) }
        else if loading { ProgressView() }
        else { Text("暂时无法读取原片预览") }
      }.frame(height: 315)
    }.padding(10).task(id: source) {
      if let data = try? await library.request("preview/" + source) { picture = NSImage(data: data) }
      if picture == nil, let data = try? Data(contentsOf: manifest),
        let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
        let ext = object["extension"] as? String,
        ext.range(of: "^[A-Za-z0-9]+$", options: .regularExpression) != nil {
        fallback = FileManager.default.homeDirectoryForCurrentUser
          .appendingPathComponent("NAS/UnimichUUID/Originals/" + source + "." + ext)
      }
      loading = false
    }
  }
}

struct AnnualReview: View {
  @ObservedObject var library: Library
  @Environment(\.dismiss) private var dismiss
  @State private var groups: [AnnualGroup] = []
  @State private var selected: String?
  @State private var query = ""
  @State private var message = ""
  @State private var loading = false
  @State private var rejecting: AnnualEdit?
  @State private var reason = ""
  @State private var generation = 0
  @State private var zoom = 1.0
  private var root: URL {
    FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Unimich Media/Lightroom/annual").resolvingSymlinksInPath()
  }
  private var filtered: [AnnualGroup] {
    if query.isEmpty { return groups }
    return groups.filter { row in
      row.id.localizedCaseInsensitiveContains(query) || row.edits.contains {
        [$0.meta.style, $0.id, $0.status, $0.version ?? "", $0.rejected ?? ""].contains { $0.localizedCaseInsensitiveContains(query) }
      }
    }
  }

  private func change(_ edit: AnnualEdit, _ action: String, reason: String = "") {
    do {
      let site = AnnualApproval.sha(Data(library.origin.utf8))
      guard let fresh = AnnualEdit.read(edit.dir, origin: library.origin, site: site), fresh.meta.source == edit.meta.source else {
        throw LightroomFailure("工程已变化，请刷新")
      }
      if action == "reject", fresh.approved, fresh.version == nil { throw LightroomFailure("版本正在等待叠放，请先核对回传状态") }
      try fresh.record(action, reason: reason)
      if action == "retry" {
        let marker = fresh.dir.appendingPathComponent("approved")
        library.failedReturns.removeValue(forKey: marker.path)
        library.annualErrors.removeValue(forKey: edit.id)
        AnnualQueue.shared.retry(marker)
      }
      if let index = groups.firstIndex(where: { $0.id == edit.meta.source }),
        let updated = AnnualEdit.read(edit.dir, origin: library.origin, site: site) {
        groups[index] = AnnualGroup(id: edit.meta.source, edits: groups[index].edits.map { $0.id == edit.id ? updated : $0 })
      }
      message = action == "retry" ? "已排入重试，请刷新查看回执" : "已记录本次审片"
    } catch { message = error.localizedDescription }
  }

  private func column(_ item: AnnualEdit, preferred: Bool) -> some View {
    VStack(alignment: .leading, spacing: 9) {
      HStack {
        Text(item.meta.style).font(.headline)
        if preferred { Label("推荐", systemImage: "star.fill").foregroundStyle(.yellow) }
        Spacer()
        Text(library.annualErrors[item.id] == nil ? item.status : "回传失败").foregroundStyle(.secondary)
      }
      AnnualImage(url: item.image).frame(height: 315)
      Text(item.meta.notes).lineLimit(2).help(item.meta.notes)
      Text(item.meta.createdAt.prefix(19) + " · " + item.id.prefix(8)).font(.caption).foregroundStyle(.secondary)
      if let issue = item.problem ?? library.annualErrors[item.id] ?? item.rejected {
        Text(issue).foregroundStyle(.orange).lineLimit(2).help(issue)
      }
      HStack {
        if let version = item.version, let url = URL(string: library.origin + "/photos/" + version) {
          Link("查看成片", destination: url)
        }
        if item.approved && item.version == nil {
          Button("重试叠放") { change(item, "retry") }.disabled(!library.automaticVersions || library.sending)
        } else if item.rejected != nil {
          Button("撤销淘汰") { change(item, "restore") }
        } else {
          if item.rendered && !item.baseline && item.meta.restoredFrom == nil {
            Button("设为推荐") { change(item, "recommend") }.disabled(preferred)
          }
          Button("淘汰…") { reason = ""; rejecting = item }
        }
        Spacer()
        Button("工程") { NSWorkspace.shared.activateFileViewerSelecting([item.dir]) }
      }
      DisclosureGroup("审片记录（\(item.events.count)）") {
        ForEach(item.events.indices, id: \.self) { i in
          let event = item.events[i]
          let label = ["restore":"撤销淘汰", "reject":"淘汰", "recommend":"设为推荐", "retry":"重试叠放"][event.action] ?? event.action
          Text("\(event.at) · \(label) \(event.reason)").font(.caption).textSelection(.enabled)
        }
      }
      Spacer()
    }.frame(width: 360 * zoom).padding(10).background(.quaternary, in: RoundedRectangle(cornerRadius: 10))
  }

  var body: some View {
    VStack(spacing: 12) {
      HStack {
        Text("年度审片").font(.title2.bold())
        Text("\(groups.count) 张原片").foregroundStyle(.secondary)
        Spacer()
        if loading { ProgressView().controlSize(.small) }
        Slider(value: $zoom, in: 0.7...1.6).frame(width: 100).accessibilityLabel("对比列宽")
        Button("刷新") { generation += 1 }.disabled(loading)
        Button("完成") { dismiss() }.keyboardShortcut(.cancelAction)
      }
      HStack(alignment: .top) {
        VStack {
          TextField("风格、状态或 ID", text: $query).textFieldStyle(.roundedBorder)
          List(filtered, selection: $selected) { row in
            VStack(alignment: .leading) {
              Text(row.edits.last?.meta.style ?? "").font(.headline)
              Text("\(row.id.prefix(8)) · \(row.edits.count) 版").foregroundStyle(.secondary)
              if let name = row.edits.first(where: { $0.id == row.preferred })?.meta.style {
                Label(name, systemImage: "star.fill").font(.caption).foregroundStyle(.yellow)
              }
            }.tag(row.id)
          }
        }.frame(width: 185)
        if let group = groups.first(where: { $0.id == selected }) {
          VStack(alignment: .leading) {
            HStack {
              if let url = URL(string: library.origin + "/photos/" + group.id) {
                Link("查看原片", destination: url)
              }
              Text(group.id).font(.caption.monospaced()).textSelection(.enabled)
            }
            ScrollView([.horizontal, .vertical]) {
              LazyHStack(alignment: .top) {
                if !group.edits.contains(where: { $0.baseline && $0.rendered }) {
                  OriginalPreview(library: library, source: group.id, manifest: group.edits[0].dir.appendingPathComponent("manifest.json")).frame(width: 360 * zoom)
                }
                ForEach(group.edits) { item in column(item, preferred: item.id == group.preferred) }
              }
            }.id(group.id)
          }
        } else {
          ContentUnavailableView("选择原片查看版本", systemImage: "photo.stack")
        }
      }
      Text(message.isEmpty ? "推荐与淘汰仅用于本地审片，不会删除原片或成片。横向滚动查看更多版本。" : message)
        .font(.caption).foregroundStyle(.secondary)
    }.padding(18).frame(width: 1040, height: 660)
    .task(id: generation) {
      loading = true
      defer { loading = false }
      let folder = root, origin = library.origin
      do {
        groups = try await Task.detached { try AnnualGroup.load(folder, origin: origin) }.value
        let target = selected ?? library.selected.first?.id
        selected = groups.first(where: { $0.id == target })?.id ?? groups.first?.id
        message = ""
      } catch { message = error.localizedDescription }
    }
    .alert("记录淘汰原因", isPresented: Binding(get: { rejecting != nil }, set: { if !$0 { rejecting = nil } }), presenting: rejecting) { item in
      TextField("失焦、重复或其他原因", text: $reason)
      Button("取消", role: .cancel) {}
      Button("确认淘汰") { change(item, "reject", reason: reason) }
        .disabled(reason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }
  }
}
