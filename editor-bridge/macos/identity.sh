#!/bin/sh
set -eu
config="$HOME/.config/unimich"
mkdir -p "$config"
pin="$config/bridge-signing-id"
choices=$(security find-identity -v -p codesigning | awk '/"Apple Development:|"Developer ID Application:/ {print $2}')
if [ -f "$pin" ]; then
  id=$(cat "$pin")
else
  id=${UNIMICH_BRIDGE_SIGN_IDENTITY:-$choices}
fi
if [ "${#id}" != 40 ] || ! printf '%s\n' "$choices" | grep -Fxq "$id"; then
  echo "Select one valid Apple signing identity via UNIMICH_BRIDGE_SIGN_IDENTITY or restore the pinned certificate." >&2
  exit 1
fi
printf '%s\n' "$id"
