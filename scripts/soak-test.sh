#!/usr/bin/env bash
# 运行长时间稳定性测试；默认 10 分钟。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

dur="${1:-10m}"
echo "soak duration: $dur"
NETRELAY_SOAK="$dur" go test ./tests/integration/ -run TestSoak -count=1 -v -timeout 660s
