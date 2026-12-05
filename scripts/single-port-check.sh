#!/usr/bin/env bash
# 启动服务端二进制，断言该进程只有一个 TCP LISTEN，且端口与日志一致。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

bin="${1:-}"
if [[ -z "$bin" ]]; then
  bin="dist/bin/netrelay-server-$(go env GOOS)-$(go env GOARCH)"
fi
if [[ ! -x "$bin" ]]; then
  echo "缺少服务端产物：$bin（先执行 make build）" >&2
  exit 1
fi
if ! command -v ss >/dev/null 2>&1; then
  echo "ss 未安装，跳过单端口检查" >&2
  exit 0
fi

tmp="$(mktemp -d /tmp/opencode/netrelay-port.XXXXXX)"
pid=""
cleanup() {
  if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
    kill -INT "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT

token="$("$bin" gen-token)"
cat > "$tmp/server.yaml" <<EOF
server:
  listen: "127.0.0.1:0"
  path: "/znet"
  admin:
    enabled: true
    unix_socket: "$tmp/admin.sock"
  log:
    level: info
    format: text
devices:
  - id: "dev_bgreabmrhp5yjsi2mfqe3f2giy"
    token: "$token"
    permissions:
      allowed_owners: ["*"]
EOF

"$bin" -config "$tmp/server.yaml" >"$tmp/server.log" 2>&1 &
pid=$!

for _ in $(seq 1 50); do
  if grep -q 'wss: listening' "$tmp/server.log"; then
    break
  fi
  if ! kill -0 "$pid" 2>/dev/null; then
    cat "$tmp/server.log" >&2
    echo "服务端提前退出" >&2
    exit 1
  fi
  sleep 0.1
done

addr="$(grep -o 'addr=[^ ]*' "$tmp/server.log" | head -1 | cut -d= -f2)"
if [[ -z "$addr" ]]; then
  cat "$tmp/server.log" >&2
  echo "无法从日志解析监听地址" >&2
  exit 1
fi
port="${addr##*:}"

listeners="$(ss -ltnpH 2>/dev/null | grep "pid=$pid," || true)"
count="$(printf '%s\n' "$listeners" | grep -c . || true)"
if [[ "$count" -ne 1 ]]; then
  echo "期望 1 个 TCP LISTEN，实际 $count：" >&2
  printf '%s\n' "$listeners" >&2
  exit 1
fi
if ! printf '%s\n' "$listeners" | grep -q ":$port "; then
  echo "监听端口与日志不一致（$port）：" >&2
  printf '%s\n' "$listeners" >&2
  exit 1
fi
# 管理接口必须是 Unix Socket，而不是额外 TCP 端口。
if ! [[ -S "$tmp/admin.sock" ]]; then
  echo "管理接口不是 Unix Socket：$tmp/admin.sock" >&2
  exit 1
fi

echo "单端口检查通过：$listeners"
