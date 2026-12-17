#!/bin/sh
set -eu
modules="$HOME/Library/Application Support/Adobe/Lightroom/Modules"
plugin="$modules/Unimich.lrplugin"
mkdir -p "$modules"
[ ! -L "$plugin" ]
if [ -e "$plugin" ]; then
  grep -q "LrToolkitIdentifier = 'local.unimich.lightroom'" "$plugin/Info.lua" || exit 1
fi
mkdir -p "$plugin"
cp lightroom/Unimich.lrplugin/*.lua "$plugin/"
