#!/usr/bin/env bash
# 运行单元测试与多客户端集成测试。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

echo "==> go test ./..."
go test ./... -count=1

echo "==> go test -race ./tests/integration/"
go test -race ./tests/integration/ -count=1 -timeout 120s
