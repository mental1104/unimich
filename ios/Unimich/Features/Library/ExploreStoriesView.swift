import SwiftUI

struct ExploreStoriesView: View {
    let source: ImmichTimelineRepository
    let media: MediaLibraryController
    let assetDetails: any AssetDetailReading
    let active: Bool
    @State private var stories = [ExploreStory]()
    @State private var selected: ExploreStory.Photo?
    @State private var refresh = 0
    @State private var failed = false
    @State private var loaded: Int?
    @State private var loading = false

    private var chinese: Bool { L10n.language.resolvedCode() == "zh-Hans" }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if !stories.isEmpty || failed {
                HStack {
                    Text(chinese ? "重新发现" : "Rediscover").font(.title2.bold())
                    Spacer()
                    Button {
                        refresh += 1
                    } label: {
                        Label(failed ? L10n.string("Retry") : (chinese ? "换一批" : "Shuffle"), systemImage: "arrow.clockwise")
                    }
                    .disabled(loading)
                }
            }
            ForEach(stories, id: \.kind) { story in
                Text(chinese ? story.zh : story.en).font(.headline)
                Self.strip(story.photos, media: media) { selected = $0 }
            }
        }
        .task(id: active ? refresh : nil) {
            guard active, loaded != refresh else { return }
            loading = true
            defer { loading = false }
            do {
                let result = try await load(nil)
                try Task.checkCancellation()
                stories = result
                loaded = refresh
                failed = false
            } catch let LibraryWriteError.http(status) where [400, 404, 405, 501].contains(status) {
                stories = []
                failed = false
            } catch {
                if !Task.isCancelled { failed = true }
            }
        }
        .sheet(item: $selected) { initial in
            Journey(photo: initial, source: source, media: media, assetDetails: assetDetails, load: load)
        }
    }

    private func load(_ anchor: String?) async throws -> [ExploreStory] {
        #if DEBUG
            if ProcessInfo.processInfo.arguments.contains("-ui-testing-profile"),
               ProcessInfo.processInfo.arguments.contains("-ui-testing-stories") {
                return Self.fixture(anchor)
            }
        #endif
        if anchor == nil, refresh == 0, let cached = try await source.indexedLibraryValue([ExploreStory].self, key: "explore-stories") {
            return cached
        }
        guard let client = media.management.client, let scope = media.scope, scope == media.management.backupScope else { return [] }
        let result = try await client.exploreStories(anchor: anchor)
        guard media.management.client === client, scope == media.scope, scope == media.management.backupScope else { throw CancellationError() }
        return result
    }

    private static func strip(_ photos: [ExploreStory.Photo], media: MediaLibraryController, select: @escaping (ExploreStory.Photo) -> Void) -> some View {
        ScrollView(.horizontal) {
            HStack(spacing: 10) {
                ForEach(photos) { photo in
                    Button { select(photo) } label: {
                        LibraryAssetCover(assetID: photo.id, revision: Date(timeIntervalSince1970: photo.revision), media: media)
                            .frame(width: 156, height: 122)
                            .overlay(alignment: .bottomLeading) {
                                Text(photo.day).font(.caption.bold()).monospacedDigit().foregroundStyle(.white)
                                    .padding(7).background(.black.opacity(0.52), in: Capsule()).padding(8)
                            }
                            .clipShape(.rect(cornerRadius: 16))
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(photo.day)
                    .accessibilityIdentifier("story-photo")
                }
            }
        }.scrollIndicators(.hidden)
    }

    private struct Journey: View {
        @State var photo: ExploreStory.Photo
        let source: ImmichTimelineRepository
        let media: MediaLibraryController
        let assetDetails: any AssetDetailReading
        let load: (String?) async throws -> [ExploreStory]
        @Environment(\.dismiss) private var dismiss
        @State private var history = [ExploreStory.Photo]()
        @State private var results: [ExploreStory.Photo]?
        @State private var failed = false
        @State private var retry = 0

        var body: some View {
            NavigationStack {
                VStack(spacing: 14) {
                    ImmichThumbnail(descriptor: .init(assetID: photo.id, updatedAt: Date(timeIntervalSince1970: photo.revision),
                                                      derivative: .preview, targetPixels: nil), media: media, contentMode: .fit)
                        .id(photo.id)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    if failed {
                        Button(L10n.string("Retry")) { retry += 1 }
                    } else if let results {
                        if results.isEmpty {
                            Text(L10n.language.resolvedCode() == "zh-Hans" ? "暂时没有其他相似画面" : "No more similar photos")
                        } else {
                            ExploreStoriesView.strip(results, media: media) { next in
                                history.append(photo)
                                photo = next
                            }.id(photo.id)
                        }
                    } else {
                        ProgressView()
                    }
                }
                .padding()
                .navigationTitle(photo.day)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .principal) {
                        NavigationLink {
                            ExploreThemeGallery(source: source, media: media, assetDetails: assetDetails, theme: "all",
                                                title: L10n.string("Explore"), anchor: photo.id)
                        } label: {
                            HStack(spacing: 4) {
                                Text(photo.day).font(.headline)
                                Image(systemName: "arrow.up.right").font(.caption)
                            }
                        }.accessibilityIdentifier("story-open")
                    }
                    ToolbarItem(placement: .cancellationAction) {
                        if !history.isEmpty {
                            Button("Back", systemImage: "chevron.backward") { photo = history.removeLast() }
                        }
                    }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Done") { dismiss() }
                    }
                }
                .task(id: "\(photo.id)-\(retry)") {
                    results = nil
                    failed = false
                    do {
                        let response = try await load(photo.id)
                        try Task.checkCancellation()
                        results = Array((response.first?.photos ?? []).dropFirst())
                    } catch {
                        if !Task.isCancelled { failed = true }
                    }
                }
            }
        }
    }

    #if DEBUG
        private static func fixture(_ anchor: String?) -> [ExploreStory] {
            let photos = (1 ... 6).map { ExploreStory.Photo(id: "story-\($0)", day: "202\($0)-04-12", revision: 0) }
            if let first = photos.first(where: { $0.id == anchor }) {
                return [.init(kind: "walk", zh: "画面漫游", en: "Visual journey", photos: [first] + photos.filter { $0.id != anchor })]
            }
            return [.init(kind: "echo", zh: "似曾相识 · 相隔至少一年", en: "Visual echoes", photos: photos),
                    .init(kind: "outside", zh: "主题之外的旧照片", en: "Beyond the usual themes", photos: Array(photos.reversed()))]
        }
    #endif
}
