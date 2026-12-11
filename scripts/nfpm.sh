#!/usr/bin/env bash
# 用 nfpm 生成 Linux deb/rpm 包。由 package-server.sh / package-client.sh 调用。
#
# 用法: nfpm.sh <server|client> <version> <amd64|arm64> <binfile>
# 产物: dist/netrelay-server-<version>-linux-<arch>.{deb,rpm}
#       dist/netrelay-client-cli-<version>-linux-<arch>.{deb,rpm}
set -euo pipefail

component="$1"; version="$2"; arch="$3"; binfile="$4"
version="${version#v}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

die() { echo "nfpm.sh: ERROR: $*" >&2; exit 1; }

if ! command -v nfpm >/dev/null 2>&1; then
  PATH="$PATH:$HOME/.local/bin:$HOME/go/bin"
fi
command -v nfpm >/dev/null 2>&1 \
  || die "未找到 nfpm，请先安装: go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.1"

[[ -s "$binfile" ]] || die "二进制不存在或为空: $binfile"
binfile="$(cd "$(dirname "$binfile")" && pwd)/$(basename "$binfile")"

case "$arch" in
  amd64 | arm64) ;;
  *) die "不支持的架构: $arch" ;;
esac

# RPM 版本号不允许 '-'，开发版号（如 0.6.0-12-gabc）统一替换为 '.'。
pkg_version="$(printf '%s' "${version:-0.0.0}" | sed -e 's/[^0-9A-Za-z._+~]/-/g' -e 's/-/./g')"
[[ -n "$pkg_version" ]] || pkg_version="0.0.0"

cfg="$(mktemp)"
trap 'rm -f "$cfg"' EXIT

case "$component" in
  server)
    name="netrelay-server"
    prefix="netrelay-server"
    description="NetRelay server: single-port reverse tunnel server."
    bin_dst="/usr/sbin/netrelay-server"
    config_src="$root/configs/server.example.yaml"
    config_dst="/etc/netrelay/server.yaml"
    extra_contents="  - src: $root/deploy/netrelay-server.service
    dst: /usr/lib/systemd/system/netrelay-server.service
    file_info:
      mode: 0644"
    scripts_block="scripts:
  preinstall: $root/deploy/package/server-preinstall.sh
  postinstall: $root/deploy/package/server-postinstall.sh
  preremove: $root/deploy/package/server-preremove.sh
  postremove: $root/deploy/package/server-postremove.sh"
    ;;
  client)
    name="netrelay-client-cli"
    prefix="netrelay-client-cli"
    description="NetRelay command-line client."
    bin_dst="/usr/bin/netrelay-client-cli"
    config_src="$root/configs/client.default.yaml"
    config_dst="/etc/netrelay/client.yaml"
    extra_contents="  - src: $root/deploy/netrelay-client-cli.service
    dst: /usr/lib/systemd/system/netrelay-client-cli.service
    file_info:
      mode: 0644
  - src: $root/deploy/netrelay-client-cli.user.service
    dst: /usr/lib/systemd/user/netrelay-client-cli.service
    file_info:
      mode: 0644"
    scripts_block="scripts:
  preinstall: $root/deploy/package/client-preinstall.sh
  postinstall: $root/deploy/package/client-postinstall.sh
  preremove: $root/deploy/package/client-preremove.sh
  postremove: $root/deploy/package/client-postremove.sh"
    ;;
  *) die "未知组件: $component" ;;
esac

cat >"$cfg" <<EOF
name: "$name"
arch: "$arch"
platform: linux
version: "$pkg_version"
section: net
priority: optional
maintainer: "zhuyuqinlan <2910694449@qq.com>"
description: |
  $description
vendor: "NetRelay"
homepage: "https://github.com/zhuyuqinlan/netrelay"
license: "MIT"
contents:
  - src: "$binfile"
    dst: "$bin_dst"
    file_info:
      mode: 0755
  - src: "$config_src"
    dst: "$config_dst"
    type: config|noreplace
    file_info:
      mode: 0644
  - src: "$root/LICENSE"
    dst: "/usr/share/doc/$name/LICENSE"
    file_info:
      mode: 0644
$extra_contents
$scripts_block
EOF

mkdir -p dist
deb="dist/$prefix-$version-linux-$arch.deb"
rpm="dist/$prefix-$version-linux-$arch.rpm"
rm -f "$deb" "$rpm"

nfpm package --config "$cfg" --packager deb --target "$deb"
nfpm package --config "$cfg" --packager rpm --target "$rpm"
echo "nfpm.sh: 生成 $deb"
echo "nfpm.sh: 生成 $rpm"
