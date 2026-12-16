import AppKit

// Finder 入口只传递目标应用。原有登录钥匙串助手继续负责凭据，不改变其签名。
let bundle = Bundle.main
guard let helper = bundle.object(forInfoDictionaryKey: "PickerHelper") as? String,
  let target = bundle.object(forInfoDictionaryKey: "PickerTarget") as? String,
  ["resolve", "affinity"].contains(target)
else { exit(1) }
let configuration = NSWorkspace.OpenConfiguration()
configuration.createsNewApplicationInstance = true
configuration.arguments = [target]
NSWorkspace.shared.openApplication(at: URL(fileURLWithPath: helper), configuration: configuration) {
  app, error in
  if let error {
    NSAlert(error: error).runModal()
    exit(1)
  }
  exit(0)
}
RunLoop.main.run()
