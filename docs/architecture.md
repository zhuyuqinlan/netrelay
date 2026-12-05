# NetRelay 总体架构

> Phase 1 产出。回答的核心问题：
>
> **在公网只有一个 TCP 32920 端口的前提下，如何让多个客户端通过同一条 WSS 入口，实现设备注册、服务发现、TCP 端口发布和双向流量中继？**

## 1. 目标与约束

### 1.1 目标

- 公网服务器只监听一个 TCP 端口 `32920`，路径 `/znet`。
- 所有设备主动连接服务器，不需要公网入站能力。
- 设备可以发布本地 TCP 服务；其他设备可以发现并按权限访问。
- 一条 WSS 长连接承载多个独立 TCP 流，支持双向、并发、半关闭、背压。
- 设备断线自动重连；服务端及时清理离线设备、服务和流。
- 服务端与客户端核心可测试、可观测、可打包；桌面端只负责 UI。

### 1.2 硬约束

| 约束 | 架构含义 |
|---|---|
| 只开放 32920 | 服务端不得 `net.Listen` 任何业务端口；所有业务数据复用设备 WSS 会话 |
| 客户端主动连接 | 服务端不主动拨客户端；NAT/防火墙友好 |
| 不依赖客户端公网 IP | 服务端只使用已建立的 WS 连接 |
| 一条 WSS 多条逻辑 TCP | 需要应用层多路复用与每流流控 |
| 服务端不额外监听 | 管理接口使用 Unix Socket；无 HTTP 管理端口 |
| 第一阶段不引入数据库 | 设备/服务/流状态全部在内存 |

## 2. 系统上下文

```text
                        公网服务器 play.zhuyuqinlan.top
                             TCP 32920 / WSS /znet
                                      |
                              NetRelay Server
                     +----------------+----------------+
                     |  设备注册 / 认证 / 服务目录     |
                     |  逻辑流配对 / 数据转发 / 限流   |
                     +----------------+----------------+
                                      |
              +-----------------------+-----------------------+
              |                       |                       |
          WSS 长连接              WSS 长连接              WSS 长连接
              |                       |                       |
          设备 A                   设备 B                   设备 C
      发布 127.0.0.1:8080      映射 127.0.0.1:18080     映射 127.0.0.1:18081
              |                       |                       |
        本地 TCP 服务            本地 TCP 客户端          本地 TCP 客户端
```

设备 A/B/C 各自只有一条到服务端的 WSS 会话。A 发布服务、B/C 创建本地映射后，B/C 访问本地端口，数据经服务端配对到 A 的会话，再由 A 拨本地目标。**服务端是唯一中继点，没有任何设备之间或服务端到客户端的额外监听端口。**

## 3. 分层与模块

### 3.1 三层

| 层 | 职责 | 不做什么 |
|---|---|---|
| 传输层 | WSS/TLS、Upgrade、心跳、读写超时、代理头、断线检测 | 不理解设备、服务、权限 |
| 控制层 | 注册、认证、设备/服务注册表、服务发现、ACL、逻辑流控制 | 不搬运业务字节 |
| 数据层 | 逻辑流、帧复用、窗口/背压、半关闭、配对转发、统计 | 不解析 HTTP/TLS 业务内容 |

### 3.2 目录结构

```text
netrelay/
├── cmd/
│   ├── netrelay-server/          # 服务端入口
│   └── netrelay-core/            # 客户端 Go 核心（CLI + Tauri sidecar）
├── internal/
│   ├── version/                  # 版本注入与 --version
│   ├── config/                   # 服务端/客户端 YAML、校验、env 展开
│   ├── logging/                  # slog、脱敏、审计
│   ├── protocol/                 # 帧头、类型、控制消息、编解码（纯逻辑，无 I/O）
│   ├── auth/                     # HMAC 挑战应答、nonce、失败限流
│   ├── registry/                 # 设备/服务注册表、ACL、快照
│   ├── session/                  # 单条 WSS 会话：读循环、写循环、流表、窗口
│   ├── relay/                    # 服务端：OPEN_STREAM 校验与两条流配对
│   ├── wsserver/                 # HTTP/TLS/WebSocket 服务端
│   ├── wsclient/                 # WebSocket 客户端、TLS、重连
│   ├── clientcore/               # 客户端核心：发布、映射、本地监听
│   ├── ipc/                      # stdio NDJSON JSON-RPC
│   ├── admin/                    # Unix Socket 只读管理接口
│   ├── stats/                    # 计数器、速率
│   └── testutil/                 # 内存 transport、临时证书、测试帧
├── desktop/                      # Tauri + Vue
│   ├── src/                      # Vue 页面 / stores / components
│   └── src-tauri/                # Rust sidecar 桥、tauri.conf.json
├── configs/                      # server / client-a / client 示例配置
├── scripts/                      # build / package / verify / integration
├── tests/integration/            # 多客户端集成测试（Go）
├── deploy/                       # systemd、反向代理示例
├── docs/
└── .github/workflows/
```

### 3.3 依赖方向

```text
protocol  ← 无内部依赖（只依赖标准库）
config    ← 只依赖标准库 + yaml
auth      ← protocol? 否（纯 HMAC/nonce）
registry  ← 无 I/O 依赖
session   ← protocol, stats
relay     ← session, registry
wsserver  ← session, config, auth
wsclient  ← session, config, auth
clientcore← wsclient, registry(本地视图), config, ipc
ipc       ← 无网络依赖
```

规则：

- `protocol` 不导入任何业务包；可单独 fuzz。
- `registry` 不持有网络连接；只存元数据和会话接口。
- `session` 不直接读配置文件；参数由构造函数注入。
- `relay` 不直接操作 WebSocket；只操作 `Session` / `Stream` 抽象。
- 任何跨网络写操作不得在持有注册表锁时执行。

## 4. 核心组件

### 4.1 WSS Server

职责：

- `http.Server` 只注册 `/znet`；其他路径 404。
- 强制 HTTP/1.1；`ReadHeaderTimeout=10s`；`MaxHeaderBytes=16KiB`。
- `websocket.Upgrader`：
  - `HandshakeTimeout=10s`
  - `ReadBufferSize/WriteBufferSize` 可配
  - `CheckOrigin`：允许空 Origin（原生客户端）；浏览器 Origin 走白名单
  - 子协议：只接受 `netrelay.v1`
- TLS（二选一，由 `tls.cert_file` / `tls.key_file` 是否设置决定）：
  - **有证书**：两项都设置时直接在 Go 内终止 TLS，`tls.Config` 从文件加载证书，`MinVersion=1.2`（推荐 1.3）；证书通过 `GetCertificate` 原子切换，支持 SIGHUP 热重载。
  - **无证书**：两项都为空时以明文 WS 监听，仅用于反向代理终止 TLS 或可信内网/测试环境；启动日志会给出警告。
  - 只设置其中一项（或文件不存在）时启动直接失败，避免误配置成明文。
  - 证书、私钥、CA 均可写相对路径，加载时相对于配置文件所在目录解析。
- 连接准入：
  - 每 IP 并发 WS 上限（默认 8）。
  - 握手速率限制（默认 10/min/IP）。
  - 未认证连接总数上限（默认 32）。
- 每个 Upgrade 成功后交给 `session.New`；session 负责认证与控制。

**单端口保证：** 组件只创建一个 TCP Listener。管理接口是 Unix Socket，不进入公网监听；`scripts/single-port-check.sh` 会在真实进程上用 `ss` 断言只有一个 TCP LISTEN。

**热重载：** SIGHUP 重新加载配置文件中的设备列表、Token、ACL 与证书内容（同一路径覆盖）。监听地址、路径、证书路径、限流/心跳参数变更需要重启进程。

### 4.2 Session

`session.Session` 是一个“带控制面的虚拟多路复用器”，对上层暴露：

```go
type Session interface {
    ID() string
    DeviceID() string
    RemoteAddr() net.Addr
    OpenStream(ctx context.Context, open protocol.OpenPayload) (net.Conn, error)
    AcceptStream() (InboundStream, error) // 带 OPEN 负载
    Close(code int, reason string) error
    Stats() Stats
}

type InboundStream struct {
    Stream net.Conn
    Open   protocol.OpenPayload
}
```

内部：

- **读循环（唯一）**：读 WS 消息 → 逐帧解析 → 控制帧交给控制处理器；流帧按 `stream_id` 投递。
- **写循环（唯一）**：优先控制队列，其次按流轮转的 DATA 队列；合并小帧；设置写超时。
- **流表**：`map[uint32]*stream`，含状态、窗口、队列、定时器。
- **控制请求表**：`map[uint64]chan response`，用于 `req_id` 关联。
- **窗口**：每流每方向一个 `send_window` / `recv_window`。
- **生命周期**：认证超时、心跳超时、空闲流超时、优雅关闭。

`session.Stream` 实现 `net.Conn`：

- `Read`：从入站队列读；FIN 后返回 EOF；RST 返回错误。
- `Write`：按 32 KiB 切片，等待发送窗口，入 DATA 队列。
- `CloseWrite`：发 `CLOSE_STREAM(FIN)`。
- `Close`：发 `CLOSE_STREAM(RST)`，释放队列。
- `SetDeadline`：只作用于该流，不作用于共享的 WS 连接。

这个抽象让转发层只需要 `io.Copy` / 半关闭工具，不需要理解帧。

### 4.3 控制层

#### 认证

```text
REGISTER → CHALLENGE → AUTH(HMAC) → AUTH_OK
```

- 设备配置是唯一身份来源；`device_id` 必须匹配配置。
- 会话身份在 AUTH_OK 后固定；后续消息中的任何 `device_id` 字段都不改变身份。
- Token 只存在于服务端配置与客户端本地配置；不通过协议传输。

#### 注册表

```go
type Device struct {
    ID        string
    Name      string
    Online    bool
    LastSeen  time.Time
    Session   Session        // nil 表示离线
    Services  map[string]*Service
    Perm      Permissions
}

type Service struct {
    ID          string
    DeviceID    string
    Name        string
    Protocol    string // v1 固定 "tcp"
    Target      string
    Access      AccessMode
    Allowed     map[string]struct{}
    Description string
    UpdatedAt   time.Time
}
```

- 启动时从配置载入已知设备（离线）。
- `AUTH_OK` 时绑定会话；旧会话被接管时先清理。
- 服务发布只作用于当前会话所属设备。
- 设备离线：标记 offline、删除服务、关闭所有关联流、广播事件。
- 所有查询返回快照，避免锁跨网络 I/O。

#### 服务发现与 ACL

- `SERVICE_LIST` 只返回调用者有权访问的服务；未授权服务不暴露存在性。
- ACL 判定顺序：
  1. 请求者设备级 `allowed_owners` 是否允许目标设备。
  2. 服务 `access`：`public` 放行；`private` 仅发布者；`allowlist` 检查设备 ID。
  3. 目标设备是否在线。
  4. 全局/设备流数限制。
- 任一失败 → `STREAM_REJECT`，不向发布者开流。

### 4.4 数据层：服务端配对

服务端收到 B 的 `OPEN_STREAM` 后：

```text
1. 从 session 上下文取 deviceB（已认证）
2. registry 查 serviceID → serviceA、deviceA
3. ACL + 在线 + 流数校验
4. deviceA.Session.OpenStream(openPayload{origin=B, service=...})
   ├─ 向 A 发送 OPEN_STREAM(even SID)
   ├─ 等 A 的 STREAM_ACCEPT/REJECT（10s）
   └─ 成功返回 A 侧 net.Conn
5. 建立 pair：B 侧 stream ↔ A 侧 stream
6. 向 B 发送 STREAM_ACCEPT
7. 两个方向各一个 goroutine：
   B→A: io.Copy(A, B) + CloseWrite
   A→B: io.Copy(B, A) + CloseWrite
8. 任一方向 RST/错误 → 关闭 pair；双向 FIN → 正常释放
```

**为什么先向 A 开流、再向 B ACCEPT：** A 可能在 ACCEPT 后立即发送数据（如 SMTP 欢迎语）。服务端必须在转发 ACCEPT 前把 pair 放入路由表，否则 A 的首个 DATA 找不到对端。

**背压链路：**

```text
B 本地 TCP 读 → B session 发送窗口 → WS → 服务端 B 流入队
→ 服务端 relay goroutine → A session 发送窗口 → WS → A 流队列
→ A 写入本地 TCP
```

- B 的窗口只有在服务端把数据交给 A 的发送队列后才补充；A 的窗口只有在 A 写入本地 TCP 后才补充。
- 因此 A 的本地 TCP 阻塞会逐级反压到 B 的本地 TCP，不会在服务端无限堆积。
- 每条流队列上限 = `window / frame + 2`；超限说明对端违反窗口，服务端 RST 该流并记日志。

### 4.5 客户端核心

职责：

- 读取客户端配置：设备 ID/Token、服务器 URL、发布列表、映射列表。
- 维护 WSS 会话、认证、心跳、重连。
- 发布配置中的服务；处理发布结果与错误。
- 为每个启用的映射启动本地 `net.Listener`（默认只绑定 `127.0.0.1`）。
- 接受本地连接 → `OPEN_STREAM(service_id)` → 成功后双向拷贝；失败则关闭本地连接。
- 处理服务端拨入的流：校验 `service_id` 属于本设备且已发布 → 拨本地 target（超时 10s）→ `STREAM_ACCEPT` → 拷贝。
- 将状态、设备/服务列表、日志、统计通过 IPC 提供给 Tauri。
- CLI 模式不启动 IPC，直接按配置运行，便于 Phase 2/3 验证。

**本地映射不实现任何代理协议解析**：它只是 TCP 转发。HTTP、SSH、数据库协议都透明。

### 4.6 IPC（Tauri）

- `netrelay-core --config ... --ipc stdio`
- stdout：NDJSON JSON-RPC 2.0；stderr：日志。
- Tauri Rust 侧：
  - 启动 sidecar（`externalBin`）。
  - 读取 stdout 行 → 解析 → `app.emit("core://event", ...)`。
  - Tauri command → 写一行 JSON 到 stdin。
  - 子进程退出 → 发事件给 UI；可手动重启。
  - 窗口关闭 → 先发 `core.shutdown`，等待 3s，再 kill。
- 事件：`state`、`devices`、`services`、`mappings`、`stats`、`log`、`error`。
- 命令：`status`、`devices.list`、`services.list`、`services.publish`、`services.unpublish`、`mappings.list/add/update/remove`、`logs.query`、`config.get`（Token 脱敏）、`config.update`、`core.shutdown`。
- 不在本地开 TCP 端口，不需要 IPC Token。

### 4.7 管理接口

- Unix Socket `/run/netrelay/admin.sock`，`0600`。
- 只读：`GET /healthz`、`/stats`、`/devices`、`/services`。
- 可选：`POST /reload`（等价 SIGHUP）用于重载设备 Token/ACL/证书。
- 不新增 TCP 端口；默认只允许本机 root/netrelay 用户。

## 5. 关键流程

### 5.1 启动与注册

```text
Server: load config → seed devices → start WSS listener → start admin socket
Client: load config → start local mappings (可先监听) → dial WSS
        → REGISTER → CHALLENGE → AUTH → AUTH_OK
        → publish configured services
        → fetch device/service lists
        → heartbeat loop
```

### 5.2 A 发布、B 映射、B 访问

```text
A: SERVICE_PUBLISH{name=web,target=127.0.0.1:8080,access=allowlist,allowed=[B]}
S: 计算 service_id，写入 registry，广播 SERVICE_EVENT 给 A/B
B: SERVICE_LIST → 看到 svc_web；用户/配置创建 mapping 127.0.0.1:18080 → dev_A/web
B: 本地 Listener 接受连接
B: OPEN_STREAM(svc_web)
S: ACL 通过 → 向 A 开流 → A 校验/拨号/ACCEPT
S: 向 B ACCEPT → 双向拷贝
B: 浏览器访问 http://127.0.0.1:18080 → A 的 127.0.0.1:8080
```

### 5.3 断线与重连

```text
Client: read error / heartbeat timeout
        → 关闭 session（所有流 RST）
        → 本地 mappings 继续 accept（等待最多 10s）
        → 指数退避重连
        → AUTH_OK
        → 重新发布配置中的服务（Service ID 不变）
        → 重新拉取列表
        → 新连接通过 mappings 建立新流
Server: session close
        → device offline
        → remove services
        → close pairs (RST to peers)
        → broadcast DEVICE_EVENT/SERVICE_EVENT
```

### 5.4 优雅关闭

服务端：

1. 停止接受新 WS。
2. 向所有会话发 `GOODBYE(SERVER_SHUTDOWN)`。
3. 等待 2s 让客户端关闭；关闭会话。
4. 等待 relay goroutine 退出，最长 10s。
5. 关闭 admin socket、释放证书、退出。

客户端：

1. 停止本地 Listener（不再 accept）。
2. 关闭所有映射连接。
3. 发 `GOODBYE`；关闭 WS。
4. 退出。

## 6. 并发模型

| 组件 | 协程 |
|---|---|
| 每个 WS 会话 | 1 读、1 写、1 心跳定时器、每流 1 接收/发送（或由队列驱动） |
| 服务端每条 pair | 2 个转发 goroutine |
| 每个本地 mapping | 1 accept 循环 + 每连接 1 goroutine |
| 注册表 | 读写锁，不跨 I/O |
| 写循环 | 单写者，控制优先，DATA 轮转 |

限制：

- 每设备最大流 64；全局 1024。
- 每映射最大 pending 连接 128。
- 每 IP 最大 WS 连接 8。
- 每会话写队列 4 MiB；每流队列 `window/frame+2` 帧。

所有阻塞点必须有：

- context 取消；
- 读/写 deadline；
- 或显式超时定时器。

禁止：

- 在持有锁时写网络。
- 无界 goroutine / 无界 channel。
- 无超时的 `io.Copy` 到共享 WS。
- 在 panic 后不清理流。

## 7. 容量与资源预算

默认参数：

| 参数 | 默认 | 说明 |
|---|---|---|
| 单帧 DATA | 32 KiB | 低开销与低延迟平衡 |
| 每流窗口 | 256 KiB | 8 帧；100ms RTT 下理论 ~20 Mbps/流 |
| 窗口更新阈值 | 64 KiB | 减少控制帧 |
| 每设备流 | 64 | 个人集群足够 |
| 全局流 | 1024 | 服务端上限 |
| 每设备服务 | 32 | 防止目录膨胀 |
| 每会话写队列 | 4 MiB | 慢客户端保护 |
| 设备数 | 64 | 可配置 |
| 每流空闲超时 | 300s | 防止僵尸流 |

内存上界（理论）：

```text
全局接收窗口 = 1024 × 256 KiB = 256 MiB
全局写队列   = 设备数 × 4 MiB（默认 64 × 4 = 256 MiB）
协议/连接/日志开销 = 数十 MiB
```

实际远低于上界；仍建议服务端 ≥2 GiB 内存，并通过 `max_streams_global`、`max_devices` 控制。若部署在 512 MiB VPS，降低 `stream_window_bytes=131072`、`max_streams_global=512`。

帧开销：

- 32 KiB DATA：12 B 帧头 + WebSocket 头（2–14 B）+ TLS 记录，约 0.1%。
- 1 KiB DATA：约 1–3%；Phase 3 合并小帧可降低。
- 控制消息是 JSON，频率低，可忽略。

**不承诺固定吞吐**；Phase 3 用基准测试给出本机与公网样本。

## 8. 安全模型

### 8.1 信任边界

```text
客户端本地 ──(TLS)──> 公网服务器 ──(TLS)──> 其他客户端
     ^                    ^
     |                    |
  本地用户可信        服务器运营者可信
```

- 服务器能看到中继的明文业务数据（TLS 在服务器终止）。这是 v1 的明确非目标：不做端到端加密。若未来需要，可在服务层加 per-service PSK + AEAD，但不进入 v1。
- 服务器不信任客户端声明的任何身份；只信任 AUTH 结果。
- 客户端不信任服务器下发的任意目标；只拨自己的配置/已发布 target。
- 服务端不拨任意地址；只通过已认证设备的会话转发。

### 8.2 主要防护

| 风险 | 防护 |
|---|---|
| 冒充设备 | HMAC 挑战应答；device_id 必须与 Token 绑定；AUTH 后忽略自称 ID |
| 未授权访问服务 | 服务 ACL + 设备级 allowed_owners；列表过滤；OPEN_STREAM 二次校验 |
| 任意目标 SSRF | 协议没有“目标地址”字段；目标只存在于发布者本地配置 |
| Token 泄露 | 不上线传输；日志脱敏；配置 0600；支持环境变量 |
| 暴力认证 | 每 IP 失败限流 + 封禁；nonce 一次性；常量时间比较 |
| 连接/流耗尽 | 每 IP/设备/全局上限；打开速率限制；空闲超时 |
| 慢消费者 | 每流窗口 + 有界队列；超限 RST；会话写超时 |
| 大帧/内存攻击 | 帧头上限、WS ReadLimit、控制 JSON 上限、分页 |
| 恶意帧 | 版本/类型/长度/奇偶/状态机校验；未知类型忽略或拒绝 |
| 重放 | nonce + 30s TTL + 一次性 |
| 代理头伪造 | 只信任配置的 CIDR；代理头仅用于日志/限流 |
| 管理面暴露 | 仅 Unix Socket 0600；无 TCP 管理端口 |
| 日志泄密 | 统一 redact；禁止记录 Token/proof/Authorization |

### 8.3 速率限制默认值

| 对象 | 限制 |
|---|---|
| WS 握手 | 10/min/IP，突发 20 |
| 未认证并发 | 32 全局 |
| 认证失败 | 5/min/IP → 封禁 60s |
| 控制帧 | 200/s/会话，突发 400 |
| OPEN_STREAM | 20/s/设备，突发 50 |
| SERVICE_PUBLISH | 5/s/设备 |
| 每 IP WS 连接 | 8 |
| 每设备 WS 连接 | 1（可接管） |

## 9. 故障模式与处理

| 故障 | 检测 | 处理 |
|---|---|---|
| WS 断开 | 读错误 / 心跳超时 | 会话关闭；所有流 RST；设备离线；客户端退避重连 |
| 设备重复登录 | 新 AUTH_OK | 默认接管：旧会话 GOODBYE + 关闭；新会话生效 |
| 发布者离线 | 会话关闭 | 删除服务；通知；后续 OPEN 返回 OFFLINE |
| 目标拨号失败 | `dial` 错误 | `STREAM_REJECT(INTERNAL/TIMEOUT)`；释放发起端流 |
| 目标不接受 | ACCEPT 超时 | `STREAM_REJECT(TIMEOUT)`；服务端释放两条流 |
| 慢消费者 | 窗口耗尽 / 队列满 | 反压；队列超限 → RST；会话写超时 → 关闭会话 |
| 半关闭不支持 | 本地连接非 TCP | 记录并退化为双向结束后完全关闭 |
| 服务端重启 | 客户端读错误 | 客户端重连；重新发布；映射保留 |
| 证书过期 | TLS 握手失败 | 启动时报错/告警；SIGHUP 热重载；客户端重连失败日志 |
| 时钟偏差 | nonce TTL | 使用服务端 ts；客户端不校验本地时间 |
| 内存压力 | 全局流/队列上限 | 拒绝新流（LIMIT_EXCEEDED）；不 OOM |
| 协议解析失败 | 帧校验 | ERROR + 关闭；不 panic；记录最小上下文 |
| 代理断开空闲连接 | 心跳停止 | 20s 心跳保持活跃；重连 |

## 10. 可观测性

### 10.1 日志

- 服务端：slog 文本/JSON → stderr/journald。
- 客户端核心：slog → stderr + 2000 条环形缓冲 → IPC。
- 字段：`device_id`、`service_id`、`stream_id`、`remote`、`duration_ms`、`bytes_in/out`、`err`。
- 审计：认证成功/失败、发布/撤销、授权拒绝、限流、接管、配置重载。
- 脱敏：Token、proof、完整配置、Authorization。

### 10.2 统计

服务端：

- `devices_online/total`
- `services_total`
- `streams_open/total`
- `bytes_up/down`（按设备、按服务）
- `auth_failures`、`rate_limited`、`stream_rejects`
- 每会话 RTT（心跳）、最后在线时间

客户端：

- 连接状态、重连次数、uptime
- 发布服务数、映射数、活动流
- 每映射 bytes up/down、错误数
- 最近日志

### 10.3 管理接口

- `GET /healthz`：进程、监听、会话数。
- `GET /stats`：JSON 快照。
- `GET /devices`、`/services`：只读快照。
- `POST /reload`：重载设备 Token/ACL/证书；失败返回错误，不破坏当前状态。

## 11. 部署拓扑

### 11.1 直连 TLS（推荐简单场景）

```text
Internet → :32920 (Go TLS + WSS) → NetRelay Server
```

- 证书文件由 DNS-01（acme.sh/lego）或现有证书系统签发。
- 只开放 32920/tcp。
- 证书热重载：SIGHUP。
- 注意：不能使用 HTTP-01/TLS-ALPN-01，因为 80/443 不开放。

### 11.2 反向代理（已有 Nginx/Caddy）

```text
Internet → :32920 (Nginx/Caddy TLS) → 127.0.0.1:32920 (Go WS)
```

- 公网仍只有一个端口 32920。
- 代理必须：
  - 转发 `Upgrade` / `Connection` 头；
  - 关闭响应缓冲；
  - `proxy_read_timeout` ≥ 3600s；
  - 传递真实 IP（`X-Forwarded-For`）；
  - 不重写 `/znet` 路径。
- Go 侧 `trusted_proxies` 只信任代理地址；`require_forwarded_proto: true` 可强制要求 HTTPS。

### 11.3 systemd

- `User=netrelay`，`NoNewPrivileges=true`，`ProtectSystem=strict`。
- 配置 `/etc/netrelay/server.yaml`，权限 0600。
- 管理 Socket 目录 `/run/netrelay`。
- `LimitNOFILE=65536`。
- `Restart=on-failure`。
- Token 通过 `EnvironmentFile` 或 systemd credentials 注入，不写进 unit。

## 12. 可测试性设计

1. **protocol 纯函数**：帧编解码、控制 JSON、状态机；可 fuzz。
2. **内存 transport**：`testutil.NewPipe()` 提供双向帧通道，不启 WebSocket 即可测试 session/窗口/半关闭。
3. **Session 可注入时钟**：心跳、超时、nonce TTL 用 `Clock` 接口；测试不 sleep。
4. **注册表无 I/O**：ACL 矩阵可表驱动测试。
5. **服务端可嵌入**：`wsserver.New(cfg)` 返回 `Serve/Close`；集成测试在进程内启动，随机端口 + 自签证书。
6. **客户端核心可嵌入**：`clientcore.New(cfg)` 可编程控制重连；测试可主动断开会话。
7. **集成测试**：3 个客户端 + 服务端 + A 的 HTTP 服务 + B/C 映射；并发/断线/未授权/单端口断言。
8. **压力测试**：100 流 × 1 MiB、慢消费者、半关闭、10 分钟 soak；监控 RSS/goroutine。
9. **单端口断言**：在 Linux netns 中运行二进制，`ss -ltnp` 只看到 32920；或在进程内检查 Listener 注册表。

## 13. 配置概要

配置使用 YAML，严格模式（未知字段报错），支持 `${ENV_NAME}` 展开。完整字段与默认值在 Phase 2 的 `configs/*.example.yaml` 中固化；以下是架构级示例。

### 13.1 服务端

```yaml
server:
  listen: "0.0.0.0:32920"
  path: "/znet"

  tls:
    # cert_file/key_file 都为空 = 明文 WS（仅反向代理后端或可信网络）；都设置 = 直接 TLS。
    # 相对路径相对于本配置文件所在目录解析。
    cert_file: /etc/netrelay/fullchain.pem
    key_file: /etc/netrelay/privkey.pem
    min_version: "1.2"

  # 反向代理模式（明文 WS 监听 127.0.0.1，由代理终止 TLS）
  behind_proxy:
    trusted_cidrs: ["127.0.0.1/32"]
    require_forwarded_proto: true

  handshake_timeout: 10s
  auth_timeout: 10s
  allow_takeover: true

  heartbeat:
    interval: 20s
    timeout: 90s

  limits:
    max_devices: 64
    max_conns_per_ip: 8
    max_streams_per_device: 64
    max_streams_global: 1024
    max_frame_bytes: 32768
    max_control_bytes: 65536
    stream_window_bytes: 262144
    window_update_threshold_bytes: 65536
    session_write_queue_bytes: 4194304
    max_services_per_device: 32
    idle_stream_timeout: 300s
    open_timeout: 10s

  auth:
    challenge_ttl: 30s
    max_failures_per_ip: 5
    ban_duration: 60s

  admin:
    enabled: true
    unix_socket: /run/netrelay/admin.sock

  log:
    level: info
    format: text              # text | json
    audit_file: ""

devices:
  - id: "dev_bgreabmrhp5yjsi2mfqe3f2giy"
    name: "A-laptop"
    token: "${NETRELAY_TOKEN_A}"   # 32 字节随机数，base64url
    permissions:
      publish: true
      max_services: 32
      allowed_owners: ["*"]        # 允许访问哪些设备；"*" 表示全部

  - id: "dev_q2g3octfbmytrpbli2q4cecyau"
    name: "B-laptop"
    token: "${NETRELAY_TOKEN_B}"
    permissions:
      publish: true
      max_services: 32
      allowed_owners: ["dev_bgreabmrhp5yjsi2mfqe3f2giy"]
```

### 13.2 客户端

```yaml
device:
  id: "dev_q2g3octfbmytrpbli2q4cecyau"
  name: "B-laptop"
  token: "${NETRELAY_TOKEN_B}"

server:
  url: "wss://play.zhuyuqinlan.top:32920/znet"
  connect_timeout: 10s
  tls:
    ca_file: ""                    # 空 = 系统根证书；支持相对路径（相对本配置文件目录）
    server_name: ""                # 空 = 从 URL 取
    insecure_skip_verify: false
  heartbeat_interval: 20s
  reconnect:
    min_delay: 1s
    max_delay: 60s
    jitter: 0.2

publish:
  - name: "echo"
    target: "127.0.0.1:9090"
    access: "allowlist"
    allowed_devices: ["dev_bgreabmrhp5yjsi2mfqe3f2giy"]
    description: "B 的本地 echo 服务"

mappings:
  - id: "map-home-web"
    listen: "127.0.0.1:18080"
    device: "dev_bgreabmrhp5yjsi2mfqe3f2giy"
    service: "web"
    enabled: true

ipc:
  mode: "stdio"                   # stdio | none

log:
  level: "info"
```

约定：

- 上例是 B 的配置；A 的配置需发布 `web → 127.0.0.1:8080`，且 `access=allowlist`、`allowed_devices` 包含 B。
- Token 只从配置/环境读取，不通过协议传输；文件权限建议 `0600`。
- 映射配置使用 `device_id + service_name`，而不是直接写 Service ID；核心从服务列表解析，设备重连后仍然稳定。
- 服务端配置中的 `devices` 是身份与权限的唯一来源；客户端配置中的 `device.id/token` 必须与之匹配。
- 配置重载：SIGHUP 重载设备 Token/ACL/证书；监听地址与端口变更需要重启。

## 14. 明确不做（v1）

- UDP 中继、SOCKS5、HTTP 代理、链式代理。
- 客户端之间 P2P/直连。
- 多租户、计费、配额中心。
- 数据库/Redis/消息队列。
- 端到端加密（服务器可见明文）。
- Web 管理后台（桌面端即管理端）。
- Windows 服务端。
- 公网端口除 32920 外的任何监听。
