#if DEBUG
    import SwiftUI

    /// 仅显式测试入口使用。会话、图库、网络拒绝管线和临时传输目录均为隔离合成数据。
    struct ProfileNavigationUITestHost: View {
        @State private var fixture = SearchUIFixtureHarness()
        @State private var photos = PhotosTimelineStore(reader: PreviewTimelineReader())
        @State private var videos = PhotosTimelineStore(reader: VideoTimelineReader(source: PreviewTimelineReader()))
        @State private var albums = PreviewAlbumReader()
        @State private var details = PreviewTimelineReader()
        @State private var presentation = PhotosPresentationState()
        @State private var index = LibraryIndexController(source: PreviewTimelineReader())
        @State private var offline = ImmichTimelineRepository()

        var body: some View {
            AppShellView(session: .fixture, profile: .init(), activeRoute: nil, routeStatus: .waitingForNetwork,
                         photos: photos, videos: videos, assetDetails: details, albumSource: albums,
                         presentation: presentation, media: fixture.media, libraryIndex: index,
                         saveProfile: { _ in .saved(profile: .init()) }, signOut: { _ in },
                         previewRepository: offline)
        }
    }
#endif
