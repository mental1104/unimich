#!/bin/sh
set -eu
cd "$(dirname "$0")"
target="../../.cache/web/nikon-he"
cargo rustc --locked --target-dir "$target" --target wasm32-unknown-unknown --release -- -C link-arg=--max-memory=536870912
cp "$target/wasm32-unknown-unknown/release/unimich_nef.wasm" "$target/he-v1.wasm"
