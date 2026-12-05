#!/usr/bin/env bash
# 用法: build-go.sh <server|core> <os> <arch> <version> <commit> <build_time> <outfile>
set -euo pipefail

component="$1"; os="$2"; arch="$3"; version="$4"; commit="$5"; build_time="$6"; outfile="$7"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

case "$component" in
  server) pkg="./cmd/netrelay-server" ;;
  core)   pkg="./cmd/netrelay-core" ;;
  *) echo "unknown component: $component" >&2; exit 2 ;;
esac

mkdir -p "$(dirname "$outfile")"
CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
  -trimpath -buildvcs=false \
  -ldflags "-s -w \
    -X github.com/zhuyuqinlan/netrelay/internal/version.Version=$version \
    -X github.com/zhuyuqinlan/netrelay/internal/version.Commit=$commit \
    -X github.com/zhuyuqinlan/netrelay/internal/version.BuildTime=$build_time" \
  -o "$outfile" "$pkg"

echo "built: $outfile ($os/$arch, version=$version)"
