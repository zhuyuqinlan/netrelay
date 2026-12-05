#!/usr/bin/env bash
# 代码检查：gofmt、go vet，可选 golangci-lint。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

unformatted="$(gofmt -l . | grep -v '^dist/' || true)"
if [[ -n "$unformatted" ]]; then
  echo "以下文件未通过 gofmt：" >&2
  echo "$unformatted" >&2
  exit 1
fi

go vet ./...

if command -v golangci-lint >/dev/null 2>&1; then
  golangci-lint run
else
  echo "golangci-lint 未安装，跳过"
fi
