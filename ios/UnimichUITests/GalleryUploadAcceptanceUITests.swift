import XCTest

final class GalleryUploadAcceptanceUITests: XCTestCase {
    @MainActor func testToolbarAndTwoColumns() {
        let app = launch()
        let sync = app.buttons["gallery-library-sync"]
        let select = app.buttons["timeline-select-toggle"]
        XCTAssertTrue(sync.waitForExistence(timeout: 10))
        XCTAssertLessThan(sync.frame.midX, select.frame.midX)
        capture("gallery-toolbar", app)
        sync.tap()
        XCTAssertTrue(app.staticTexts["Waiting uploads"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Failed uploads"].exists)
        XCTAssertLessThan(app.staticTexts["Waiting uploads"].frame.midX, app.staticTexts["Failed uploads"].frame.midX)
        XCTAssertTrue(app.buttons["Retry"].exists)
        XCTAssertFalse(app.staticTexts["Total"].exists)
        XCTAssertFalse(app.otherElements["gallery-uploads-complete"].exists)
        capture("gallery-upload-queues", app)
        app.buttons["Retry"].tap()
        XCTAssertTrue(app.staticTexts["No failed uploads"].waitForExistence(timeout: 5))
    }

    @MainActor func testCompletedUploads() {
        let app = launch(complete: true)
        app.buttons["gallery-library-sync"].tap()
        XCTAssertTrue(app.staticTexts["All uploads complete"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["No waiting uploads"].exists)
        capture("gallery-uploads-complete", app)
    }

    @MainActor private func launch(complete: Bool = false) -> XCUIApplication {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["-ui-testing-gallery-uploads", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        if complete {
            app.launchArguments.append("-gallery-uploads-complete")
        }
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
