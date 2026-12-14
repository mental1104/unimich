import Foundation

/// 复用元数据响应校验，智能相簿只取查看器摘要，不写入本地索引。
nonisolated struct LocalSearchRecord {
    let document: String
    let summary: TimelineAssetSummary
    let captureWall: Date
    let exposureSeconds: Double?
    init(_ item: [String: Any]) throws {
        func date(_ key: String) throws -> Date {
            guard let value = item[key] as? String, let result = (try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(value)) ?? (try? Date.ISO8601FormatStyle().parse(value)) else { throw LocalSearchFailure.invalidSnapshot }
            return result
        }
        guard let id = item["id"] as? String, UUID(uuidString: id) != nil, let owner = item["ownerId"] as? String, UUID(uuidString: owner) != nil,
              let type = item["type"] as? String, ["IMAGE", "VIDEO", "AUDIO", "OTHER"].contains(type), let favorite = item["isFavorite"] as? Bool,
              let visibility = item["visibility"] as? String, ["timeline", "archive"].contains(visibility), item["isTrashed"] as? Bool == false,
              item["originalFileName"] is String, item["originalPath"] is String, item["people"] is [[String: Any]] else { throw LocalSearchFailure.invalidSnapshot }
        let captured = try date("fileCreatedAt"), created = try date("createdAt"); captureWall = try date("localDateTime")
        let exif = item["exifInfo"] as? [String: Any]
        let width = (item["width"] as? NSNumber)?.doubleValue ?? 1, height = (item["height"] as? NSNumber)?.doubleValue ?? 1
        let kind: TimelineMediaKind = switch type { case "IMAGE":.image;case "VIDEO":.video;case "AUDIO":.audio;default:.other }
        summary = .init(id: id.lowercased(), ownerID: owner, capturedAt: captured, uploadedAt: created, localOffsetHours: captureWall.timeIntervalSince(captured) / 3600, mediaKind: kind, durationMilliseconds: (item["duration"] as? NSNumber)?.intValue, aspectRatio: max(1, width) / max(1, height), isFavorite: favorite, visibility: visibility == "archive" ? .archive : .timeline, livePhotoVideoID: item["livePhotoVideoId"] as? String, stack: nil, projectionType: exif?["projectionType"] as? String, thumbhash: item["thumbhash"] as? String, thumbnailRevision: max(created, captured), place: TimelinePlace(city: exif?["city"] as? String, country: exif?["country"] as? String))
        document = try String(decoding: JSONSerialization.data(withJSONObject: item, options: [.sortedKeys]), as: UTF8.self)
        let exposure = exif?["exposureTime"]
        if let value = exposure as? NSNumber {
            exposureSeconds = value.doubleValue
        } else if let value = exposure as? String {
            let parts = value.split(separator: "/").compactMap { Double($0) }
            exposureSeconds = parts.count == 2 && parts[1] > 0 ? parts[0] / parts[1] : Double(value)
        } else {
            exposureSeconds = nil
        }
    }
}
