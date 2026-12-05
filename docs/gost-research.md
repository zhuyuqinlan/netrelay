# GOST 源码调研报告

> Phase 1 产出。所有结论基于实际拉取的源码，不以教程或第三方博客为依据。
> 调研时间：2026-12-05。

## 1. 调研对象与版本

GOST v3 已拆分为多个仓库，`gost` 本身只是装配层。要理解实现，必须同时看 `x`、`core`、`relay`。

| 仓库 | 本次提交 | 作用 |
|---|---|---|
| `github.com/go-gost/gost` | `4f67518df68478379a1892ff90de11a51c479e13` | 主程序、配置加载、服务装配 |
| `github.com/go-gost/x` | `d6868c17b5c00d1a880918c9f59be5d6403e7c75` | Handler / Listener / Connector / Mux 等实现 |
| `github.com/go-gost/core` | `832db16afd24ee3fa78e75c170ffcc8953446ba3` | 纯接口与抽象 |
| `github.com/go-gost/relay` | `d3237303308bbf9f9d4ae1fb789428a53d04f105` | Relay 协议的线格式与 Feature |
| `github.com/hashicorp/yamux` | `98ba9c9ac60f4c45b2331377b50305798b41f611` | 可选多路复用实现 |
| `github.com/xtaci/smux` | `9d53ac27e12b5e8de95d1db84ec15b611cec12ab` | 默认多路复用实现 |

`gost/go.mod` 只依赖 `go-gost/core`、`go-gost/x` 等模块：

- https://github.com/go-gost/gost/blob/4f67518df68478379a1892ff90de11a51c479e13/go.mod
- `x/go.mod` 同时依赖 `gorilla/websocket v1.5.3` 与 `hashicorp/yamux v0.1.1`：https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/go.mod#L24-L25

结论：**GOST 可以作为协议和工程实现的参考，但不适合作为 NetRelay 的强依赖整体嵌入。** 原因见第 8 节。

---

## 2. Relay 协议

### 2.1 线格式

`go-gost/relay` 是一个零第三方依赖的协议库。请求与响应都是 4 字节头部 + 可变长 Features：

```text
Request:  +-----+-------------+--------+----------+
          | VER |  CMD/FLAGS  | FEALEN | FEATURES |
          |  1  |      1      |   2    |   VAR    |
Response: +-----+--------+--------+----------+
          | VER | STATUS | FEALEN | FEATURES |
          |  1  |   1    |   2    |   VAR    |
```

- 版本固定为 `0x01`：`relay.Version1`。
- 命令：`CmdConnect=0x01`、`CmdBind=0x02`、`CmdAssociate=0x03`、`CmdMask=0x0F`。
- 状态码：`StatusOK=0x00` 到 `StatusInternalServerError=0x08`。
- 多字节整数使用 BigEndian。

源码：
- https://github.com/go-gost/relay/blob/d3237303308bbf9f9d4ae1fb789428a53d04f105/relay.go#L22-L44
- Request：https://github.com/go-gost/relay/blob/d3237303308bbf9f9d4ae1fb789428a53d04f105/relay.go#L61
- Response：https://github.com/go-gost/relay/blob/d3237303308bbf9f9d4ae1fb789428a53d04f105/relay.go#L144

### 2.2 Feature 机制

Feature 是协议扩展的核心，结构为 `TYPE(1) + LEN(2) + DATA`：

- `FeatureUserAuth=0x01`：用户名/密码认证。
- `FeatureAddr=0x02`：目标地址，支持 IPv4 / 域名 / IPv6。
- `FeatureTunnel=0x03`：Tunnel ID / Connector ID。
- `FeatureNetwork=0x04`：TCP / UDP / IP / Unix / Serial。
- `FeatureMetadata=0x05`：键值对元数据。

源码：https://github.com/go-gost/relay/blob/d3237303308bbf9f9d4ae1fb789428a53d04f105/feature.go#L20-L36

关键设计点：

1. **未知 Feature 不拒绝。** `OpaqueFeature` 保留原始字节，旧服务端会忽略新客户端的未知特性，提供前向兼容。
2. **认证是连接级的。** `UserAuthFeature` 只有用户名和密码，不包含设备 ID、权限或服务范围。
3. **地址是客户端指定的。** `AddrFeature` 允许客户端要求服务端连接任意地址，这是典型的代理语义，也意味着如果直接暴露给不可信客户端，会形成 SSRF 风险。

### 2.3 Relay 服务端流程

`relayHandler.Handle` 的调用链：

```text
Handle (handler/relay/handler.go:162)
├─ 读取 relay.Request（带读超时）
├─ 校验版本
├─ 提取 UserAuth / Addr / Network
├─ 认证（如果配置了 Auther）
├─ hop 存在 → handleForward
└─ 按 Cmd 分发 (handler/relay/handler.go:296-300)
   ├─ CmdConnect → handleConnect
   └─ CmdBind    → handleBind
```

源码：
- https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/handler/relay/handler.go#L162
- 分发：https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/handler/relay/handler.go#L296-L300

`handleConnect` 的要点：

- 先写 `relay.Response` 表示成功/失败，再开始双向拷贝。
- `noDelay=false` 时把响应头缓存在 `tcpConn.wbuf`，与第一段数据合并写出，避免单独发送一个小包。源码：`handler/relay/conn.go`。
- 最终使用 `xnet.Pipe` 做双向转发：https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/handler/relay/connect.go#L254

**可借鉴点：** 控制握手必须先于数据；响应可以与首批数据合并以降低延迟。NetRelay 的 `STREAM_ACCEPT` 与首批 DATA 也可以由写协程合并。

---

## 3. BIND / 反向端口转发

这是与 NetRelay 最接近、但**不能直接照搬**的部分。

### 3.1 服务端 BIND

`handler/relay/bind.go` 的 `bindTCP`：

```text
bindTCP (handler/relay/bind.go:138)
├─ xnet.ListenConfig.Listen(network, address)  // 在服务端新开监听端口
├─ 把监听地址写进 relay.Response 返回给客户端
├─ mux.ClientSession(conn)             // 同一条连接升级为多路复用会话
├─ 创建内部 tcpListener + tcpHandler
│  ├─ tcpHandler: 每条入站连接从 mux 取一条 stream
│  │              写入 AddrFeature(对端地址)，然后双向拷贝
│  └─ tcpListener: 接受服务端本地 TCP 连接
└─ srv.Serve() 阻塞
```

源码：
- https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/handler/relay/bind.go#L138
- 服务端 `xnet.ListenConfig.Listen`：同文件 `#L148`
- 返回监听地址：同文件 `#L168-L177`
- 升级 mux：同文件 `#L180`

客户端侧对应：

```text
Bind (connector/relay/bind.go:18)
└─ bindTCP (connector/relay/bind.go:42)
   ├─ 发送 CmdBind + AddrFeature
   ├─ 读取 Response 得到服务端监听地址
   └─ mux.ServerSession(conn)   // 客户端成为 mux 的 server 端
```

源码：https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/connector/relay/bind.go#L42-L59

### 3.2 为什么 NetRelay 不能直接使用 BIND

1. **BIND 会在服务端通过 `xnet.ListenConfig.Listen` 新开一个业务端口**（`bind.go:148`）。这直接违反 NetRelay 的“公网只开放 32920，不允许额外监听动态业务端口”。
2. **BIND 的目标地址由客户端指定**，没有“设备注册 / 服务发现 / 按服务授权”的概念。
3. **BIND 的发现依赖外部 ingress 规则或手工配置**。GOST 的 tunnel handler 通过 Tunnel ID / Connector ID 和 ingress 规则把流量导到某个 connector，而不是“设备 A 发布的名为 web 的服务”。
4. **BIND 的 mux 会话是单向语义**：客户端在 BIND 后主要作为被拨入方；NetRelay 需要同一条会话既能接受服务端拨入（有人访问我发布的服务），又能主动拨出（我访问别人的服务）。

### 3.3 可以借鉴的部分

- “先在原始连接上完成握手，再把同一条连接升级为 mux 会话”的时序。
- 每条逻辑连接对应一条 mux stream。
- stream 首部携带对端地址/元数据，用于让接收端知道“这条流是谁来的”。
- mux 会话关闭时统一清理所有 stream。

NetRelay 会把“服务端新开监听端口”替换为“服务端在已注册设备会话上打开一条逻辑流”，从根源上满足单端口约束。

---

## 4. WebSocket / WSS 传输

`listener/ws/listener.go` 的服务端实现：

```text
Init (listener/ws/listener.go:71)
├─ 解析 ws.path / handshakeTimeout / readBufferSize / writeBufferSize 等
├─ websocket.Upgrader{ CheckOrigin: return true }
├─ http.ServeMux 注册 ws.path
├─ http.Server{ ReadHeaderTimeout, ErrorLog }
├─ net.ListenConfig.Listen
├─ 可选 TLS 包装：xtls.NewListener
└─ srv.Serve(ln)

upgrade (listener/ws/listener.go:181)
├─ 解析真实客户端 IP（支持代理头）
├─ upgrader.Upgrade
└─ 把 *websocket.Conn 放进 cqueue 供 Accept 使用
```

源码：
- https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/listener/ws/listener.go#L71
- Upgrade：https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/listener/ws/listener.go#L181-L198

要点：

1. **路径可配置**：`ws.path`，默认 `/ws`。NetRelay 使用 `/znet`。
2. **`ReadHeaderTimeout` 必须设置**，否则慢速 HTTP 头会长期占用连接。
3. **`CheckOrigin` 被设为恒真**：GOST 是通用代理，不能依赖浏览器同源策略。NetRelay 是原生客户端，应该改为“允许无 Origin 的原生客户端 + 可选白名单”，而不是无条件放行浏览器 Origin。
4. **代理环境**：GOST 通过 `xhttp.GetClientIP(r)` 解析 `X-Forwarded-For` 等头，说明反向代理场景需要显式处理真实 IP，不能直接信任 `r.RemoteAddr`。
5. **TLS 是包在 listener 外层**，HTTP Server 不感知 TLS 细节；这允许同一套 WebSocket 代码同时支持 `ws` 和 `wss`。

### 4.1 WebSocket 到 net.Conn 的适配

GOST 提供 `internal/util/ws/ws.go`：

- 把 `*websocket.Conn` 包装成 `net.Conn`。
- `Read` 通过 `NextReader()` 逐消息读取，消息边界对上层透明。
- `Write` 把一次 `Write` 映射为一条 BinaryMessage。
- `WriteMessage` 用互斥锁串行化，因为 gorilla 不允许并发写。
- 支持 `CloseRead` / `CloseWrite`（转发到底层 TCP）。

源码：https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/internal/util/ws/ws.go#L15-L78

**结论：** WebSocket 与 `net.Conn` 的语义可以适配，但需要显式处理“消息边界 vs 字节流”“并发写”“半关闭”三件事。

---

## 5. 多路复用

### 5.1 实现方式

`x/internal/util/mux/mux.go` 提供统一 `Session` 接口，默认 smux，可切 yamux：

```go
type Session interface {
    GetConn() (net.Conn, error)
    GetConnContext(ctx context.Context) (net.Conn, error)
    Accept() (net.Conn, error)
    Close() error
    IsClosed() bool
}
```

源码：https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/internal/util/mux/mux.go#L74-L82

- `ClientSession` / `ServerSession` 根据 `mux.type` 选择实现：同文件 `#L163-L171`
- yamux 后端：同文件 `#L420-L470`
- 打开 stream 有超时与“会话停滞检测”：`openAwaited`、`sessionStall`。这是值得借鉴的稳定性设计。

### 5.2 WebSocket + mux 的实际组合

`listener/mws/listener.go`（“multiplexed WebSocket”）直接证明了组合可行：

```text
upgrade (listener/mws/listener.go:177)
└─ mux.ServerSession(conn, muxCfg)   // conn 是 ws_util.ContextConn 包装后的 net.Conn
   └─ Accept 循环，把每条 stream 放进 cqueue
```

源码：
- https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/listener/mws/listener.go#L177-L234
- `mux.ServerSession`：同文件 `#L216`

**结论：** WebSocket + yamux/smux 在工程上可行，GOST 已经在生产路径使用。NetRelay 需要评估的是“是否值得自己实现帧协议”，而不是“能不能组合”。

### 5.3 yamux 的能力与限制

- 流控：`MaxStreamWindowSize`，默认 256 KiB（`initialStreamWindow`）。
- keepalive：默认 30s，写超时 10s。
- `StreamCloseTimeout` 默认 5 分钟。
- `Close()` 的语义是**关闭本端写方向**，进入 `streamLocalClose`，仍可继续读；等对端 FIN 后才完全关闭。源码：https://github.com/hashicorp/yamux/blob/98ba9c9ac60f4c45b2331377b50305798b41f611/stream.go#L335
- 没有公开的 `CloseWrite()` API，也没有公开的单流 RST API；需要异常中止时只能关闭整个会话，或等待 `StreamCloseTimeout` 后由内部 `closeTimeout` 发 RST。
- 没有 stream 级别的元数据通道：`OpenStream()` 后需要自己在流首部写业务头。

`smux` 的能力：

- 显式 `CloseWrite()`：https://github.com/xtaci/smux/blob/9d53ac27e12b5e8de95d1db84ec15b611cec12ab/stream.go#L868
- 显式 `Close()` 全关闭。
- 服务端/客户端 stream，支持双向打开。
- 配置有 `MaxFrameSize`、`MaxReceiveBuffer`、`MaxStreamBuffer`。

**结论：** 如果选择现成 mux，`smux` 的半关闭语义更贴近 TCP；`yamux` 的流控与稳定性实现更成熟但缺少单流 RST。两者都需要额外的业务头、控制通道和权限校验。

---

## 6. 核心抽象

GOST 把“传输”和“代理逻辑”解耦得很彻底：

| 抽象 | 职责 | 源码 |
|---|---|---|
| `Listener` | 接受连接，产出 `net.Conn` | `core/listener/listener.go:21-30` |
| `Handler` | 处理一条入站连接：认证、选路、转发 | `core/handler/handler.go:17-23` |
| `Connector` | 在已建立的连接上执行应用层握手，到达目标 | `core/connector/connector.go` |
| `Chain` / `Route` | 选择代理链 | `core/chain/chain.go` |
| `Hop` | 在一组等价节点中选择一个 | `core/hop/hop.go` |
| `Service` | 组合 Listener + Handler，形成可运行的代理服务 | `core/service/service.go` |
| `Relay` | 协议处理器 + 连接器，实现 Relay 的 CONNECT/BIND | `x/handler/relay`、`x/connector/relay` |

源码链接：
- https://github.com/go-gost/core/blob/832db16afd24ee3fa78e75c170ffcc8953446ba3/handler/handler.go#L17-L23
- https://github.com/go-gost/core/blob/832db16afd24ee3fa78e75c170ffcc8953446ba3/listener/listener.go#L21-L30
- https://github.com/go-gost/core/blob/832db16afd24ee3fa78e75c170ffcc8953446ba3/service/service.go
- https://github.com/go-gost/x/blob/d6868c17b5c00d1a880918c9f59be5d6403e7c75/service/service.go

这种“Listener 只负责传输、Handler 只负责语义”的分层值得直接借鉴。NetRelay 的映射关系：

| GOST | NetRelay |
|---|---|
| Listener | WSS Listener（只接受 WebSocket 连接） |
| Handler | Session/Control Handler（认证、注册、控制消息） |
| Connector | 客户端本地 dialer（只拨 `127.0.0.1:port` 或配置目标） |
| Relay | 服务端 Stream Pair（两条逻辑流对接） |
| Service | 设备会话 + 服务注册表 |

---

## 7. 复用策略分类

| 模块 | 分类 | 说明 |
|---|---|---|
| `gorilla/websocket` | **可以直接复用** | 成熟、GOST 生产使用、支持控制帧、写控制并发安全 |
| `go-gost/relay` 的 Feature TLV 思路 | **可以借鉴** | 类型+长度+值的扩展模型；NetRelay 控制消息可用 JSON，但帧头沿用 TLV 思路 |
| `x/listener/ws` 的启动/升级/超时/代理 IP 处理 | **可以借鉴** | 不直接依赖 `x`，按 NetRelay 需求重写 |
| `x/internal/util/ws` 的 `net.Conn` 适配 | **可以借鉴** | 尤其并发写锁、消息边界、半关闭转发 |
| `x/internal/util/mux` 的 Session 抽象与停滞检测 | **可以借鉴** | 若采用现成 mux，可参考其 open timeout / stall 处理 |
| `x/handler/relay` 的 CONNECT 流程 | **可以借鉴** | “先响应、再转发”、响应与首批数据合并 |
| `x/handler/relay/bind` 的 BIND | **不建议复用** | 服务端经 `xnet.ListenConfig.Listen` 新开端口，违反单端口约束 |
| `x/handler/tunnel` 的 Tunnel/Connector 池 | **可以借鉴概念，不建议复用实现** | 有连接池/TTL/权重，但没有服务发现和按服务 ACL |
| `x/registry` 的插件注册表 | **不建议复用** | 为 GOST 的配置驱动插件体系服务，NetRelay 不需要 |
| `gost` 主程序 / 配置体系 | **不建议复用** | 体量大、概念多，和 NetRelay 的轻量目标不符 |
| `smux` / `yamux` | **备选，不作为默认** | 成熟但缺少 NetRelay 所需的业务头、控制平面与单流语义；见技术决策 ADR |
| GOST 的 `UserAuthFeature` | **不建议直接复用** | 用户名/密码是连接级认证，无法表达设备身份、Token 轮换、设备级权限 |
| GOST 的 `AddrFeature` / CONNECT 语义 | **不建议复用** | 允许客户端指定任意目标，NetRelay 要求只能访问“已发布服务” |
| GOST 的 UDP / SOCKS / 链式代理 | **不建议复用** | NetRelay v1 只做 TCP，保持范围可控 |

---

## 8. 对 NetRelay 的最终结论

### 可以直接复用的

- `github.com/gorilla/websocket`：WebSocket 传输。
- Go 标准库 `net` / `tls` / `http` / `slog`。
- `gopkg.in/yaml.v3`（工程依赖，不是 GOST）。

### 可以借鉴、必须重写的

- WSS Listener 的生命周期、超时、代理头、TLS 包装。
- WebSocket 到 `net.Conn` 的适配思想。
- Relay 的“握手先于数据”“每条逻辑连接一条流”“响应与首批数据合并”。
- mux 的 open timeout、会话停滞检测、每流窗口。
- Feature/TLV 的向前兼容思想。

### 不建议复用的

- 整个 GOST 作为库或 sidecar。
- Relay CONNECT/BIND 协议本身。
- GOST 的配置、注册表、链式代理、UDP/SOCKS。
- 服务端动态监听业务端口的任何方案。

### 核心判断

NetRelay 的需求不是“一个通用代理”，而是“**一个有设备身份、服务目录和访问控制的单端口 TCP 中继**”。GOST 的传输层和 mux 经验可以直接借鉴，但控制层（设备注册、服务发布、服务发现、授权、逻辑流配对）必须自己设计。把 GOST 整体引入会带来大量无关能力、配置复杂度和攻击面，不符合“轻量、可测试、单端口”的目标。

---

## 9. 参考链接

- GOST 主仓库：https://github.com/go-gost/gost
- GOST 官方站点：https://gost.run/
- GOST 实现库：https://github.com/go-gost/x
- GOST 核心接口：https://github.com/go-gost/core
- GOST Relay 协议库：https://github.com/go-gost/relay
- yamux：https://github.com/hashicorp/yamux
- smux：https://github.com/xtaci/smux
- gorilla/websocket：https://github.com/gorilla/websocket

### 关键源码索引

| 主题 | 路径 |
|---|---|
| Relay Request/Response | `go-gost/relay/relay.go` |
| Relay Feature | `go-gost/relay/feature.go` |
| Relay Handler 分发 | `go-gost/x/handler/relay/handler.go` |
| Relay CONNECT | `go-gost/x/handler/relay/connect.go` |
| Relay BIND | `go-gost/x/handler/relay/bind.go` |
| Relay Connector | `go-gost/x/connector/relay/connector.go` |
| WS Listener | `go-gost/x/listener/ws/listener.go` |
| Multiplexed WS Listener | `go-gost/x/listener/mws/listener.go` |
| WS net.Conn 适配 | `go-gost/x/internal/util/ws/ws.go` |
| Mux 抽象 | `go-gost/x/internal/util/mux/mux.go` |
| Core 接口 | `go-gost/core/handler`、`listener`、`connector`、`service` |
