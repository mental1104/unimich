import AppKit
import Carbon
import SwiftUI

struct Asset: Decodable, Identifiable {
  let ID, OriginalFileName, `Type`, FileCreatedAt: String
  let Width, Height: Int
  let IsFavorite, Supported: Bool
  var LocalDateTime: String?
  var id: String { self.ID }
}
struct Album: Decodable, Identifiable {
  let ID, AlbumName, CustomGroupName: String
  let AssetCount: Int
  var id: String { self.ID }
}
struct Page: Decodable {
  let Items: [Asset]?
  let NextPage: String?
}

struct Filter: Encodable {
  var Query = "", `Type` = "", Album = "", Favorite = false, Page = 1
}

@MainActor final class Library: ObservableObject {
  let base: URL
  let session: URLSession
  @Published var target = ""
  @Published var preferRAW = UserDefaults.standard.object(forKey: "lightroomPreferRAW") as? Bool ?? true {
    didSet {
      UserDefaults.standard.set(preferRAW, forKey: "lightroomPreferRAW")
      files = []
      message = ""
    }
  }
  @Published var albumMode = false
  @Published var connection = ""
  @Published var directory = AlbumDirectory(Sections: [], Unavailable: false)
  var albums: [Album] { directory.Sections.flatMap(\.Albums) }
  @Published var loadingAlbums = false
  @Published var albumError = false
  @Published var filter = Filter()
  @Published var results: [Asset] = []
  @Published var selected: [Asset] = [] { didSet { files = [] } }
  @Published var files: [URL] = []
  @Published var preview: Asset?
  var comparison: Asset?
  var previewItems: [Asset] = []
  var hovered: String?
  var pagingPreview = false
  @Published var checkingAlbum = false
  @Published var automatic = true
  @Published var origin = ""
  @Published var archive: URL?
  @Published var publishing = false
  var searchAfterPublish = false
  @Published var shortcutWarning = ""
  var incompatible: Bool { (lightroom || affinity) && selected.contains { $0.Type != "IMAGE" } }
  func choose(_ value: String) {
    guard !sending, value != target, !target.isEmpty else { return }
    files = []
    affinityFiles = []
    target = value
    if !affinity { Task { await checkConnection() } }
    search()
  }
  @Published var review = false
  @Published var loading = false
  @Published var sending = false
  @Published var message = ""
  @Published var failure = ""
  @Published var next: Int?
  @Published var folder: URL?
  private var searchTask: Task<Void, Never>?
  private var applied = Filter()
  @Published private(set) var showingSearch = false
  var affinity: Bool { target == "affinity" }
  var editor: String { lightroom ? "Lightroom Classic" : affinity ? "Affinity" : "DaVinci Resolve" }

  init(base: URL) {
    self.base = base
    let config = URLSessionConfiguration.ephemeral
    config.urlCache = nil
    config.httpMaximumConnectionsPerHost = 6
    session = URLSession(configuration: config)
  }

  func request(_ path: String, _ body: Data? = nil, fromLightroom: Bool = false) async throws -> Data {
    var request = URLRequest(url: base.appendingPathComponent(path))
    if let body {
      request.httpMethod = "POST"
      request.httpBody = body
      request.setValue("application/json", forHTTPHeaderField: "Content-Type")
      request.setValue("http://127.0.0.1:" + String(base.port!), forHTTPHeaderField: "Origin")
    }
    request.setValue(target, forHTTPHeaderField: "X-Unimich-Target")
    if lightroom && preferRAW { request.setValue("1", forHTTPHeaderField: "X-Unimich-Prefer-RAW") }
    if path.hasPrefix("annual/") { request.timeoutInterval = 600 }
    if path.hasPrefix("draft/") {
      if fromLightroom { request.setValue("lightroom", forHTTPHeaderField: "X-Unimich-Editor") }
      request.timeoutInterval = 200
      request.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
    }
    if path == "album-plan" || path == "send-album" || path == "send" || path == "prepare" { request.timeoutInterval = 7200 }
    let (data, response) = try await session.data(for: request)
    guard (response as? HTTPURLResponse)?.statusCode == 200 else {
      throw NSError(
        domain: "Picker", code: 1,
        userInfo: [NSLocalizedDescriptionKey: String(decoding: data.prefix(512), as: UTF8.self)])
    }
    return data
  }

  func start() async {
    do {
      origin = String(decoding: try await request("origin"), as: UTF8.self)
      archive = URL(
        fileURLWithPath: String(decoding: try await request("library-root"), as: UTF8.self))
      let value = String(decoding: try await request("target"), as: UTF8.self)
      guard ["resolve", "affinity"].contains(value) else { throw URLError(.badServerResponse) }
      files = []
      target = value
      DistributedNotificationCenter.default().postNotificationName(
        Notification.Name("local.unimich.ready"), object: nil, userInfo: nil, deliverImmediately: true)
      startReturns()
      search()
      Task { await checkConnection() }
      await loadAlbums()
    } catch { failure = "连接选片服务失败，请重新打开窗口" }
  }

  private var checking = false
  func checkConnection() async {
    guard !affinity, !checking else { return }
    checking = true
    defer { checking = false }
    connection = "正在检查 NAS…"
    do {
      _ = try await request("connection", Data())
      connection = "NAS 已连接"
    } catch { connection = error.localizedDescription }
  }

  func loadAlbums() async {
    guard !loadingAlbums else { return }
    loadingAlbums = true
    defer { loadingAlbums = false }
    do {
      directory = try JSONDecoder().decode(AlbumDirectory.self, from: await request("album-directory"))
      albumError = false
      if !filter.Album.isEmpty && !albums.contains(where: { $0.id == filter.Album }) && !sending {
        filter.Album = ""
        search()
      }
    } catch { albumError = true }
  }

  func search(more: Bool = false) {
    guard !sending, !target.isEmpty else { return }
    if more && (next == nil || loading || review || showingSources) { return }
    searchTask?.cancel()
    if !more {
      pagingPreview = false
      hovered = nil
      showingSources = false
      applied = filter
      showingSearch = !filter.Query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
      results = []
      next = nil
      review = false
    }
    if albumMode && filter.Album.isEmpty { loading = false; failure = ""; message = ""; return }
    var input = applied
    if more { input.Page = next ?? 1 }
    loading = true
    failure = ""
    if !more { message = "" }
    searchTask = Task {
      do {
        let data = try await request("search", JSONEncoder().encode(input))
        let page = try JSONDecoder().decode(Page.self, from: data)
        guard !Task.isCancelled else { return }
        var seen = Set(results.map(\.id))
        let additions = (page.Items ?? []).filter { seen.insert($0.id).inserted }
        results += additions
        if more && preview != nil && pagingPreview {
          previewItems += additions.filter(\.Supported)
        }
        next = Int(page.NextPage ?? "").flatMap { $0 > input.Page ? $0 : nil }
      } catch {
        guard !Task.isCancelled else { return }
        failure = error.localizedDescription
      }
      loading = false
    }
  }

  @Published var showingSources = false
  func showSources(_ asset: Asset) {
    guard !sending else { return }
    searchTask?.cancel()
    loading = true
    message = ""
    searchTask = Task {
      do {
        let page = try JSONDecoder().decode(Page.self, from: await request("sources/" + asset.id))
        guard !Task.isCancelled else { return }
        results = page.Items ?? []
        showingSources = true
        review = false
        next = nil
        failure = ""
      } catch {
        guard !Task.isCancelled else { return }
        message = "没有可查看的关联原片"
      }
      loading = false
    }
  }
  func toggle(_ asset: Asset) {
    guard !sending else { return }
    guard asset.Supported else {
      message = "此格式暂不支持选片：" + asset.OriginalFileName
      return
    }
    NSApp?.keyWindow?.makeFirstResponder(nil)
    message = ""
    affinityFiles = []
    if let index = selected.firstIndex(where: { $0.id == asset.id }) {
      selected.remove(at: index)
      if selected.isEmpty { review = false }
    } else if selected.count < 500 {
      selected.append(asset)
    } else {
      message = "每批最多选择 500 项"
    }
  }

  var returns = ReturnQueue()
  var uploadSession: (site: String, key: String)?
  var returnTask: Task<Void, Never>?
  @Published var annualErrors: [String: String] = [:]
  func retryReturns() {
    for path in failedReturns.keys where path.hasSuffix("/approved") {
      AnnualQueue.shared.retry(URL(fileURLWithPath: path))
    }
    failedReturns.removeAll()
  }
  var failedReturns: [String: ReturnQueue.Stamp] = [:]
  @Published var versionStatus = ""
  @Published var versionSource: String?
  @Published var authorizing = false
  @Published var automaticVersions = !UserDefaults.standard.bool(forKey: "disableVersionReturn") {
    didSet {
      if !automaticVersions { uploadSession = nil }
      UserDefaults.standard.set(!automaticVersions, forKey: "disableVersionReturn")
    }
  }
  @Published var affinityFiles: [URL] = []

  func presentAffinity() async {
    guard !affinityFiles.isEmpty,
      let app = NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.canva.affinity")
    else { message = "找不到 Affinity，请检查安装。"; return }
    let config = NSWorkspace.OpenConfiguration()
    config.activates = true
    do {
      let editor = try await NSWorkspace.shared.open(affinityFiles, withApplicationAt: app, configuration: config)
      if automaticVersions {
        for working in affinityFiles {
          returns.register(working)
          if let archive {
            do { try returns.mark(working.resolvingSymlinksInPath(), root: archive) }
            catch { versionStatus = "工作文档关联失败，请重新发送。"; versionSource = nil }
          }
        }
        saveQueue()
      }
      editor.unhide()
      editor.activate(options: [.activateAllWindows])
      for _ in 0..<20 {
        if editor.isActive { break }
        try await Task.sleep(for: .milliseconds(100))
      }
      guard editor.isActive else { message = "未能切到 Affinity，点显示文档重试"; return }
      didSend()
      NSApp.hide(nil)
    } catch { message = "打开失败，点显示文档重试" }
  }

  func didSend(triggered: Bool = false) {
    if affinity {
      message = "已请求打开 " + (affinityFiles.count == 1 ? affinityFiles[0].lastPathComponent : "\(affinityFiles.count) 张照片")
      selected = []
      review = false
    } else {
      message = triggered ? "已请求导入，请查看当前素材箱" : "手动导入 · 工作区 → 脚本 → Unimich"
    }
  }

  var albumAction: String {
    if lightroom { return "导入相簿全部照片" }
    switch filter.Type {
    case "IMAGE": return "导入相簿全部照片"
    case "VIDEO": return "导入相簿全部视频"
    default: return "导入整个相簿"
    }
  }

  func importAlbum() {
    guard albumMode, !filter.Album.isEmpty, !affinity, !sending, !review, !showingSources else { return }
    struct Receipt: Decodable { let Count: Int; let Directory: String }
    struct Plan: Decodable { let Count, RawCount: Int; let Digest: String }
    var snapshot = ["Album": filter.Album, "Type": lightroom ? "IMAGE" : filter.Type]
    guard let album = albums.first(where: { $0.id == filter.Album }) else { return }
    let name = album.AlbumName + " · " + filter.Album.prefix(8)
    ResolveNotice.shared.close()
    searchTask?.cancel()
    loading = false
    sending = true
    message = ""
    folder = nil
    Task {
      defer { sending = false }
      do {
        checkingAlbum = true
        defer { checkingAlbum = false }
        let plan = try JSONDecoder().decode(Plan.self, from: await request("album-plan", JSONEncoder().encode(snapshot)))
        checkingAlbum = false
        let scope = snapshot["Type"] == "VIDEO" ? "段视频" : snapshot["Type"] == "IMAGE" ? "张照片" : "项素材"
        let formats = lightroom && preferRAW ? "优先 RAW，含 \(plan.RawCount) 张 RAW，同一配对只导入一次。" : ""
        guard confirm("从「\(album.AlbumName)」导入 \(plan.Count) \(scope)？",
          "目标为 \(editor)。\(formats)按相簿当前内容导入，忽略搜索和手选。已选列表将保留。", action:"导入 \(plan.Count) 项") else { return }
        snapshot["Digest"] = plan.Digest
        let session = lightroom ? try await lightroomSession() : nil
        let data = try await request("send-album", JSONEncoder().encode(snapshot))
        if let session {
          try await importLightroom(data, name: String(name), session: session)
          return
        }
        let batch = try JSONDecoder().decode(Receipt.self, from: data)
        folder = URL(fileURLWithPath: batch.Directory)
        let triggered = await ResolveMenu.invoke()
        Task { await loadAlbums() }
        message = triggered ? "已请求导入相簿 · \(batch.Count) 项" : "手动导入 · 工作区 → 脚本 → Unimich"
        ResolveNotice.shared.show(count: batch.Count, triggered: triggered)
      } catch { message = error.localizedDescription }
    }
  }

  func send(prepare: Bool = false) {
    guard !incompatible, !loading, !sending, !selected.isEmpty else { return }
    if outside > 0 && !confirm("已选中 \(summary)，其中 \(outside) 项在当前结果之外",
      "将全部\(prepare ? "准备拖放" : "交给 " + editor)。可取消后在下方移除多余素材。", action: "继续处理 \(selected.count) 项") { return }
    ResolveNotice.shared.close()
    sending = true
    message = ""
    failure = ""
    folder = nil
    Task {
      defer { sending = false }
      do {
        let session = lightroom && !prepare ? try await lightroomSession() : nil
        let data = try await request(
          (prepare || affinity) ? "prepare" : "send", JSONEncoder().encode(selected.map(\.id)))
        if let session {
          try await importLightroom(data, name: "选片", session: session)
          return
        }
        if affinity && !prepare {
          affinityFiles = try JSONDecoder().decode([String].self, from: data).map { URL(fileURLWithPath: $0) }
          folder = affinityFiles.first?.deletingLastPathComponent()
          await presentAffinity()
          return
        }
        if prepare {
          files = try JSONDecoder().decode([String].self, from: data).map {
            URL(fileURLWithPath: $0)
          }
          return
        }
        folder = URL(fileURLWithPath: String(decoding: data, as: UTF8.self))
        let triggered = await ResolveMenu.invoke()
        didSend(triggered: triggered)
        ResolveNotice.shared.show(count: selected.count, triggered: triggered)
      } catch { message = error.localizedDescription }
    }
  }
}

struct Tile: View {
  @ObservedObject var library: Library
  let asset: Asset
  let order: Int?
  let pair: Asset?
  @State private var over = false
  @State private var image: NSImage?
  @State private var failed = false
  @State private var retry = 0
  var body: some View {
    VStack(alignment: .leading, spacing: 6) {
      ZStack {
        Color.white.opacity(0.045)
        if let image {
          GeometryReader { geo in
            Image(nsImage: image).resizable().scaledToFill()
              .frame(width: geo.size.width, height: geo.size.height).clipped()
          }
        } else if failed {
          Label("无缩略图 · 仍可选择", systemImage: "photo").foregroundStyle(.mint)
        } else {
          ProgressView().controlSize(.small)
        }
      }
      .aspectRatio(1.48, contentMode: .fit)
      .overlay {
        if over && library.hovered == asset.id && asset.Type == "VIDEO" && asset.Supported && library.preview == nil && !library.sending {
          HoverMovie(url:library.base.appendingPathComponent(asset.playback))
        }
      }
      .overlay(alignment:.bottomLeading) {
        if over || !asset.Supported {
          VStack(alignment:.leading,spacing:2) {
            Text(asset.OriginalFileName).font(.callout.bold()).truncationMode(.middle)
            Text(asset.info).font(.caption)
          }.lineLimit(1).padding(7).frame(maxWidth:.infinity,alignment:.leading)
            .background(.black.opacity(0.72)).allowsHitTesting(false)
        }
      }
      .overlay(alignment: .topLeading) {
        if asset.Type == "VIDEO" || asset.IsFavorite || asset.raw || pair != nil {
          HStack(spacing: 5) {
            if asset.Type == "VIDEO" { Image(systemName: "video.fill") }
            if pair != nil { Text("RAW + JPG").font(.caption.bold()) }
            else if asset.raw { Text(asset.ext).font(.caption.bold()) }
            if asset.IsFavorite { Image(systemName: "heart.fill").foregroundStyle(.pink) }
          }.padding(6).background(.black.opacity(0.55), in: Capsule()).padding(8)
        }
      }
      .overlay(alignment: .topTrailing) {
        if let order {
          Label("\(order)", systemImage: "checkmark").padding(.horizontal, 6).font(.headline).foregroundStyle(.black)
            .frame(minWidth: 24, minHeight: 24).background(.mint, in: Capsule()).padding(8)
        }
      }
      .clipShape(RoundedRectangle(cornerRadius: 9))
      .overlay(
        RoundedRectangle(cornerRadius: 9).stroke(order == nil ? Color.clear : .mint, lineWidth: 3))
    }
    .opacity(asset.Supported ? 1 : 0.52)
    .contentShape(Rectangle())
    .onDisappear { if library.hovered == asset.id { library.hovered = nil } }
    .onHover { inside in
      over = inside
      if inside { library.hovered = asset.id }
      else if library.hovered == asset.id { library.hovered = nil }
    }
    .gesture(TapGesture(count:2).exclusively(before:TapGesture()).onEnded { tap in
      switch tap {
      case .first: library.openPreview(asset,list:library.review ? library.selected : library.results)
      case .second: library.toggle(asset)
      }
    })
    .contextMenu {
      if failed { Button("重试缩略图") { retry += 1 } }
      if asset.Supported {
        Button("预览") { library.openPreview(asset,list:library.review ? library.selected : library.results) }
        if let pair {
          Button("对比 RAW 与 JPEG") { library.openPreview(asset,list:[asset],reference:pair) }
          Button("选中这一对") { library.selectPair(asset,pair) }
        }
        Button("查看关联选片") { library.showSources(asset) }
      }
    }
    .accessibilityElement(children: .combine)
    .accessibilityLabel(asset.OriginalFileName)
    .accessibilityHint(pair == nil ? "双击预览" : "右键对比 RAW 与 JPEG")
    .accessibilityValue(order.map { "已选 · 第 \($0) 项" } ?? "未选")
    .accessibilityAddTraits(.isButton)
    .accessibilityAction { library.toggle(asset) }
    .task(id: retry) {
      guard image == nil else { return }
      failed = false
      for _ in 0..<2 {
        if Task.isCancelled { return }
        if let data = try? await library.request("thumb/" + asset.id),
          let picture = NSImage(data: data)
        {
          image = picture
          return
        }
      }
      failed = !Task.isCancelled
    }
  }
}

struct PickerWindow: View {
  @ObservedObject var library: Library
  @State private var albumQuery = ""
  @State private var expanded: String?
  @State private var expandedGroup: String?
  @State private var size = 192.0
  @State private var settings = false
  @State private var annualShown = false
  @State private var environmentShown = false
  var finding: Bool { !albumQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
  var sections: [AlbumSection] { library.directory.Sections.compactMap { $0.matching(albumQuery) } }
  var currentAlbum: Album? {
    sections.lazy.compactMap { $0.Albums.first { $0.id == library.filter.Album } }.first
  }
  @FocusState private var searching: Bool
  var title: String {
    if library.review { return "已选素材" }
    if library.showingSources { return "关联选片" }
    if library.albumMode && library.filter.Album.isEmpty {
      if finding { return "相簿搜索" }
      return sections.first { $0.id == expanded }?.Name ?? "相簿"
    }
    if library.showingSearch { return "搜索结果" }
    if library.filter.Favorite { return "我的收藏" }
    return library.albums.first(where: { $0.id == library.filter.Album })?.AlbumName ?? "照片时间线"
  }
  func source(_ name: String, icon: String, id: String = "", favorite: Bool = false) -> some View {
    let active =
      library.filter.Album == id && library.filter.Favorite == favorite && !library.review
    return Button {
      library.filter.Query = ""
      if !id.isEmpty {
        expanded = sections.first { $0.Albums.contains(where: { $0.id == id }) }?.id
        expandedGroup = library.albums.first { $0.id == id }?.CustomGroupName
      }
      library.filter.Album = id
      library.filter.Favorite = favorite
      library.search()
    } label: {
      Label(name, systemImage: icon).lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
        .padding(9).foregroundStyle(active ? Color.mint : .primary)
        .background(
          active ? Color.mint.opacity(0.14) : .clear, in: RoundedRectangle(cornerRadius: 8))
    }.buttonStyle(.plain).help(name)
  }
  func clearAlbum() {
    guard !library.filter.Album.isEmpty else { return }
    library.filter.Album = ""
    library.filter.Query = ""
    library.search()
  }

  func albumFolder(
    _ name: String, count: Int, open: Bool, nested: Bool = false, action: @escaping () -> Void
  ) -> some View {
    Button(action: action) {
      HStack(spacing: 7) {
        Image(systemName: open ? "chevron.down" : "chevron.right").font(.caption.bold()).frame(
          width: 11)
        Text(name).fontWeight(nested ? .regular : .medium).lineLimit(1)
        Spacer(minLength: 2)
        Text(String(count)).monospacedDigit().font(.caption).foregroundStyle(.secondary)
      }.padding(nested ? 7 : 9).contentShape(Rectangle())
        .background(
          open ? Color.white.opacity(0.07) : Color.clear, in: RoundedRectangle(cornerRadius: 7))
    }.buttonStyle(.plain).padding(.leading, nested ? 14 : 0)
      .accessibilityLabel(name + " · \(count) 本相簿")
      .accessibilityValue(open ? "已展开" : "已收起").help(name)
  }

  var albumList: some View {
    ScrollView {
      LazyVStack(alignment: .leading, spacing: 3) {
        ForEach(sections) { section in
          let open = finding || expanded == section.id
          if finding {
            Text(section.Name + " · \(section.Albums.count)").font(.headline).padding(7)
          } else {
            albumFolder(section.Name, count: section.Albums.count, open: open) {
              expanded = open ? nil : section.id
              expandedGroup = nil
              clearAlbum()
            }
          }
          if open {
            let groups = section.grouped
            let nested = !finding && section.Albums.count > 12 && groups.count > 1
            ForEach(groups, id: \.key) { group in
              if nested {
                let active = expandedGroup == group.key
                albumFolder(
                  group.key.isEmpty ? "未分组" : group.key, count: group.albums.count, open: active,
                  nested: true
                ) {
                  expandedGroup = active ? nil : group.key
                  clearAlbum()
                }
              } else if !group.key.isEmpty && group.key != section.Name {
                Text(group.key).font(.caption.bold()).foregroundStyle(.secondary)
                  .padding(.leading, 19).padding(.top, 6)
              }
              if !nested || expandedGroup == group.key {
                ForEach(group.albums) { album in
                  source(album.AlbumName, icon: "rectangle.stack", id: album.id)
                    .padding(.leading, nested ? 20 : 10)
                    .help(album.AlbumName + " · \(album.AssetCount) 项")
                }
              }
            }
          }
        }
      }
    }
  }

  var sidebar: some View {

    VStack(alignment: .leading, spacing: 5) {
      Label("Unimich", systemImage: "square.stack.3d.up.fill").font(.title2.bold()).foregroundStyle(
        .mint
      ).padding(9)
      Picker("浏览", selection: $library.albumMode) {
        Text("照片时间线").tag(false)
        Text("相簿").tag(true)
      }.labelsHidden().pickerStyle(.segmented)
        .onChange(of: library.albumMode) { _, albums in
          albumQuery = ""
          expanded = nil
          expandedGroup = nil
          library.filter = Filter()
          library.search()
          if albums { Task { await library.loadAlbums() } }
        }
      if library.albumMode {
        HStack {
          TextField("搜分区、分组或相簿", text: $albumQuery).textFieldStyle(.roundedBorder)
            .onChange(of:albumQuery) { _,_ in
              if currentAlbum == nil { clearAlbum() }
            }
          if !albumQuery.isEmpty {
            Button { albumQuery = "" } label: { Image(systemName:"xmark.circle.fill") }.buttonStyle(.plain)
          }
          Button { Task { await library.loadAlbums() } } label: {
            Image(systemName: "arrow.clockwise")
          }.help("刷新相簿")
        }.padding(.vertical, 6)
        if library.albumError { Text("无法读取相簿，请检查 album.read 权限后刷新").foregroundStyle(.orange) }
        if library.directory.Unavailable {
          Text("分区暂不可用，已归入默认分区。").font(.caption).foregroundStyle(.orange)
        }
        albumList
      } else {
        source("全部素材", icon: "photo.on.rectangle")
        source("我的收藏", icon: "heart", favorite: true)
        Spacer()
      }
      Divider()
      Button { settings.toggle() } label: {
        HStack {
          Label("连接与设置",systemImage:"gearshape")
          Spacer()
          if !library.affinity {
            Circle().fill(library.connection == "NAS 已连接" ? Color.green : .orange).frame(width:7,height:7).help(library.connection)
          }
        }.padding(9).contentShape(Rectangle())
      }.buttonStyle(.plain).popover(isPresented:$settings,arrowEdge:.trailing) {
        VStack(alignment:.leading,spacing:14) {
          Text(library.editor).font(.headline)
          Toggle("跟随前台",isOn:$library.automatic)
          Button { settings = false; environmentShown = true } label: { Label("剪辑环境…",systemImage:"waveform.path.ecg") }
      if !library.affinity {
        Button {
          Task { await library.checkConnection() }
        } label: {
          Label(library.connection.isEmpty ? "检查 NAS" : library.connection, systemImage: "externaldrive.connected.to.line.below")
            .font(.caption).foregroundStyle(library.connection == "NAS 已连接" ? Color.mint : .orange)
        }.buttonStyle(.plain).help("重新连接只读 NAS")
        if library.lightroom {
          Text("打开 Lightroom Classic，在文件 → 增效工具管理器确认 Unimich 已启用。").font(.caption)
        } else if !AXIsProcessTrusted() {
          Text("首次一键导入，请在辅助功能中允许 UnimichPicker，再返回这里。").font(.caption)
          Button("设置一键导入…") { ResolveMenu.requestAccess() }
        }
        if !library.lightroom && NSRunningApplication.runningApplications(withBundleIdentifier: ResolveMenu.bundleID).isEmpty {
          Text("请打开 Resolve 工程并选择素材箱").font(.caption).foregroundStyle(.secondary)
        }
      }
      if library.affinity || library.lightroom {
        Toggle("自动叠放新版本", isOn: $library.automaticVersions)
          .help(library.lightroom ? "通过 Lightroom 增效工具保存新版本，单张最大 32 MiB" : "保存工作副本或导出到同目录后，自动叠放至 Unimich 原图，单张最大 32 MiB")
      }
      if library.affinity && library.automaticVersions {
        Menu("Affinity 脚本") {
          ForEach(AffinityAction.allCases, id: \.rawValue) { action in
            Button("复制「" + action.title + "」") { library.copyScript(action) }
          }
        }.disabled(library.archive == nil)
        Button("从剪贴板保存新版本…") { library.pasteVersion() }
          .disabled(library.sending || library.selected.count != 1)
          .help("在 Affinity 中复制合并的画面，再勾选曾发送的原片。")
      }
      if (library.affinity || library.lightroom) && library.automaticVersions {
        Button(library.authorizing ? "等待钥匙串授权…" : "授权自动叠放…") {
          library.authorizeReturns()
        }.disabled(library.authorizing)
          .help("若出现系统提示，允许此应用读取 Unimich Desktop Publish 上传密钥")
      }
        }.padding(18).frame(width:300)
      }
      if !library.versionStatus.isEmpty {
        Text(library.versionStatus).font(.caption).lineLimit(4).help(library.versionStatus)
        if let source = library.versionSource, UUID(uuidString: source) != nil,
          let page = URL(string: library.origin + "/photo-edit-advice?assetId=" + source) {
          Link("查看原图版本", destination: page)
        }
        if !library.failedReturns.isEmpty {
          Button("重试叠放") { library.retryReturns() }
        }
      }
      Button { library.publishing = true } label: {
        Label("成片入库", systemImage: "square.and.arrow.up").padding(9)
      }.buttonStyle(.plain).disabled(library.archive == nil)
    }.padding(12).frame(width: 206).background(.white.opacity(0.035))
  }
  var controls: some View {
    HStack(spacing: 12) {
      HStack {
        Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
        TextField("搜索画面，例如雪山日落", text: $library.filter.Query)
          .textFieldStyle(.plain).focused($searching).onSubmit { library.search() }
        if !library.filter.Query.isEmpty {
          Button {
            library.filter.Query = ""
            library.search()
          } label: {
            Image(systemName: "xmark.circle.fill")
          }.buttonStyle(.plain)
        }
      }.padding(10).background(.white.opacity(0.075), in: RoundedRectangle(cornerRadius: 10))
      Button("搜索") { library.search() }.controlSize(.regular)
      if !library.affinity && !library.lightroom {
        Picker("类型", selection: $library.filter.Type) {
          Text("全部").tag("")
          Text("照片").tag("IMAGE")
          Text("视频").tag("VIDEO")
        }.labelsHidden().pickerStyle(.segmented).frame(width: 172)
          .onChange(of: library.filter.Type) { _, _ in library.search() }
      }
    }
    .background(Button("") { searching = true }.keyboardShortcut("f").hidden())
  }
  var grid: some View {
    let items = library.review ? library.selected : library.results
    let order = Dictionary(uniqueKeysWithValues: library.selected.enumerated().map { ($1.id, $0 + 1) })
    let pairs = BrowseGroup.pairs(items)
    let columns = library.review && items.count <= 2
      ? Array(repeating:GridItem(.flexible(),spacing:7),count:max(1,items.count))
      : [GridItem(.adaptive(minimum:size),spacing:7)]
    let groups = BrowseGroup.groups(items,dated: !library.albumMode && !library.review && !library.showingSearch && !library.showingSources)
    return ScrollView {
      LazyVGrid(columns:columns,spacing:7) {
        ForEach(groups) { group in
          Section {
            ForEach(group.items) { asset in
              Tile(library:library,asset:asset,order:order[asset.id],pair:pairs[asset.id])
                .onAppear {
                  if asset.id == items.last?.id && library.failure.isEmpty { library.search(more:true) }
                }
            }
          } header: {
            if !group.title.isEmpty {
              Text(group.title).font(.headline).frame(maxWidth:.infinity,alignment:.leading).padding(.vertical,6)
            }
          }
        }
      }.padding(3)
      if !library.review {
        if library.loading {
          ProgressView().padding()
        } else if !library.failure.isEmpty {
          Text(library.failure).foregroundStyle(.secondary)
          Button("重试") { library.search(more:library.next != nil) }
        } else if let next = library.next {
          Button("加载更多") { library.search(more:true) }.padding()
            .id(next)
        } else if items.isEmpty {
          ContentUnavailableView("没有匹配的素材", systemImage:"photo.stack")
        }
      }
    }.id(library.review ? "review" : library.filter.Album)
  }
  var toolbar: some View {
    HStack(spacing:14) {
      controls.disabled(library.review || library.target.isEmpty || (library.albumMode && currentAlbum == nil))
      if library.lightroom {
        Toggle("优先 RAW", isOn: $library.preferRAW)
          .toggleStyle(.checkbox).fixedSize()
          .help("发送时，JPG 主图优先使用同一叠放、同一拍摄时刻的唯一 RAW。没有匹配则保留原图。")
      }
      Divider().frame(height:20)
      Picker("发送目标",selection: Binding(get:{library.target},set:{library.choose($0)})) {
        Text("DaVinci Resolve").tag("resolve")
        Text("Affinity").tag("affinity")
        Text("Lightroom Classic").tag("lightroom")
      }.labelsHidden().frame(width:164)
    }
  }
  var heading: some View {
    HStack {
      if library.showingSources { Button("返回") { library.search() } }
      Text(title).font(.title2.bold()).lineLimit(1)
      if library.lightroom {
        Button { annualShown = true } label: { Label("年度审片", systemImage: "rectangle.split.2x1") }
      }
      if let album = currentAlbum, !library.review && !library.showingSources {
        Text("相簿共 \(album.AssetCount) 项").foregroundStyle(.secondary)
      }
      Spacer()
      if !library.review || library.selected.count > 2 {
        Image(systemName:"square.grid.3x3.fill").foregroundStyle(.secondary)
        Slider(value:$size,in:148...360).frame(width:110).accessibilityLabel("缩略图大小")
      }
    }
  }
  var body: some View {
    HStack(spacing:0) {
      sidebar.disabled(library.sending)
      Divider()
      VStack(spacing:12) {
        toolbar.disabled(library.sending)
        heading.disabled(library.sending)
        if library.albumMode && currentAlbum == nil && !library.review && !library.showingSources {
          Group {
          if library.loadingAlbums && sections.isEmpty {
            ProgressView("正在读取分区…").frame(maxWidth:.infinity,maxHeight:.infinity)
          } else if sections.isEmpty {
            ContentUnavailableView(library.albumError ? "暂时无法读取相簿" : finding ? "没有匹配的相簿" : "暂无相簿",systemImage:"rectangle.stack")
          } else if let empty = finding ? (sections.count == 1 ? sections.first : nil) : sections.first(where: { $0.id == expanded }),
                    empty.Albums.isEmpty {
            ContentUnavailableView("「\(empty.Name)」暂无普通相簿", systemImage: "folder",
              description: Text(empty.HasGroups == true
                ? "此分区已有分组。智能相簿请在网页查看，选片器只导入普通相簿。"
                : "在 Unimich 网页中将普通相簿移入该分区，然后刷新。"))
          } else if !finding && expanded == nil {
            ContentUnavailableView("选择分区",systemImage:"folder",
              description:Text("展开左侧分区，或直接搜索相簿。"))
          } else {
            ContentUnavailableView("选择一个相簿",systemImage:"rectangle.stack",
              description:Text("从左侧点选相簿，再浏览和导入素材。"))
          }
          }.frame(maxWidth:.infinity,maxHeight:.infinity)
        } else {
          grid
        }
        if !library.selected.isEmpty {
          Divider()
          Filmstrip(library:library)
        }
        Divider()
        footer
      }.padding(16)
    }.frame(minWidth:998,minHeight:560).tint(.mint)
      .sheet(isPresented:$annualShown) { AnnualReview(library:library) }
      .sheet(isPresented:$environmentShown) { EditingEnvironment() }
      .sheet(isPresented:$library.publishing) { PublishPane(library:library) }
      .sheet(item:$library.preview,onDismiss:{ library.previewItems=[]; library.comparison=nil; library.pagingPreview=false }) { PreviewPane(library:library,asset:$0) }
      .overlay(alignment:.top) {
        if !library.shortcutWarning.isEmpty { Text(library.shortcutWarning).background(.black) }
      }
      .preferredColorScheme(.dark).task { await library.start() }
  }
  var footer: some View {
    VStack(alignment:.leading,spacing:6) {
      HStack {
          if library.incompatible && !library.sending && library.message.isEmpty {
            Text("含视频，请取消视频或切回 Resolve").foregroundStyle(.orange)
          } else if library.sending {
            ProgressView().controlSize(.small)
            if library.checkingAlbum { Text("正在核对相簿数量…") }
            else if library.versionStatus.hasPrefix("正在叠放") {
              Text(library.versionStatus)
            } else if library.lightroom && !library.message.isEmpty {
              Text(library.message)
            } else {
              Text(library.affinity ? "正在下载并核对原片…" : "正在读取素材并核对 NAS 原片…")
            }
          } else if !library.message.isEmpty {
            Text(library.message).font(.callout).lineLimit(2).textSelection(.enabled)
            if library.affinity && !library.affinityFiles.isEmpty && library.folder != nil {
              Button("显示文档") {
                library.sending = true
                Task {
                  await library.presentAffinity()
                  library.sending = false
                }
              }
            }
            if let folder = library.folder {
              Button {
                NSWorkspace.shared.open(folder)
              } label: {
                Image(systemName: "folder")
              }.help("打开本批素材目录")
            }
          }
      }
      HStack(spacing:12) {
          if !library.affinity && currentAlbum != nil && !library.review && !library.showingSources {
            Button(library.albumAction + "…") { library.importAlbum() }
              .disabled(library.loading || library.sending || library.albumError)
              .help("核对相簿和数量后再导入，忽略搜索和手选")
          }
          Spacer()
          Button("预览") {
            let list = library.review ? library.selected : library.results
            if let item = list.first(where: {$0.id == library.hovered && $0.Supported}) ?? library.selected.last ?? list.first(where:{$0.Supported}) {
              library.openPreview(item,list:list.contains(where:{$0.id==item.id}) ? list : library.selected)
            }
          }.keyboardShortcut(.space,modifiers:[]).disabled(library.sending || (library.selected.isEmpty && library.results.isEmpty))
          if library.files.isEmpty && !library.lightroom {
            Button("准备拖放") { library.send(prepare: true) }.disabled(
              library.incompatible || library.selected.isEmpty || library.sending || library.loading
            )
          } else if !library.lightroom {
            Label("拖出 " + String(library.files.count) + " 项", systemImage: "hand.draw.fill")
              .foregroundStyle(.mint).padding(9).background(
                .mint.opacity(0.16), in: RoundedRectangle(cornerRadius: 8)
              ).overlay(DragHandle(urls: library.files)).disabled(library.sending)
            Button {
              NSWorkspace.shared.activateFileViewerSelecting(library.files)
            } label: {
              Image(systemName: "folder")
            }.help("在访达中显示")
          }
          Button(library.selected.isEmpty ? "发送所选" : "发送 \(library.selected.count) 项到 " + (library.lightroom ? "Lightroom" : library.affinity ? "Affinity" : "Resolve")) { library.send() }
            .buttonStyle(.borderedProminent).controlSize(.large).keyboardShortcut(.return,modifiers:.command)
            .disabled(library.incompatible || library.selected.isEmpty || library.sending || library.loading)
      }
    }
  }
}

final class Delegate: NSObject, NSApplicationDelegate, NSWindowDelegate {
  var status: NSStatusItem?
  var shortcuts: [NSMenuItem] = []
  var hotKey: EventHotKeyRef?
  var model: Library?
  var window: NSWindow?
  func applicationDidFinishLaunching(_ notification: Notification) {
    guard CommandLine.arguments.contains("--session"), let line = readLine(),
      let base = URL(string: line),
      base.scheme == "http", base.host == "127.0.0.1", base.port != nil
    else {
      let alert = NSAlert()
      alert.messageText = "请从 Unimich 选片启动器打开"
      alert.runModal()
      NSApp.terminate(nil)
      return
    }
    let parent = getppid()
    Timer.scheduledTimer(withTimeInterval: 2, repeats: true) { _ in
      if getppid() != parent || parent == 1 { exit(0) }
    }
    let library = Library(base: base)
    model = library
    installMenu()
    let window = NSWindow(
      contentRect: NSRect(x: 0, y: 0, width: 1180, height: 780),
      styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: false
    )
    self.window = window
    window.title = "Unimich · 素材中心"
    window.appearance = NSAppearance(named: .darkAqua)
    window.isReleasedWhenClosed = false
    window.delegate = self
    window.contentView = NSHostingView(rootView: PickerWindow(library: library))
    window.center()
    window.makeKeyAndOrderFront(nil)
    NSApp.activate(ignoringOtherApps: true)
  }
  func windowShouldClose(_ sender: NSWindow) -> Bool {
    sender.orderOut(nil)
    return false
  }
  func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
    model?.sending == true ? .terminateCancel : .terminateNow
  }
  func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }
}

#if !PICKER_CHECK
  @main struct PickerApp: App {
    @NSApplicationDelegateAdaptor(Delegate.self) var delegate
    var body: some Scene { Settings { EmptyView() } }
  }
#endif

struct EditingHealth: Decodable, Identifiable, Sendable {
  let Name, State, Detail: String
  var id: String { Name }
  static func read(repair: Bool) -> [EditingHealth] {
    let task = Process(), pipe = Pipe()
    task.executableURL = Bundle.main.bundleURL.deletingLastPathComponent().appendingPathComponent("editor-bridge")
    task.arguments = [repair ? "-repair-environment" : "-environment"]
    task.standardOutput = pipe
    task.standardError = FileHandle.nullDevice
    do {
      try task.run()
      let data = pipe.fileHandleForReading.readDataToEndOfFile()
      task.waitUntilExit()
      if task.terminationStatus == 0 {
        return try JSONDecoder().decode([EditingHealth].self, from: data)
      }
    } catch {}
    return [EditingHealth(Name:"诊断程序", State:"fail", Detail:"请重新安装配套的素材中心和桥接程序")]
  }
}

private struct EditingEnvironment: View {
  @Environment(\.dismiss) private var dismiss
  @State private var rows = [EditingHealth]()
  @State private var progress = ""
  @State private var details = false
  @State private var checked: Date?
  private var issues: Int { rows.filter { $0.State == "fail" }.count }
  private var unknown: Int { rows.filter { $0.State == "skip" }.count }
  private func refresh(_ repair: Bool) {
    guard progress.isEmpty else { return }
    progress = repair ? "正在重连共享并复检…" : "正在检查剪辑环境…"
    Task {
      rows = await Task.detached { EditingHealth.read(repair:repair) }.value
      progress = ""
      checked = Date()
    }
  }

  var body: some View {
    VStack(alignment:.leading,spacing:14) {
      HStack {
        Image(systemName:"waveform.path.ecg").font(.title).foregroundStyle(.mint)
        VStack(alignment:.leading,spacing:4) {
          Text("剪辑环境").font(.title2.bold())
          if !progress.isEmpty { Text(progress).foregroundStyle(.secondary) }
          else if let checked {
            Text("\(issues) 项异常  ·  \(unknown) 项未核验  ·  \(checked.formatted(date:.omitted,time:.standard))").foregroundStyle(.secondary)
          }
        }
        Spacer()
        if !progress.isEmpty { ProgressView().controlSize(.small) }
        Button("完成") { dismiss() }.keyboardShortcut(.cancelAction)
      }
      ScrollView {
        VStack(spacing:0) {
          ForEach(rows) { item in
            let ok = item.State == "ok", skip = item.State == "skip"
            HStack(spacing:12) {
              Image(systemName:ok ? "checkmark.circle.fill" : skip ? "minus.circle" : "exclamationmark.triangle.fill")
                .foregroundStyle(ok ? Color.mint : skip ? .secondary : .orange)
              VStack(alignment:.leading,spacing:3) {
                Text(item.Name).fontWeight(.medium)
                if details || !ok { Text(item.Detail).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal:false,vertical:true) }
              }
              Spacer()
              Text(ok ? "通过" : skip ? "未核验" : "异常").font(.callout)
                .foregroundStyle(ok ? Color.mint : skip ? .secondary : .orange)
            }.padding(.horizontal,14).padding(.vertical,10)
            if item.id != rows.last?.id { Divider() }
          }
        }.background(.quaternary,in:RoundedRectangle(cornerRadius:12))
      }.frame(height:350)
      Text("自动修复会重试挂载和已授权的恢复任务，保留工程、路径设置和现有连接。").font(.caption).foregroundStyle(.secondary)
      HStack {
        Button(details ? "收起诊断" : "查看诊断") { details.toggle() }
        Spacer()
        Button("重新检测") { refresh(false) }
        Button("自动修复") { refresh(true) }.buttonStyle(.borderedProminent)
      }.disabled(!progress.isEmpty)
    }.padding(22).frame(width:550).tint(.mint).onAppear { refresh(false) }
  }
}
