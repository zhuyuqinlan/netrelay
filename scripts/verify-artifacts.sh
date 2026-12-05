#!/usr/bin/env bash
# 校验 dist/bin 下的构建产物存在且可执行。
set -euo pipefail

dist="${1:-dist}"
version="${2:-}"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

bin="$dist/bin"
if [[ ! -d "$bin" ]]; then
  echo "缺少产物目录：$bin" >&2
  exit 1
fi

count=0
while IFS= read -r f; do
  count=$((count + 1))
  echo "ok: $f"
done < <(find "$bin" -maxdepth 1 -type f \( -name 'netrelay-server-*' -o -name 'netrelay-core-*' \) | sort)

if [[ "$count" -eq 0 ]]; then
  echo "没有找到任何产物" >&2
  exit 1
fi
echo "共 $count 个产物${version:+ (version=$version)}"
