import Foundation

@main struct Check {
  @MainActor static func main() throws {
    let state = Library(base: URL(string: "http://127.0.0.1:1/check/")!)
    func asset(_ i: Int, _ supported: Bool = true) -> Asset {
      Asset(
        ID: String(i), OriginalFileName: "image.jpg", Type: "IMAGE", FileCreatedAt: "", Width: 100,
        Height: 50, IsFavorite: false, Supported: supported)
    }
    state.toggle(asset(0, false))
    precondition(state.selected.isEmpty)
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
