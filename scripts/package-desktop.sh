#!/usr/bin/env bash
# 用 Wails 构建桌面安装包并收集到 dist/，按统一命名重命名。
#
# 用法: package-desktop.sh <linux|windows|macos> <amd64|arm64|universal> <version>
# macOS 的 universal 会同时构建 Intel 与 Apple Silicon 并合成单一 dmg。
# 前置条件：已安装 Wails v3 CLI、pnpm 依赖与平台构建依赖。
set -euo pipefail

platform="$1"; arch="$2"; version="$3"
version="${version#v}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

die() { echo "package-desktop: ERROR: $*" >&2; exit 1; }

if ! command -v wails3 >/dev/null 2>&1; then
  PATH="$PATH:$HOME/go/bin"
  command -v wails3 >/dev/null 2>&1 || die "未找到 wails3，请先安装 Wails v3 CLI"
fi

cd desktop

case "$platform" in
  linux)
    # 一次构建 + 生成 AppImage / deb / rpm（AUR 产物不收集）。
    wails3 task linux:package VERSION="$version" ARCH="$arch"
    src_dir="bin"
    ;;
  windows)
    # ARCH 传给 Wails：Windows 同时构建 amd64 与 arm64 安装包。
    wails3 task windows:package VERSION="$version" ARCH="$arch"
    src_dir="bin"
    ;;
  macos)
    case "$arch" in
      universal)
        # 一次构建 arm64 + amd64，再用 lipo 合成 universal App 与 dmg。
        wails3 task darwin:package:universal VERSION="$version"
        wails3 task darwin:create:dmg VERSION="$version"
        ;;
      amd64 | arm64)
        wails3 task darwin:package:dmg VERSION="$version" ARCH="$arch"
        ;;
      *) die "macOS 架构必须是 universal、amd64 或 arm64，收到: $arch" ;;
    esac
    src_dir="bin"
    ;;
  *) die "未知平台: $platform（可选 linux/windows/macos）" ;;
esac

cd "$root"
mkdir -p dist
shopt -s nullglob

copy_one() {
  local src="$1" dest="$2"
  [[ -s "$src" ]] || die "未找到安装包: $src"
  cp "$src" "dist/$dest"
  echo "package-desktop: 生成 dist/$dest"
}

pick() {
  local pattern="$1"
  local files=($pattern)
  [[ ${#files[@]} -gt 0 ]] || die "未生成匹配 $pattern 的安装包"
  printf '%s\n' "${files[0]}"
}

case "$platform" in
  linux)
    copy_one "$(pick "desktop/$src_dir/*.AppImage")" "netrelay-client-$version-linux-$arch.AppImage"
    copy_one "$(pick "desktop/$src_dir/*.deb")" "netrelay-client-$version-linux-$arch.deb"
    copy_one "$(pick "desktop/$src_dir/*.rpm")" "netrelay-client-$version-linux-$arch.rpm"
    ;;
  windows)
    copy_one "$(pick "desktop/$src_dir/netrelay-client-$arch-installer.exe")" "netrelay-client-$version-windows-$arch-setup.exe"
    ;;
  macos)
    copy_one "$(pick "desktop/$src_dir/*.dmg")" "netrelay-client-$version-macos-$arch.dmg"
    ;;
esac
