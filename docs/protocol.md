# NetRelay 通信协议规范（v1）

> Phase 1 产出。协议版本：`proto=1`；WebSocket 子协议：`netrelay.v1`。
> 本文是 Phase 2 实现与测试的唯一协议依据。任何字段变更必须先改本文。

## 1. 设计目标

1. 一条 WSS 长连接承载多个独立 TCP 流。
2. 控制消息与业务数据严格区分；业务数据不走 JSON/Base64。
3. 支持设备注册、认证、服务发布/撤销/发现、逻辑流建立/关闭。
4. 支持 TCP 半关闭、背压、异常中止、流量统计。
5. 对非法帧、超限、未授权访问有明确的拒绝路径。
6. 可向前兼容：新增字段不破坏旧客户端；不兼容变更走新的协议版本。

## 2. 传输层

### 2.1 端点

```text
wss://<server>:32920/znet
Sec-WebSocket-Protocol: netrelay.v1
```

- 只使用 BinaryMessage。
- 客户端必须携带子协议；服务端只接受 `netrelay.v1`。缺失或不匹配 → HTTP 400。
- 部署上允许两种 TLS 终止方式：Go 进程直接 `wss://`（配置证书），或前置反向代理终止 TLS 后以明文 WS 转发到 Go 进程（Go 不配置证书）。两种方式下的帧协议完全一致。
- 服务端强制 HTTP/1.1，不承诺 WebSocket over HTTP/2。
- 默认关闭 permessage-deflate。
- 客户端不得依赖 `Origin`；服务端对原生客户端（无 Origin）放行，对浏览器 Origin 采用可选白名单。

### 2.2 WebSocket 消息与帧

一条 WebSocket BinaryMessage 可以包含 **一个或多个完整帧**。接收方按帧头中的 `payload_len` 循环解析，直到消息结束。

规则：

- 帧不得跨 WebSocket 消息拆分。
- 消息末尾出现不完整帧头/负载 → `PROTOCOL_ERROR`，关闭连接。
- 单条 WS 消息上限 `1 MiB`；超限由 WebSocket 层以 1009 关闭。
- 发送方可以合并小帧以减少开销；控制帧优先，不被数据帧无限期压后。

### 2.3 帧头

固定 12 字节，BigEndian：

| 偏移 | 长度 | 字段 | 说明 |
|---|---|---|---|
| 0 | 1 | `version` | 固定 `0x01` |
| 1 | 1 | `type` | 帧类型 |
| 2 | 2 | `flags` | 位标志 |
| 4 | 4 | `stream_id` | `0` = 控制帧；非 0 = 流帧 |
| 8 | 4 | `payload_len` | 负载字节数，不含帧头 |

```text
 0                   1                   2                   3
 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
+----------------+----------------+-------------------------------+
|    version     |      type      |            flags              |
+----------------+----------------+-------------------------------+
|                          stream_id                            |
+---------------------------------------------------------------+
|                          payload_len                          |
+---------------------------------------------------------------+
```

不做帧级 CRC：TLS 与 WebSocket/TCP 已提供完整性校验。

### 2.4 帧标志

| 位 | 名称 | 适用 | 含义 |
|---|---|---|---|
| `0x0001` | `FIN` | `CLOSE_STREAM` | 本端不再发送 DATA；反向仍可读 |
| `0x0002` | `RST` | `CLOSE_STREAM` | 立即中止双向流，丢弃缓冲 |
| 其他 | 保留 | — | 必须为 0；非 0 视为协议错误 |

`DATA` 帧的 `flags` 必须为 0；`FIN/RST` 只能出现在 `CLOSE_STREAM` 上。

### 2.5 流 ID 分配

| 发起方 | stream_id |
|---|---|
| 客户端发起 | 奇数：1, 3, 5, ... |
| 服务端发起 | 偶数：2, 4, 6, ... |
| 控制帧 | 0 |

- 服务端只接受客户端发起的奇数流；客户端只接受服务端发起的偶数流。违反 → `PROTOCOL_ERROR`。
- 流 ID 在单条会话内单调递增，不复用；32 位耗尽前必须重建会话（实际不可能在合理时间内耗尽）。
- 每条流在任一时刻最多有一个 `OPEN_STREAM`。

### 2.6 帧类型总表

控制帧（`stream_id=0`）：

| 值 | 名称 | 方向 | 用途 |
|---|---|---|---|
| `0x01` | `REGISTER` | C→S | 注册设备身份与协议版本 |
| `0x02` | `CHALLENGE` | S→C | 下发认证 nonce |
| `0x03` | `AUTH` | C→S | 提交 HMAC proof |
| `0x04` | `AUTH_OK` | S→C | 认证成功、会话参数 |
| `0x05` | `HEARTBEAT` | C→S | 应用层心跳 |
| `0x06` | `HEARTBEAT_ACK` | S→C | 心跳回应 |
| `0x07` | `ERROR` | 双向 | 控制面错误 |
| `0x08` | `GOODBYE` | 双向 | 优雅关闭 |
| `0x09` | `STATS` | C→S | 请求统计 |
| `0x0A` | `STATS_RESULT` | S→C | 统计结果 |
| `0x10` | `DEVICE_LIST` | C→S | 请求设备列表 |
| `0x11` | `DEVICE_LIST_RESULT` | S→C | 设备列表结果 |
| `0x12` | `DEVICE_EVENT` | S→C | 设备上下线事件 |
| `0x13` | `SERVICE_PUBLISH` | C→S | 发布/更新服务 |
| `0x14` | `SERVICE_PUBLISH_OK` | S→C | 发布结果 |
| `0x15` | `SERVICE_UNPUBLISH` | C→S | 撤销服务 |
| `0x16` | `SERVICE_UNPUBLISH_OK` | S→C | 撤销结果 |
| `0x17` | `SERVICE_LIST` | C→S | 查询可访问服务 |
| `0x18` | `SERVICE_LIST_RESULT` | S→C | 服务列表结果 |
| `0x19` | `SERVICE_EVENT` | S→C | 服务发布/撤销/状态事件 |

流帧（`stream_id != 0`）：

| 值 | 名称 | 方向 | 用途 |
|---|---|---|---|
| `0x20` | `OPEN_STREAM` | 双向 | 请求建立逻辑流 |
| `0x21` | `STREAM_ACCEPT` | 双向 | 接受逻辑流 |
| `0x22` | `STREAM_REJECT` | 双向 | 拒绝逻辑流 |
| `0x23` | `DATA` | 双向 | TCP 字节片段 |
| `0x24` | `CLOSE_STREAM` | 双向 | 半关闭或中止 |
| `0x25` | `WINDOW_UPDATE` | 双向 | 增加对端发送窗口 |

范围约定：`0x01–0x1F` 控制帧；`0x20–0x2F` 流帧；其余保留。未知控制类型忽略并记 debug；未知流类型回 `STREAM_REJECT(PROTOCOL_ERROR)`。

### 2.7 长度限制

| 对象 | 上限 |
|---|---|
| `DATA` 负载 | `32768` 字节 |
| 控制帧 JSON 负载 | `65536` 字节 |
| `WINDOW_UPDATE` 负载 | 4 字节 |
| `CLOSE_STREAM` 负载 | 0 字节 |
| 单条 WS 消息 | `1048576` 字节 |
| 单条流并发 | 由 AUTH_OK 的 `max_streams` 决定 |
| 单设备服务数 | 默认 32 |
| 单服务 ACL 设备数 | 64 |

超限处理：

- 帧头声明超限 → `ERROR(PROTOCOL_ERROR)` 或直接关闭；不得分配对应内存。
- WS 消息超限 → 1009 关闭。
- 控制 JSON 非法 UTF-8 → `ERROR(BAD_REQUEST)`；同一会话 3 次解析失败 → 关闭。

## 3. 认证与注册

### 3.1 时序

```text
Client                                   Server
  | -- WS Upgrade (netrelay.v1) ----------> |
  | <------------- 101 Switching Protocols -|
  | -- REGISTER --------------------------> |
  | <--------------------------- CHALLENGE -|
  | -- AUTH(proof) -----------------------> |
  | <------------------------------ AUTH_OK-|
  | -- DEVICE_LIST / SERVICE_LIST --------> |
  | <-------------------------- RESULT -----|
  | -- HEARTBEAT (every 20s) -------------> |
  | <------------------------- HEARTBEAT_ACK|
```

- 连接后 `5s` 内必须收到合法 `REGISTER`。
- `CHALLENGE` 后 `10s` 内必须收到合法 `AUTH`。
- `AUTH_OK` 之前只允许 `REGISTER`、`AUTH`、`ERROR`、`GOODBYE`；其他帧 → `ERROR(UNAUTHORIZED)` 并关闭。
- 认证总超时 `10s`；失败 5 次/IP/分钟 → 封禁 60s。

### 3.1.1 标识与密钥格式

| 对象 | 格式 | 说明 |
|---|---|---|
| `device_id` | `dev_` + base32(16 字节随机数，小写无填充) | 共 30 字符；客户端首次启动生成并持久化 |
| `device_name` | 1–64 字符 | 展示名；允许中文/空格，服务端去除首尾空白 |
| `token` | base64url(32 字节随机数，无填充) | 43 字符；服务端配置与客户端本地各存一份 |
| `session_id` | `sess_` + base32(16 字节随机数) | 服务端生成，仅用于日志/追踪 |
| `nonce` | base64url(16 字节随机数) | 22 字符，一次性 |
| `service_name` | `^[a-z0-9][a-z0-9_-]{0,31}$` | 单设备内唯一 |
| `service_id` | `svc_` + hex(SHA-256(device_id + "\n" + name))[:20] | 24 字符；确定性 |
| `mapping_id` | `^[a-z0-9][a-z0-9_-]{0,63}$` | 客户端本地标识 |

> 本文出现的 `dev_a`、`dev_b`、`svc_web`、`sess_...` 仅为叙述简写，实际值必须符合上表格式；完整示例见 `dev_bgreabmrhp5yjsi2mfqe3f2giy`。

连接凭证：

- 服务端在配置文件的 `server.password` 设置共享密码；留空表示不校验凭证。
- 客户端把同一密码填入“连接凭证”（可选）；未设置密码时留空即可。
- 密码只用于派生 HMAC 密钥，不进入协议、日志或 IPC 的明文返回。
- `gen-device` 仍可生成 `device_id`；旧版按设备 Token 校验仍兼容（未设置 server.password 且设备配置了 Token 时生效）。

### 3.2 REGISTER

```json
{
  "proto": 1,
  "min_proto": 1,
  "device_id": "dev_bgreabmrhp5yjsi2mfqe3f2giy",
  "device_name": "A-laptop",
  "client_version": "0.1.0",
  "capabilities": ["tcp", "publish", "mapping", "stats", "half-close"]
}
```

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `proto` | int | 是 | 客户端最高协议版本 |
| `min_proto` | int | 是 | 客户端最低可接受版本 |
| `device_id` | string | 是 | 客户端持久化的设备 ID；未在服务端配置中列出的会自动登记 |
| `device_name` | string | 否 | 展示名；长度 ≤ 64；服务端以配置为准，可覆盖 |
| `client_version` | string | 是 | 应用版本，仅用于展示/日志 |
| `capabilities` | string[] | 否 | 能力声明，未知值忽略 |

服务端行为：

- 版本无交集 → `ERROR(UNSUPPORTED_VERSION)`，关闭（4001）。
- 服务端未设置共享密码且该设备未配置 Token → 免凭证模式，直接进入 `AUTH_OK`。
- 服务端设置了共享密码 → 所有客户端必须提交相同密码的 proof，否则 `ERROR(UNAUTHORIZED)`，关闭（4000）。
- 日志记录来源 IP 与 device_id，不记录密码/Token。
- 设备已有活跃会话：
  - `allow_takeover: true`（默认）→ 旧会话收 `GOODBYE(TAKEOVER)`，旧流全部 RST，新会话继续。
  - `false` → 新会话 `ERROR(LIMIT_EXCEEDED)`，关闭。
- 生成 16 字节 nonce，回复 `CHALLENGE`。

### 3.3 CHALLENGE

```json
{
  "req_id": 1,
  "nonce": "u9Qm3xT0k2V6pR8sW1yZ4A",
  "ts": 1765000000,
  "exp": 1765000030,
  "alg": "HMAC-SHA256"
}
```

- `nonce`：16 字节随机数的 base64url（无填充）。
- `ts`/`exp`：服务端 Unix 秒；TTL 30 秒。
- 同一连接只允许一个未完成 challenge；重复 `REGISTER` → `ERROR(BAD_REQUEST)`。

### 3.4 AUTH

```json
{
  "req_id": 1,
  "device_id": "dev_bgreabmrhp5yjsi2mfqe3f2giy",
  "nonce": "u9Qm3xT0k2V6pR8sW1yZ4A",
  "proof": "5mJ0b9Q2m8s3X1c7V4n6K0p9R2t5Y8u1I3o4P6a7S8d"
}
```

Proof 计算：

```text
key   = SHA-256(服务端共享密码 或 设备 Token)
msg   = "netrelay-auth-v1\n" + device_id + "\n" + nonce + "\n" + ts
proof = base64url(HMAC-SHA256(key, msg))
```

免凭证模式下（服务端未设置密码且设备未配置 Token）服务端不校验 proof。

- `ts` 使用 CHALLENGE 中的值，不要求客户端时钟准确。
- 服务端校验：device_id 与 REGISTER 一致、nonce 一致且未过期；无密码时跳过 proof 校验，有密码时常量时间比较 proof。
- Nonce 一次性使用；失败后必须重新 `REGISTER` 获取新 nonce。
- 不记录 token、proof、完整 AUTH 帧。

### 3.5 AUTH_OK

```json
{
  "device_id": "dev_bgreabmrhp5yjsi2mfqe3f2giy",
  "device_name": "A-laptop",
  "session_id": "sess_yotb5a3qvqet4moaitum7wszju",
  "proto": 1,
  "server_time": 1765000001,
  "heartbeat_interval_ms": 20000,
  "limits": {
    "max_frame_bytes": 32768,
    "max_control_bytes": 65536,
    "stream_window_bytes": 262144,
    "window_update_threshold_bytes": 65536,
    "max_streams": 64,
    "max_streams_global": 1024,
    "idle_stream_timeout_ms": 300000,
    "open_timeout_ms": 10000,
    "max_services": 32
  }
}
```

客户端必须使用服务端下发的 limits，而不是本地默认值。服务端可以在后续版本增加字段；客户端忽略未知字段。

## 4. 设备与服务

### 4.1 设备列表

请求：

```json
{ "req_id": 9, "offset": 0, "limit": 200 }
```

结果：

```json
{
  "req_id": 9,
  "devices": [
    {
      "device_id": "dev_bgreabmrhp5yjsi2mfqe3f2giy",
      "device_name": "A-laptop",
      "online": true,
      "last_seen": 1765000000,
      "published_services": 2,
      "client_version": "0.1.0"
    }
  ],
  "next_offset": null
}
```

- 列表包含配置中的离线设备；`online=false`，`last_seen` 可能为 0（服务端重启后未见过）。
- 按 `device_id` 稳定排序；`limit` 上限 500。
- `next_offset` 为 null 表示没有更多。

设备事件：

```json
{ "event": "online", "device_id": "dev_...", "device_name": "A-laptop", "last_seen": 1765000000, "published_services": 1 }
```

`event`：`online` | `offline` | `updated`。广播给所有已认证设备。

### 4.2 发布服务

```json
{
  "req_id": 10,
  "service_id": "svc_9fcd8b654dfd0e80daa0",
  "name": "web",
  "protocol": "tcp",
  "target": "127.0.0.1:8080",
  "access": "allowlist",
  "allowed_devices": ["dev_q2g3octfbmytrpbli2q4cecyau"],
  "description": "A 的本地 Web 服务"
}
```

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `req_id` | int | 是 | 请求关联 ID |
| `service_id` | string | 否 | 若提供，必须等于服务端计算结果；否则忽略并返回计算值 |
| `name` | string | 是 | 单设备唯一，`^[a-z0-9][a-z0-9_-]{0,31}$` |
| `protocol` | string | 否 | v1 固定 `tcp`；缺省为 `tcp`，其他值返回 `BAD_REQUEST` |
| `target` | string | 是 | `host:port`，≤ 255 字节；不支持 URL/scheme；由发布者本地拨号 |
| `access` | string | 是 | `public` / `allowlist` / `private` |
| `allowed_devices` | string[] | 条件 | `allowlist` 必填；≤ 64 个 |
| `description` | string | 否 | ≤ 200 字符 |

Service ID 计算：

```text
service_id = "svc_" + hex(SHA-256(device_id + "\n" + name))[:20]
```

- 同名重复发布 = 更新（target/access/description 可改），`state="updated"`；Service ID 不变。
- 超过 `max_services` → `ERROR(LIMIT_EXCEEDED)`。
- 设备无发布权限 → `ERROR(FORBIDDEN)`。

响应：

```json
{ "req_id": 10, "service_id": "svc_...", "name": "web", "state": "published", "updated_at": 1765000002 }
```

`state`：`published` | `updated`。

### 4.3 撤销服务

```json
{ "req_id": 11, "service_id": "svc_..." }
```

响应：

```json
{ "req_id": 11, "service_id": "svc_...", "state": "unpublished" }
```

- 只能撤销本会话所属设备的服务；否则 `ERROR(FORBIDDEN)`。
- 已存在的流不强制中断（优雅撤销）；新 `OPEN_STREAM` 返回 `STREAM_REJECT(NOT_FOUND)`。
- 若配置 `drain_on_unpublish: false`，服务端对所有关联流发 `RST`（Phase 3 可选）。

### 4.4 服务列表 / 发现

请求：

```json
{ "req_id": 12, "offset": 0, "limit": 200, "include_self": true }
```

结果：

```json
{
  "req_id": 12,
  "services": [
    {
      "service_id": "svc_...",
      "device_id": "dev_a...",
      "device_name": "A-laptop",
      "name": "web",
      "protocol": "tcp",
      "description": "A 的本地 Web 服务",
      "access": "allowlist",
      "online": true,
      "updated_at": 1765000002
    }
  ],
  "next_offset": null
}
```

过滤规则：

- 只返回请求者有权访问的服务。
- `public`：所有已认证设备可见。
- `allowlist`：仅 `allowed_devices` 中的设备与发布者可见。
- `private`：仅发布者可见（用于自测/本机回环）。
- 设备级权限进一步限制：若请求者的 `allowed_owners` 不包含目标设备，则不可见。
- 未授权服务不出现在列表中，避免泄露存在性。
- `include_self=false` 时排除自己的服务。

服务事件：

```json
{ "event": "published", "service": { "...同列表示例..." } }
```

`event`：`published` | `updated` | `unpublished` | `online` | `offline`。仅推送给有权看到该服务的设备；发布者始终收到自己的事件。服务端可以对短时间内的多次变更做 200ms 合并。

## 5. 逻辑流

### 5.1 建立流程（B 访问 A 的服务）

```text
B core                Server                     A core
  |                      |                         |
  | OPEN_STREAM(17)      |                         |
  | service_id=svc_web   |                         |
  |--------------------->|                         |
  |                      | 校验 B 身份/ACL/在线     |
  |                      | OPEN_STREAM(18)         |
  |                      | service_id, origin=B    |
  |                      |------------------------>|
  |                      |                         | 校验 service 属于 A
  |                      |                         | dial 127.0.0.1:8080
  |                      |<---- STREAM_ACCEPT(18)--|
  |<-- STREAM_ACCEPT(17)-|                         |
  |                      |                         |
  | DATA(17) ----------->| DATA(18) -------------->|
  |<---------- DATA(17) -|<---------- DATA(18) -----|
  | CLOSE_STREAM(17,FIN)->| CLOSE_STREAM(18,FIN) -->|
  |<-- CLOSE_STREAM(17,FIN)| <-- CLOSE_STREAM(18,FIN)|
```

关键规则：

1. 服务端必须先完成 ACL/在线校验，才向 A 打开流。
2. A 必须先校验 `service_id` 属于自己且当前已发布，才拨号；否则 `STREAM_REJECT(FORBIDDEN/NOT_FOUND)`。
3. 服务端必须在向 B 发送 `STREAM_ACCEPT` **之前**建立 pair 映射，确保 A 的首个 DATA 能被路由。
4. B 在收到 `STREAM_ACCEPT` 之前不得发送 DATA；A 在发送 `STREAM_ACCEPT` 之前不得发送 DATA。
5. A 拨号失败 → `STREAM_REJECT`，服务端向 B 转发拒绝并清理两条流。

### 5.2 OPEN_STREAM 负载

B → Server：

```json
{
  "service_id": "svc_...",
  "mapping_id": "map-home-web",
  "req_id": 13
}
```

Server → A：

```json
{
  "origin_device_id": "dev_b...",
  "origin_device_name": "B-laptop",
  "origin_stream_id": 17,
  "service_id": "svc_...",
  "service_name": "web",
  "mapping_id": "map-home-web",
  "opened_at": 1765000003
}
```

- 帧头里的 `stream_id` 是接收方本端的流 ID（服务端→A 为偶数）。
- `origin_stream_id` 仅用于日志/追踪，不用于路由。
- `mapping_id` 是发起端本地映射的标识，便于排查；服务端不依赖它做授权。

### 5.3 STREAM_ACCEPT / STREAM_REJECT

`STREAM_ACCEPT`（同一条流的 `stream_id`）：

```json
{ "code": 0 }
```

`STREAM_REJECT`：

```json
{ "code": 6, "message": "service offline" }
```

- `message` ≤ 200 字符，不得包含内部地址、Token、堆栈。
- 服务端转发拒绝时使用相同 code；`OFFLINE` 表示发布者离线，`NOT_FOUND` 表示服务不存在/已撤销，`FORBIDDEN` 表示 ACL 拒绝，`LIMIT_EXCEEDED` 表示流数超限，`TIMEOUT` 表示拨号/接受超时。
- 拒绝后双方立即释放流，不发送 DATA。

### 5.4 DATA

```text
stream_id = 本端流 ID
flags     = 0
payload   = 原始 TCP 字节，长度 1..32768
```

- DATA 是 TCP 字节流片段；接收方按到达顺序写入本地 TCP，**不需要按帧重组**。
- 发送方可以把一次 `Read` 拆成多个 ≤32768 的帧；接收方也可以把多个帧合并写入。
- 单条流的所有 DATA 共享一个 `stream_window_bytes` 发送窗口。
- 不允许在 `OPEN_STREAM` 之前、`STREAM_ACCEPT` 之前、收到 `FIN` 之后发送 DATA。

#### 5.4.1 分片与重组

- **发送方分片**：每次从本地 TCP 读取最多 32768 字节，作为一个 DATA 帧；大块数据自然拆成多帧。
- **接收方重组**：不需要按帧做业务重组。DATA 帧的边界没有业务含义，接收方按序写入本地 TCP 即可；TCP 协议栈负责字节流的重组。
- 帧序由 WebSocket/TCP 保证；同一条流内不会乱序。
- 控制消息不做应用层分片。超过 64 KiB 的控制结果（设备/服务列表）通过 `offset/limit` 分页，而不是拆帧。
- 未来若出现必须超大传输的控制消息，新增独立帧类型并在新 `proto` 版本中定义，不复用 DATA。

### 5.5 CLOSE_STREAM（半关闭 / 中止）

```text
flags = FIN 或 RST
payload_len = 0
```

FIN：

- 发送方承诺不再发送 DATA，但继续接收反向 DATA。
- **有序性**：同一流上的 DATA 与 FIN 必须共用同一有序发送队列，FIN 不得越过仍在排队的 DATA；否则接收方可能先看到 EOF 而丢弃尾部数据。RST 属于中止语义，可以走优先队列并丢弃缓冲。
- 接收方对本地 TCP 调用 `CloseWrite()`（`*net.TCPConn`）；若底层不支持，则记录并在反向也结束后完全关闭。
- 双方都发送/收到 FIN 后，流进入 `CLOSED` 并释放。
- FIN 可重复发送；重复 FIN 幂等。

RST：

- 立即中止双向流，丢弃未消费缓冲，关闭本地连接。
- 服务端收到一侧 RST 后，向另一侧发送 RST，并释放 pair。
- RST 优先于 FIN；收到 RST 后忽略该流后续所有帧。

### 5.6 WINDOW_UPDATE

```text
stream_id = 本端流 ID
payload   = 4 字节 BigEndian uint32 credit（>0）
```

- 初始窗口由 `AUTH_OK.limits.stream_window_bytes` 决定，双方相同。
- 发送方维护 `send_window`；发送 DATA 前必须满足 `send_window >= len(payload)`，否则阻塞等待。
- 接收方在把数据写入本地 TCP（或转发到对端发送队列）后，累计 `consumed`；当 `consumed >= window_update_threshold_bytes` 时发送一次 `WINDOW_UPDATE(consumed)`，并清零。
- 接收方的 `recv_window` 不得为负；发送方的 `send_window` 不得超过 `2 × 初始窗口`。超出视为 `PROTOCOL_ERROR`，对该流发 RST。
- 不允许发送 0 credit 的更新。

### 5.7 流状态机

发起端：

```text
IDLE
 └─ send OPEN_STREAM → OPENING
      ├─ recv STREAM_ACCEPT → ESTABLISHED
      ├─ recv STREAM_REJECT → REJECTED → CLOSED
      └─ timeout → send RST → CLOSED

ESTABLISHED
 ├─ send CLOSE_STREAM(FIN) → HALF_CLOSED_LOCAL
 ├─ recv CLOSE_STREAM(FIN) → HALF_CLOSED_REMOTE
 └─ send/recv RST → CLOSED

HALF_CLOSED_LOCAL + recv FIN → CLOSED
HALF_CLOSED_REMOTE + send FIN → CLOSED
```

接收端：

```text
recv OPEN_STREAM → DIALING
 ├─ dial 成功 → send STREAM_ACCEPT → ESTABLISHED
 ├─ dial 失败/校验失败 → send STREAM_REJECT → CLOSED
 └─ timeout → send STREAM_REJECT(TIMEOUT) → CLOSED
```

服务端 pair：

```text
接收 OPEN_STREAM → 校验 → PENDING（向发布者开流）
 ├─ 发布者 ACCEPT → 建立 pair → 向发起者 ACCEPT → ESTABLISHED
 ├─ 发布者 REJECT/TIMEOUT → 向发起者 REJECT → CLOSED
 └─ 会话断开 → 向另一侧 RST → CLOSED
```

### 5.8 并发与公平性

- 每条流有独立的入站队列和发送窗口。
- 单条慢流不得阻塞其他流的控制帧和 DATA。
- 写调度：控制帧优先；DATA 按流轮转（round-robin），避免单条大流量流饥饿其他流。
- 允许合并同一方向的多个小帧到一条 WS 消息；合并上限 256 KiB 或 1ms，以先到者为准（Phase 3 优化，Phase 2 可逐帧发送）。

## 6. 心跳、超时与重连

### 6.1 心跳

- 客户端每 `20s` 发送 `HEARTBEAT`，携带单调递增 `seq`。
- 服务端立即回 `HEARTBEAT_ACK`，携带相同 `seq` 和服务端时间。
- 客户端连续 3 个心跳周期未收到 ACK → 判定连接失效，主动关闭并重连。
- 服务端读超时 `90s`（3 × 20s + 30s 宽限）；任何合法帧都会续期。
- 服务端可以额外发送 WebSocket Ping（30s）；Pong 由 gorilla 自动处理。应用层心跳是权威在线判定。

负载（两者都是 `stream_id=0` 的控制帧，JSON）：

`HEARTBEAT`：

```json
{ "seq": 42, "ts": 1765000042 }
```

`HEARTBEAT_ACK`：

```json
{ "seq": 42, "server_time": 1765000043, "last_seen_ms": 1200 }
```

- `seq` 从 0 开始，单调递增；服务端只回显，不要求严格连续。
- `last_seen_ms` 是服务端记录的本会话最近一次合法帧的间隔，用于客户端诊断；未知字段忽略。

### 6.2 超时表

| 阶段 | 超时 |
|---|---|
| WS 握手 | 10s |
| REGISTER | 5s |
| CHALLENGE→AUTH | 10s |
| 控制请求响应 | 10s |
| OPEN_STREAM 总超时（发起端） | 15s |
| 发布者拨号 | 10s |
| 发布者 ACCEPT/REJECT | 10s |
| 空闲流 | 300s（无 DATA） |
| 服务端优雅关闭 | 10s |
| 客户端重连退避 | 1s → 60s，指数 + 20% 抖动 |

### 6.3 重连

- 客户端检测到读错误、心跳超时、服务端 GOODBYE 非正常关闭 → 关闭会话，所有流 RST。
- 本地映射监听器保持运行；断线期间接受的新连接最多等待 `10s` 会话恢复，超时则关闭。
- 重连成功后：重新 `REGISTER/AUTH`、重新发布配置中的服务（Service ID 不变）、重新拉取设备/服务列表、恢复映射。
- 服务端在旧会话断开后立即清理其流和服务；新会话接管同名服务。
- 服务端重启后客户端按退避重连，不需要人工干预。

## 7. 错误码、GOODBYE 与统计

| code | 名称 | 含义 |
|---|---|---|
| 0 | `OK` | 成功 |
| 1 | `BAD_REQUEST` | 字段缺失/格式错误 |
| 2 | `UNAUTHORIZED` | 未认证/认证失败 |
| 3 | `FORBIDDEN` | 无权限（ACL/设备级） |
| 4 | `NOT_FOUND` | 设备/服务/流不存在 |
| 5 | `CONFLICT` | 服务名冲突/重复操作冲突 |
| 6 | `OFFLINE` | 目标设备离线 |
| 7 | `LIMIT_EXCEEDED` | 连接/流/服务数超限 |
| 8 | `TIMEOUT` | 拨号/接受/请求超时 |
| 9 | `PROTOCOL_ERROR` | 帧格式/状态机违反 |
| 10 | `INTERNAL` | 服务端内部错误 |
| 11 | `UNSUPPORTED_VERSION` | 协议版本不兼容 |
| 12 | `RATE_LIMITED` | 触发速率限制 |

控制面错误用 `ERROR`：

```json
{ "req_id": 10, "code": 3, "message": "forbidden", "fatal": false, "stream_id": 0 }
```

流级错误用 `STREAM_REJECT`；已建立流的异常用 `CLOSE_STREAM(RST)`。

### 7.1 GOODBYE

```json
{
  "code": 4003,
  "reason": "server_shutdown",
  "retry_after_ms": 5000,
  "message": "server is restarting"
}
```

| 字段 | 说明 |
|---|---|
| `code` | 建议的 WebSocket 关闭码；0 表示不指定 |
| `reason` | `server_shutdown` / `takeover` / `client_shutdown` / `policy` |
| `retry_after_ms` | 建议重连延迟；仅提示，客户端仍按自己的退避策略 |
| `message` | ≤ 200 字符，人类可读 |

### 7.2 STATS / STATS_RESULT

请求（`STATS`，0x09）：

```json
{ "req_id": 14 }
```

结果（服务端视角，按设备）：

```json
{
  "req_id": 14,
  "device_id": "dev_...",
  "uptime_ms": 3600000,
  "streams_open": 3,
  "streams_total": 42,
  "bytes_up": 1048576,
  "bytes_down": 2097152,
  "stream_rejects": 1,
  "reconnect_count": 0
}
```

- `bytes_up`：客户端 → 服务端方向的业务字节。
- `bytes_down`：服务端 → 客户端方向。
- 服务端全局统计通过 Unix Socket `/stats` 获取，不占用 WS 控制帧。
- 客户端 UI 的首页流量优先使用本地计数（实时），服务端统计用于对账。

## 8. WebSocket 关闭码

| code | 含义 |
|---|---|
| 1000 | 正常关闭 |
| 1001 | 端点离开 |
| 1008 | 策略拒绝 |
| 1009 | 消息过大 |
| 1011 | 内部错误 |
| 4000 | 认证失败 |
| 4001 | 协议错误 |
| 4002 | 会话被接管 |
| 4003 | 服务端关闭 |
| 4004 | 限流/封禁 |

`GOODBYE` 是应用层优雅关闭；WebSocket 关闭码用于传输层收尾。两者可以同时出现。

## 9. 示例：完整帧序列

假设 B 访问 A 的 `web` 服务，B 的本地映射端口收到一个 HTTP 请求：

```text
B -> S  OPEN_STREAM sid=17  {"service_id":"svc_web","mapping_id":"map1","req_id":13}
S -> A  OPEN_STREAM sid=18  {"origin_device_id":"dev_b","origin_stream_id":17,"service_id":"svc_web","service_name":"web",...}
A -> S  STREAM_ACCEPT sid=18 {"code":0}
S -> B  STREAM_ACCEPT sid=17 {"code":0}
B -> S  DATA sid=17  "GET / HTTP/1.1\r\nHost: ...\r\n\r\n"
S -> A  DATA sid=18  "GET / HTTP/1.1\r\nHost: ...\r\n\r\n"
A -> S  DATA sid=18  "HTTP/1.1 200 OK\r\n...\r\n\r\nhello"
S -> B  DATA sid=17  "HTTP/1.1 200 OK\r\n...\r\n\r\nhello"
A -> S  CLOSE_STREAM sid=18 flags=FIN
S -> B  CLOSE_STREAM sid=17 flags=FIN
B -> S  CLOSE_STREAM sid=17 flags=FIN
S -> A  CLOSE_STREAM sid=18 flags=FIN
```

注意：B 收到 FIN 后仍可发送剩余请求体；A 也可以先发 FIN 再继续读。半关闭是双向独立的。

## 10. 协议校验清单（实现必须逐条覆盖）

1. 帧头版本、类型、长度、保留位。
2. `stream_id=0` 与流帧的分离。
3. 奇偶流 ID 校验。
4. 控制 JSON 大小、UTF-8、字段类型、未知字段。
5. 认证前只允许 REGISTER/AUTH/ERROR/GOODBYE。
6. 每条流的 `OPEN → ACCEPT/REJECT → DATA → FIN/RST` 状态迁移。
7. DATA 长度 ≤32768；窗口不超发。
8. WINDOW_UPDATE credit >0；窗口不溢出。
9. FIN/RST 幂等；RST 优先。
10. 流数、服务数、帧率、打开速率限制。
11. 未授权 `service_id` 不泄露存在性。
12. 会话关闭时所有流、pair、队列、定时器释放。
13. 任何 goroutine 阻塞都有超时或 context 取消路径。
14. 任何错误都不得 panic；不得记录 Token/proof。

## 11. 版本兼容策略

- 应用版本与协议版本独立。应用 `v1.x` 可以使用 `proto=1`。
- 新增可选 JSON 字段：旧端忽略；不提升 `proto`。
- 新增控制帧类型：旧端忽略；不提升 `proto`（若该帧不是必需）。
- 删除/重命名字段、改变状态机语义、改变帧头：提升 `proto` 主版本，并使用新的 WebSocket 子协议（`netrelay.v2`）。
- 服务端同时支持 `netrelay.v1` 与未来 `v2` 的过渡期至少一个发布周期。
- 客户端在 `REGISTER` 中声明 `min_proto/proto`；服务端选择最高交集；无交集则拒绝。
