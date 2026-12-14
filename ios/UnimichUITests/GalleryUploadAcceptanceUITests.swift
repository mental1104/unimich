import XCTest

final class GalleryUploadAcceptanceUITests: XCTestCase {
    @MainActor func testFailureAboveQueueDisappearsAfterRetry() {
        let app = launch()
        let sync = app.buttons["gallery-library-sync"]
        let select = app.buttons["timeline-select-toggle"]
        XCTAssertTrue(sync.waitForExistence(timeout: 10))
        XCTAssertLessThan(sync.frame.midX, select.frame.midX)
        capture("gallery-toolbar", app)
        sync.tap()
        let failed = app.staticTexts["Failed uploads"]
        let queue = app.staticTexts["Upload queue"]
        XCTAssertTrue(failed.waitForExistence(timeout: 5))
        XCTAssertTrue(queue.exists)
        XCTAssertLessThan(failed.frame.midY, queue.frame.midY)
        XCTAssertTrue(app.buttons["Retry"].exists)
        XCTAssertFalse(app.staticTexts["All uploads complete"].exists)
        capture("gallery-upload-queues", app)
        app.buttons["Retry"].tap()
        XCTAssertTrue(failed.waitForNonExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["No failed uploads"].exists)
        XCTAssertTrue(queue.exists)
        XCTAssertFalse(app.staticTexts["All uploads complete"].exists)
    }

    @MainActor func testLongQueueFiltersAndRetainsPositionAfterInspectingLastItem() {
        let app = launch(extra: ["-gallery-uploads-long", "-gallery-uploads-open"])
        let all = app.buttons["gallery-all-uploads"]
        XCTAssertTrue(all.waitForExistence(timeout: 10))
        XCTAssertFalse(app.staticTexts["Failed uploads"].exists)
        XCTAssertFalse(app.buttons["gallery-backup-item-6"].exists)
        capture("gallery-long-queue", app)
        all.tap()
        XCTAssertTrue(app.buttons["Waiting 71"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["All 72"].exists)
        XCTAssertTrue(app.buttons["Active 1"].exists)
        app.buttons["Waiting 71"].tap()
        let jump = app.buttons["gallery-queue-jump"]
        XCTAssertTrue(jump.waitForExistence(timeout: 5))
        jump.tap()
        let last = app.buttons["gallery-backup-item-71"]
        XCTAssertTrue(last.waitForExistence(timeout: 5))
        capture("gallery-queue-tail", app)
        last.tap()
        XCTAssertTrue(app.staticTexts["Queue position"].waitForExistence(timeout: 5))
        app.navigationBars.buttons["BackButton"].firstMatch.tap()
        XCTAssertTrue(last.waitForExistence(timeout: 5))
        XCTAssertTrue(last.isHittable)
    }

    @MainActor func testCompletedUploads() {
        let app = launch(extra: ["-gallery-uploads-complete"])
        app.buttons["gallery-library-sync"].tap()
        XCTAssertTrue(app.staticTexts["All uploads complete"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["No waiting uploads"].exists)
        XCTAssertFalse(app.staticTexts["Failed uploads"].exists)
        capture("gallery-uploads-complete", app)
        // 宽屏系统会把检查栏的展开状态保留至下次启动。
        app.buttons["Done"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["All uploads complete"].waitForNonExistence(timeout: 5))
    }

    @MainActor private func launch(extra: [String] = []) -> XCUIApplication {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["-ui-testing-gallery-uploads", "-remmich-app-language", "en", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + extra
        app.launch()
        return app
    }

    @MainActor private func capture(_ name: String, _ app: XCUIApplication) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
