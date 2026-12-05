#!/usr/bin/env bash
# 打包客户端核心发行归档：二进制 + 配置模板 + 文档。
#
# 用法: package-core.sh <version> <goos> <goarch> [binfile] [outfile]
#   默认 binfile: dist/bin/netrelay-core-<goos>-<goarch>[.exe]
#   默认 outfile: dist/netrelay-core-<version>-<goos>-<goarch>.zip
set -euo pipefail

version="$1"; goos="$2"; goarch="$3"
version="${version#v}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

exe=""
[[ "$goos" == windows ]] && exe=".exe"
binfile="${4:-dist/bin/netrelay-core-$goos-$goarch$exe}"
outfile="${5:-dist/netrelay-core-$version-$goos-$goarch.zip}"

die() { echo "package-core: ERROR: $*" >&2; exit 1; }
[[ -s "$binfile" ]] || die "二进制不存在或为空: $binfile"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

stage="$work/netrelay-core"
mkdir -p "$stage"
cp "$binfile" "$stage/netrelay-core$exe"
cp "configs/client.example.yaml" "$stage/config.example.yaml"
cp "README.md" "$stage/README.md"
[[ -f LICENSE ]] && cp LICENSE "$stage/LICENSE"
[[ "$goos" != windows ]] && chmod 755 "$stage/netrelay-core"

mkdir -p "$(dirname "$outfile")"
outfile_abs="$(cd "$(dirname "$outfile")" && pwd)/$(basename "$outfile")"
(cd "$work" && zip -r -X -q "$outfile_abs" netrelay-core)

echo "package-core: 生成 $outfile (version=$version, $goos/$goarch)"
