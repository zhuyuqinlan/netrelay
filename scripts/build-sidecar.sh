#!/usr/bin/env bash
# 兼容文档中的命名：构建 Tauri sidecar 核心二进制。
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
exec "$root/scripts/build-desktop.sh" "$@"
