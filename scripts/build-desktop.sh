#!/usr/bin/env bash
# 为桌面端准备 sidecar：把 netrelay-core 编译成 Tauri 期望的三元组命名。
# 用法: scripts/build-desktop.sh [--with-ui]
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

target="$(rustc -vV | sed -n 's/^host: //p')"
if [[ -z "$target" ]]; then
  echo "无法从 rustc 获取 host 三元组" >&2
  exit 1
fi

case "$target" in
  *-linux-*)   goos=linux ;;
  *-darwin-*)  goos=darwin ;;
  *-windows-*) goos=windows ;;
  *) echo "暂不支持的目标: $target" >&2; exit 1 ;;
esac
case "$target" in
  x86_64-*)  goarch=amd64 ;;
  aarch64-*) goarch=arm64 ;;
  i686-*)    goarch=386 ;;
  *) echo "暂不支持的架构: $target" >&2; exit 1 ;;
esac

version="${VERSION:-dev}"
commit="${COMMIT:-none}"
build_time="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"

exe=""
[[ "$goos" == windows ]] && exe=".exe"
out="$root/desktop/src-tauri/binaries/netrelay-core-$target$exe"

./scripts/build-go.sh core "$goos" "$goarch" "$version" "$commit" "$build_time" "$out"

if [[ "${1:-}" == "--with-ui" ]]; then
  (cd desktop && pnpm build)
fi
echo "sidecar 就绪: $out"
