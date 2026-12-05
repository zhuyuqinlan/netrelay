#!/usr/bin/env bash
# 从 SVG 源生成各平台图标：
#   build/appicon.svg -> build/appicon.png + build/appicon-128.png
#   -> build/windows/icon.ico、build/darwin/icons.icns
#
# 依赖：ImageMagick（含 librsvg）、Wails v3 CLI。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
build="$root/desktop/build"

if ! command -v magick >/dev/null 2>&1; then
  echo "需要 ImageMagick（magick）来渲染 SVG" >&2
  exit 1
fi
if ! command -v wails3 >/dev/null 2>&1; then
  PATH="$PATH:$HOME/go/bin"
  command -v wails3 >/dev/null 2>&1 || {
    echo "未找到 wails3，请先安装: go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0" >&2
    exit 1
  }
fi

magick -background none "$build/appicon.svg" -resize 1024x1024 "PNG32:$build/appicon.png"
magick "$build/appicon.png" -resize 128x128 "PNG32:$build/appicon-128.png"

wails3 generate icons \
  -input "$build/appicon.png" \
  -macfilename "$build/darwin/icons.icns" \
  -windowsfilename "$build/windows/icon.ico" \
  -macassetdir "$build/darwin"

echo "图标已生成："
echo "  desktop/build/appicon.png (1024)"
echo "  desktop/build/appicon-128.png (128)"
echo "  desktop/build/windows/icon.ico"
echo "  desktop/build/darwin/icons.icns"
