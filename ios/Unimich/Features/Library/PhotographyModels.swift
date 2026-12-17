import Foundation

nonisolated struct StudyPoint: Codable, Sendable, Equatable {
    let x: Double
    let y: Double
    var valid: Bool { (0 ... 1).contains(x) && (0 ... 1).contains(y) }
}

nonisolated struct PortraitGuide: Decodable, Sendable {
    struct Line: Decodable, Sendable {
        let from: StudyPoint
        let to: StudyPoint
    }

    let body: Line
    let axis: Line?
    let target: StudyPoint
    let reference: StudyPoint
    let head: StudyPoint?
    let aligned: Bool?
    let layout: String
    let lesson: String?
}

nonisolated struct StudySubject: Decodable, Sendable {
    struct Choice: Codable, Sendable, Equatable {
        let role: String
        let points: [StudyPoint]

        var valid: Bool {
            guard points.allSatisfy(\.valid) else { return false }
            switch role {
            case "single": return points.count == 1
            case "group": return (2 ... 8).contains(points.count)
            case "overall", "uncertain": return points.isEmpty
            default: return false
            }
        }
    }

    struct Review: Decodable, Sendable {
        let role: String
        let light: String
        let bands: [Double]
        let objects: [StudyPoint]?
        let spots: [StudyPoint]?
    }

    let id: String
    let version: String
    let review: Review
    let choice: Choice?
    let scene: String?
}

nonisolated struct StudyPage<Item: Decodable & Sendable>: Decodable, Sendable {
    let items: [Item]
    let nextOffset: Int?

    func checked(after offset: Int) throws -> Self {
        guard nextOffset.map({ $0 > offset }) ?? true else { throw LibraryWriteError.malformedResponse }
        return self
    }
}

nonisolated enum StudyCorrection: Sendable {
    case label(String)
    case manual(StudyPoint?)
    case subject(StudySubject.Choice?)

    func body(version: String, topic: String) throws -> Data {
        guard !version.isEmpty else { throw LibraryWriteError.malformedResponse }
        var data: [String: Any] = ["version": version]
        switch self {
        case let .subject(choice):
            if let choice {
                guard choice.valid else { throw LibraryWriteError.malformedResponse }
                data["choice"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode(choice))
            } else {
                data["choice"] = NSNull()
            }
        case let .label(label):
            guard ["yes", "no", "unsure", "example", "reset"].contains(label) else { throw LibraryWriteError.malformedResponse }
            data["topic"] = topic
            data["label"] = label
        case let .manual(point):
            data["topic"] = topic
            if let point {
                guard point.valid else { throw LibraryWriteError.malformedResponse }
                data["manual"] = ["x": point.x, "y": point.y]
            } else {
                data["manual"] = NSNull()
            }
        }
        if data["topic"] != nil && !["portrait", "snow"].contains(topic) { throw LibraryWriteError.malformedResponse }
        return try JSONSerialization.data(withJSONObject: data)
    }
}

nonisolated struct AdviceOverview: Decodable, Sendable {
    struct Project: Decodable, Sendable {
        let assetId: String
        let assetName: String
    }

    let enabled: Bool
    let analysisEnabled: Bool
    let projects: [Project]
}

nonisolated struct AdviceHistory: Decodable, Sendable {
    let assetId: String
    let assetName: String
    let versions: [AdviceVersion]
}

nonisolated struct AdviceVersion: Decodable, Identifiable, Sendable {
    struct Progress: Decodable, Sendable { let summary: String }
    let id: String
    let assetId: String
    let parentId: String?
    let filename: String
    let kind: String
    let note: String
    let state: String
    let createdAt: String
    let analyzing: Bool
    let progress: Progress?
    let report: AdviceReport?
    var pending: Bool { analyzing }
}

nonisolated struct AdviceReport: Decodable, Sendable {
    struct Step: Decodable, Sendable {
        let tool: String
        let change: String
        let check: String
    }

    struct Plan: Decodable, Sendable {
        struct Render: Decodable, Sendable {
            struct Region: Decodable, Sendable {}
            let regions: [Region]?
        }
        let render: Render?
        let verdict: String
        let score: Double
        let diagnosis: String
        let style: String
        let mask: String
        let curve: String
        let recoverable: String
        let limits: String
        let lightroom: [Step]
        let snapseed: [Step]
        let photomator: [Step]
    }

    struct Review: Decodable, Sendable {
        let verdict: String
        let improvements: [String]
        let regressions: [String]
        let nextStep: String
    }

    struct Histogram: Decodable, Sendable {
        let darkPercent: Double
        let middlePercent: Double
        let brightPercent: Double
    }

    let original: Histogram
    let edited: Histogram?
    let plan: Plan?
    let review: Review?
}
