#!/usr/bin/env bash
# 开发模式启动桌面端：先构建 sidecar，再运行 Tauri dev。
# 配置路径可通过 NETRELAY_CONFIG 指定，默认由应用自动查找 client.yaml。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
"$root/scripts/build-desktop.sh"

cd "$root/desktop"
exec pnpm tauri dev
