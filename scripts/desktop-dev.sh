#!/usr/bin/env bash
# 开发模式启动桌面端（Wails dev：前端热更新 + Go 重编译）。
# 配置路径可通过 NETRELAY_CONFIG 指定，默认由应用自动查找 client.yaml。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root/desktop"

if ! command -v wails3 >/dev/null 2>&1; then
  PATH="$PATH:$HOME/go/bin"
  command -v wails3 >/dev/null 2>&1 || {
    echo "未找到 wails3，请先安装: go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0" >&2
    exit 1
  }
fi

exec wails3 dev
