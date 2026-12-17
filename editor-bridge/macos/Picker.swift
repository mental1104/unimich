import AppKit
import Carbon
import SwiftUI

struct Asset: Decodable, Identifiable {
  let ID, OriginalFileName, `Type`, FileCreatedAt: String
  let Width, Height: Int
  let IsFavorite, Supported: Bool
  var id: String { self.ID }
}
struct Album: Decodable, Identifiable {
  let ID, AlbumName: String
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
  @Published var albumMode = false
  @Published var connection = ""
  @Published var albums: [Album] = []
  @Published var albumError = false
  @Published var filter = Filter()
  @Published var results: [Asset] = []
  @Published var selected: [Asset] = [] { didSet { files = [] } }
  @Published var files: [URL] = []
  @Published var preview: Asset?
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
    if path.hasPrefix("draft/") {
      if fromLightroom { request.setValue("lightroom", forHTTPHeaderField: "X-Unimich-Editor") }
      request.timeoutInterval = 200
      request.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
    }
    if path == "send-album" || path == "send" || path == "prepare" { request.timeoutInterval = 7200 }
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
    albumError = false
    do {
      albums = try JSONDecoder().decode([Album]?.self, from: await request("albums")) ?? []
    } catch { albumError = true }
  }

  func search(more: Bool = false) {
    guard !sending, !target.isEmpty else { return }
    searchTask?.cancel()
    if !more {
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
    message = ""
    searchTask = Task {
      do {
        let data = try await request("search", JSONEncoder().encode(input))
        let page = try JSONDecoder().decode(Page.self, from: data)
        guard !Task.isCancelled else { return }
        var seen = Set(results.map(\.id))
        results += (page.Items ?? []).filter { seen.insert($0.id).inserted }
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
    let snapshot = ["Album": filter.Album, "Type": lightroom ? "IMAGE" : filter.Type]
    let name = (albums.first { $0.id == filter.Album }?.AlbumName ?? "相簿") + " · " + filter.Album.prefix(8)
    ResolveNotice.shared.close()
    searchTask?.cancel()
    loading = false
    sending = true
    message = ""
    folder = nil
    Task {
      defer { sending = false }
      do {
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
      .overlay(alignment: .topLeading) {
        if asset.Type == "VIDEO" || asset.IsFavorite {
          HStack(spacing: 5) {
            if asset.Type == "VIDEO" { Image(systemName: "video.fill") }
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
      Text(asset.OriginalFileName).font(.system(size: 12, weight: .medium)).truncationMode(.middle)
        .lineLimit(1)
      Text(
        asset.Supported
          ? "\(asset.FileCreatedAt.prefix(10))   \(String(asset.Width)) × \(String(asset.Height))"
          : "暂不支持此格式"
      )
      .font(.caption).foregroundStyle(.secondary).lineLimit(1)
    }
    .opacity(asset.Supported ? 1 : 0.52)
    .contentShape(Rectangle())
    .onTapGesture { library.toggle(asset) }
    .contextMenu {
      if failed { Button("重试缩略图") { retry += 1 } }
      if asset.Supported {
        Button("预览") { library.preview = asset }
        Button("查看关联选片") { library.showSources(asset) }
      }
    }
    .accessibilityElement(children: .combine)
    .accessibilityLabel(asset.OriginalFileName)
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
  @State private var size = 202.0
  @FocusState private var searching: Bool
  var title: String {
    if library.review { return "已选素材" }
    if library.showingSources { return "关联选片" }
    if library.albumMode && library.filter.Album.isEmpty { return "相簿" }
    if library.showingSearch { return "搜索结果" }
    if library.filter.Favorite { return "我的收藏" }
    return library.albums.first(where: { $0.id == library.filter.Album })?.AlbumName ?? "照片时间线"
  }
  func source(_ name: String, icon: String, id: String = "", favorite: Bool = false) -> some View {
    let active =
      library.filter.Album == id && library.filter.Favorite == favorite && !library.review
    return Button {
      library.filter.Query = ""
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
          library.filter = Filter()
          library.search()
          if albums { Task { await library.loadAlbums() } }
        }
      if library.albumMode {
        HStack {
          TextField("筛选相簿", text: $albumQuery).textFieldStyle(.roundedBorder)
          Button { Task { await library.loadAlbums() } } label: {
            Image(systemName: "arrow.clockwise")
          }.help("刷新相簿")
        }.padding(.vertical, 6)
        if library.albumError { Text("无法读取相簿，请检查 album.read 权限后刷新").foregroundStyle(.orange) }
        ScrollView {
          LazyVStack(spacing: 2) {
            ForEach(library.albums.filter {
              albumQuery.isEmpty || $0.AlbumName.localizedCaseInsensitiveContains(albumQuery)
            }) { album in
              source(album.AlbumName, icon: "rectangle.stack", id: album.id)
                .help(album.AlbumName + " · " + String(album.AssetCount) + " 项")
            }
          }
        }
      } else {
        source("全部素材", icon: "photo.on.rectangle")
        source("我的收藏", icon: "heart", favorite: true)
        Spacer()
      }
      Divider()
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
      if !library.versionStatus.isEmpty {
        Text(library.versionStatus).font(.caption).lineLimit(4).help(library.versionStatus)
        if let source = library.versionSource, UUID(uuidString: source) != nil,
          let page = URL(string: library.origin + "/photo-edit-advice?assetId=" + source) {
          Link("查看原图版本", destination: page)
        }
        if !library.failedReturns.isEmpty {
          Button("重试叠放") { library.failedReturns.removeAll() }
        }
      }
      Button { library.publishing = true } label: {
        Label("成片入库", systemImage: "square.and.arrow.up").padding(9).foregroundStyle(.mint)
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
      Button("搜索") { library.search() }.controlSize(.large)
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
    let order = Dictionary(
      uniqueKeysWithValues: library.selected.enumerated().map { ($1.id, $0 + 1) })
    return ScrollView {
      LazyVGrid(columns: [GridItem(.adaptive(minimum: size), spacing: 14)], spacing: 18) {
        ForEach(items) { asset in
          Tile(library: library, asset: asset, order: order[asset.id])
        }
      }.padding(4)
      if !library.review {
        if library.loading {
          ProgressView("正在读取图库…").padding(30)
        } else if !library.failure.isEmpty {
          Text(library.failure).foregroundStyle(.secondary)
          Button("重试") { Task { await library.start() } }
        } else if items.isEmpty {
          ContentUnavailableView("没有匹配的素材", systemImage: "photo.stack")
        } else if library.next != nil {
          Button("加载更多") { library.search(more: true) }.padding()
        }
      }
    }.id(library.review ? "review" : library.filter.Album)
  }
  var body: some View {
    HStack(spacing: 0) {
      sidebar.disabled(library.sending)
      Divider()
      VStack(spacing: 14) {
        controls.disabled(library.sending || library.target.isEmpty || (library.albumMode && library.filter.Album.isEmpty))
        HStack {
          if library.showingSources { Button("返回") { library.search() } }
          Text(title).font(.title2.bold()).lineLimit(1)
          Picker("发送目标", selection: Binding(get: { library.target }, set: { library.choose($0) })) {
            Text("Resolve").tag("resolve")
            Text("Affinity").tag("affinity")
            Text("Lightroom").tag("lightroom")
          }.labelsHidden().pickerStyle(.segmented).frame(width: 264).disabled(library.sending)
          Toggle("跟随前台", isOn: $library.automatic).help("通过快捷键呼出时识别当前编辑器")
          Spacer()

          Image(systemName: "square.grid.3x3.fill").foregroundStyle(.secondary)
          Slider(value: $size, in: 148...360).frame(width: 108).accessibilityLabel("缩略图大小")
          Button(library.review ? "返回图库" : "查看已选 · \(library.selected.count)") {
            library.review.toggle()
          }
          .disabled(library.selected.isEmpty || library.sending)
        }
        if library.albumMode && library.filter.Album.isEmpty && !library.review && !library.showingSources {
          ContentUnavailableView("从左侧选择相簿", systemImage: "rectangle.stack",
            description: Text("选择相簿后，可以逐项选片，也可以向 Resolve 导入整簿或向 Lightroom 导入相簿照片。"))
        } else {
          if library.albumMode && !library.review && !library.showingSources && !library.affinity,
            let album = library.albums.first(where: { $0.id == library.filter.Album }) {
            HStack {
              Label(album.AlbumName + " · " + String(album.AssetCount) + " 项", systemImage: "rectangle.stack")
                .lineLimit(1).font(.headline)
              Spacer()
              Text(library.lightroom ? "当前全部照片，忽略搜索和手选" : "按最新内容导入当前素材箱，忽略搜索和手选").font(.caption).foregroundStyle(.secondary)
              Button(library.albumAction) { library.importAlbum() }
                .buttonStyle(.borderedProminent).disabled(library.sending)
            }.padding(10).background(.mint.opacity(0.09), in: RoundedRectangle(cornerRadius: 9))
          }
          grid
        }
        Divider()
        HStack {
          Button("清空") {
            library.selected = []
            library.message = ""
            library.review = false
          }
          .disabled(library.selected.isEmpty || library.sending)
          if library.incompatible {
            Text("含视频，请取消视频或切回 Resolve").foregroundStyle(.orange)
          } else if library.sending {
            ProgressView().controlSize(.small)
            if library.versionStatus.hasPrefix("正在叠放") {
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
          } else {
            Text(library.affinity ? "已选 \(library.selected.count) 项" : "已选 \(library.selected.count) 项 · NAS 直连").foregroundStyle(.secondary)
          }
          Spacer()
          Button("预览") { library.preview = library.selected.last }.keyboardShortcut(
            .space, modifiers: []
          ).disabled(library.selected.isEmpty)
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
          Button(library.lightroom ? "导入 Lightroom" : library.affinity ? "发送到 Affinity" : (AXIsProcessTrusted() ? "导入 Resolve 当前素材箱" : "准备并切到 Resolve")) { library.send() }
            .buttonStyle(.borderedProminent).controlSize(.large).keyboardShortcut(
              .return, modifiers: .command
            )
            .disabled(
              library.incompatible || library.selected.isEmpty || library.sending || library.loading
            )
        }
      }.padding(20)
    }.frame(minWidth: 998, minHeight: 560).tint(.mint)
      .sheet(isPresented: $library.publishing) { PublishPane(library: library) }
      .sheet(item: $library.preview) { PreviewPane(library: library, asset: $0) }
      .overlay(alignment: .top) {
        if !library.shortcutWarning.isEmpty { Text(library.shortcutWarning).background(.black) }
      }
      .preferredColorScheme(.dark).task { await library.start() }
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
