import AVKit
import AppKit
import Carbon
import SwiftUI

@MainActor extension Delegate {
  func installMenu() {
    let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    status = item
    item.button?.image = NSImage(
      systemSymbolName: "square.stack.3d.up.fill", accessibilityDescription: "Unimich 素材中心")
    let menu = NSMenu()
    item.menu = menu
    func add(_ title: String, _ action: Selector, _ key: String = "") -> NSMenuItem {
      let entry = menu.addItem(withTitle: title, action: action, keyEquivalent: key)
      entry.target = self
      return entry
    }
    _ = add("显示素材中心", #selector(showHub))
    menu.addItem(.separator())
    for (i, title) in ["⌥ 空格", "⌃⌥ 空格", "关闭快捷键"].enumerated() {
      let choice = add(title, #selector(setShortcut(_:)))
      choice.tag = i
      shortcuts.append(choice)
    }
    menu.addItem(.separator())
    _ = add("退出素材中心", #selector(quitHub), "q")
    var spec = EventTypeSpec(
      eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
    InstallEventHandler(
      GetApplicationEventTarget(),
      { _, _, _ in
        DispatchQueue.main.async {
          NotificationCenter.default.post(name: Notification.Name("hubShortcut"), object: nil)
        }
        return noErr
      }, 1, &spec, nil, nil)
    let index = UserDefaults.standard.integer(forKey: "hubShortcut")
    setShortcut(shortcuts[shortcuts.indices.contains(index) ? index : 0])
    NotificationCenter.default.addObserver(
      self, selector: #selector(showHub), name: Notification.Name("hubShortcut"), object: nil)
    NotificationCenter.default.addObserver(
      self, selector: #selector(showAffinity), name: Notification.Name("affinityPicker"), object: nil)
    NotificationCenter.default.addObserver(
      self, selector: #selector(reopenHub(_:)), name: Notification.Name("lightroomPicker"), object: nil)
    DistributedNotificationCenter.default().addObserver(
      self, selector: #selector(reopenHub(_:)), name: Notification.Name("local.unimich.show"),
      object: nil)
  }
  @objc func setShortcut(_ sender: NSMenuItem) {
    if let hotKey { UnregisterEventHotKey(hotKey) }
    hotKey = nil
    for item in shortcuts { item.state = .off }
    sender.state = .on
    UserDefaults.standard.set(sender.tag, forKey: "hubShortcut")
    model?.shortcutWarning = ""
    guard sender.tag != 2 else { return }
    let flags = sender.tag == 0 ? optionKey : optionKey | controlKey
    if RegisterEventHotKey(
      UInt32(kVK_Space), UInt32(flags), EventHotKeyID(signature: 0x554e_494d, id: 1),
      GetApplicationEventTarget(), 0, &hotKey) != noErr
    {
      sender.state = .off
      model?.shortcutWarning = "快捷键被占用，请从菜单栏切换"
    } else {
      model?.shortcutWarning = ""
    }
  }
  @objc func showAffinity() {
    model?.choose("affinity")
    present()
  }
  @objc func quitHub() { NSApp.terminate(nil) }
  @objc func reopenHub(_ note: Notification) {
    if let target = note.object as? String, ["resolve", "affinity", "lightroom"].contains(target) {
      model?.choose(target)
      present()
    } else {
      showHub()
    }
  }
  @objc func showHub() {
    if model?.automatic == true, let name = NSWorkspace.shared.frontmostApplication?.localizedName {
      if name.contains("Lightroom") { model?.choose("lightroom") }
      if name.hasPrefix("Affinity") { model?.choose("affinity") }
      if name.contains("DaVinci Resolve") { model?.choose("resolve") }
    }
    present()
  }
  func present() {
    if let model, !model.sending {
      Task {
        if model.albumMode { await model.loadAlbums() }
        await model.checkConnection()
      }
    }
    NSApp.unhide(nil)
    window?.deminiaturize(nil)
    window?.makeKeyAndOrderFront(nil)
    NSApp.activate(ignoringOtherApps: true)
  }
  func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool
  {
    showHub()
    return true
  }
}

struct DragHandle: NSViewRepresentable {
  let urls: [URL]
  final class Source: NSView, NSDraggingSource {
    var files: [URL] = []
    override func resetCursorRects() { addCursorRect(bounds, cursor: .openHand) }
    override func mouseDown(with event: NSEvent) {}
    override func mouseDragged(with event: NSEvent) {
      guard !files.isEmpty else { return }
      let items = files.map { url in
        let item = NSDraggingItem(pasteboardWriter: url as NSURL)
        item.setDraggingFrame(
          NSRect(
            origin: convert(event.locationInWindow, from: nil), size: NSSize(width: 36, height: 36)),
          contents: NSWorkspace.shared.icon(forFile: url.path))
        return item
      }
      beginDraggingSession(with: items, event: event, source: self)
        .animatesToStartingPositionsOnCancelOrFail = true
    }
    func draggingSession(
      _ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext
    ) -> NSDragOperation { .copy }
  }
  func makeNSView(context: Context) -> Source { Source() }
  func updateNSView(_ view: Source, context: Context) { view.files = urls }
}

struct PreviewPane: View {
  @ObservedObject var library: Library
  let asset: Asset
  @State private var index = 0
  @State private var zoom = 1.0
  @Environment(\.dismiss) private var dismiss
  var items: [Asset] { library.previewItems }
  var current: Asset { items.indices.contains(index) ? items[index] : asset }
  var selected: Bool { library.selected.contains { $0.id == current.id } }
  func move(_ delta: Int) {
    guard items.indices.contains(index+delta) else { return }
    index += delta
    if current.Type == "VIDEO" { zoom = 1 }
  }
  func change(_ state: Bool) {
    if selected != state { library.toggle(current) }
  }
  var body: some View {
    VStack(spacing:12) {
      HStack {
        if let left = library.comparison {
          Label(left.OriginalFileName, systemImage:"pin").lineLimit(1).truncationMode(.middle)
          Divider().frame(height:16)
        }
        Text(current.OriginalFileName).font(.headline).lineLimit(1).truncationMode(.middle)
        Spacer()
        if current.Type == "IMAGE" {
          Button("\(Int(zoom*100))%") { zoom = 1 }.buttonStyle(.plain)
          Slider(value:$zoom,in:1...4).frame(width:120).accessibilityLabel("放大预览")
        }
        Button("关闭预览") { dismiss() }.keyboardShortcut(.cancelAction)
      }
      HStack(spacing:4) {
        if let left = library.comparison {
          PreviewMedia(library:library,asset:left,zoom:zoom)
            .overlay(alignment:.topLeading) {
              Button(library.selected.contains{$0.id==left.id} ? "取消左图" : "选中左图") { library.toggle(left) }.padding()
            }
        }
        PreviewMedia(library:library,asset:current,zoom:zoom).id(current.id)
      }
      HStack {
        Button { move(-1) } label: { Image(systemName:"chevron.left") }.disabled(index==0).accessibilityLabel("上一张")
        Text(library.comparison == nil ? "\(index+1) / \(items.count)" : "右图 \(index+1) / \(items.count)").monospacedDigit()
        Button { move(1) } label: { Image(systemName:"chevron.right") }.disabled(index+1>=items.count).accessibilityLabel("下一张")
        Text(current.info).foregroundStyle(.secondary)
        Spacer()
        Text(library.selected.count >= 500 ? "已达 500 项上限" : items.count > 1 ? "← → 切换   P 选中   X 取消" : "P 选中   X 取消").foregroundStyle(.secondary)
        Button(selected ? "取消选中" : "选中") { change(!selected) }.buttonStyle(.borderedProminent).disabled(library.sending)
      }
    }.padding().frame(width:min(library.comparison == nil ? 1000 : 1320,(NSScreen.main?.visibleFrame.width ?? 1060)-60),
                      height:min(760,(NSScreen.main?.visibleFrame.height ?? 800)-110))
      .onChange(of:index,initial:true) { _,i in
        if library.pagingPreview && i >= items.count-3 { library.search(more:true) }
      }
      .onAppear { index = items.firstIndex { $0.id == asset.id } ?? 0 }
      .background(PreviewInput { event in
        if event.type == .scrollWheel {
          guard current.Type == "IMAGE" else { return false }
          let factor = event.hasPreciseScrollingDeltas ? 0.01 : 0.15
          zoom = min(4,max(1,zoom+event.scrollingDeltaY*factor))
          return true
        }
        guard event.modifierFlags.intersection([.command,.option,.control]).isEmpty else {return false}
        switch event.keyCode {
        case 123: move(-1)
        case 124: move(1)
        case 49,53: dismiss()
        default:
          switch event.charactersIgnoringModifiers?.lowercased() {
          case "p": change(true)
          case "x": change(false)
          default: return false
          }
        }
        return true
      })
  }
}

// 仅在预览窗口为当前窗口时处理快捷键，避免截获搜索输入和其他应用事件。
private struct PreviewInput: NSViewRepresentable {
  let handle: (NSEvent)->Bool
  init(_ handle: @escaping (NSEvent)->Bool) { self.handle = handle }
  final class Monitor: NSView {
    var handle: ((NSEvent)->Bool)?
    var token: Any?
    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      if let token { NSEvent.removeMonitor(token); self.token=nil }
      guard window != nil else {return}
      token = NSEvent.addLocalMonitorForEvents(matching:[.keyDown,.scrollWheel]) { [weak self] event in
        guard let self, let window = self.window, window.isKeyWindow, event.window === window else {return event}
        return self.handle?(event) == true ? nil : event
      }
    }
  }
  func makeNSView(context:Context)->Monitor { Monitor() }
  func updateNSView(_ view:Monitor,context:Context) { view.handle = handle }
  static func dismantleNSView(_ view:Monitor,coordinator:()) {
    if let token = view.token { NSEvent.removeMonitor(token); view.token=nil }
    view.handle=nil
  }
}

private struct PreviewMedia: View {
  let library: Library
  let asset: Asset
  let zoom: Double
  @State private var image: NSImage?
  @State private var player: AVPlayer?
  @State private var failed = false
  @State private var retry = 0
  @State private var offset = CGSize.zero
  @GestureState private var drag = CGSize.zero
  func bounded(_ size: CGSize, _ frame: CGSize) -> CGSize {
    let x = frame.width*(zoom-1)/2, y = frame.height*(zoom-1)/2
    return CGSize(width:max(-x,min(x,size.width)),height:max(-y,min(y,size.height)))
  }
  var body: some View {
    Color.black.overlay {
      if failed {
        Button("预览不可用，点此重试") { retry += 1 }
      } else if let player {
        PlaybackView(player:player)
      } else if let image {
        GeometryReader { geo in
          Image(nsImage:image).resizable().scaledToFit()
            .frame(width:geo.size.width,height:geo.size.height)
            .scaleEffect(zoom)
            .offset(bounded(CGSize(width:offset.width+drag.width,height:offset.height+drag.height),geo.size))
            .gesture(DragGesture().updating($drag) { value,state,_ in state = value.translation }
              .onEnded { value in
                offset = bounded(CGSize(width:offset.width+value.translation.width,height:offset.height+value.translation.height),geo.size)
              })
        }.clipped().onChange(of:zoom) { _,z in if z==1 { offset = .zero } }
      } else { ProgressView() }
    }.task(id:retry) {
      failed = false
      if asset.Type == "VIDEO" {
        let p = AVPlayer(url:library.base.appendingPathComponent(asset.playback))
        player = p
        p.isMuted = true
        p.play()
        defer { p.pause(); p.replaceCurrentItem(with:nil) }
        while !Task.isCancelled {
          if p.currentItem?.status == .failed { player=nil;failed=true;return }
          try? await Task.sleep(for:.milliseconds(400))
        }
      } else if let data = try? await library.request("preview/"+asset.id),let picture = NSImage(data:data) {
        image = picture
      } else { failed=true }
    }
  }
}

struct PlaybackView: NSViewRepresentable {
  let player: AVPlayer
  var compact = false
  func makeNSView(context: Context) -> AVPlayerView {
    let view = AVPlayerView()
    view.controlsStyle = compact ? .none : .floating
    view.videoGravity = compact ? .resizeAspectFill : .resizeAspect
    return view
  }
  func updateNSView(_ view: AVPlayerView, context: Context) { view.player = player }
}
