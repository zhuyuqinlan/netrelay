#!/usr/bin/env bash
# 打包服务端发行归档：二进制 + 配置模板 + 文档 + systemd unit（仅 Linux）。
#
# 用法: package-server.sh <version> <goos> <goarch> [binfile] [outfile]
#   默认 binfile: dist/bin/netrelay-server-<goos>-<goarch>[.exe]
#   默认 outfile: dist/netrelay-server-<version>-<goos>-<goarch>.tar.gz
set -euo pipefail

version="$1"; goos="$2"; goarch="$3"
version="${version#v}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

exe=""
[[ "$goos" == windows ]] && exe=".exe"
binfile="${4:-dist/bin/netrelay-server-$goos-$goarch$exe}"
outfile="${5:-dist/netrelay-server-$version-$goos-$goarch.tar.gz}"

die() { echo "package-server: ERROR: $*" >&2; exit 1; }
[[ -s "$binfile" ]] || die "二进制不存在或为空: $binfile"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

stage="$work/netrelay-server"
mkdir -p "$stage"
cp "$binfile" "$stage/netrelay-server$exe"
cp "configs/server.example.yaml" "$stage/config.example.yaml"
cp "README.md" "$stage/README.md"
[[ -f LICENSE ]] && cp LICENSE "$stage/LICENSE"
if [[ "$goos" != windows ]]; then
  chmod 755 "$stage/netrelay-server"
fi
# systemd 单元只对 Linux 有意义，macOS 归档不放。
if [[ "$goos" == linux ]]; then
  [[ -f deploy/netrelay-server.service ]] && cp "deploy/netrelay-server.service" "$stage/"
fi

mkdir -p "$(dirname "$outfile")"
outfile_abs="$(cd "$(dirname "$outfile")" && pwd)/$(basename "$outfile")"
tar -C "$work" -czf "$outfile_abs" netrelay-server

echo "package-server: 生成 $outfile (version=$version, $goos/$goarch)"

# Linux 额外生成 deb/rpm（含 systemd 单元与 /etc/netrelay/server.yaml 默认配置）。
if [[ "$goos" == linux ]]; then
  ./scripts/nfpm.sh server "$version" "$goarch" "$binfile"
fi
