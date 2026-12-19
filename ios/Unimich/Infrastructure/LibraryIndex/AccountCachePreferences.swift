import Foundation

nonisolated struct AccountCachePreferences: Codable, Equatable, Sendable {
    var enabled = false
    var paused = false
    var placesEnabled: Bool?
    var placesPaused: Bool?

    var effectivePlacesEnabled: Bool {
        placesEnabled ?? enabled
    }

    var effectivePlacesPaused: Bool {
        placesPaused ?? paused
    }

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.enabled == rhs.enabled && lhs.paused == rhs.paused
            && lhs.effectivePlacesEnabled == rhs.effectivePlacesEnabled
            && lhs.effectivePlacesPaused == rhs.effectivePlacesPaused
    }

    static func load(from defaults: UserDefaults, scope: MediaAccountScope) -> Self {
        load(from: defaults, namespace: scope.cacheNamespace)
    }

    static func load(from defaults: UserDefaults, namespace: String) -> Self {
        guard let data = defaults.data(forKey: key(namespace)),
              let value = try? JSONDecoder().decode(Self.self, from: data) else { return .init() }
        return value
    }

    /// 一次性启用离线缩略图补齐；保留暂停和地点选择，之后尊重用户手动关闭。
    static func adoptingThumbnailRetention(from defaults: UserDefaults, scope: MediaAccountScope) -> Self {
        let marker = "library-thumbnail-retention-v1-\(scope.cacheNamespace)"
        var value = load(from: defaults, scope: scope)
        guard !defaults.bool(forKey: marker) else { return value }
        value.placesEnabled = value.effectivePlacesEnabled
        value.placesPaused = value.effectivePlacesPaused
        value.enabled = true
        value.save(to: defaults, scope: scope)
        defaults.set(true, forKey: marker)
        return value
    }

    func save(to defaults: UserDefaults, scope: MediaAccountScope) {
        guard let data = try? JSONEncoder().encode(self) else { return }
        defaults.set(data, forKey: Self.key(scope.cacheNamespace))
    }

    static func remove(from defaults: UserDefaults, namespace: String) {
        defaults.removeObject(forKey: key(namespace))
        defaults.removeObject(forKey: "library-thumbnail-retention-v1-\(namespace)")
        defaults.removeObject(forKey: "library-cache-cursor-\(namespace)")
        defaults.removeObject(forKey: "library-thumbnail-inclusive-" + namespace)
        defaults.removeObject(forKey: "library-thumbnail-cursor-\(namespace)")
    }

    private static func key(_ namespace: String) -> String {
        "library-cache-preferences-\(namespace)"
    }
}
