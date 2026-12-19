#!/bin/sh
set -eu
root="$1"
app="$root/Unimich Picker.app"
export CLANG_MODULE_CACHE_PATH="$UNIMICH_BUILD_ROOT/swift-modules"
if [ "${2:-}" = check ]; then
  mkdir -p "$root"
  trap 'rm -f "$root/check-picker"' EXIT
  xcrun swiftc -parse-as-library -D PICKER_CHECK macos/Picker.swift macos/ResolveMenu.swift macos/Hub.swift macos/Publish.swift macos/Returns.swift macos/Affinity.swift macos/Lightroom.swift macos/Annual.swift macos/Browse.swift macos/Check.swift -o "$root/check-picker"
  node --test affinity/script.test.cjs
  "$root/check-picker"
  xcrun swiftc -typecheck macos/Launcher.swift
  xcrun swiftc -typecheck macos/Protocol.swift
  xcrun swiftc -typecheck macos/Helper.swift
  xcrun swiftc -typecheck macos/Stop.swift
  exit 0
fi
mkdir -p "$app/Contents/MacOS"
mkdir -p "$app/Contents/Resources"
cp affinity/Unimich.js "$app/Contents/Resources/Unimich.js"
cp macos/Info.plist "$app/Contents/Info.plist"
xcrun swiftc -parse-as-library macos/Picker.swift macos/ResolveMenu.swift macos/Hub.swift macos/Publish.swift macos/Returns.swift macos/Affinity.swift macos/Lightroom.swift macos/Annual.swift macos/Browse.swift -o "$app/Contents/MacOS/Picker"
codesign --force -s "${UNIMICH_BRIDGE_SIGN_IDENTITY:--}" "$app"
if [ -n "${UNIMICH_BRIDGE_SIGN_IDENTITY:-}" ]; then
  codesign --force -s "$UNIMICH_BRIDGE_SIGN_IDENTITY" -i local.unimich.bridge "$root/editor-bridge"
fi
