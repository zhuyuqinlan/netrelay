#!/usr/bin/env bash
# 构建桌面安装包并收集到 dist/，按统一命名重命名。
#
# 用法: package-tauri.sh <linux|windows|macos> <amd64|arm64> <version>
# 前置条件：已安装 pnpm 依赖（pnpm --dir desktop install），并具备 Rust 与平台构建依赖。
set -euo pipefail

platform="$1"; arch="$2"; version="$3"
version="${version#v}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

die() { echo "package-tauri: ERROR: $*" >&2; exit 1; }

case "$platform" in
  linux)   bundles="appimage,deb" ;;
  windows) bundles="nsis" ;;
  macos)   bundles="dmg" ;;
  *) die "未知平台: $platform（可选 linux/windows/macos）" ;;
esac

# 先准备 sidecar 核心，Tauri 打包时会将其嵌入安装包。
VERSION="$version" ./scripts/build-desktop.sh

# 用 --config 覆盖版本与 externalBin，避免修改仓库内的 tauri.conf.json。
config="{\"version\":\"$version\",\"bundle\":{\"externalBin\":[\"binaries/netrelay-core\"]}}"
(cd desktop && pnpm tauri build --config "$config" --bundles "$bundles")

bundle_dir="desktop/src-tauri/target/release/bundle"
mkdir -p dist
shopt -s nullglob

copy_one() {
  local src="$1" dest="$2"
  [[ -s "$src" ]] || die "未找到安装包: $src"
  cp "$src" "dist/$dest"
  echo "package-tauri: 生成 dist/$dest"
}

case "$platform" in
  linux)
    files=("$bundle_dir"/appimage/*.AppImage)
    [[ ${#files[@]} -gt 0 ]] || die "未生成 AppImage"
    copy_one "${files[0]}" "netrelay-client-$version-linux-$arch.AppImage"
    files=("$bundle_dir"/deb/*.deb)
    [[ ${#files[@]} -gt 0 ]] || die "未生成 deb"
    copy_one "${files[0]}" "netrelay-client-$version-linux-$arch.deb"
    ;;
  windows)
    files=("$bundle_dir"/nsis/*.exe)
    [[ ${#files[@]} -gt 0 ]] || die "未生成 NSIS 安装包"
    copy_one "${files[0]}" "netrelay-client-$version-windows-$arch-setup.exe"
    ;;
  macos)
    files=("$bundle_dir"/dmg/*.dmg)
    [[ ${#files[@]} -gt 0 ]] || die "未生成 dmg"
    copy_one "${files[0]}" "netrelay-client-$version-macos-$arch.dmg"
    ;;
esac
