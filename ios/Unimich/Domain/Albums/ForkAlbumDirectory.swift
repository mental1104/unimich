import Foundation

/// Fork目录独立于官方DTO；未启用扩展的服务器继续使用标准相簿列表。
nonisolated struct ForkAlbumDirectory: Codable, Sendable {
    struct Category: Codable, Identifiable, Sendable {
        let id: String
        let name: String
    }

    struct Group: Decodable, Sendable {
        let groupName: String
        let categoryId: String
    }

    struct Partitions: Decodable, Sendable {
        let categories: [Category]
    }

    struct State: Decodable, Sendable {
        let categories: [Category]
        let groups: [Group]
        var headings: [String: String]? = nil
        var headingOrders: [String: [String]]? = nil
        var labels: [String: String]? = nil
    }

    struct Album: Decodable, Sendable {
        let id: String
        let customGroupName: String?
    }

    static let defaultCategory = "__default__"
    let categories: [Category]
    private var albumGroups: [String: String]
    private let headings: [String: String]
    private let headingOrders: [String: [String]]
    private let labels: [String: String]
    private let searchByGroup: [String: String]
    private let groupCategories: [String: String]

    init(state: State, albums: [Album]) {
        categories = state.categories
        headings = (state.headings ?? [:]).mapValues { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
        headingOrders = state.headingOrders ?? [:]
        labels = state.labels ?? [:]
        albumGroups = Dictionary(albums.map { ($0.id, ($0.customGroupName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)) }, uniquingKeysWith: { first, _ in first })
        groupCategories = Dictionary(state.groups.map { ($0.groupName, $0.categoryId) }, uniquingKeysWith: { first, _ in first })
        // 目录快照建立时解析一次分区与展示名，键入搜索时按组直接查找。
        let names = Dictionary(state.categories.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
        let labels = state.labels ?? [:]
        searchByGroup = groupCategories.mapValues { names[$0] ?? "默认" }
            .reduce(into: [:]) { result, pair in
                result[pair.key] = "\(pair.value) \(labels[pair.key] ?? pair.key)"
            }
    }

    var cardOrder: [String]?
    private var folderOrder: [String]?

    func ordered<Item>(_ items: [Item], id: KeyPath<Item, String>) -> [Item] {
        let ranks = Dictionary((cardOrder ?? []).enumerated().map { ($1, $0) }, uniquingKeysWith: min)
        return items.sorted { ranks[$0[keyPath: id], default: .max] < ranks[$1[keyPath: id], default: .max] }
    }

    // 智能文件夹只交换各自的槽位，普通组仍按名称自然排序。
    var groupNames: [String] {
        let active = Set(albumGroups.values)
        var known = Set<String>()
        var folders = (folderOrder ?? []).filter { known.insert($0).inserted }.makeIterator()
        let keys = active.union(known).sorted { a, b in
            !a.isEmpty && (b.isEmpty || a.localizedStandardCompare(b) == .orderedAscending)
        }
        return keys.compactMap { known.contains($0) ? folders.next() : $0 }.filter(active.contains)
    }

    func blocks<Item>(_ items: [Item], id: KeyPath<Item, String>) -> [(group: String, items: [Item])] {
        let buckets = Dictionary(grouping: items) { albumGroups[$0[keyPath: id]] ?? "" }
        var names = groupNames
        if buckets[""] != nil && !names.contains("") { names.append("") }
        return names.compactMap { name in buckets[name].map { (name, $0) } }
    }

    func including(_ catalog: SmartAlbumCatalog) -> Self {
        var value = self
        value.folderOrder = catalog.folderOrder
        for rule in catalog.rules {
            value.albumGroups[rule.id] = rule.group
        }
        return value
    }

    func groupLabel(_ key: String) -> String {
        labels[key] ?? key
    }

    func groups(in category: String?) -> [String] {
        groupNames.filter { category == nil || category == (groupCategories[$0] ?? Self.defaultCategory) }
    }

    func includes(albumID: String, category: String?, group: String?) -> Bool {
        let name = albumGroups[albumID] ?? ""
        let categoryID = groupCategories[name] ?? Self.defaultCategory
        return (category == nil || category == categoryID) && (group == nil || group == name)
    }

    func category(for group: String) -> String {
        groupCategories[group] ?? Self.defaultCategory
    }

    // 与 Web albumSections 一致，未命名项在前，未指定顺序的标题按首次出现补齐。
    func sections<Item>(_ items: [Item], group: String?, id: KeyPath<Item, String>) -> [(heading: String, items: [Item])] {
        guard let group, !group.isEmpty, !headings.isEmpty else { return [("", items)] }
        var order = [""]
        var seen: Set<String> = [""]
        for key in headingOrders[group] ?? [] where seen.insert(key).inserted { order.append(key) }
        var buckets: [String: [Item]] = [:]
        for item in items {
            let key = headings[item[keyPath: id]] ?? ""
            if seen.insert(key).inserted { order.append(key) }
            buckets[key, default: []].append(item)
        }
        return order.compactMap { key in buckets[key].map { (key, $0) } }
    }

    func searchText(albumID: String) -> String {
        let group = albumGroups[albumID] ?? ""
        let text = searchByGroup[group] ?? "默认 \(groupLabel(group))"
        guard !group.isEmpty, let heading = headings[albumID], !heading.isEmpty else { return text }
        return "\(text) \(heading)"
    }
}

/// 仅发送GET，不写服务器；鉴权失败与功能不支持必须区分，且禁止跨站重定向携带凭据。
nonisolated struct ForkServerReader: Sendable {
    let apiURL: URL
    let token: String

    private final class NoRedirect: NSObject, URLSessionTaskDelegate, Sendable {
        func urlSession(_: URLSession, task _: URLSessionTask, willPerformHTTPRedirection _: HTTPURLResponse,
                        newRequest _: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void)
        {
            completionHandler(nil)
        }
    }

    /// read替换固定GET的字节来源，nil保留生产NoRedirect会话；validateContext在每次请求前后验证原仓库代际。
    /// 返回完整目录或扩展明确缺失时的nil；HTTP、解码、取消和已退休上下文均抛错，不能继续下一次GET。
    func albumDirectory(partitionsOnly: Bool = false,
                        read: (@Sendable (URLRequest) async throws -> (Data, URLResponse))? = nil,
                        validateContext: (@Sendable () async throws -> Void)? = nil) async throws -> ForkAlbumDirectory?
    {
        guard let stateData = try await get("fork/album-categories", optional: true, read: read, validateContext: validateContext) else { return nil }
        // 分区首页只解码分区名称，不保留相簿映射、小标题或触发第二次列表请求。
        if partitionsOnly {
            let index = try JSONDecoder().decode(ForkAlbumDirectory.Partitions.self, from: stateData)
            return ForkAlbumDirectory(state: .init(categories: index.categories, groups: []), albums: [])
        }
        let state = try JSONDecoder().decode(ForkAlbumDirectory.State.self, from: stateData)
        guard let albumData = try await get("albums", optional: false, read: read, validateContext: validateContext) else { return nil }
        let albums = try JSONDecoder().decode([ForkAlbumDirectory.Album].self, from: albumData)
        return ForkAlbumDirectory(state: state, albums: albums)
    }

    /// path只来自目录固定两路GET，optional只允许扩展缺失降级；read不改变请求，validateContext拒绝退休后的后续读取。
    /// 返回成功字节或允许缺失时的nil；请求前后均传播取消、原仓库代际和HTTP错误。
    private func get(_ path: String, optional: Bool, read: (@Sendable (URLRequest) async throws -> (Data, URLResponse))?,
                     validateContext: (@Sendable () async throws -> Void)?) async throws -> Data?
    {
        try Task.checkCancellation()
        try await validateContext?()
        var request = URLRequest(url: apiURL.appendingPathComponent(path))
        request.timeoutInterval = 10
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        let result: (Data, URLResponse)
        if let read {
            result = try await read(request)
        } else {
            let config = URLSessionConfiguration.ephemeral
            config.httpShouldSetCookies = false
            config.urlCache = nil
            let session = URLSession(configuration: config, delegate: NoRedirect(), delegateQueue: nil)
            defer { session.invalidateAndCancel() }
            result = try await session.data(for: request)
        }
        try Task.checkCancellation()
        try await validateContext?()
        let (data, response) = result
        guard let response = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        if optional, [404, 405, 501].contains(response.statusCode) {
            return nil
        }
        guard response.statusCode == 200 else { throw URLError(.badServerResponse) }
        return data
    }
}
