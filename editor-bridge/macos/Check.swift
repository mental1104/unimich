import Foundation

@main struct Check {
  @MainActor static func main() async throws {
    let root = FileManager.default.temporaryDirectory.resolvingSymlinksInPath().appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: root) }
    let batch = root.appendingPathComponent("2026-12-16/sample")
    let id = UUID().uuidString
    let other = UUID().uuidString
    let photo = root.appendingPathComponent(id + ".jpg")
    let leaves = try LightroomBridge.leaves([photo.path], root: root)
    precondition(leaves == [photo.lastPathComponent])
    precondition((try? LightroomBridge.leaves([photo.path, photo.path], root: root)) == nil)
    precondition((try? LightroomBridge.leaves([photo.path], root: batch)) == nil)
    let lrExport = root.appendingPathComponent("site_" + id + "_" + other + ".jpg")
    precondition(LightroomBridge.source(lrExport, site: "site", registered: [id]) == id)
    precondition(LightroomBridge.source(lrExport, site: "other", registered: [id]) == nil)
    precondition(LightroomBridge.source(lrExport, site: "site", registered: [other]) == nil)
    let edits = batch.appendingPathComponent("Edits/" + id)
    let exports = batch.appendingPathComponent("Exports")
    for dir in [edits, exports] {
      try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    }
    let annual = root.appendingPathComponent(other)
    try FileManager.default.createDirectory(at: annual, withIntermediateDirectories: true)
    let approvalFile = annual.appendingPathComponent("approved")
    try Data(id.utf8).write(to: approvalFile)
    precondition((try? AnnualApproval.read(annual)) == nil)
    let approved = try JSONEncoder().encode(["source": id, "edit": other, "jpegSHA256": AnnualApproval.sha(Data())])
    try approved.write(to: approvalFile)
    let checked = try AnnualApproval.read(annual)
    precondition(checked.0.source == id && checked.1 == AnnualApproval.sha(approved))
    let origin = "https://library.example"
    let baseline = root.appendingPathComponent(UUID().uuidString)
    try FileManager.default.createDirectory(at: baseline, withIntermediateDirectories: true)
    for dir in [annual, baseline] {
      let data = try JSONEncoder().encode(["source": id, "edit": dir.lastPathComponent,
        "site": AnnualApproval.sha(Data(origin.utf8)), "createdAt": "2026-01-01",
        "style": dir == annual ? "自然" : "原始基准", "notes": "测试"])
      try data.write(to: dir.appendingPathComponent("manifest.json"))
      try Data(dir.lastPathComponent.utf8).write(to: dir.appendingPathComponent("done"))
      try Data([1]).write(to: dir.appendingPathComponent("result.jpg"))
    }
    let wrongSite = try AnnualGroup.load(root, origin: "https://different.example")
    precondition(wrongSite.isEmpty)
    let groups = try AnnualGroup.load(root, origin: origin)
    precondition(groups.count == 1 && groups[0].edits.count == 2 && groups[0].edits[0].baseline)
    let result = groups[0].edits[1]
    precondition(result.id == other && result.status == "待叠放")
    try result.record("recommend")
    let recommended = try AnnualGroup.load(root, origin: origin)
    precondition(recommended.first?.preferred == other)
    precondition((try? result.record("reject", reason: " ")) == nil)
    try result.record("reject", reason: "失焦")
    let rejected = try AnnualGroup.load(root, origin: origin)
    precondition(rejected.first?.preferred == nil && rejected.first?.edits.last?.rejected == "失焦")
    try result.record("restore")
    let restored = try AnnualGroup.load(root, origin: origin)
    precondition(restored.first?.preferred == other && restored.first?.edits.last?.events.count == 3)
    let monitor = AnnualQueue.shared
    await monitor.update(root)
    precondition(monitor.pop()?.path == annual.path && monitor.pop() == nil)
    try Data([1]).write(to: annual.appendingPathComponent("receipt.json"))
    let second = baseline.appendingPathComponent("approved")
    try Data([1]).write(to: second)
    var received = false
    for _ in 0..<40 {
      try await Task.sleep(for: .milliseconds(125))
      await monitor.update(root)
      if monitor.pop()?.path == baseline.path { received = true; break }
    }
    precondition(received, "missing incremental approval event")
    monitor.retry(approvalFile)
    await monitor.update(root)
    precondition(monitor.pop() == nil)
    let manifest = id + "\tMedia/" + id + "/a.jpg\n" + other + "\tMedia/" + other + "/b.mov\n"
    try Data(manifest.utf8).write(to: batch.appendingPathComponent("selection.tsv"))
    for file in [
      edits.appendingPathComponent("still.jpg"), edits.appendingPathComponent("still.af"),
      exports.appendingPathComponent("cut.mov"), exports.appendingPathComponent("project.drp"),
    ] {
      try Data([1]).write(to: file)
    }
    let movie = exports.appendingPathComponent("雨崩-v003--um-" + id + "-" + other + ".mov")
    try Data([1]).write(to: movie)
    let revision = Output(movie, selected: [])
    precondition(revision?.resolveIDs == ["project": id.lowercased(), "timeline": other.lowercased()])
    precondition(revision?.uploadName == "雨崩-v003.mov")
    precondition(Output(exports.appendingPathComponent("cut.mov"), selected: [])?.resolveIDs == nil)
    try FileManager.default.removeItem(at: movie)
    let recent = Output.recent(root)
    precondition(recent.count == 2)
    precondition(recent.first(where: { $0.video })?.sources == [id, other])
    precondition(recent.first(where: { !$0.video })?.sources == [id])
    let media = batch.appendingPathComponent("Media/" + id)
    try FileManager.default.createDirectory(at: media, withIntermediateDirectories: true)
    try Data([1]).write(to: media.appendingPathComponent("a.jpg"))
    let working = edits.appendingPathComponent("a.jpg")
    try Data([1]).write(to: working)
    var queue = ReturnQueue()
    queue.register(working)
    queue.register(working)
    precondition(queue.files.count == 1)
    try queue.mark(working, root: root)
    try queue.mark(working, root: root)
    let marker = try String(contentsOf: edits.appendingPathComponent(".unimich-source"), encoding: .utf8)
    precondition(marker == "a.jpg")
    precondition(queue.originalID("view " + id) == id)
    precondition(queue.originalID("view " + other) == nil)
    precondition(queue.originalID("view ../" + id) == nil)
    precondition(queue.source(working, root: batch) == nil)
    precondition(queue.source(edits.appendingPathComponent("still.jpg"), root: root) == nil)
    try Data([4]).write(to: edits.appendingPathComponent(".Unimich-test.png"))
    let saved = try JSONEncoder().encode(queue)
    queue = try JSONDecoder().decode(ReturnQueue.self, from: saved)
    precondition(queue.ready(root: root).isEmpty)
    let exported = edits.appendingPathComponent("still.jpg")
    try Data([1, 2]).write(to: exported)
    precondition(queue.ready(root: root).isEmpty)
    let candidates = queue.ready(root: root)
    precondition(candidates.count == 1 && candidates.first?.0.sources == [id])
    queue.finished[exported.path] = candidates[0].1
    precondition(queue.ready(root: root).isEmpty)
    try Data([1, 2, 3]).write(to: working)
    precondition(queue.ready(root: root).isEmpty)
    precondition(queue.ready(root: root).first?.0.file.path == working.path)
    precondition(queue.ready(root: batch).isEmpty)
    let state = Library(base: URL(string: "http://127.0.0.1:1/check/")!)
    state.uploadSession = ("https://example.invalid", "test")
    state.automaticVersions = false
    precondition(state.uploadSession == nil)
    state.automaticVersions = true
    func asset(_ i: Int, _ supported: Bool = true) -> Asset {
      Asset(
        ID: String(i), OriginalFileName: "image.jpg", Type: "IMAGE", FileCreatedAt: "", Width: 100,
        Height: 50, IsFavorite: false, Supported: supported)
    }
    state.toggle(asset(0, false))
    precondition(state.selected.isEmpty)
    let video = Asset(ID: "v", OriginalFileName: "clip.MP4", Type: "VIDEO", FileCreatedAt: "",
                      Width: 3840, Height: 2160, IsFavorite: false, Supported: true)
    func sample(_ name:String,_ date:String)->Asset {
      Asset(ID:name,OriginalFileName:name,Type:"IMAGE",FileCreatedAt:date,Width:100,Height:50,IsFavorite:false,Supported:true)
    }
    let empty = AlbumSection(ID: "edit", Name: "视频剪辑", Albums: [])
    precondition(empty.matching("剪辑")?.Albums.isEmpty == true && empty.matching("旅行") == nil)
    let section = AlbumSection(ID: "travel", Name: "旅行", Albums: [
      Album(ID: "one", AlbumName: "大理", CustomGroupName: "云南", AssetCount: 2),
      Album(ID: "two", AlbumName: "成都", CustomGroupName: "四川", AssetCount: 6),
      Album(ID: "three", AlbumName: "昆明", CustomGroupName: "云南", AssetCount: 3)
    ])
    precondition(section.matching("  大理 ")?.Albums.map(\.id) == ["one"])
    precondition(section.matching("云南")?.Albums.map(\.id) == ["one","three"])
    precondition(section.matching("旅行")?.Albums.count == 3)
    precondition(section.matching("其他") == nil && section.matching(" ")?.Albums.count == 3)
    precondition(section.grouped.map(\.key) == ["云南","四川"])
    let raw = sample("DSC001.NEF","2026-01-01T12:34:56Z")
    let jpeg = sample("dsc001.jpg","2026-01-01T12:34:56.000Z")
    let nextDay = sample("DSC001.JPG","2026-01-02T12:34:56Z")
    let ambiguous = sample("DSC001.jpeg","2026-01-01T12:34:56Z")
    var local = raw
    local.LocalDateTime = "2026-01-02T00:01:00"
    precondition(local.day == "2026-01-02")
    let samples = [raw,jpeg,nextDay]
    precondition(BrowseGroup.groups(samples,dated:true).map{$0.items.count} == [2,1])
    precondition(BrowseGroup.groups(samples,dated:false).count == 1)
    precondition(BrowseGroup.pairs(samples)[raw.id]?.id == jpeg.id)
    precondition(BrowseGroup.pairs(samples+[ambiguous]).isEmpty)
    state.selectPair(raw,jpeg)
    state.selectPair(jpeg,raw)
    state.toggle(video)
    state.results = [video]
    precondition(state.outside == 2 && state.summary == "2 张照片 · 1 段视频")
    state.openPreview(jpeg,list:state.selected,reference:raw)
    precondition(state.previewItems.map(\.id) == [jpeg.id] && state.comparison?.id == raw.id)
    state.toggle(jpeg)
    precondition(state.previewItems.count == 1 && state.outside == 1)
    state.selected = []
    state.results = []
    state.preview = nil
    state.target = "resolve"

    precondition(state.albumAction == "导入整个相簿")
    state.filter.Type = "VIDEO"
    precondition(state.albumAction == "导入相簿全部视频")
    state.filter.Type = "IMAGE"
    precondition(state.albumAction == "导入相簿全部照片")
    state.filter.Type = ""
    state.toggle(video)
    state.review = true
    state.didSend()
    precondition(state.message.contains("手动导入"))
    precondition(ResolveMenu.matches("工作区", level: 0))
    precondition(ResolveMenu.matches("Scripts", level: 1))
    precondition(ResolveMenu.matches("Unimich", level: 2))
    precondition(!ResolveMenu.matches("Unimich Export", level: 2))
    state.didSend(triggered: true)
    precondition(state.message.contains("已请求导入"))
    precondition(state.selected.map(\.id) == ["v"] && state.review)
    state.toggle(video)
    precondition(state.selected.isEmpty && !state.review)
    state.toggle(asset(2))
    state.toggle(asset(1))
    precondition(state.selected.map(\.id) == ["2", "1"])
    state.files = [URL(fileURLWithPath: "/tmp/fixture.jpg")]
    state.target = "affinity"
    precondition(!state.incompatible)
    state.review = true
    state.toggle(asset(2))
    precondition(state.files.isEmpty)
    precondition(state.review && state.selected.map(\.id) == ["1"])
    state.toggle(asset(1))
    precondition(!state.review && state.selected.isEmpty)
    for i in 0...500 { state.toggle(asset(i)) }
    precondition(state.selected.count == 500)
    state.sending = true
    state.toggle(asset(0))
    precondition(state.selected.count == 500)
    let filter = Filter(Query: "snow", Type: "VIDEO", Album: "", Favorite: true, Page: 3)
    let payload =
      try JSONSerialization.jsonObject(with: JSONEncoder().encode(filter)) as! [String: Any]
    precondition(payload["Type"] as? String == "VIDEO" && payload["Page"] as? Int == 3)
  }
}
