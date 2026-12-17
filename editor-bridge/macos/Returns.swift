import Foundation

// 每次交接只登记工作副本。版本来源必须能由同一批次清单及其 Media 原片验证。
struct ReturnQueue: Codable {
  struct Stamp: Codable, Equatable {
    let size: Int
    let modified: Int64
    init?(_ file: URL) {
      guard let v = try? URL(fileURLWithPath: file.path).resourceValues(forKeys: [
        .fileSizeKey, .contentModificationDateKey, .isSymbolicLinkKey, .isRegularFileKey,
      ]), v.isSymbolicLink == false, v.isRegularFile == true, let size = v.fileSize, size > 0,
        let date = v.contentModificationDate else { return nil }
      self.size = size
      modified = Int64(date.timeIntervalSince1970 * 1000)
    }
  }

  var files: [String] = []
  var finished: [String: Stamp] = [:]
  var pending: [String: Stamp] = [:]

  mutating func register(_ working: URL) {
    let working = working.resolvingSymlinksInPath()
    guard !files.contains(working.path) else { return }
    files.append(working.path)
    finished[working.path] = Stamp(working)
  }

  // 两轮一致才交接。只返回图片，排除工程、临时文件、符号链接和其他相簿。
  mutating func ready(root: URL) -> [(Output, Stamp, URL)] {
    var choices: [(Output, Stamp, URL)] = []
    let fm = FileManager.default
    for path in files {
      let working = URL(fileURLWithPath: path)
      let directory = working.deletingLastPathComponent()
      guard let original = source(working, root: root),
        let entries = try? fm.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil, options: .skipsHiddenFiles)
      else { continue }
      for entry in entries {
        let file = directory.appendingPathComponent(entry.lastPathComponent)
        guard let stamp = Stamp(file), finished[file.path] != stamp,
          let output = Output(file, selected: []), !output.video, output.sources == [directory.lastPathComponent] else { continue }
        if pending[file.path] == stamp { choices.append((output, stamp, original)) }
        pending[file.path] = stamp
      }
    }
    return choices
  }
}

@MainActor extension Library {
  private var returnKey: String { "affinityReturns." + origin }

  func saveQueue() {
    if let data = try? JSONEncoder().encode(returns) {
      UserDefaults.standard.set(data, forKey: returnKey)
    }
  }

  func authorizeReturns() {
    guard !authorizing else { return }
    authorizing = true
    let site = origin
    Task {
      defer { authorizing = false }
      let key = await Task.detached { try? UploadKey.read(site) }.value
      guard site == origin, automaticVersions else { return }
      versionSource = nil
      guard let key, UploadKey.valid(key) else {
        uploadSession = nil
        versionStatus = "未获授权，请在成片入库中配置上传密钥"
        return
      }
      uploadSession = (site, key)
      versionStatus = "本次运行已授权，关闭自动叠放后清除。"
      failedReturns.removeAll()
    }
  }

  func startReturns() {
    guard returnTask == nil else { return }
    if let data = UserDefaults.standard.data(forKey: returnKey),
      let saved = try? JSONDecoder().decode(ReturnQueue.self, from: data) {
      returns = saved
      returns.pending = [:]
    }
    if let archive {
      for path in returns.files { try? returns.mark(URL(fileURLWithPath: path), root: archive) }
    }
    try? configureLightroom()
    returnTask = Task { [weak self] in
      while !Task.isCancelled {
        try? await Task.sleep(for: .seconds(4))
        guard let self else { return }
        self.receiveAffinityAction()
        await self.scanLightroom()
        await self.scanReturns()
      }
    }
  }

  func scanReturns() async {
    guard automaticVersions, !authorizing, !sending, !publishing, let archive, !returns.files.isEmpty else { return }
    let waiting = returns
    let (queue, candidates) = await Task.detached {
      var next = waiting
      let items = next.ready(root: archive)
      return (next, items)
    }.value
    guard automaticVersions, !authorizing, !sending, !publishing, returns.files == waiting.files else { return }
    returns = queue
    guard let (output, stamp, original) = candidates.first(where: { failedReturns[$0.0.file.path] != $0.1 }) else { return }
    let file = output.file
    versionSource = output.sources.first
    sending = true
    defer { sending = false }
    do {
      let unchanged = await Task.detached { FileManager.default.contentsEqual(atPath: original.path, andPath: file.path) }.value
      guard ReturnQueue.Stamp(file) == stamp else { return }
      if !unchanged {
        guard stamp.size <= 32 << 20 else { throw PublishError.tooLarge }
        guard automaticVersions, ReturnQueue.Stamp(file) == stamp else { return }
        versionStatus = "正在叠放 · " + file.lastPathComponent
        try await Publisher.stack(output, library: self)
        versionStatus = "已叠放 · " + file.lastPathComponent
      }
      failedReturns.removeValue(forKey: file.path)
      returns.finished[file.path] = stamp
      returns.pending.removeValue(forKey: file.path)
      saveQueue()
    } catch {
      failedReturns[file.path] = stamp
      versionStatus = "待叠放 · " + file.lastPathComponent + " · " + error.localizedDescription
    }
  }
}
