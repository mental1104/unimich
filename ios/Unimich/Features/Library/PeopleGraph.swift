import Foundation

extension LibraryPerson {
    var birthday: Date? {
        guard let birthDate else { return nil }
        let parser = DateFormatter()
        parser.calendar = Calendar(identifier: .gregorian)
        parser.locale = Locale(identifier: "en_US_POSIX")
        parser.dateFormat = "yyyy-MM-dd"
        return parser.date(from: birthDate)
    }
}

nonisolated struct GraphEvidence: Codable {
    let from, to, kind: String
    let count: Int
}

nonisolated struct PeopleGraph {
    struct Link: Identifiable {
        let person: LibraryPerson
        let confirmed: Bool
        let facts: [GraphEvidence]
        var id: String { person.id }
    }

    let people: [LibraryPerson]
    let me: String?
    private let neighbors: [String: [Link]]

    func links(_ id: String) -> [Link] { neighbors[id] ?? [] }

    // 只投影当前可见的服务端证据，不在端侧推断关系。人工确认可以没有合照。
    init(people: [LibraryPerson], facts: [GraphEvidence], preferences: [String: String]) {
        self.people = people
        let directory = Dictionary(people.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        me = preferences["self"].flatMap { directory[$0]?.id }
        var pairs = [String: [GraphEvidence]]()
        for fact in facts where ["together", "near", "time"].contains(fact.kind) && fact.count > 0 {
            let key = [fact.from, fact.to].sorted().joined(separator: ":")
            pairs[key, default: []].append(fact)
        }
        for (key, value) in preferences where value == "confirmed" && pairs[key] == nil { pairs[key] = [] }
        var result = [String: [Link]]()
        for (key, evidence) in pairs where preferences[key] != "rejected" {
            let ids = key.components(separatedBy: ":")
            guard ids.count == 2, ids[0] != ids[1], let a = directory[ids[0]], let b = directory[ids[1]] else { continue }
            for (first, second) in [(a, b), (b, a)] {
                result[first.id, default: []].append(Link(person: second, confirmed: preferences[key] == "confirmed", facts: evidence))
            }
        }
        neighbors = result.mapValues { links in
            links.sorted {
                if $0.confirmed != $1.confirmed { return $0.confirmed }
                let left = $0.facts.first { $0.kind == "together" }?.count ?? 0
                let right = $1.facts.first { $0.kind == "together" }?.count ?? 0
                return left == right ? $0.id < $1.id : left > right
            }
        }
    }
}

nonisolated struct GraphSnapshot: Codable, Sendable {
    static let key = "people-graph-v1"
    let visible: Set<String>
    let preferences: [String: String]
    let evidence: [GraphEvidence]?
}
