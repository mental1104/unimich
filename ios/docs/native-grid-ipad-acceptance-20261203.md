# Native grid physical iPad acceptance, 2026-12-03

The frozen Debug package `/tmp/remmich-native-ipad-20261203.app` was built, signature-verified, installed and launched normally on the wired iPad Pro 11-inch (4th generation), iPadOS 27.3. This pass began after the other chat explicitly released the device. No sampler launch flags or synthetic fixture were used.

Photo open/return, one selection checkmark followed by deselection/cancel, and long-press preview/dismissal were visibly verified. The app was left in ordinary photo browsing. These checks do not certify every asset type or management action.

| Gesture | UTC report time | Intervals | Duration (s) | p95 (ms) | Max (ms) | Over two expected periods | Cell configurations | Process thumbnail views |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Forward drag | 2026-12-03T15:49:57Z | 360 | 3.035 | 8.337 | 41.826 | 1 | 189 | 126 |
| Fast forward fling | 2026-12-03T15:50:27Z | 528 | 5.211 | 24.146 | 78.835 | 44 | 4083 | 230 |
| Reverse fling | 2026-12-03T15:50:59Z | 497 | 4.352 | 8.337 | 66.502 | 9 | 1855 | 279 |
| Short-distance drag | 2026-12-03T15:51:38Z | 378 | 3.168 | 8.337 | 20.932 | 1 | 243 | 279 |

Fast forward and reverse flings visibly exposed a whole-grid blank frame; later observations showed populated tiles again. Blank duration was not measured. Short-distance scrolling showed populated tiles at capture. The performance gate therefore remains open: changing the photo cell host and unifying thumbnail consumers has not eliminated fast-fling blanking.

The raw reports are `/tmp/remmich-native-ipad-scroll-1.json` through `-4.json`, read from the app container at `Library/Application Support/scroll-performance-debug.json`. Dates are fresh and distinct. Each file contains anonymous cadence/work counters, not media identities. Earlier missing-file probes targeted Documents incorrectly; no usable pre-change cadence baseline was collected.

Display-link cadence does not measure image availability or finger-to-screen latency. Remote gesture velocity and cache state differ between windows, so these figures cannot support an improvement percentage, Apple Photos parity, or a controlled FPS claim. Native thumbnail view counts are process lifetime counters. The second sample traversed 4,083 cell configurations and produced a distant known landing; nearby/landing candidate queries remain bounded to 144 prefetch assets. That observation identifies a stress case, not the causal source of blanking.

Next performance gate: correlate visible-image readiness and active/queued thumbnail demand with fast traversal and reversal; validate decoded cache availability and cancellation/priority behavior before changing concurrency or preheat policy. Then repeat controlled warm/cold traversals and physical-touch checks. The broader local-first index/cache architecture and the interrupted corrected simulator test replay are still pending.
