import Foundation
import Testing
@testable import Unimich

struct RootPageSwipePolicyTests {
    @Test @MainActor func bottomPullLeavesTapsHorizontalSwipesAndGridScrollAlone() {
        for bottom in [CGFloat(720), CGFloat(1024)] {
            #expect(PhotosBottomPullPolicy.opensSearch(start: bottom - 20, bottom: bottom, dx: 4, dy: -52))
            #expect(!PhotosBottomPullPolicy.opensSearch(start: bottom - 45, bottom: bottom, dx: 0, dy: -90))
            #expect(!PhotosBottomPullPolicy.opensSearch(start: bottom - 3, bottom: bottom, dx: 0, dy: 0))
            #expect(!PhotosBottomPullPolicy.opensSearch(start: bottom - 3, bottom: bottom, dx: 70, dy: -45))
            #expect(!PhotosBottomPullPolicy.opensSearch(start: bottom - 3, bottom: bottom, dx: 0, dy: 90))
        }
    }

    @Test @MainActor func preparingOpeningTabsLeavesPhotosActive() {
        let state = NativeTabContentActivationState()
        state.prepare(.videos)
        state.prepare(.albums)
        state.prepare(.library)
        state.prepare(.search)

        #expect(state.activeDestination == .photos)
        #expect(state.isHydrated(.videos))
        #expect(state.isHydrated(.albums))
        #expect(state.isHydrated(.library))
        #expect(state.isHydrated(.search))
    }

    @Test func expandedProfileBlocksDraggingButRetainsAnimatedTabTaps() {
        #expect(!RootPageSwipePolicy.allowsPaging(viewerPresented: false, hasNavigationDestination: false,
                                                  librarySelected: true, libraryAccountPresented: true))
        #expect(NativeTabPageAnimationPolicy.allowsTap(viewerPresented: false, reduceMotion: false))
        #expect(!NativeTabPageAnimationPolicy.allowsTap(viewerPresented: true, reduceMotion: false))
        #expect(!NativeTabPageAnimationPolicy.allowsTap(viewerPresented: false, reduceMotion: true))
    }

    @Test func retainedLibraryProfileOnlyBlocksPagingWhileLibraryIsSelected() {
        // Reproduce: Library -> expand Profile -> tap Photos -> return to Library.
        for librarySelected in [true, false, true] {
            #expect(RootPageSwipePolicy.allowsPaging(
                viewerPresented: false,
                hasNavigationDestination: false,
                librarySelected: librarySelected,
                libraryAccountPresented: true
            ) == !librarySelected)
        }
    }

    @Test func closingLibraryProfileRestoresPagingOnLibrary() {
        #expect(RootPageSwipePolicy.allowsPaging(
            viewerPresented: false,
            hasNavigationDestination: false,
            librarySelected: true,
            libraryAccountPresented: false
        ))
    }

    @Test func viewerStillOwnsGesturesAfterLeavingAnExpandedLibraryProfile() {
        #expect(!RootPageSwipePolicy.allowsPaging(
            viewerPresented: true,
            hasNavigationDestination: false,
            librarySelected: false,
            libraryAccountPresented: true
        ))
    }

    @Test func pushedDetailStillOwnsGesturesAfterLeavingAnExpandedLibraryProfile() {
        #expect(!RootPageSwipePolicy.allowsPaging(
            viewerPresented: false,
            hasNavigationDestination: true,
            librarySelected: false,
            libraryAccountPresented: true
        ))
    }
}
