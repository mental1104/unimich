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
  let library: Library
  let asset: Asset
  @State private var image: NSImage?
  @State private var player: AVPlayer?
  @State private var zoom = 1.0
  @State private var failed = false
  @State private var retry = 0
  @Environment(\.dismiss) private var dismiss
  var body: some View {
    VStack {
      HStack {
        Text(asset.OriginalFileName).font(.headline)
        Spacer()
        if image != nil {
          Slider(value: $zoom, in: 1...4).frame(width: 140).accessibilityLabel("放大预览")
        }
        Button("关闭预览") { dismiss() }.keyboardShortcut(.cancelAction)
        Button("") { dismiss() }.keyboardShortcut(.space, modifiers: []).hidden().frame(width: 0)
      }
      ZStack {
        Color.black
        if failed {
          Button("预览不可用，点此重试") { retry += 1 }
        } else if let player {
          PlaybackView(player: player)
        } else if let image {
          GeometryReader { geo in
            ScrollView([.horizontal, .vertical]) {
              Image(nsImage: image).resizable().scaledToFit()
                .frame(width: geo.size.width * zoom, height: geo.size.height * zoom)
            }
          }
        } else {
          ProgressView()
        }
      }
    }.padding().frame(
      width: min(960, (NSScreen.main?.visibleFrame.width ?? 1000) - 60),
      height: min(640, (NSScreen.main?.visibleFrame.height ?? 760) - 110)
    )
    .task(id: retry) {
      failed = false
      let path = "preview/" + asset.id
      if asset.Type == "VIDEO" {
        let ext = asset.OriginalFileName.lowercased().hasSuffix(".mov") ? ".mov" : ".mp4"
        let p = AVPlayer(url: library.base.appendingPathComponent(path + ext))
        player = p
        p.isMuted = true
        p.play()
        while !Task.isCancelled {
          if p.currentItem?.status == .failed {
            p.pause()
            player = nil
            failed = true
            break
          }
          try? await Task.sleep(for: .milliseconds(400))
        }
      } else if let data = try? await library.request(path), let picture = NSImage(data: data) {
        image = picture
      } else {
        failed = true
      }
    }.onDisappear {
      player?.pause()
      player = nil
    }
  }
}

struct PlaybackView: NSViewRepresentable {
  let player: AVPlayer
  func makeNSView(context: Context) -> AVPlayerView {
    let view = AVPlayerView()
    view.controlsStyle = .floating
    return view
  }
  func updateNSView(_ view: AVPlayerView, context: Context) {
    view.player = player
  }
}
