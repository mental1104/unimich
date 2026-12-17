import SwiftUI

nonisolated struct CityVisit: Identifiable {
    let id: Date
    var items: [TimelineAssetSummary]

    // 拍摄地日历的连续拍摄日算作一段；不推断未拍照时的停留情况。
    static func group(_ items: [TimelineAssetSummary]) -> [Self] {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        var result = [Self]()
        var previous: Date?
        for item in items.sorted(by: { $0.captureLocalDate > $1.captureLocalDate }) {
            let day = calendar.startOfDay(for: item.captureLocalDate)
            if let previous, previous.timeIntervalSince(day) <= 86400 {
                result[result.count - 1].items.append(item)
            } else {
                result.append(Self(id: day, items: [item]))
            }
            previous = day
        }
        return result
    }
}

struct CityJournal: View {
    let media: MediaLibraryController
    let anchor: LibraryMapPoint
    var city: LibraryMapGroup?
    @Environment(\.dismiss) private var dismiss
    @Environment(\.browseRepository) private var source
    @State private var group: LibraryMapGroup?
    @State private var visits: [CityVisit] = []
    @State private var filters: [LibraryPerson] = []
    @State private var selectedPerson: LibraryPerson?
    @State private var selectedYear: String?
    @State private var nearby = false
    @State private var error = false
    @State private var loading = true
    @State private var retry = 0
    @State private var selection: RandomPhotoSelection?
    @Namespace private var space

    private var title: String { group?.name ?? anchor.place?.city ?? studio("拍摄地点", "Photo location") }
    private var years: [String] {
        Array(Set(visits.flatMap { $0.items.map { String(day($0.captureLocalDate).prefix(4)) } })).sorted(by: >)
    }

    private func day(_ date: Date) -> String {
        date.ISO8601Format(.iso8601.year().month().day())
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    AssetLocationMapView(coordinate: anchor.coordinate, place: nil, viewportSize: .zero, isSelected: true,
                                         interactionEnabled: true, standalone: true)
                        .environment(\.assetLocations, nil)
                    Text(title).font(.largeTitle.bold()).accessibilityIdentifier("city-title")
                    if let first = visits.last?.items.last, let last = visits.first?.items.first {
                        Text(day(first.captureLocalDate) + "  —  " + day(last.captureLocalDate))
                            .font(.subheadline).foregroundStyle(.secondary)
                    }
                    Picker("", selection: $nearby) {
                        Text(studio("全城", "City")).tag(false)
                        Text(studio("附近 1 公里", "Within 1 km")).tag(true)
                    }.pickerStyle(.segmented).accessibilityIdentifier("city-range")
                    if loading {
                        ProgressView().frame(maxWidth: .infinity)
                    } else if error {
                        Button("Retry") { retry += 1 }
                    } else {
                        controls
                        if visits.isEmpty {
                            Text(studio("本机索引中暂无匹配照片", "No matching photos in the local index")).foregroundStyle(.secondary)
                        }
                        timeline
                    }
                    Text(studio("连续拍摄日计为一段。仅统计本机已同步的时间线项目。", "Consecutive shooting days form one visit. Only synced timeline items are counted."))
                        .font(.footnote).foregroundStyle(.secondary)
                }.padding().frame(maxWidth: 820)
            }
            .navigationTitle(studio("城市足迹", "City visits")).navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("Done") { dismiss() }.accessibilityIdentifier("city-done") }
            .fullScreenCover(item: $selection) { selected in
                if let source {
                    AssetViewerView(route: selected.route, store: selected.timeline, media: media, assetDetails: source,
                                    opensFromSource: false, namespace: space, close: { selection = nil }, visibilityChanged: { _ in })
                }
            }
        }
        .preferredColorScheme(.dark)
        .presentationBackground(Color.black)
        .task(id: "\(nearby)|\(selectedPerson?.id ?? "")|\(retry)") { await load() }
        .onChange(of: media.management.generation) { dismiss() }
    }

    private var controls: some View {
        HStack {
            Text(studio("\(visits.count) 段 · \(visits.reduce(0) { $0 + $1.items.count }) 项",
                        "\(visits.count) visits · \(visits.reduce(0) { $0 + $1.items.count }) items")).font(.headline)
            Spacer()
            Menu {
                Button(studio("全部年份", "All years")) { selectedYear = nil }
                ForEach(years, id: \.self) { year in Button(year) { selectedYear = year } }
            } label: { Label(selectedYear ?? studio("年份", "Year"), systemImage: "calendar") }
            Menu {
                Button(studio("全部人物", "Everyone")) { selectedPerson = nil }
                ForEach(filters) { person in Button(person.displayName) { selectedPerson = person } }
            } label: { Label(selectedPerson?.displayName ?? studio("人物", "People"), systemImage: "person") }
        }.font(.subheadline).lineLimit(1)
    }

    private var timeline: some View {
        ForEach(visits) { visit in
            let items = visit.items.filter { item in selectedYear.map { day(item.captureLocalDate).hasPrefix($0) } ?? true }
            if let first = items.last, let last = items.first {
                let start = day(first.captureLocalDate)
                let end = day(last.captureLocalDate)
                Text(start == end ? start : start + " — " + end).font(.subheadline.bold())
                LazyVGrid(columns: [.init(.adaptive(minimum: 96), spacing: 3)], spacing: 3) {
                    ForEach(items) { item in
                        Button { selection = RandomPhotoSelection(assetID: item.id, assets: items, contentName: title) } label: {
                            LocalCover(asset: item, media: media).aspectRatio(1, contentMode: .fit).clipped()
                        }.buttonStyle(.plain)
                    }
                }
            }
        }
    }

    private func load() async {
        loading = true
        error = false
        selectedYear = nil
        defer { if !Task.isCancelled { loading = false } }
        do {
            if group == nil { group = try await media.cityGroup(anchor: anchor, known: city) }
            guard let group else { return }
            let values = try await media.cityItems(group, anchor: nearby ? anchor : nil, person: selectedPerson?.id)
            try Task.checkCancellation()
            if selectedPerson == nil { filters = values.1 }
            visits = values.0
        } catch {
            if !Task.isCancelled { self.error = true }
        }
    }
}

extension CityVisit {
    nonisolated static func near(_ a: PlaceCoordinate, _ b: PlaceCoordinate) -> Bool {
        let rad = Double.pi / 180
        let dLat = (a.latitude - b.latitude) * rad / 2
        let dLon = (a.longitude - b.longitude) * rad / 2
        let h = sin(dLat) * sin(dLat) + cos(a.latitude * rad) * cos(b.latitude * rad) * sin(dLon) * sin(dLon)
        return 12_742_000 * asin(sqrt(min(1, h))) <= 1000
    }
}
