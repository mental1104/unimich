import CoreGraphics
import Foundation
import Testing
@testable import Unimich

@Suite("Continuous photo density")
nonisolated struct TimelinePhotoDensityTests {
    @Test func phoneLadderHasOnlyIndividualPhotosAndStopsAtBothEnds() {
        let ladder = TimelineSemanticScale.photoDensities
        #expect(ladder.compactMap(\.photoColumns) == [1, 3, 5, 10])
        #expect(ladder.first?.adjacent(coarser: false) == nil)
        #expect(ladder.last?.adjacent(coarser: true) == nil)
        for index in ladder.indices {
            #expect(ladder[index].isAssets)
            if index + 1 < ladder.count {
                #expect(ladder[index].adjacent(coarser: true) == ladder[index + 1])
                #expect(ladder[index + 1].adjacent(coarser: false) == ladder[index])
            }
        }
    }

    @Test func padUsesContentWidthIncludingSplitView() {
        let phone = TimelineSemanticScale.photoDensities.compactMap { $0.photoColumnCount(size: .init(width: 393, height: 852), isPhone: true) }
        let split = TimelineSemanticScale.photoDensities.compactMap { $0.photoColumnCount(size: .init(width: 480, height: 1000), isPhone: false) }
        let pad = TimelineSemanticScale.photoDensities(size: .init(width: 834, height: 1194), isPhone: false).compactMap { $0.photoColumnCount(size: .init(width: 834, height: 1194), isPhone: false) }
        #expect(split == phone)
        #expect(pad == [1, 4, 10])
    }

    @Test func defaultDensityAndPreferenceUpgradeKeepExplicitChoices() throws {
        let name = "density-upgrade-" + UUID().uuidString
        let preferences = try #require(UserDefaults(suiteName: name))
        defer { preferences.removePersistentDomain(forName: name) }
        let selected = TimelineSemanticScale.restorePhotoDensity(in: preferences)
        #expect(selected.photoColumnCount(size: .init(width: 393, height: 852), isPhone: true) == 5)
        #expect(selected.photoColumnCount(size: .init(width: 834, height: 1194), isPhone: false) == 10)
        #expect(selected.photoColumnCount(size: .init(width: 1194, height: 834), isPhone: false) == 10)
        preferences.removeObject(forKey: TimelineSemanticScale.photoDensityPreferenceKey)
        preferences.set(TimelineSemanticScale.photo3.rawValue, forKey: "Timeline.photoDensity.v1")
        #expect(TimelineSemanticScale.restorePhotoDensity(in: preferences) == .photo5)
        preferences.removeObject(forKey: TimelineSemanticScale.photoDensityPreferenceKey)
        preferences.set(TimelineSemanticScale.photo30.rawValue, forKey: "Timeline.photoDensity.v1")
        #expect(TimelineSemanticScale.restorePhotoDensity(in: preferences) == .photo10)
        for legacy in [TimelineSemanticScale.photo15, .photo30] {
            preferences.set(legacy.rawValue, forKey: TimelineSemanticScale.photoDensityPreferenceKey)
            #expect(TimelineSemanticScale.restorePhotoDensity(in: preferences) == .photo10)
            #expect(preferences.integer(forKey: TimelineSemanticScale.photoDensityPreferenceKey) == TimelineSemanticScale.photo10.rawValue)
        }
        preferences.set(TimelineSemanticScale.photo1.rawValue, forKey: TimelineSemanticScale.photoDensityPreferenceKey)
        #expect(TimelineSemanticScale.restorePhotoDensity(in: preferences) == .photo1)
    }

    @Test func everyWindowAndLegacyDenseChoiceStopsAtTenActualColumns() {
        for phone in [false, true] {
            for width in [320.0, 480, 599, 600, 834, 1000, 1194] {
                let size = CGSize(width: width, height: 1000)
                let ladder = TimelineSemanticScale.photoDensities(size: size, isPhone: phone)
                let columns = ladder.compactMap { $0.photoColumnCount(size: size, isPhone: phone) }
                #expect(columns == columns.sorted() && Set(columns).count == columns.count)
                #expect(columns.max() == 10)
                #expect(ladder.last?.adjacentPhotoDensity(coarser: true, size: size, isPhone: phone) == nil)
                for legacy in [TimelineSemanticScale.photo15, .photo30] {
                    #expect(legacy.photoColumnCount(size: size, isPhone: phone) == 10)
                    #expect(legacy.constrainedPhotoDensity == .photo10)
                }
            }
        }
        #expect(TimelineSemanticScale.photo10.adjacentPhotoDensity(coarser: false, size: .init(width: 1194, height: 834), isPhone: false) == .photo3)
    }

    @Test(arguments: TimelineSemanticScale.photoDensities)
    func continuousRowsKeepAllIdentitiesAndTouchWithoutDateGaps(_ scale: TimelineSemanticScale) throws {
        let assets = (0 ..< 137).map { index in
            let date = Date(timeIntervalSince1970: 1_767_225_600 + Double(index) * 86400)
            return TimelineAssetSummary(id: "density-\(index)", ownerID: "owner", capturedAt: date, uploadedAt: date,
                                        localOffsetHours: 0, mediaKind: .image, durationMilliseconds: nil, aspectRatio: 1,
                                        isFavorite: false, visibility: .timeline, livePhotoVideoID: nil, stack: nil,
                                        projectionType: nil, thumbhash: nil, thumbnailRevision: date)
        }
        let catalog = TimelineSemanticCatalog(assets: assets)
        let layout = TimelineSemanticProjection.complete(catalog: catalog, scale: scale, size: .init(width: 393, height: 852), isPhone: true, dark: false)
        #expect(layout.items.count == assets.count)
        let headers = layout.items.filter(\.isHeader)
        #expect(headers.isEmpty)
        #expect(layout.items.map(\.id) == catalog.assets.map(\.presentationID))
        let columns = try #require(scale.photoColumns)
        for row in stride(from: 0, to: layout.items.count, by: columns) {
            let end = min(layout.items.count, row + columns)
            #expect(layout.items[row].frame.minX == 0)
            for column in row + 1 ..< end {
                #expect(layout.items[column - 1].frame.maxX == layout.items[column].frame.minX)
                #expect(layout.items[column - 1].frame.minY == layout.items[column].frame.minY)
            }
            if end < layout.items.count {
                #expect(layout.items[row].frame.maxY == layout.items[end].frame.minY)
            }
        }
    }

    @Test func visibleDatesUseWallDaysAndIgnoreInputOrder() throws {
        let dates = try ["2026-01-31T23:30:00Z", "2026-02-02T01:00:00Z", "2026-02-01T12:00:00Z"].map {
            try #require(ISO8601DateFormatter().date(from: $0))
        }
        let range = try #require(TimelineVisiblePhotoDates(dates: Array(dates.reversed())))
        #expect(range.start == ISO8601DateFormatter().date(from: "2026-01-31T00:00:00Z"))
        #expect(range.end == ISO8601DateFormatter().date(from: "2026-02-02T00:00:00Z"))
        #expect(TimelineVisiblePhotoDates(dates: []) == nil)
    }
}
