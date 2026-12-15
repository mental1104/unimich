import Foundation
import Testing
@testable import Unimich

struct ExplorePlaceLayoutTests {
    @Test func narrowWindowsKeepTheCompactOverview() {
        #expect(ExplorePlaceLayout(width: 599, accessibility: false) == nil)
        #expect(ExplorePlaceLayout(width: .infinity, accessibility: false) == nil)
    }

    @Test(arguments: [CGFloat(600), 802, 959, 960, 1162], [false, true])
    func cardsFillTwoRowsWithinTheAvailableWidth(width: CGFloat, accessibility: Bool) throws {
        let layout = try #require(ExplorePlaceLayout(width: width, accessibility: accessibility))
        #expect(layout.columns == (accessibility ? 2 : (width < 960 ? 3 : 4)))
        #expect(layout.limit == 2 * layout.columns)
        #expect(abs(layout.itemWidth * CGFloat(layout.columns) + 12 * CGFloat(layout.columns - 1) - width) < 0.01)
    }
}
