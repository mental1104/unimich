import AppKit

let expected = URL(fileURLWithPath: CommandLine.arguments[1]).standardizedFileURL
for app in NSRunningApplication.runningApplications(withBundleIdentifier: "local.unimich.editor-picker") {
  guard app.bundleURL?.standardizedFileURL.path == expected.path, app.terminate() else { exit(1) }
  for _ in 0..<50 where !app.isTerminated {
    RunLoop.current.run(until: Date().addingTimeInterval(0.1))
  }
  if !app.isTerminated {
    fputs("Finish the active transfer before upgrading.\n", stderr)
    exit(1)
  }
}
