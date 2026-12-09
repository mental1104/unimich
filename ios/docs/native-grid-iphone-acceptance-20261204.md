# Native grid physical iPhone acceptance, 2026-12-04

The same frozen signed package used on iPad, `/tmp/remmich-native-ipad-20261203.app`, was covered onto the iPhone 15 Pro, iOS 27.3, and launched normally. Device-family and target provisioning checks passed; strict signature validation passed. Installation and launch receipts are `/tmp/remmich-native-iphone-install.json` and `/tmp/remmich-native-iphone-launch.json`. One matching-settings file and the backup diagnostic witness were byte-identical across installation before launch; this is not a full database audit.

The user confirmed no concurrent device operation after an unexpected system-widget frame. Testing then resumed: the previously selected tile and selected-count-one state were visible, cancel returned to ordinary browsing, and long-press preview/dismissal worked. Earlier a matching photo detail and explicit return to the original grid were observed. Some earlier remote captures were black or showed unexpected system UI, so they are not attributed to an app crash or a proven return bug. The device remained unlocked and the app process existed during the black capture.

| Gesture | UTC report time | Intervals | Duration (s) | p95 (ms) | Max (ms) | Over two expected periods | Cell configurations | Process thumbnail views |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Short drag | 2026-12-03T16:01:39Z | 284 | 3.101 | 16.670 | 45.021 | 1 | 190 | 115 |
| Forward fling | 2026-12-03T16:02:10Z | 348 | 3.584 | 16.670 | 16.670 | 0 | 438 | 150 |
| Reverse fling | 2026-12-03T16:02:29Z | 172 | 1.667 | 16.670 | 26.025 | 2 | 580 | 157 |
| Longer forward fling | 2026-12-03T16:02:58Z | 383 | 3.956 | 16.670 | 40.394 | 3 | 873 | 174 |

All four timestamps are fresh and distinct (December 4, 00:01–00:02 Asia/Shanghai). Raw files are `/tmp/remmich-native-iphone-scroll-1.json` through `-4.json`, from `Library/Application Support/scroll-performance-debug.json`. The previously retrieved five-interval 04:05Z sample was stale and excluded.

Captured forward/reverse frames showed populated images. No whole-grid blank frame was captured in these four scroll windows, but some individual tiles remained missing or showed retry, and a partial row was empty during the longer fling before a later populated settled frame. This does not prove blank-free scrolling. The iPad pass independently reproduced whole-grid blanking. Remote gesture velocity, traversal, device geometry and cache readiness differ, so there is no controlled device comparison, before/after improvement percentage, physical-touch latency or Apple Photos parity claim. Display-link cadence measures callbacks rather than image readiness.

The app was left in ordinary photo browsing. No share/export/delete/favorite action, backup start, cache purge or uninstall was performed. No product-code change, rebuild, push, merge or server deployment was made during this pass. Next gate remains tracing image readiness, thumbnail scheduling/cancellation and cache availability during fast traversal and reversal.
