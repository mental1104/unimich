import AVKit
import SwiftUI

extension Asset {
  var ext: String { (OriginalFileName as NSString).pathExtension.uppercased() }
  static let rawFormats: Set<String> = ["DNG", "NEF", "ARW", "CR2", "CR3", "RAF", "RW2"]
  var raw: Bool { Self.rawFormats.contains(ext) }
  var day: String {
    if let local = LocalDateTime, local.count >= 10 { return String(local.prefix(10)) }
    return FileCreatedAt.isEmpty ? "日期未知" : String(FileCreatedAt.prefix(10))
  }
  var playback: String { "preview/" + id + (ext == "MOV" ? ".mov" : ".mp4") }
  var info: String { Supported ? "\(ext)   \(Width) × \(Height)   \(day)" : "暂不支持此格式" }
}

struct BrowseGroup: Identifiable {
  let id: String
  let title: String
  var items: [Asset]
  static func groups(_ items: [Asset], dated: Bool) -> [BrowseGroup] {
    if !dated { return [BrowseGroup(id: "all", title: "", items: items)] }
    var groups = [BrowseGroup]()
    for item in items {
      if groups.last?.title != item.day {
        groups.append(BrowseGroup(id: item.id, title: item.day, items: []))
      }
      groups[groups.count - 1].items.append(item)
    }
    return groups
  }

  // 仅提示当前结果中唯一匹配的候选，始终保留两个 UUID。
  static func pairs(_ items: [Asset]) -> [String: Asset] {
    let candidates = items.filter {
      $0.Supported && $0.Type == "IMAGE" && ($0.raw || ["JPG", "JPEG"].contains($0.ext))
        && $0.FileCreatedAt.count >= 19
    }
    let groups = Dictionary(grouping: candidates) { a in
      (a.OriginalFileName as NSString).deletingPathExtension.lowercased() + "|"
        + a.FileCreatedAt.prefix(19)
    }
    var result = [String: Asset]()
    for pair in groups.values where pair.count == 2 && pair[0].raw != pair[1].raw {
      result[pair[0].id] = pair[1]
      result[pair[1].id] = pair[0]
    }
    return result
  }
}

@MainActor extension Library {
  var outside: Int {
    let ids = Set(results.map(\.id))
    return selected.filter { !ids.contains($0.id) }.count
  }
  var summary: String {
    let videos = selected.filter { $0.Type == "VIDEO" }.count
    let photos = selected.count - videos
    return [photos > 0 ? "\(photos) 张照片" : "", videos > 0 ? "\(videos) 段视频" : ""].filter {
      !$0.isEmpty
    }.joined(separator: " · ")
  }
  var comparable: [Asset] { selected.filter { $0.Type == "IMAGE" } }
  func openPreview(_ asset: Asset, list: [Asset], reference: Asset? = nil) {
    guard asset.Supported else { return }
    pagingPreview =
      reference == nil && !review && !showingSources && list.map(\.id) == results.map(\.id)
    previewItems = list.filter {
      $0.Supported && (reference == nil || ($0.id != reference?.id && $0.Type == "IMAGE"))
    }
    if !previewItems.contains(where: { $0.id == asset.id }) { previewItems = [asset] }
    comparison = reference
    preview = asset
  }
  func confirm(_ title: String, _ detail: String, action: String) -> Bool {
    let alert = NSAlert()
    alert.messageText = title
    alert.informativeText = detail
    alert.addButton(withTitle: action)
    alert.addButton(withTitle: "取消").keyEquivalent = "\u{1b}"
    return alert.runModal() == .alertFirstButtonReturn
  }
}

struct HoverMovie: View {
  let url: URL
  @State private var player: AVPlayer?
  var body: some View {
    Group {
      if let player { PlaybackView(player: player, compact: true) } else { Color.clear }
    }.allowsHitTesting(false).task(id: url) {
      do { try await Task.sleep(for: .milliseconds(400)) } catch { return }
      guard !Task.isCancelled else { return }
      let movie = AVPlayer(url: url)
      movie.isMuted = true
      movie.currentItem?.preferredForwardBufferDuration = 2
      defer {
        movie.pause()
        movie.replaceCurrentItem(with: nil)
        player = nil
      }
      movie.play()
      for _ in 0..<80 {
        if Task.isCancelled || movie.currentItem?.status == .failed { return }
        if movie.timeControlStatus == .playing && player == nil { player = movie }
        try? await Task.sleep(for: .milliseconds(100))
      }
    }
  }
}

struct StripItem: View {
  @ObservedObject var library: Library
  let asset: Asset
  let index: Int
  @State private var image: NSImage?
  var body: some View {
    ZStack(alignment: .topTrailing) {
      Button {
        library.openPreview(asset, list: library.selected)
      } label: {
        ZStack(alignment: .bottomLeading) {
          Color.black.opacity(0.45)
          if let image {
            Image(nsImage: image).resizable().scaledToFill().frame(width: 76, height: 54).clipped()
          }
          HStack(spacing: 3) {
            if asset.Type == "VIDEO" { Image(systemName: "video.fill") }
            Text("\(index)")
          }.font(.caption.bold()).padding(3).background(.black.opacity(0.78))
        }.frame(width: 76, height: 54).clipShape(RoundedRectangle(cornerRadius: 5))
      }.help(asset.OriginalFileName).accessibilityLabel("预览 " + asset.OriginalFileName)
      Button {
        library.toggle(asset)
      } label: {
        Image(systemName: "xmark.circle.fill").symbolRenderingMode(.palette).foregroundStyle(
          .white, .black.opacity(0.75)
        ).font(.system(size: 16)).padding(2)
      }.accessibilityLabel("移除 " + asset.OriginalFileName)
    }.buttonStyle(.plain).task(id: asset.id) {
      if let data = try? await library.request("thumb/" + asset.id) { image = NSImage(data: data) }
    }
  }
}

struct Filmstrip: View {
  @ObservedObject var library: Library
  var body: some View {
    HStack(spacing: 14) {
      VStack(alignment: .leading, spacing: 4) {
        Button(library.review ? "返回图库" : "查看已选 · \(library.selected.count)") {
          library.review.toggle()
        }
        .buttonStyle(.plain).font(.headline)
        Text(library.summary).font(.caption).foregroundStyle(.secondary)
        if library.outside > 0 {
          Text("当前结果外 \(library.outside) 项").font(.caption).foregroundStyle(.orange)
        }
      }
      ScrollViewReader { proxy in
        ScrollView(.horizontal, showsIndicators: false) {
          LazyHStack(spacing: 7) {
            ForEach(Array(library.selected.enumerated()), id: \.element.id) { index, asset in
              StripItem(library: library, asset: asset, index: index + 1).id(asset.id)
            }
          }
        }.onChange(of: library.selected.count) { old, new in
          if new > old, let id = library.selected.last?.id { proxy.scrollTo(id, anchor: .trailing) }
        }
      }
      if library.comparable.count >= 2 {
        Button("对比") {
          let photos = library.comparable
          library.openPreview(photos[1], list: photos, reference: photos[0])
        }.help("固定首张照片，依次对比其余照片")
      }
      Button("清空") {
        library.selected = []
        library.review = false
        library.message = ""
      }.buttonStyle(.plain).foregroundStyle(.secondary)
    }.frame(height: 58).disabled(library.sending)
  }
}

@MainActor extension Library {
  func selectPair(_ first: Asset, _ second: Asset) {
    guard !sending else { return }
    let additions = [first, second].filter { a in !selected.contains { $0.id == a.id } }
    guard selected.count + additions.count <= 500 else {
      message = "剩余位置不足以选中这一对"
      return
    }
    for item in additions { toggle(item) }
  }
}

struct AlbumDirectory: Decodable {
  let Sections: [AlbumSection]
  let Unavailable: Bool
}

struct AlbumSection: Decodable, Identifiable {
  let ID, Name: String
  let Albums: [Album]
  var HasGroups: Bool? = nil
  var id: String { self.ID }

  func matching(_ query: String) -> AlbumSection? {
    let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
    if term.isEmpty || Name.localizedCaseInsensitiveContains(term) { return self }
    let matches = Albums.filter {
      $0.AlbumName.localizedCaseInsensitiveContains(term)
        || $0.CustomGroupName.localizedCaseInsensitiveContains(term)
    }
    return matches.isEmpty ? nil : AlbumSection(ID: self.ID, Name: Name, Albums: matches)
  }

  var grouped: [(key: String, albums: [Album])] {
    let buckets = Dictionary(grouping: Albums, by: \.CustomGroupName)
    var seen = Set<String>()
    return Albums.compactMap { album in
      let key = album.CustomGroupName
      guard seen.insert(key).inserted, let items = buckets[key] else { return nil }
      return (key, items)
    }
  }
}
