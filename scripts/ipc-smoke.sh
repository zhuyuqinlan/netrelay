#!/usr/bin/env bash
# 启动真实 server 与 core 进程，验证 `--ipc stdio` 的 stdout 只包含 NDJSON 协议消息。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

tmp="$(mktemp -d /tmp/opencode/netrelay-ipc.XXXXXX)"
pids=()
cleanup() {
  for pid in "${pids[@]:-}"; do
    kill -INT "$pid" 2>/dev/null || true
  done
  for pid in "${pids[@]:-}"; do
    wait "$pid" 2>/dev/null || true
  done
  exec 3>&- 2>/dev/null || true
  rm -rf "$tmp"
}
trap cleanup EXIT

go build -o "$tmp/netrelay-server" ./cmd/netrelay-server
go build -o "$tmp/netrelay-core" ./cmd/netrelay-core

read -r device_id token < <("$tmp/netrelay-core" gen-device | awk -F': ' '/device_id/{id=$2} /token/{t=$2} END{print id, t}')

cat > "$tmp/server.yaml" <<EOF
server:
  listen: "127.0.0.1:0"
  path: "/znet"
  log:
    level: info
devices:
  - id: "$device_id"
    token: "$token"
    permissions:
      allowed_owners: ["*"]
EOF

"$tmp/netrelay-server" -config "$tmp/server.yaml" >"$tmp/server.out" 2>"$tmp/server.err" &
pids+=("$!")
for _ in $(seq 1 50); do
  grep -q 'wss: listening' "$tmp/server.err" && break
  sleep 0.1
done
addr="$(grep -o 'addr=[^ ]*' "$tmp/server.err" | head -1 | cut -d= -f2)"
if [[ -z "$addr" ]]; then
  cat "$tmp/server.err" >&2
  echo "无法解析服务端监听地址" >&2
  exit 1
fi

cat > "$tmp/client.yaml" <<EOF
device:
  id: "$device_id"
  name: "ipc-smoke"
  token: "$token"
server:
  url: "ws://$addr/znet"
ipc:
  mode: "stdio"
log:
  level: info
EOF

mkfifo "$tmp/in"
"$tmp/netrelay-core" -config "$tmp/client.yaml" --ipc stdio <"$tmp/in" >"$tmp/core.out" 2>"$tmp/core.err" &
core_pid=$!
pids+=("$core_pid")
exec 3>"$tmp/in"

# 等待连接成功，避免 status 恰好落在线前。
for _ in $(seq 1 100); do
  grep -q 'client: connected' "$tmp/core.err" && break
  if ! kill -0 "$core_pid" 2>/dev/null; then
    cat "$tmp/core.err" >&2
    echo "netrelay-core 提前退出" >&2
    exit 1
  fi
  sleep 0.1
done

printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"status"}' >&3
for _ in $(seq 1 100); do
  grep -q '"id":1' "$tmp/core.out" && break
  sleep 0.1
done

printf '%s\n' '{"jsonrpc":"2.0","id":2,"method":"core.shutdown"}' >&3
for _ in $(seq 1 50); do
  kill -0 "$core_pid" 2>/dev/null || break
  sleep 0.1
done
if kill -0 "$core_pid" 2>/dev/null; then
  echo "core.shutdown 后进程未退出" >&2
  exit 1
fi

python3 - "$tmp/core.out" <<'PY'
import json, sys
path = sys.argv[1]
lines = [l for l in open(path).read().splitlines() if l.strip()]
if not lines:
    raise SystemExit("stdout 没有输出")
ids = set()
for line in lines:
    try:
        msg = json.loads(line)
    except Exception as exc:
        raise SystemExit(f"stdout 含非 JSON 行: {line!r} ({exc})")
    if msg.get("jsonrpc") != "2.0":
        raise SystemExit(f"非 JSON-RPC 2.0 消息: {line!r}")
    if "id" in msg:
        ids.add(msg["id"])
if 1 not in ids or 2 not in ids:
    raise SystemExit(f"缺少响应 id: {ids}")
status = [json.loads(l) for l in lines if json.loads(l).get("id") == 1][0]
if not status.get("result", {}).get("online"):
    raise SystemExit(f"status 未显示在线: {status}")
print(f"IPC smoke 通过：{len(lines)} 行 NDJSON，全部为 JSON-RPC 2.0")
PY

if grep -Eq '^(time=|level=|.*msg=)' "$tmp/core.out"; then
  echo "stdout 混入了日志内容" >&2
  exit 1
fi
