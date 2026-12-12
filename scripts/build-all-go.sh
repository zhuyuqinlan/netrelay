#!/usr/bin/env bash
# 构建服务端与命令行客户端的全部 Go 目标平台（桌面端由 Wails 在各自系统上原生构建）。
set -euo pipefail

version="${1:-dev}"; commit="${2:-none}"; build_time="${3:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

targets=(
  "linux amd64"
  "linux arm64"
  "windows amd64"
  "windows arm64"
  "darwin amd64"
  "darwin arm64"
)
components=(
  server
  client
)

for component in "${components[@]}"; do
  for t in "${targets[@]}"; do
    read -r os arch <<<"$t"
    exe=""
    [[ "$os" == "windows" ]] && exe=".exe"
    ./scripts/build-go.sh "$component" "$os" "$arch" "$version" "$commit" "$build_time" \
      "dist/bin/netrelay-$component-$os-$arch$exe"
  done
done
