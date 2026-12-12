#!/usr/bin/env bash
# 本地生成服务端与命令行客户端发行包（tar.gz + Linux deb/rpm）并校验；
# 桌面端安装包由 Wails 构建脚本生成。
#
# 用法: release-go.sh <version> <commit> <build_time>
set -euo pipefail

version="${1:-dev}"; commit="${2:-none}"; build_time="${3:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
version="${version#v}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

if ! command -v nfpm >/dev/null 2>&1; then
  PATH="$PATH:$HOME/.local/bin:$HOME/go/bin"
fi
command -v nfpm >/dev/null 2>&1 \
  || { echo "release-go: 需要 nfpm，请先安装: go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.1" >&2; exit 1; }

mkdir -p dist

build_and_pack() {
  local component="$1" goos="$2" goarch="$3"
  local exe=""
  [[ "$goos" == windows ]] && exe=".exe"
  local bin="dist/bin/netrelay-$component-$goos-$goarch$exe"
  ./scripts/build-go.sh "$component" "$goos" "$goarch" "$version" "$commit" "$build_time" "$bin"
  ./scripts/package-$component.sh "$version" "$goos" "$goarch" "$bin"
}

# 服务端与命令行客户端：发布 Linux、Windows 与 macOS 的 amd64/arm64。
for target in "linux amd64" "linux arm64" "windows amd64" "windows arm64" \
              "darwin amd64" "darwin arm64"; do
  read -r goos goarch <<<"$target"
  build_and_pack server "$goos" "$goarch"
  build_and_pack client "$goos" "$goarch"
done

# 汇总校验和（不含以往运行残留）。
(
  cd dist
  shopt -s nullglob
  files=(netrelay-server-* netrelay-client-cli-*)
  [[ ${#files[@]} -gt 0 ]] || { echo "release-go: 没有生成发行包" >&2; exit 1; }
  sha256sum "${files[@]}" > SHA256SUMS
  cat SHA256SUMS
)

./scripts/verify-artifacts.sh dist "$version"
echo "release-go: 发行包与 SHA256SUMS 已生成于 dist/"
