#!/bin/bash
set -euo pipefail

cd "$(dirname "$0")"
cache="$(cd ../../.. && pwd)/.cache/server/framing"
mkdir -p "$cache/modules"
compiler=(xcrun swiftc -O -module-cache-path "$cache/modules" -warnings-as-errors)
"${compiler[@]}" Framing.swift Ridge.swift Body.swift main.swift -o "$cache/framing-vision"
if [[ "${1:-}" == "--test" ]]; then
  "${compiler[@]}" Framing.swift Ridge.swift Body.swift Tests.swift -o "$cache/framing-vision-test"
  "$cache/framing-vision-test" "$cache/framing-vision"
fi
