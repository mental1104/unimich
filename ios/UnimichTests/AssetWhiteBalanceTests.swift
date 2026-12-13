import Foundation
import SQLite3
import Testing
@testable import Unimich

/// 从合成 GET 响应到本地账号缓存及详情视图，覆盖旧服务端和字段不全的照片。
@Suite("Photo white balance", .serialized)
@MainActor struct AssetWhiteBalanceTests {
    /// 使用隔离缓存与生成的 SDK。从同一照片的旧记录刷新后，重开数据库仍能看到微调零值。
    @Test func refreshesExistingPhotoThroughGeneratedClient() async throws {
        let root = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let session = AccountSession.fixture
        let scope = MediaAccountScope(session: session)
        let url = root.appending(path: "index.sqlite")
        let store = SQLiteLibraryIndexStore(databaseURL: url)
        let old = try await readDetail(exif: #"{"iso":125}"#, store: store)
        #expect(old.iso == 125 && old.whiteBalance == nil)
        let files = await store.databaseFiles(scope: scope)
        // 还原上线前的表结构，保留已缓存照片。新客户端必须能无损打开旧账号库。
        var handle: OpaquePointer?
        try #require(sqlite3_open(files.cache.path, &handle) == SQLITE_OK)
        defer { sqlite3_close(handle) }
        try #require(sqlite3_exec(handle, "ALTER TABLE asset_details DROP COLUMN white_balance", nil, nil, nil) == SQLITE_OK)
        let reopened = SQLiteLibraryIndexStore(databaseURL: url)
        #expect(try await reopened.cachedAssetDetail(id: old.id, scope: scope) == old)

        let refreshed = try await readDetail(
            exif: #"{"iso":125,"whiteBalance":{"mode":"Auto1","temperature":5470,"fineTune":"0 / 0"}}"#,
            store: reopened
        )
        #expect(refreshed.whiteBalance == AssetWhiteBalance(mode: "Auto1", temperature: 5470, fineTune: "0 / 0"))
        let offline = SQLiteLibraryIndexStore(databaseURL: url)
        #expect(try await offline.cachedAssetDetail(id: old.id, scope: scope) == refreshed)
        let partial = try await readDetail(exif: #"{"whiteBalance":{"mode":"Manual"}}"#, store: reopened)
        #expect(partial.whiteBalance == AssetWhiteBalance(mode: "Manual", temperature: nil, fineTune: nil))
        #expect(try await offline.cachedAssetDetail(id: old.id, scope: scope) == partial)
    }

    /// 空项隐藏，未知模式和微调保留厂商原值，切换语言不会改变缓存中的值。
    @Test func rendersOnlyRecordedFields() {
        let empty = AssetWhiteBalance(mode: " ", temperature: 0, fineTune: "\n")
        #expect(AssetViewerInfoView.whiteBalanceFacts(empty).isEmpty)
        let full = AssetWhiteBalance(mode: "Auto1", temperature: 5470, fineTune: "+2 / -1")
        let zh = AssetViewerInfoView.whiteBalanceFacts(full, language: .simplifiedChinese)
        #expect(zh.map(\.0) == ["白平衡模式", "色温", "白平衡微调"])
        #expect(zh.map(\.1) == ["自动 1", "5470 K", "+2 / -1"])
        let only = AssetWhiteBalance(mode: "Natural Auto", temperature: nil, fineTune: nil)
        #expect(AssetViewerInfoView.whiteBalanceFacts(only, language: .english).map(\.1) == ["Natural Light Auto"])
        let custom = AssetWhiteBalance(mode: "Custom 3", temperature: nil, fineTune: nil)
        #expect(AssetViewerInfoView.whiteBalanceFacts(custom, language: .simplifiedChinese).map(\.1) == ["自定义 3"])
        let unknown = AssetWhiteBalance(mode: "Camera Mode X", temperature: nil, fineTune: "A-B -3 / G-M -4")
        #expect(AssetViewerInfoView.whiteBalanceFacts(unknown).map(\.1) == ["Camera Mode X", "A-B -3 / G-M -4"])
    }

    /// exif 为合成 JSON 对象，store 为临时 SQLite。返回通过真实账号隔离和缓存回读的详情。
    private func readDetail(exif: String, store: SQLiteLibraryIndexStore) async throws -> AssetDetail {
        let session = AccountSession.fixture
        let timeline = ImmichTimelineRepository(readLoader: { request, operation in
            #expect(operation == "getAssetInfo" && request.httpMethod == "GET")
            let url = try #require(request.url)
            #expect(url.path.hasSuffix("/assets/photo"))
            let json = #"""
            {
              "id":"photo","originalPath":"/synthetic/example.jpg","checksum":"synthetic","exifInfo":\#(exif),
              "createdAt":"2026-11-01T00:00:00Z","fileCreatedAt":"2026-11-01T00:00:00Z","fileModifiedAt":"2026-11-01T00:00:00Z",
              "hasMetadata":true,"isArchived":false,"isEdited":false,"isFavorite":false,"isOffline":false,"isTrashed":false,
              "localDateTime":"2026-11-01T00:00:00Z","originalFileName":"example.jpg","ownerId":"synthetic",
              "type":"IMAGE","updatedAt":"2026-11-01T00:00:00Z","visibility":"timeline"
            }
            """#
            return try (Data(json.utf8), #require(HTTPURLResponse(url: url, statusCode: 200,
                                                                  httpVersion: nil, headerFields: ["Content-Type": "application/json"])))
        })
        await timeline.configure(session: session, activeEndpoint: session.apiURL)
        let reader = CachedAssetDetailReader(source: timeline, store: store)
        await reader.configure(session: session)
        return try await reader.assetDetail(id: "photo")
    }
}
