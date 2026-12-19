import XCTest

/// 在独立DEBUG宿主验证真实搜索视图；全部账号、结果和像素为本地合成资料。
final class SearchAcceptanceUITests: XCTestCase {
    @MainActor func testImmersivePaging() {
        let app = launch()
        submit("synthetic", in: app)
        let first = app.buttons["search-result-search-alpha-1"]
        XCTAssertTrue(first.waitForExistence(timeout: 10))
        first.tap()
        XCTAssertTrue(element("asset-viewer-rendered-pixels-search-alpha-1", in: app).waitForExistence(timeout: 10))
        let back = element("asset-viewer-back", in: app)
        XCTAssertTrue(back.waitForExistence(timeout: 5))
        let center = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        capture("live-viewer", app: app)
        center.tap()
        XCTAssertTrue(back.waitForNonExistence(timeout: 5))
        app.swipeLeft()
        XCTAssertTrue(element("asset-viewer-rendered-pixels-search-alpha-2", in: app).waitForExistence(timeout: 10))
        let still = element("asset-viewer-page-search-alpha-2", in: app)
        XCTAssertTrue(still.waitForExistence(timeout: 5))
        XCTAssertFalse(back.exists)
        capture("live-clean", app: app)
        center.tap()
        XCTAssertTrue(back.waitForExistence(timeout: 5))
        let second = app.buttons["asset-viewer-filmstrip-search-alpha-2"]
        XCTAssertTrue(second.waitForExistence(timeout: 5))
        XCTAssertTrue(second.isSelected)
        app.buttons["asset-viewer-filmstrip-search-alpha-1"].tap()
        let selected = XCTNSPredicateExpectation(predicate: NSPredicate(format: "selected == true"),
                                                  object: app.buttons["asset-viewer-filmstrip-search-alpha-1"])
        XCTAssertEqual(XCTWaiter.wait(for: [selected], timeout: 6), .completed)
        let photo = element("asset-viewer-still-search-alpha-1", in: app)
        XCTAssertTrue(photo.waitForExistence(timeout: 5))
        func expectZoom(_ value: String) {
            let state = XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", value), object: photo)
            XCTAssertEqual(XCTWaiter.wait(for: [state], timeout: 6), .completed)
        }
        center.doubleTap()
        expectZoom("Zoomed")
        center.doubleTap()
        expectZoom("Fit")
    }

    @MainActor func testPhotoContext() {
        let app = launch()
        submit("synthetic", in: app)
        let first = app.buttons["search-result-search-alpha-1"]
        XCTAssertTrue(first.waitForExistence(timeout: 12))
        first.tap()
        XCTAssertTrue(element("asset-viewer-rendered-pixels-search-alpha-1", in: app).waitForExistence(timeout: 10))
        let info = element("asset-viewer-info", in: app)
        XCTAssertTrue(info.waitForExistence(timeout: 10))
        info.tap()
        let camera = element("asset-viewer-camera", in: app)
        XCTAssertTrue(camera.waitForExistence(timeout: 10))
        let start = app.coordinate(withNormalizedOffset: .init(dx: 0.5, dy: 0.36))
        start.press(forDuration: 0.08, thenDragTo: app.coordinate(withNormalizedOffset: .init(dx: 0.5, dy: 0.14)))
        let people = app.buttons.matching(identifier: "photo-person")
        XCTAssertTrue(people.firstMatch.waitForExistence(timeout: 8))
        XCTAssertEqual(people.count, 2)
        let location = element("asset-viewer-location", in: app)
        XCTAssertTrue(location.waitForExistence(timeout: 8))
        XCTAssertTrue(element("asset-viewer-map", in: app).waitForExistence(timeout: 8))
        XCTAssertTrue(app.frame.contains(people.firstMatch.frame))
        XCTAssertTrue(app.frame.contains(location.frame))
        capture("live-context", app: app)
        people.firstMatch.tap()
        let neighbor = app.buttons.matching(identifier: "graph-neighbor").firstMatch
        XCTAssertTrue(neighbor.waitForExistence(timeout: 8))
        let title = app.staticTexts["graph-focus"]
        XCTAssertEqual(title.label, "Alex")
        capture("live-graph", app: app)
        app.buttons["Network"].firstMatch.tap()
        XCTAssertTrue(app.buttons.matching(identifier: "network-node").firstMatch.waitForExistence(timeout: 8))
        capture("live-network", app: app)
        app.buttons["Person"].firstMatch.tap()
        let pair = app.buttons.matching(identifier: "graph-pair").firstMatch
        XCTAssertTrue(pair.waitForExistence(timeout: 6))
        if !pair.isHittable { app.swipeUp() }
        pair.tap()
        let done = app.buttons["pair-done"].firstMatch
        XCTAssertTrue(done.waitForExistence(timeout: 6))
        capture("live-pair", app: app)
        done.tap()
        if !neighbor.isHittable { app.swipeDown() }
        neighbor.tap()
        XCTAssertTrue(title.wait(for: \.label, toEqual: "Robin", timeout: 6))
        capture("live-refocus", app: app)
        app.buttons["Previous person"].firstMatch.tap()
        XCTAssertTrue(title.wait(for: \.label, toEqual: "Alex", timeout: 6))
        app.buttons["Done"].firstMatch.tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 6))
        XCTAssertTrue(people.firstMatch.isHittable)
        XCTAssertTrue(app.frame.contains(location.frame))
        capture("live-returned", app: app)
        location.tap()
        XCTAssertTrue(app.staticTexts["city-title"].firstMatch.waitForExistence(timeout: 8))
        sleep(2)
        capture("live-city", app: app)
        app.buttons["Within 1 km"].firstMatch.tap()
        app.buttons["city-done"].firstMatch.tap()
        XCTAssertTrue(people.firstMatch.waitForExistence(timeout: 6))
    }

    @MainActor func testPhotoDetails() {
        let app = launch()
        submit("synthetic", in: app)
        let first = app.buttons["search-result-search-alpha-1"]
        XCTAssertTrue(first.waitForExistence(timeout: 12))
        first.tap()
        XCTAssertTrue(element("asset-viewer-rendered-pixels-search-alpha-1", in: app).waitForExistence(timeout: 10))
        let info = element("asset-viewer-info", in: app)
        XCTAssertTrue(info.waitForExistence(timeout: 10))
        capture("live-viewer", app: app)
        info.tap()
        capture("live-tap", app: app)
        let camera = element("asset-viewer-camera", in: app)
        XCTAssertTrue(camera.waitForExistence(timeout: 10))
        XCTAssertEqual(camera.label, "NIKON Z 8")
        capture("live-summary", app: app)
        let expand = element("photo-info-expand", in: app)
        if expand.exists { expand.tap() }
        capture("live-expanded", app: app)
        XCTAssertFalse(app.buttons["photo-info-advice"].exists)
        if UIDevice.current.userInterfaceIdiom == .pad {
            XCUIDevice.shared.orientation = .landscapeLeft
            XCTAssertTrue(element("asset-viewer-landscape-split", in: app).waitForExistence(timeout: 8))
            let close = element("photo-info-close", in: app)
            let ready = XCTNSPredicateExpectation(predicate: NSPredicate(format: "hittable == true"), object: close)
            XCTAssertEqual(XCTWaiter.wait(for: [ready], timeout: 8), .completed)
            XCTAssertGreaterThan(app.frame.width, app.frame.height)
            XCTAssertTrue(app.frame.contains(close.frame))
            capture("live-side", app: app)
        }
        element("photo-info-close", in: app).tap()
        XCTAssertTrue(camera.waitForNonExistence(timeout: 5))
        XCTAssertTrue(element("asset-viewer-page-search-alpha-1", in: app).exists)
        XCUIDevice.shared.orientation = .portrait
    }

    @MainActor func testStudio() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["-ui-testing-profile", "-ui-testing-signed-in", "-ui-testing-studio"]
        app.launchEnvironment["REMMICH_UI_TEST_PREFERENCES_SUITE"] = "studio-" + UUID().uuidString
        app.launchEnvironment["REMMICH_UI_TEST_LANGUAGE"] = "zh-Hans"
        app.launch()
        XCTAssertTrue(app.segmentedControls.firstMatch.waitForExistence(timeout: 15))
        func tap(_ id: String) {
            let button = app.buttons[id].firstMatch
            XCTAssertTrue(button.waitForExistence(timeout: 8))
            button.tap()
        }
        if app.buttons["sidebar-account"].exists {
            tap("sidebar-rectangle.on.rectangle.angled")
        } else {
            primaryTab("探索", in: app).tap()
            tap("open-studio")
        }
        XCTAssertTrue(app.buttons["studio-pick"].firstMatch.waitForExistence(timeout: 8))
        capture("studio-home", app: app)
        tap("studio-pick")
        tap("studio-next")
        tap("studio-page")
        tap("studio-candidate")
        capture("studio-choice", app: app)
        tap("studio-save")
        let next = app.buttons["studio-next"].firstMatch
        XCTAssertTrue(next.waitForExistence(timeout: 6))
        XCTAssertEqual(next.label, "完成工作")
        next.tap()
        XCTAssertEqual(next.label, "重新打开")
        capture("studio-done", app: app)
        next.tap()
        XCTAssertEqual(next.label, "完成工作")
        app.segmentedControls.buttons["逐张复盘"].firstMatch.tap()
        tap("studio-next")
        tap("studio-inspect")
        tap("studio-inspect-close")
        tap("studio-save")
        tap("studio-skip")
        tap("studio-back")
        XCTAssertTrue(next.waitForExistence(timeout: 6))
        capture("studio-review", app: app)
    }

    @MainActor func testExploreStories() {
        let app = XCUIApplication()
        app.launchArguments = ["-ui-testing-profile", "-ui-testing-signed-in", "-ui-testing-stories"]
        app.launchEnvironment["REMMICH_UI_TEST_PREFERENCES_SUITE"] = "stories-" + UUID().uuidString
        app.launchEnvironment["REMMICH_UI_TEST_LANGUAGE"] = "zh-Hans"
        app.launch()
        XCTAssertTrue(app.segmentedControls.firstMatch.waitForExistence(timeout: 15))
        if app.buttons["sidebar-account"].exists {
            app.buttons["sidebar-safari"].tap()
        } else {
            primaryTab("探索", in: app).tap()
        }
        let first = app.buttons["story-photo"].firstMatch
        XCTAssertTrue(first.waitForExistence(timeout: 8))
        let hero = app.buttons["topic-featured"].firstMatch
        XCTAssertTrue(hero.waitForExistence(timeout: 5))
        capture("explore-home", app: app)
        hero.tap()
        let tile = app.buttons["topic-photo"].firstMatch
        XCTAssertTrue(tile.waitForExistence(timeout: 8))
        capture("explore-gallery", app: app)
        tile.tap()
        let back = element("asset-viewer-back", in: app)
        XCTAssertTrue(back.waitForExistence(timeout: 8))
        back.tap()
        XCTAssertTrue(tile.waitForExistence(timeout: 5))
        app.navigationBars.buttons.firstMatch.tap()
        XCTAssertTrue(first.waitForExistence(timeout: 5))
        first.tap()
        XCTAssertTrue(app.navigationBars["2021-04-12"].waitForExistence(timeout: 6))
        capture("explore-walk", app: app)
        app.buttons["story-photo"].firstMatch.tap()
        XCTAssertTrue(app.navigationBars["2022-04-12"].waitForExistence(timeout: 6))
        capture("explore-next", app: app)
        app.buttons["story-open"].firstMatch.tap()
        XCTAssertTrue(tile.waitForExistence(timeout: 5))
    }

    /// 手机五项固定主导航，平板在宽窗口使用独立侧栏。账号面板关闭后保留原浏览状态。
    @MainActor func testUnifiedProfileAndLibraryNavigation() {
        let app = launchProfile(language: "en")
        let picker = app.segmentedControls.firstMatch
        XCTAssertTrue(picker.waitForExistence(timeout: 10))
        let wide = app.buttons["sidebar-account"].exists
        if !wide {
            let titles = ["Photos", "Albums", "People", "Map", "Explore"]
            for (left, right) in zip(titles, titles.dropFirst()) {
                XCTAssertLessThan(primaryTab(left, in: app).frame.midX, primaryTab(right, in: app).frame.midX)
            }
            XCTAssertFalse(primaryTab("Me", in: app).exists)
        }
        capture("navigation-photos", app: app)
        picker.buttons["Videos"].tap()
        XCTAssertTrue(element("videos-root", in: app).waitForExistence(timeout: 5))
        capture("navigation-videos", app: app)
        (wide ? app.buttons["sidebar-person.2"] : primaryTab("People", in: app)).tap()
        XCTAssertTrue(element("people-manage-entry", in: app).waitForExistence(timeout: 5))
        capture("navigation-people", app: app)
        (wide ? app.buttons["sidebar-map"] : primaryTab("Map", in: app)).tap()
        let modes = app.segmentedControls["map-modes"]
        XCTAssertTrue(modes.waitForExistence(timeout: 5))
        for title in ["Photos", "Counts", "Heat", "City"] {
            let mode = modes.buttons[title]
            XCTAssertTrue(mode.exists)
            mode.tap()
            XCTAssertTrue(mode.isSelected)
        }
        modes.buttons["Photos"].tap()
        capture("navigation-map", app: app)
        (wide ? app.buttons["sidebar-safari"] : primaryTab("Explore", in: app)).tap()
        XCTAssertTrue(element("explore-root", in: app).waitForExistence(timeout: 5))
        capture("navigation-explore", app: app)
        (wide ? app.buttons["sidebar-video"] : primaryTab("Photos", in: app)).tap()
        XCTAssertTrue(element("videos-root", in: app).waitForExistence(timeout: 5))
        app.buttons[wide ? "sidebar-account" : "account-button"].firstMatch.tap()
        XCTAssertTrue(element("my-language", in: app).waitForExistence(timeout: 5))
        capture("profile-english", app: app)
        app.buttons["Done"].firstMatch.tap()
        XCTAssertTrue(element("videos-root", in: app).waitForExistence(timeout: 5))
        (wide ? app.buttons["sidebar-rectangle.stack"] : primaryTab("Albums", in: app)).tap()
        XCTAssertTrue(element("library-section-picker", in: app).waitForExistence(timeout: 5))
        app.segmentedControls.buttons["Collections"].firstMatch.tap()
        capture("library-collections-english", app: app)
    }

    @MainActor func testConnectionPageWaitsForExplicitCheck() {
        let app = launchProfile(language: "en")
        XCTAssertTrue(app.segmentedControls.firstMatch.waitForExistence(timeout: 15))
        let wide = app.buttons["sidebar-account"].exists
        app.buttons[wide ? "sidebar-account" : "account-button"].firstMatch.tap()
        let entry = app.buttons["Server & Connection"].firstMatch
        XCTAssertTrue(entry.waitForExistence(timeout: 5))
        entry.tap()
        let check = element("connection-check-latency", in: app)
        XCTAssertTrue(check.waitForExistence(timeout: 5))
        XCTAssertTrue(check.isEnabled)
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Response time:")).firstMatch.exists)
        capture("connection-manual-only", app: app)
    }

    @MainActor func testChineseProfileAndExplicitEnglishSwitch() {
        let suite = "profile-language-ui-" + UUID().uuidString
        let app = launchProfile(language: "zh-Hans", preferencesSuite: suite)
        XCTAssertTrue(app.segmentedControls.firstMatch.waitForExistence(timeout: 10))
        let wide = app.buttons["sidebar-account"].exists
        let account = wide ? "sidebar-account" : "account-button"
        if !wide {
            XCTAssertGreaterThan(primaryTab("探索", in: app).frame.midX, primaryTab("地图", in: app).frame.midX)
        }
        app.buttons[account].firstMatch.tap()
        element("my-language", in: app).tap()
        XCTAssertTrue(element("app-language-picker", in: app).waitForExistence(timeout: 5))
        capture("profile-language-chinese", app: app)
        let english = app.buttons["English"]
        XCTAssertTrue(english.waitForExistence(timeout: 5))
        english.tap()
        XCTAssertTrue(element("app-language-settings", in: app).exists)
        capture("profile-language-switched-english", app: app)
        app.terminate()
        let restored = launchProfile(language: nil, preferencesSuite: suite)
        XCTAssertTrue(restored.buttons[account].firstMatch.waitForExistence(timeout: 10))
        if !wide {
            XCTAssertTrue(primaryTab("Photos", in: restored).exists)
        }
    }

    @MainActor private func primaryTab(_ title: String, in app: XCUIApplication) -> XCUIElement {
        let buttons = app.tabBars.firstMatch.exists ? app.tabBars.firstMatch.buttons : app.buttons
        return buttons.matching(NSPredicate(format: "label == %@ AND identifier != %@", title, "BackButton")).firstMatch
    }

    /// language仅在显式DEBUG宿主中设置应用偏好；nil保留上次选择以验证重启恢复。
    @MainActor private func launchProfile(language: String?, preferencesSuite: String = "profile-ui-" + UUID().uuidString) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-ui-testing-profile", "-ui-testing-signed-in"]
        app.launchEnvironment["REMMICH_UI_TEST_PREFERENCES_SUITE"] = preferencesSuite
        if let language {
            app.launchEnvironment["REMMICH_UI_TEST_LANGUAGE"] = language
        }
        app.launch()
        return app
    }

    /// 单个断言失败即停止，避免后续手势污染首个失败证据。
    override func setUpWithError() throws {
        continueAfterFailure = false
    }

    /// 空白页不得出现演示结果；执行查询后沿用原生查看器打开合成像素。
    @MainActor func testBlankSearchAndViewer() {
        let app = launch()
        XCTAssertTrue(element("search-empty-state", in: app).waitForExistence(timeout: 5))
        XCTAssertFalse(element("search-loaded-count", in: app).exists)
        XCTAssertEqual(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'search-result-'")).count, 0)
        submit("synthetic", in: app)
        assertLabel("Loaded 2 items", identifier: "search-loaded-count", in: app)
        let first = app.buttons["search-result-search-alpha-1"]
        let second = app.buttons["search-result-search-alpha-2"]
        XCTAssertTrue(first.isHittable)
        XCTAssertLessThan(abs(first.frame.width - first.frame.height), 1)
        XCTAssertLessThan(abs(second.frame.width - second.frame.height), 1)
        XCTAssertFalse(first.frame.intersects(second.frame))
        capture("search-results-portrait", app: app)
        first.tap()
        XCTAssertTrue(element("asset-viewer-page-search-alpha-1", in: app).waitForExistence(timeout: 5))
        XCTAssertTrue(element("asset-viewer-rendered-pixels-search-alpha-1", in: app).waitForExistence(timeout: 10))
        capture("search-native-viewer", app: app)
    }

    /// 左滑选胶片条左邻、右滑选右邻；下滑仍返回当前资源，不能反向切换。
    @MainActor func testSwipeDirectionsFollowThumbnailNeighborsAndDismissCurrentPhoto() {
        assertSwipeDirections(landscape: false)
    }

    @MainActor func testLandscapeSwipeDirectionsFollowThumbnailNeighborsAndDismissCurrentPhoto() {
        assertSwipeDirections(landscape: true)
    }

    @MainActor private func assertSwipeDirections(landscape: Bool) {
        let app = launch()
        XCUIDevice.shared.orientation = landscape ? .landscapeLeft : .portrait
        submit("synthetic", in: app)
        let first = app.buttons["search-result-search-alpha-1"]
        let second = app.buttons["search-result-search-alpha-2"]
        XCTAssertTrue(first.waitForExistence(timeout: 5))
        first.tap()
        XCTAssertTrue(element("asset-viewer-rendered-pixels-search-alpha-1", in: app).waitForExistence(timeout: 10))
        let left = app.buttons["asset-viewer-filmstrip-search-alpha-2"]
        let right = app.buttons["asset-viewer-filmstrip-search-alpha-1"]
        XCTAssertTrue(left.waitForExistence(timeout: 5))
        XCTAssertLessThan(left.frame.midX, right.frame.midX)
        func expectSelected(_ button: XCUIElement) {
            let selected = XCTNSPredicateExpectation(predicate: NSPredicate(format: "selected == true"), object: button)
            XCTAssertEqual(XCTWaiter.wait(for: [selected], timeout: 5), .completed)
        }
        app.swipeLeft()
        expectSelected(left)
        XCTAssertFalse(right.isSelected)
        capture("viewer-left-swipe-left-photo", app: app)
        app.swipeRight()
        expectSelected(right)
        XCTAssertFalse(left.isSelected)
        capture("viewer-right-swipe-right-photo", app: app)
        app.swipeLeft()
        expectSelected(left)
        XCTAssertTrue(element("asset-viewer-rendered-pixels-search-alpha-2", in: app).waitForExistence(timeout: 10))
        capture("viewer-current-photo-before-return", app: app)
        app.swipeDown()
        let dismissed = XCTNSPredicateExpectation(predicate: NSPredicate(format: "exists == false"),
                                                  object: element("asset-viewer-back", in: app))
        XCTAssertEqual(XCTWaiter.wait(for: [dismissed], timeout: 5), .completed)
        XCTAssertTrue(first.isHittable && second.isHittable)
        XCTAssertFalse(first.frame.intersects(second.frame))
        capture("viewer-current-photo-returned-grid", app: app)
    }

    @MainActor func testDirectPhotoPullDownAndReopen() {
        let app = launch()
        submit("synthetic", in: app)
        for id in ["search-alpha-1", "search-alpha-2", "search-alpha-1"] {
            let tile = app.buttons["search-result-\(id)"]
            XCTAssertTrue(tile.waitForExistence(timeout: 5))
            tile.tap()
            XCTAssertTrue(element("asset-viewer-rendered-pixels-\(id)", in: app).waitForExistence(timeout: 10))
            capture("direct-open-\(id)", app: app)
            app.swipeDown()
            XCTAssertTrue(element("asset-viewer-back", in: app).waitForNonExistence(timeout: 3))
            XCTAssertTrue(tile.isHittable)
        }
        capture("direct-return-grid", app: app)
    }

    @MainActor func testPendingNextPhotoCanDismissWithoutWaitingForPreparation() {
        assertPendingPhotoDismissal(landscape: false)
    }

    @MainActor func testLandscapePendingNextPhotoCanDismissWithoutWaitingForPreparation() {
        assertPendingPhotoDismissal(landscape: true)
    }

    /// 下一张缓存/预览挂起60秒，翻页后直接下滑，不等待像素或详情加载。
    @MainActor private func assertPendingPhotoDismissal(landscape: Bool) {
        let app = launch(extraArguments: ["-ui-testing-viewer-pending-preparation"])
        XCUIDevice.shared.orientation = landscape ? .landscapeLeft : .portrait
        submit("synthetic", in: app)
        let first = app.buttons["search-result-search-alpha-1"]
        let second = app.buttons["search-result-search-alpha-2"]
        XCTAssertTrue(first.waitForExistence(timeout: 5))
        first.tap()
        XCTAssertTrue(element("asset-viewer-rendered-pixels-search-alpha-1", in: app).waitForExistence(timeout: 10))
        app.swipeLeft()
        XCTAssertTrue(app.buttons["asset-viewer-filmstrip-search-alpha-2"].isSelected)
        capture("pending-next-photo-before-dismissal", app: app)
        app.swipeDown()
        let dismissed = XCTNSPredicateExpectation(predicate: NSPredicate(format: "exists == false"),
                                                  object: element("asset-viewer-back", in: app))
        XCTAssertEqual(XCTWaiter.wait(for: [dismissed], timeout: 3), .completed)
        XCTAssertTrue(first.isHittable && second.isHittable)
        capture("pending-next-photo-dismissed-before-preparation", app: app)
    }

    /// 首次续页失败必须保留首屏；显式重试后按ID去重，不能显示重复照片。
    @MainActor func testPaginationFailureRetry() {
        let app = launch()
        submit("retry", in: app)
        assertLabel("Loaded 1 items", identifier: "search-loaded-count", in: app)
        reveal(app.buttons["search-load-more"], in: app)
        app.buttons["search-load-more"].tap()
        XCTAssertTrue(element("search-error", in: app).waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["search-result-search-alpha-1"].exists)
        app.buttons["search-retry"].tap()
        assertLabel("Loaded 2 items", identifier: "search-loaded-count", in: app)
        XCTAssertEqual(app.buttons.matching(identifier: "search-result-search-alpha-1").count, 1)
        XCTAssertTrue(app.buttons["search-result-search-alpha-2"].exists)
        XCTAssertFalse(element("search-error", in: app).exists)
        capture("search-page-retry", app: app)
    }

    /// 筛选改变真实查询；横竖屏与键盘开启时搜索入口仍应处于可交互窗口内。
    @MainActor func testFavoriteFilterRotationAndKeyboard() {
        let app = launch()
        submit("synthetic", in: app)
        assertLabel("Loaded 2 items", identifier: "search-loaded-count", in: app)
        app.buttons["Filters"].tap()
        let favorites = app.switches["search-favorites"]
        reveal(favorites, in: app)
        favorites.tap()
        assertLabel("Loaded 1 items", identifier: "search-loaded-count", in: app)
        XCTAssertFalse(app.buttons["search-result-search-alpha-2"].exists)
        XCUIDevice.shared.orientation = .landscapeLeft
        let field = searchField(in: app)
        field.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        XCTAssertTrue(field.isHittable)
        XCTAssertTrue(app.frame.contains(field.frame))
        XCTAssertFalse(app.keyboards.firstMatch.frame.intersects(field.frame))
        capture("search-landscape-keyboard", app: app)
        XCUIDevice.shared.orientation = .portrait
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertTrue(field.isHittable)
        XCTAssertTrue(app.frame.contains(field.frame))
        XCTAssertFalse(app.keyboards.firstMatch.frame.intersects(field.frame))
        capture("search-portrait-keyboard", app: app)
    }

    /// 等待旧请求进入，再切换账号并等到旧响应实际返回，证明代际发布隔离。
    @MainActor func testAccountSwitchRejectsLateResponse() {
        let app = launch()
        submit("late", in: app)
        assertLabel("started late", identifier: "search-test-request", in: app)
        dismissSearchIfAccountHidden(in: app)
        app.buttons["account-button"].tap()
        assertLabel("Synthetic account beta", identifier: "search-test-account", in: app)
        submit("synthetic", in: app)
        XCTAssertTrue(app.buttons["search-result-search-beta-1"].waitForExistence(timeout: 5))
        assertLabel("completed", identifier: "search-test-retired", in: app)
        XCTAssertFalse(app.buttons["search-result-search-alpha-9"].exists)
        XCTAssertTrue(app.buttons["search-result-search-beta-1"].exists)
        assertLabel("Loaded 2 items", identifier: "search-loaded-count", in: app)
        capture("search-account-generation", app: app)
    }

    /// 服务返回空页与错误分开展示；错误不能被错误包装成没有结果。
    @MainActor func testEmptyAndErrorStates() {
        let app = launch()
        submit("empty", in: app)
        XCTAssertTrue(app.staticTexts["No results"].waitForExistence(timeout: 5))
        submit("error", in: app)
        XCTAssertTrue(element("search-error", in: app).waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["search-retry"].exists)
        capture("search-explicit-error", app: app)
    }

    /// 返回仅合成签入的应用；独立偏好suite避免读写普通账号设置，测试结束由runner终止进程。
    @MainActor private func launch(extraArguments: [String] = []) -> XCUIApplication {
        XCUIDevice.shared.orientation = .portrait
        let app = XCUIApplication()
        app.launchArguments = ["-ui-testing-signed-in", "-ui-testing-search", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + extraArguments
        app.launchEnvironment["REMMICH_UI_TEST_PREFERENCES_SUITE"] = "search-ui-\(UUID().uuidString)"
        app.launch()
        return app
    }

    /// identifier是稳定可访问性ID；返回跨SwiftUI元素类型的首个匹配项。
    @MainActor private func element(_ identifier: String, in app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: identifier).firstMatch
    }

    /// identifier和精确label合成一次远程查询，再等待其存在，保留原10秒及完整成功条件。
    /// 分别读取exists/label会请求两次AX快照：首快照已匹配也可能被第二次读取耗尽等待预算。
    @MainActor private func assertLabel(_ label: String, identifier: String, in app: XCUIApplication) {
        let item = app.descendants(matching: .any).matching(identifier: identifier)
            .matching(NSPredicate(format: "label == %@", label)).firstMatch
        let predicate = NSPredicate(format: "exists == true")
        expectation(for: predicate, evaluatedWith: item)
        waitForExpectations(timeout: 10)
    }

    /// 返回系统searchable字段，必要时下拉展开导航栏；找不到即在本方法失败。
    @MainActor private func searchField(in app: XCUIApplication) -> XCUIElement {
        let field = app.searchFields.firstMatch
        for _ in 0 ..< 8 {
            if field.isHittable {
                break
            }
            app.swipeDown()
        }
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertTrue(field.isHittable)
        return field
    }

    /// 输入纯合成场景名；清除旧文本并提交以收起键盘，不触发正常登录入口。
    @MainActor private func submit(_ query: String, in app: XCUIApplication) {
        let field = searchField(in: app)
        field.tap()
        if let value = field.value as? String, !value.isEmpty, value != field.placeholderValue {
            field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: value.count))
        }
        field.typeText(query + "\n")
    }

    /// 搜索激活会隐藏导航栏账号入口；先点平板固定退出入口，再兼容原生Close和旧Cancel/close，不释放late响应gate。
    /// app仍是合成宿主；调用后保留原account按钮点击与所有账号代际断言，缺入口照常失败。
    @MainActor private func dismissSearchIfAccountHidden(in app: XCUIApplication) {
        guard !app.buttons["account-button"].isHittable else { return }
        if app.buttons["search-dismiss"].exists {
            app.buttons["search-dismiss"].tap()
        } else if app.buttons["Cancel"].exists {
            app.buttons["Cancel"].tap()
        } else if app.buttons["Close"].exists {
            app.buttons["Close"].tap()
        } else if app.buttons["close"].exists {
            app.buttons["close"].tap()
        }
    }

    /// 在有限次数滚动内露出指定元素；无限滚动会掩盖布局回归，因此失败即报告。
    @MainActor private func reveal(_ item: XCUIElement, in app: XCUIApplication) {
        for _ in 0 ..< 6 {
            if item.isHittable {
                return
            }
            app.swipeUp()
        }
        XCTAssertTrue(item.isHittable)
    }

    /// 保存当前设备和方向的截图到xcresult；name仅使用无私人资料的固定场景名。
    @MainActor private func capture(_ name: String, app: XCUIApplication) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
