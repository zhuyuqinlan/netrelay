#!/usr/bin/env bash
# 打包命令行客户端发行归档：二进制 + 配置模板 + systemd 单元 + MIT 许可证，
# 并在 Linux 上生成 deb/rpm。
#
# 用法: package-client.sh <version> <goos> <goarch> [binfile] [outfile]
#   默认 binfile: dist/bin/netrelay-client-<goos>-<goarch>[.exe]
#   默认 outfile: dist/netrelay-client-cli-<version>-<goos>-<goarch>.tar.gz
set -euo pipefail

version="$1"; goos="$2"; goarch="$3"
version="${version#v}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

exe=""
[[ "$goos" == windows ]] && exe=".exe"
binfile="${4:-dist/bin/netrelay-client-$goos-$goarch$exe}"
outfile="${5:-dist/netrelay-client-cli-$version-$goos-$goarch.tar.gz}"

die() { echo "package-client: ERROR: $*" >&2; exit 1; }
[[ -s "$binfile" ]] || die "二进制不存在或为空: $binfile"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

stage="$work/netrelay-client-cli"
mkdir -p "$stage"
cp "$binfile" "$stage/netrelay-client-cli$exe"
cp "configs/client.example.yaml" "$stage/config.example.yaml"
cp "README.md" "$stage/README.md"
[[ -f LICENSE ]] && cp LICENSE "$stage/LICENSE"
[[ -f deploy/netrelay-client-cli.service ]] && cp "deploy/netrelay-client-cli.service" "$stage/"
[[ -f deploy/netrelay-client-cli.user.service ]] && cp "deploy/netrelay-client-cli.user.service" "$stage/"
[[ "$goos" != windows ]] && chmod 755 "$stage/netrelay-client-cli"

mkdir -p "$(dirname "$outfile")"
outfile_abs="$(cd "$(dirname "$outfile")" && pwd)/$(basename "$outfile")"
tar -C "$work" -czf "$outfile_abs" netrelay-client-cli

echo "package-client: 生成 $outfile (version=$version, $goos/$goarch)"

# Linux 额外生成 deb/rpm（含 /etc/netrelay/client.yaml 与 system/user 两种 unit）。
if [[ "$goos" == linux ]]; then
  ./scripts/nfpm.sh client "$version" "$goarch" "$binfile"
fi
