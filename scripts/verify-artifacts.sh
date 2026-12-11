#!/usr/bin/env bash
# 校验 dist/ 下的构建产物：服务端/客户端二进制、tar.gz 归档、Linux deb/rpm、
# 桌面安装包与 SHA256SUMS。
#
# 用法: verify-artifacts.sh <dist-dir> [version]
set -euo pipefail

dist="${1:-dist}"
version="${2:-}"
version="${version#v}"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

die() { echo "verify: FAIL: $*" >&2; exit 1; }
ok() { echo "verify: ok: $*"; }

fail=0
found=0

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
shopt -s nullglob

check_version_name() {
  local base="$1"
  if [[ -n "$version" && "$base" != *"$version"* ]]; then
    echo "verify: FAIL: 文件名缺少版本 $version: $base" >&2
    fail=1
  fi
}

match_arch() {
  local target="$1" arch="$2" got
  got="$(file "$target")"
  case "$arch" in
    amd64) grep -qiE 'x86[-_]64|x86-64|amd64' <<<"$got" ;;
    arm64) grep -qiE 'aarch64|arm64' <<<"$got" ;;
    *) return 0 ;;
  esac
}

# 与 scripts/nfpm.sh 一致：RPM 版本号中的非法字符替换为 '.'。
sanitize_version() {
  printf '%s' "${1#v}" | sed -e 's/[^0-9A-Za-z._+~]/-/g' -e 's/-/./g'
}

# ---- 1. 裸二进制（make build / build-all 的输出） ----
if [[ -d "$dist/bin" ]]; then
  for p in "$dist"/bin/netrelay-server-*; do
    [[ -f "$p" ]] || continue
    found=1
    base="$(basename "$p")"
    [[ -s "$p" ]] || { echo "verify: FAIL: 产物为空: $p" >&2; fail=1; continue; }
    arch="${base##*-}"
    arch="${arch%.exe}"
    match_arch "$p" "$arch" || { echo "verify: FAIL: 架构不符: $base => $(file "$p")" >&2; fail=1; }
    ok "二进制 $base ($(file -b "$p"))"
  done
fi

# ---- 2. tar.gz 发行归档 ----
verify_archive() {
  local p="$1" topdir="$2" binname="$3" base name os arch work listing target
  base="$(basename "$p")"
  [[ -s "$p" ]] || { echo "verify: FAIL: 归档为空: $p" >&2; fail=1; return; }
  check_version_name "$base"

  name="${base%.tar.gz}"
  arch="${name##*-}"
  os="${name%-*}"
  os="${os##*-}"

  work="$tmp/$base"
  mkdir -p "$work"
  listing="$(tar -tzf "$p")"
  grep -qE "^$topdir/$binname$" <<<"$listing" \
    || { echo "verify: FAIL: $base 缺少可执行文件" >&2; fail=1; }
  grep -qE "^$topdir/config\.example\.yaml$" <<<"$listing" \
    || { echo "verify: FAIL: $base 缺少 config.example.yaml" >&2; fail=1; }
  if [[ "$topdir" == "netrelay-client-cli" ]]; then
    grep -qE "^$topdir/netrelay-client-cli\.service$" <<<"$listing" \
      || { echo "verify: FAIL: $base 缺少 netrelay-client-cli.service" >&2; fail=1; }
    grep -qE "^$topdir/netrelay-client-cli\.user\.service$" <<<"$listing" \
      || { echo "verify: FAIL: $base 缺少 netrelay-client-cli.user.service" >&2; fail=1; }
  fi
  tar -xzf "$p" -C "$work" "$topdir/$binname" 2>/dev/null || true
  target="$work/$topdir/$binname"

  if [[ -f "$target" ]]; then
    match_arch "$target" "$arch" || {
      echo "verify: FAIL: $base 架构不符($arch): $(file "$target")" >&2
      fail=1
    }
    grep -qE "^$topdir/LICENSE$" <<<"$listing" \
      || { echo "verify: FAIL: $base 缺少 LICENSE" >&2; fail=1; }
    ok "$base (os=$os arch=$arch)"
  else
    echo "verify: FAIL: $base 无法取出可执行文件" >&2
    fail=1
  fi
}

for p in "$dist"/netrelay-server-*.tar.gz; do
  [[ -f "$p" ]] || continue
  found=1
  verify_archive "$p" "netrelay-server" "netrelay-server"
done

for p in "$dist"/netrelay-client-cli-*.tar.gz; do
  [[ -f "$p" ]] || continue
  found=1
  verify_archive "$p" "netrelay-client-cli" "netrelay-client-cli"
done

# ---- 3. Linux deb/rpm 包 ----
deb_member() {
  local p="$1" prefix="$2" listing
  listing="$(ar t "$p" 2>/dev/null || true)"
  printf '%s\n' "$listing" | grep -m1 -E "^$prefix\.tar(\.(gz|xz|zst))?$" || true
}

deb_cat() {
  local p="$1" member="$2" path="$3"
  case "$member" in
    *.gz) ar p "$p" "$member" 2>/dev/null | tar -xzO "$path" 2>/dev/null ;;
    *.xz) ar p "$p" "$member" 2>/dev/null | tar -xJO "$path" 2>/dev/null ;;
    *.zst) ar p "$p" "$member" 2>/dev/null | tar --zstd -xO "$path" 2>/dev/null ;;
    *) ar p "$p" "$member" 2>/dev/null | tar -xO "$path" 2>/dev/null ;;
  esac
}

deb_list() {
  local p="$1" member="$2"
  case "$member" in
    *.gz) ar p "$p" "$member" 2>/dev/null | tar -tz 2>/dev/null ;;
    *.xz) ar p "$p" "$member" 2>/dev/null | tar -tJ 2>/dev/null ;;
    *.zst) ar p "$p" "$member" 2>/dev/null | tar --zstd -t 2>/dev/null ;;
    *) ar p "$p" "$member" 2>/dev/null | tar -t 2>/dev/null ;;
  esac
}

deb_field() {
  local p="$1" field="$2" member
  if command -v dpkg-deb >/dev/null 2>&1; then
    dpkg-deb -f "$p" "$field" 2>/dev/null
  else
    member="$(deb_member "$p" control)"
    [[ -n "$member" ]] || return 0
    deb_cat "$p" "$member" ./control | sed -n "s/^$field: //p"
  fi
}

deb_files() {
  local p="$1" member
  if command -v dpkg-deb >/dev/null 2>&1; then
    # 使用 fsys tarfile 而不是 `-c`：后者会把软链接显示成 `path -> target`，
    # awk 取最后一列会拿到目标路径而不是链接本身的路径。
    dpkg-deb --fsys-tarfile "$p" 2>/dev/null | tar -t 2>/dev/null | sed -e 's|^\./|/|'
  else
    member="$(deb_member "$p" data)"
    [[ -n "$member" ]] || return 0
    deb_list "$p" "$member" | sed -e 's|^\./|/|'
  fi
}

rpm_field() {
  local p="$1" field="$2"
  rpm -qp --queryformat "%{$field}" "$p" 2>/dev/null
}

check_package() {
  local p="$1" base want_name want_bin want_cfg want_unit want_user_unit
  local pkg_name pkg_ver pkg_arch files expect_ver got_arch
  base="$(basename "$p")"
  [[ -s "$p" ]] || { echo "verify: FAIL: 包为空: $p" >&2; fail=1; return; }
  check_version_name "$base"

  want_user_unit=""
  case "$base" in
    netrelay-server-*) want_name="netrelay-server"; want_bin="/usr/sbin/netrelay-server"; want_cfg="/etc/netrelay/server.yaml"; want_unit="/usr/lib/systemd/system/netrelay-server.service" ;;
    netrelay-client-cli-*) want_name="netrelay-client-cli"; want_bin="/usr/bin/netrelay-client-cli"; want_cfg="/etc/netrelay/client.yaml"; want_unit="/usr/lib/systemd/system/netrelay-client-cli.service"; want_user_unit="/usr/lib/systemd/user/netrelay-client-cli.service" ;;
    *) echo "verify: FAIL: 未知包名: $base" >&2; fail=1; return ;;
  esac

  case "$base" in
    *.rpm)
      pkg_name="$(rpm_field "$p" NAME)"
      pkg_ver="$(rpm_field "$p" VERSION)"
      pkg_arch="$(rpm_field "$p" ARCH)"
      files="$(rpm -qpl "$p" 2>/dev/null)"
      ;;
    *.deb)
      pkg_name="$(deb_field "$p" Package)"
      pkg_ver="$(deb_field "$p" Version)"
      pkg_arch="$(deb_field "$p" Architecture)"
      files="$(deb_files "$p")"
      ;;
    *) echo "verify: FAIL: 未知包格式: $base" >&2; fail=1; return ;;
  esac

  [[ "$pkg_name" == "$want_name" ]] \
    || { echo "verify: FAIL: $base 包名 $pkg_name != $want_name" >&2; fail=1; }
  expect_ver="$(sanitize_version "$version")"
  [[ -z "$version" || "$pkg_ver" == "$expect_ver" ]] \
    || { echo "verify: FAIL: $base 包版本 $pkg_ver != $expect_ver" >&2; fail=1; }

  # 文件名中的架构 -> 包元数据里的架构。
  got_arch="${base%-linux-*}"; got_arch="${got_arch##*-}"
  case "$got_arch" in
    amd64) [[ "$pkg_arch" == "amd64" || "$pkg_arch" == "x86_64" ]] || { echo "verify: FAIL: $base 架构 $pkg_arch != $got_arch" >&2; fail=1; } ;;
    arm64) [[ "$pkg_arch" == "arm64" || "$pkg_arch" == "aarch64" ]] || { echo "verify: FAIL: $base 架构 $pkg_arch != $got_arch" >&2; fail=1; } ;;
  esac

  grep -qx "$want_bin" <<<"$files" \
    || { echo "verify: FAIL: $base 缺少 $want_bin" >&2; fail=1; }
  grep -qx "$want_cfg" <<<"$files" \
    || { echo "verify: FAIL: $base 缺少 $want_cfg" >&2; fail=1; }
  if [[ -n "$want_unit" ]]; then
    grep -qx "$want_unit" <<<"$files" \
      || { echo "verify: FAIL: $base 缺少 systemd 单元 $want_unit" >&2; fail=1; }
  fi
  if [[ -n "$want_user_unit" ]]; then
    grep -qx "$want_user_unit" <<<"$files" \
      || { echo "verify: FAIL: $base 缺少 user 单元 $want_user_unit" >&2; fail=1; }
  fi
  ok "包 $base ($pkg_name $pkg_ver $pkg_arch)"
}

for p in "$dist"/netrelay-server-*.deb "$dist"/netrelay-server-*.rpm \
         "$dist"/netrelay-client-cli-*.deb "$dist"/netrelay-client-cli-*.rpm; do
  [[ -f "$p" ]] || continue
  found=1
  check_package "$p"
done

# ---- 4. 桌面安装包 ----
# 排除 netrelay-client-cli-*（CLI），桌面端文件名以版本号（数字）紧跟 netrelay-client-。
installers=("$dist"/netrelay-client-[0-9]*)
for p in "${installers[@]}"; do
  [[ -f "$p" ]] || continue
  found=1
  base="$(basename "$p")"
  size="$(stat -c%s "$p" 2>/dev/null || stat -f%z "$p")"
  check_version_name "$base"
  case "$base" in
    *.AppImage|*.deb|*.rpm|*-setup.exe|*.dmg) ok "安装包 $base ($size bytes)" ;;
    *) echo "verify: FAIL: 未知安装包格式: $base" >&2; fail=1 ;;
  esac
  if [[ "$size" -lt 1000000 ]]; then
    echo "verify: FAIL: 安装包过小，疑似空包: $base ($size bytes)" >&2
    fail=1
  fi
done

[[ "$found" -eq 1 ]] || die "在 $dist 中没有找到任何可校验产物"

# ---- 5. SHA256SUMS ----
if [[ -f "$dist/SHA256SUMS" ]]; then
  (cd "$dist" && sha256sum -c --ignore-missing SHA256SUMS >/dev/null) \
    || { echo "verify: FAIL: SHA256SUMS 校验失败" >&2; fail=1; }
  ok "SHA256SUMS"
fi

[[ "$fail" -eq 0 ]] || die "产物校验失败"
echo "verify: ALL ARTIFACT CHECKS PASSED"
