#!/usr/bin/env bash
# 本地生成 Go 发行包并校验：服务端 Linux + 客户端核心全平台。
#
# 用法: release-go.sh <version> <commit> <build_time>
set -euo pipefail

version="${1:-dev}"; commit="${2:-none}"; build_time="${3:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
version="${version#v}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

mkdir -p dist

build_and_pack() {
  local component="$1" goos="$2" goarch="$3"
  local exe=""
  [[ "$goos" == windows ]] && exe=".exe"
  local bin="dist/bin/netrelay-$component-$goos-$goarch$exe"
  ./scripts/build-go.sh "$component" "$goos" "$goarch" "$version" "$commit" "$build_time" "$bin"
  ./scripts/package-$component.sh "$version" "$goos" "$goarch" "$bin"
}

# 服务端：只发布 Linux。
build_and_pack server linux amd64
build_and_pack server linux arm64

# 客户端核心：桌面端 sidecar 与无 UI 场景共用。
build_and_pack core linux amd64
build_and_pack core linux arm64
build_and_pack core windows amd64
build_and_pack core darwin amd64
build_and_pack core darwin arm64

# 汇总校验和（不含以往运行残留）。
(
  cd dist
  shopt -s nullglob
  files=(netrelay-server-*.tar.gz netrelay-core-*.zip)
  [[ ${#files[@]} -gt 0 ]] || { echo "release-go: 没有生成发行包" >&2; exit 1; }
  sha256sum "${files[@]}" > SHA256SUMS
  cat SHA256SUMS
)

./scripts/verify-artifacts.sh dist "$version"
echo "release-go: 发行包与 SHA256SUMS 已生成于 dist/"
