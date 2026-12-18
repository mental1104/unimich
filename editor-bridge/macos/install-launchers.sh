#!/bin/sh
# 在已有钥匙串助手的 Mac 安装统一入口和两个兼容入口。参数是受信任的本机助手路径。
set -eu
cd "$(dirname "$0")"
helper=${1:?provide absolute path to the existing UnimichPicker.app}
case "$helper" in /*/UnimichPicker.app) ;; *) exit 1 ;; esac
test -x "$helper/Contents/MacOS/UnimichPicker"
test -x "$helper/../../editor-bridge"
test -x "$helper/../../Unimich Picker.app/Contents/MacOS/Picker"
root="$(cd ../.. && pwd)/.cache/editor-bridge"
export CLANG_MODULE_CACHE_PATH="$root/swift-modules"
mkdir -p "$root/build" "$HOME/Applications"
xcrun swiftc Launcher.swift -o "$root/build/Launcher"
for target in auto resolve affinity; do
  case "$target" in auto) name="Unimich 素材中心";; resolve) name="Unimich Resolve";; affinity) name="Unimich Affinity";; esac
  app="$HOME/Applications/$name.app"
  plist="$app/Contents/Info.plist"
  id="local.unimich.launch.$target"
  if [ -e "$app" ]; then
    test "$(plutil -extract CFBundleIdentifier raw "$plist")" = "$id"
  fi
  mkdir -p "$app/Contents/MacOS"
  cp "$root/build/Launcher" "$app/Contents/MacOS/Launcher"
  cp Info.plist "$plist"
  plutil -replace CFBundleExecutable -string Launcher "$plist"
  plutil -replace CFBundleIdentifier -string "$id" "$plist"
  plutil -replace CFBundleName -string "$name" "$plist"
  plutil -replace CFBundleDisplayName -string "$name" "$plist"
  plutil -insert PickerHelper -string "$helper" "$plist"
  plutil -insert PickerTarget -string "$target" "$plist"
  plutil -insert LSUIElement -bool true "$plist"
  codesign --force -s "${UNIMICH_BRIDGE_SIGN_IDENTITY:--}" "$app"
done

app="$HOME/Applications/Unimich Protocol.app"
plist="$app/Contents/Info.plist"
if [ -e "$app" ]; then
  test "$(plutil -extract CFBundleIdentifier raw "$plist")" = local.unimich.protocol
fi
mkdir -p "$app/Contents/MacOS"
xcrun swiftc Protocol.swift -o "$app/Contents/MacOS/Protocol"
cp Info.plist "$plist"
plutil -replace CFBundleExecutable -string Protocol "$plist"
plutil -replace CFBundleIdentifier -string local.unimich.protocol "$plist"
plutil -replace CFBundleName -string "Unimich Protocol" "$plist"
plutil -insert LSUIElement -bool true "$plist"
plutil -insert CFBundleURLTypes -json '[{"CFBundleURLName":"local.unimich.picker","CFBundleURLSchemes":["unimich"]}]' "$plist"
codesign --force -s "${UNIMICH_BRIDGE_SIGN_IDENTITY:--}" "$app"
/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f "$app"
