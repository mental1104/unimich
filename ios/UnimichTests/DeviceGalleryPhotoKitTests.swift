import Photos
import Synchronization
import UIKit
import XCTest
@testable import Unimich

/// 仅本轮专用模拟器上的真实 PhotoKit 验收；合成数据由宿主删除该模拟器统一清理。
@MainActor final class DeviceGalleryPhotoKitTests: XCTestCase {
    /// 枚举启动后新增照片，必须由系统变更观察器自动进入时间线，并可离线读取缩略图。
    func testNewPhotoAppearsThroughRealPhotoKitObserverWithoutRemote() async throws {
        #if targetEnvironment(simulator)
            guard ProcessInfo.processInfo.environment["SIMULATOR_DEVICE_NAME"]?.hasPrefix("Unimich ") == true else {
                throw XCTSkip("Use a disposable Unimich session simulator; its library is removed by host cleanup.")
            }
            guard PHPhotoLibrary.authorizationStatus(for: .readWrite) == .authorized else {
                throw XCTSkip("Grant simulator Photos access to the test host before running this opt-in integration test.")
            }
            let session = try AccountSession(apiURL: XCTUnwrap(URL(string: "https://device-gallery.invalid/api")), accessToken: "synthetic",
                                             userID: "20000000-0000-0000-0000-000000000001", userEmail: "synthetic@example.invalid",
                                             name: "Synthetic", isAdmin: false,
                                             serverVersion: .init(major: 3, minor: 4, patch: 2, prerelease: nil))
            let gallery = DeviceGalleryController()
            let timeline = PhotosTimelineStore(reader: PreviewTimelineReader(mode: .empty))
            gallery.didChange = { assets in timeline.updateDeviceAssets(assets) }
            gallery.configure(.init(session: session))
            try await wait { gallery.library.state == .ready }
            let data = try XCTUnwrap(UIGraphicsImageRenderer(size: .init(width: 40, height: 40)).image { context in
                UIColor.systemBlue.setFill(); context.fill(.init(x: 0, y: 0, width: 40, height: 40))
            }.jpegData(compressionQuality: 0.8))
            let created = Mutex<String?>(nil)
            try await PHPhotoLibrary.shared().performChanges { @Sendable in
                let request = PHAssetCreationRequest.forAsset()
                request.creationDate = Date()
                request.addResource(with: .photo, data: data, options: nil)
                created.withLock { $0 = request.placeholderForCreatedAsset?.localIdentifier }
            }
            let localID = try XCTUnwrap(created.withLock { $0 })
            do {
                try await wait { timeline.semanticAssetsSnapshot().contains { $0.deviceIdentity?.localID == localID } }
                let asset = try XCTUnwrap(timeline.semanticAssetsSnapshot().first { $0.deviceIdentity?.localID == localID })
                XCTAssertTrue(asset.isDeviceOnly)
                XCTAssertEqual(GallerySyncState.resolve(identity: asset.deviceIdentity, job: nil, enabled: false,
                                                        connected: false, active: true), .paused)
                let reader = PhotoKitLocalPhotoMediaReader()
                let image = try await reader.thumbnail(for: .init(localIdentifier: localID, modificationDate: asset.deviceIdentity?.modifiedAt,
                                                                  mediaKind: .image), targetPixels: .init(width: 128, height: 128),
                                                       validateContext: {})
                XCTAssertNotNil(image)
                gallery.configure(nil)
                XCTAssertNil(gallery.item(assetID: asset.id))
            } catch {
                gallery.configure(nil)
                throw error
            }
        #else
            throw XCTSkip("Synthetic Photos integration writes are simulator-only.")
        #endif
    }

    // PhotoKit 删除会弹出系统确认，不能由 App 单元测试自动批准。
    // 宿主只删除本轮登记的专用模拟器，连同此处创建的合成照片一起清理。

    /// predicate 等待真实系统事件和异步目录发布；最多等待十秒，超时抛出断言失败。
    private func wait(_ predicate: () -> Bool) async throws {
        for _ in 0 ..< 100 {
            if predicate() {
                return
            }
            try await Task.sleep(for: .milliseconds(100))
        }
        XCTAssertTrue(predicate(), "Expected PhotoKit publication did not arrive")
    }
}
