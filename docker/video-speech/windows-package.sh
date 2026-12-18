#!/bin/bash
# 复用现有 whisper.cpp Windows CUDA 11.8 和 cuBLAS 离线包。
set -euo pipefail
umask 077
: "${1:?whisper.cpp CUDA zip required}"
: "${2:?cuBLAS zip required}"
test ! -e UnimichSpeech.zip
work=$(mktemp -d "$PWD/windows.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
dest="$work/UnimichSpeech"
mkdir -p "$dest/models"
unzip -qj "$1" 'Release/*.dll' 'Release/whisper-cli.exe' 'Release/whisper-vad-speech-segments.exe' -d "$dest"
unzip -qj "$2" '*/bin/cublas64_11.dll' '*/bin/cublasLt64_11.dll' -d "$dest"
cp speech.exe "$dest/"
cp models/{vad,turbo}.bin "$dest/models/"
(cd "$dest"; sha256sum speech.exe whisper*.exe *.dll models/*.bin >SHA256SUMS)
(cd "$work"; zip -q -1 -r package.zip UnimichSpeech; unzip -tq package.zip)
mv "$work/package.zip" UnimichSpeech.zip
sha256sum UnimichSpeech.zip >UnimichSpeech.zip.sha256
