#!/usr/bin/env bash
# 校验 dist/ 下的构建产物：裸二进制、Go 发行归档、桌面安装包与 SHA256SUMS。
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

# ---- 1. 裸二进制（make build / build-all 的输出） ----
if [[ -d "$dist/bin" ]]; then
  for p in "$dist"/bin/netrelay-server-* "$dist"/bin/netrelay-core-*; do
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

# ---- 2. Go 发行归档 ----
archives=("$dist"/netrelay-server-*.tar.gz "$dist"/netrelay-server-*.zip "$dist"/netrelay-core-*.zip)
for p in "${archives[@]}"; do
  [[ -f "$p" ]] || continue
  found=1
  base="$(basename "$p")"
  [[ -s "$p" ]] || { echo "verify: FAIL: 归档为空: $p" >&2; fail=1; continue; }
  check_version_name "$base"

  name="${base%.tar.gz}"
  name="${name%.zip}"
  arch="${name##*-}"
  os="${name%-*}"
  os="${os##*-}"

  work="$tmp/$base"
  mkdir -p "$work"

  if [[ "$base" == *.tar.gz ]]; then
    listing="$(tar -tzf "$p")"
    grep -qE '^netrelay-server/netrelay-server$' <<<"$listing" \
      || { echo "verify: FAIL: $base 缺少可执行文件" >&2; fail=1; }
    grep -qE '^netrelay-server/config\.example\.yaml$' <<<"$listing" \
      || { echo "verify: FAIL: $base 缺少 config.example.yaml" >&2; fail=1; }
    tar -xzf "$p" -C "$work" netrelay-server/netrelay-server 2>/dev/null || true
    target="$work/netrelay-server/netrelay-server"
  else
    listing="$(unzip -l "$p")"
    grep -qE ' netrelay-(server|core)/netrelay-(server|core)(\.exe)?$' <<<"$listing" \
      || { echo "verify: FAIL: $base 缺少可执行文件" >&2; fail=1; }
    grep -qE ' netrelay-(server|core)/config\.example\.yaml$' <<<"$listing" \
      || { echo "verify: FAIL: $base 缺少 config.example.yaml" >&2; fail=1; }
    if grep -qE '\.go$|_test\.go' <<<"$listing"; then
      echo "verify: FAIL: $base 混入源码或测试文件" >&2
      fail=1
    fi
    unzip -q -o "$p" -d "$work" >/dev/null 2>&1 || true
    target="$(find "$work" -type f \( -name netrelay-server -o -name netrelay-core -o -name 'netrelay-*.exe' \) | head -1)"
  fi

  if [[ -n "${target:-}" && -f "$target" ]]; then
    match_arch "$target" "$arch" || {
      echo "verify: FAIL: $base 架构不符($arch): $(file "$target")" >&2
      fail=1
    }
    ok "$base (os=$os arch=$arch)"
  else
    echo "verify: FAIL: $base 无法取出可执行文件" >&2
    fail=1
  fi
done

# ---- 3. 桌面安装包 ----
installers=("$dist"/netrelay-client-*)
for p in "${installers[@]}"; do
  [[ -f "$p" ]] || continue
  found=1
  base="$(basename "$p")"
  size="$(stat -c%s "$p" 2>/dev/null || stat -f%z "$p")"
  check_version_name "$base"
  case "$base" in
    *.AppImage|*.deb|*-setup.exe|*.dmg) ok "安装包 $base ($size bytes)" ;;
    *) echo "verify: FAIL: 未知安装包格式: $base" >&2; fail=1 ;;
  esac
  if [[ "$size" -lt 1000000 ]]; then
    echo "verify: FAIL: 安装包过小，疑似空包: $base ($size bytes)" >&2
    fail=1
  fi
done

[[ "$found" -eq 1 ]] || die "在 $dist 中没有找到任何可校验产物"

# ---- 4. SHA256SUMS ----
if [[ -f "$dist/SHA256SUMS" ]]; then
  (cd "$dist" && sha256sum -c --ignore-missing SHA256SUMS >/dev/null) \
    || { echo "verify: FAIL: SHA256SUMS 校验失败" >&2; fail=1; }
  ok "SHA256SUMS"
fi

[[ "$fail" -eq 0 ]] || die "产物校验失败"
echo "verify: ALL ARTIFACT CHECKS PASSED"
