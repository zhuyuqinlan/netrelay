#!/usr/bin/env bash
# 构建服务端与客户端核心的全部 Go 目标平台。
set -euo pipefail

version="${1:-dev}"; commit="${2:-none}"; build_time="${3:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

targets=(
  "linux amd64"
  "linux arm64"
  "darwin amd64"
  "darwin arm64"
  "windows amd64"
)

for t in "${targets[@]}"; do
  read -r os arch <<<"$t"
  exe=""
  [[ "$os" == "windows" ]] && exe=".exe"
  ./scripts/build-go.sh server "$os" "$arch" "$version" "$commit" "$build_time" \
    "dist/bin/netrelay-server-$os-$arch$exe"
  ./scripts/build-go.sh core "$os" "$arch" "$version" "$commit" "$build_time" \
    "dist/bin/netrelay-core-$os-$arch$exe"
done
