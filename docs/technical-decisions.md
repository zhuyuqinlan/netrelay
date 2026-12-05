# NetRelay 技术决策记录（ADR）

> Phase 1 产出。每条决策包含背景、候选方案、结论与代价。
> 标注“待确认”的条目需要在进入 Phase 2 前由项目负责人确认。

## 决策总览

| 编号 | 决策 | 结论 | 状态 |
|---|---|---|---|
| ADR-001 | 公网传输 | 单端口 WSS，服务端同时支持直连 TLS 与反向代理模式 | 已定 |
| ADR-002 | 多路复用 | 自定义二进制帧 + 每流信用窗口 | 已定 |
| ADR-003 | 控制消息编码 | 二进制帧头 + 控制消息 JSON | 已定 |
| ADR-004 | 设备认证 | HMAC-SHA256 挑战应答，Token 不上线 | 已定 |
| ADR-005 | 服务身份 | 确定性 Service ID + 每设备唯一服务名 | 已定 |
| ADR-006 | 状态存储 | 进程内内存注册表，不引入数据库 | 已定 |
| ADR-007 | 服务端数据路径 | 服务端在两条设备会话之间配对转发 | 已定 |
| ADR-008 | 客户端核心 IPC | 子进程 stdio + NDJSON/JSON-RPC | **已实现** |
| ADR-009 | 配置格式 | YAML + `gopkg.in/yaml.v3` | 已定 |
| ADR-010 | WebSocket 库 | `gorilla/websocket` | 已定 |
| ADR-011 | 管理接口 | Unix Socket，不新增 TCP 端口 | 已定 |
| ADR-012 | 桌面技术栈 | Tauri 2 + Vue 3 + TS + Vite + Pinia + Tailwind | 已定 |
| ADR-013 | 日志 | `log/slog` 结构化日志 + UI 环形缓冲 | 已定 |
| ADR-014 | 版本与协议版本分离 | 应用 SemVer，协议独立 `proto=1` | 已定 |

---

## ADR-001：单端口 WSS 传输

**背景**

公网服务器只允许开放 TCP `32920`，所有客户端主动连接；服务端不得为每个映射服务开新端口。

**候选**

1. 每个服务一个公网端口（否决，违反约束）。
2. 服务端提供 TCP 裸协议 + 自定义加密（否决，TLS/代理兼容成本高）。
3. WSS 单端口 + 应用层多路复用（采纳）。
4. QUIC/HTTP3（否决，UDP 端口与现网代理兼容性不确定，且需求明确 WSS）。

**结论**

- 客户端统一连接 `wss://<host>:32920/znet`。
- 服务端 `http.Server` 只注册 `/znet`，强制 HTTP/1.1（WebSocket over HTTP/2 兼容性不作为 v1 目标）。
- 支持两种部署模式，由 `tls.cert_file` / `tls.key_file` 是否配置决定：
  - **有证书**：两项都设置时 Go 进程直接终止 TLS，监听 `0.0.0.0:32920`。
  - **无证书**：两项都为空时以明文 WS 监听（通常 `127.0.0.1:32920` 或 Unix Socket），由 Nginx/Caddy 终止 TLS 并转发 Upgrade；仅用于反向代理后端、可信内网或集成测试。
  - 只设置其中一项视为配置错误，启动失败。
- 证书/私钥/CA 只配置路径，支持相对路径，加载时相对于配置文件所在目录解析，便于整目录分发。
- 反向代理模式必须配置可信代理 CIDR，并从右向左解析 `X-Forwarded-For`，只用于日志和限流，不用于认证。

**代价**

- 单端口意味着 TLS 证书不能使用 HTTP-01/TLS-ALPN-01（80/443 不开放），必须使用 DNS-01 或由现有反向代理管理证书。部署文档必须写清楚。
- WebSocket 的队头阻塞需要通过应用层流控和写调度缓解。

---

## ADR-002：多路复用方案

**背景**

一条 WSS 长连接要承载多个独立 TCP 连接，且每个逻辑流需要携带“目标服务、来源设备、访问权限”等元数据。需要正确处理并发读写、背压、半关闭、异常清理和资源上限。

**候选**

### 方案 A：WebSocket + yamux

优点：

- 流控、窗口、keepalive、会话管理成熟。
- GOST 已在实际产品中使用（`listener/mws`）。
- 实现量小，Phase 2 风险低。

缺点：

- 需要 `wsConn` 适配层，把消息流伪装成字节流；GOST 已有参考实现。
- yamux 没有公开的 `CloseWrite()`；`Close()` 是“关闭本端写方向”，但没有单流 RST，异常中止只能关整个会话或等待 `StreamCloseTimeout`（默认 5 分钟）。
- 没有流级元数据，`OpenStream` 后还要自己写业务头。
- 控制消息仍需单独的流或独立帧通道；半关闭、流级错误码、流量统计都要在 yamux 之上再加一层。
- 两个库（ws + yamux）的日志、超时、错误语义需要桥接。

### 方案 B：WebSocket + smux

优点：

- `CloseWrite()` 语义明确，接近 TCP。
- 同样是成熟库。

缺点：

- 仍然需要 `wsConn` 适配和业务头。
- 控制平面、ACL、流级错误码仍要额外实现。
- smux 的缓冲区模型是会话级 `MaxReceiveBuffer`，对“单流慢消费者不影响其他流”的隔离不如每流信用窗口直观。

### 方案 C：WebSocket + 自定义二进制帧（采纳）

优点：

- 一个协议同时覆盖控制面与数据面：`stream_id=0` 为控制帧，非 0 为数据帧。
- 帧头直接携带 `type/flags/stream_id/length`，天然支持 `OPEN_STREAM`、`STREAM_ACCEPT/REJECT`、`CLOSE_STREAM(FIN/RST)`、`WINDOW_UPDATE`。
- 半关闭、流级错误、流量统计、限速都在同一层完成。
- 无需 `wsConn` 适配；一条 WS 消息可包含一个或多个完整帧，便于合并小包。
- 协议可单元测试、可 fuzz、可回放；不依赖第三方 mux 的行为细节。
- 后续可独立演进协议版本，不受 mux 库升级影响。

缺点：

- 需要自己实现每流信用窗口、写调度、半关闭状态机；这是主要风险。
- 需要严格的缓冲区上限、慢消费者处理、流 ID 耗尽、异常路径测试。
- 没有现成库的“多年生产验证”。

**结论（推荐 C）**

采用自定义二进制帧 + 每流信用窗口。理由：

1. 需求的核心不是“通用多路复用”，而是“带设备/服务语义的流”。自定义协议把元数据、授权结果、错误码、半关闭放在同一层，减少一层适配和状态映射。
2. yamux/smux 仍需业务头 + 控制通道 + 单流中止/半关闭补丁，实际节省的代码量没有想象中大。
3. 自定义协议可以直接做“控制帧优先、数据帧公平调度”，避免一条大流量流阻塞控制消息；现成 mux 难以干预其内部调度。
4. Phase 2 只需要单流打通，Phase 3 再完善窗口与压力测试；风险可以分阶段控制。

**风险缓解**

- 协议层先用内存 transport 做单元测试与 fuzz，再接 WebSocket。
- 用 `net.Conn` 抽象每个逻辑流，转发层只做 `io.Copy`，便于测试。
- 设保守默认值：窗口 256 KiB、单帧 32 KiB、单设备 64 流、全局 1024 流。
- 若 Phase 3 的流控测试无法在预定时间内稳定，回退方案是 **smux + WS 适配层**（不是 yamux，因为半关闭语义更清晰）；协议控制消息仍保留，数据流改为 smux stream。此回退只影响 `internal/session` 的数据面，不影响注册表、认证、UI。

**确认**

已采纳并落地为 `internal/protocol`（12 字节帧头、控制 JSON、流帧）与 `internal/session`（每流信用窗口、WINDOW_UPDATE、FIN/RST 半关闭）。smux 仅作为流控测试不稳定时的回退方案，不进入当前实现。

---

## ADR-003：控制消息编码

**候选**

1. 全 JSON（否决：TCP 数据需要 Base64，性能和内存开销大）。
2. Protobuf（可行，但增加代码生成、版本管理和调试成本）。
3. 二进制帧头 + 控制消息 JSON（采纳）。

**结论**

- 帧头固定 12 字节二进制；DATA 负载是原始字节。
- 控制消息负载是 UTF-8 JSON 对象，最大 64 KiB。控制消息频率低、体积小，JSON 便于调试和向前兼容。
- DATA、WINDOW_UPDATE 等高频消息不使用 JSON。
- 未知控制字段忽略；未知控制类型记录 debug 日志并忽略；未知流类型返回 `STREAM_REJECT(PROTOCOL_ERROR)`。

---

## ADR-004：设备认证

**候选**

1. 客户端在 REGISTER 中直接发送 Token（简单，但 Token 会出现在内存/日志/抓包调试中）。
2. 服务端配置设备 ID + Token，客户端用 HMAC 挑战应答（采纳）。
3. mTLS 客户端证书（安全，但证书分发、轮换、Tauri 打包复杂）。

**结论**

- 服务端 `devices[]` 配置：`id`、`name`、`token`、权限。
- 连接建立后：`REGISTER → CHALLENGE → AUTH(proof) → AUTH_OK`。
- `proof = HMAC-SHA256(token, "netrelay-auth-v1\n" + device_id + "\n" + nonce + "\n" + ts)`。
- Nonce 16 字节随机、一次性、30 秒过期；服务端常量时间比较。
- Token 不写入日志；错误日志只记录 device_id、来源 IP、失败原因类别。
- 认证失败 5 次/IP/分钟 → 临时封禁 60 秒；认证阶段总超时 10 秒。
- 服务端必须忽略 AUTH 之后任何消息中自称的 device_id；会话身份以认证结果为准。

**代价**

- 首次配置需要为每台设备生成 ID/Token 并写入服务端；Phase 5 可增加一次性注册码，但不作为 v1 必需。

---

## ADR-005：服务身份

**候选**

1. 服务 ID 由服务端随机生成（简单，但设备重连后 ID 变化会导致远端映射失效）。
2. 服务身份 = `device_id + service_name`，Service ID 确定性生成（采纳）。

**结论**

```text
service_id = "svc_" + hex(SHA-256(device_id + "\n" + service_name))[:20]
```

- `service_name` 在单设备内唯一，正则 `^[a-z0-9][a-z0-9_-]{0,31}$`。
- 设备重连、重新发布同名服务时 Service ID 不变，远端映射可以保留。
- 服务端按 `(device_id, name)` 建唯一索引；冲突返回 `ERROR(CONFLICT)`。
- `OPEN_STREAM` 使用 `service_id`；客户端映射配置可使用 `device_id/service_name`，由核心解析为 Service ID。

**代价**

- 服务改名等于新服务，旧映射失效；UI 必须提示。
- 设备 ID 必须稳定；客户端首次启动生成并持久化。

---

## ADR-006：状态存储

**结论**

- Phase 2–4 使用进程内内存注册表：`map[deviceID]*Device`、`map[serviceID]*Service`。
- 设备配置在启动时加载，作为“已知设备”种子；在线状态、最后在线时间、流量统计都在内存。
- 不引入 Redis/MySQL/SQLite。
- 服务端重启后：在线状态清零，`last_seen` 丢失；Phase 5 可选增加只追加的状态快照文件（非必需）。
- 所有跨网络 I/O 不得在持有注册表锁时执行；先取快照，再发送。

**代价**

- 多实例部署不共享状态；NetRelay v1 明确是单实例。

---

## ADR-007：服务端数据路径

**结论**

- 服务端是唯一的数据中继点：B → Server → A，A → Server → B。
- 不允许客户端之间直连；不依赖客户端公网 IP。
- 服务端不拨号任意目标：只根据 `service_id` 找到发布者设备，再在该设备的会话上打开逻辑流。目标地址由发布者在本地拨号。
- 这样可以从架构上消除 GOST CONNECT 那种“客户端指定任意目标”的 SSRF 风险。

---

## ADR-008：客户端核心 IPC（已实现）

**候选**

1. 本地 HTTP/WebSocket + 随机端口 + Bearer Token。
2. Unix Socket / Windows Named Pipe + JSON-RPC。
3. 子进程 stdio + NDJSON + JSON-RPC 2.0（采纳）。

**结论**

- Tauri Rust 侧启动 `netrelay-core --config <path> --ipc stdio`。
- stdout 只输出 NDJSON 协议消息；stderr 输出日志。
- 请求：`{"jsonrpc":"2.0","id":1,"method":"mappings.add","params":{...}}`
- 响应：`{"jsonrpc":"2.0","id":1,"result":{...}}`
- 事件：`{"jsonrpc":"2.0","method":"event.state","params":{...}}`
- 优点：不新增本地 TCP 端口、不需要 Token、生命周期与父进程绑定、跨平台一致。
- 风险：UI 卡顿会反压 stdout；核心使用带缓冲的编码器，事件可合并，日志走 stderr，不阻塞数据面。
- 备用：如果 Tauri sidecar 在 Windows 上出现管道问题，退回本地环回 HTTP + 随机 Token；API 语义不变。

**实现状态**

`internal/ipc` 已实现 NDJSON JSON-RPC 2.0 服务端（响应/事件共享写锁、事件按方法合并、4 MiB 行上限、ctx 可取消）；`internal/ipcservice` 提供 status、devices.list、services.list/publish/unpublish、mappings.list/add/update/remove、logs.query、config.get（Token 脱敏）、core.shutdown 与 `event.*` 事件。`netrelay-core --ipc stdio` 已接入，`make check-ipc` 用真实进程验证 stdout 只含协议消息。

---

## ADR-009：配置格式

**候选**

1. 只用标准库 + 手写 YAML 子集（NetGW 做法）。
2. `gopkg.in/yaml.v3`（采纳）。
3. TOML/JSON（否决：YAML 更适合多层配置和注释）。

**结论**

- 使用 `gopkg.in/yaml.v3`；NetRelay 配置比 NetGW 复杂（设备列表、ACL、限流、TLS、映射），手写解析器维护成本更高。
- 启动时进行严格校验：未知字段报错（`KnownFields(true)`），避免拼写错误静默生效。
- 支持 `${ENV_NAME}` 环境变量展开，用于 Token 和证书路径；日志中脱敏。
- 服务端配置权限建议 `0600`；启动时检查文件权限，过宽则警告。

---

## ADR-010：WebSocket 库

**候选**

1. `gorilla/websocket v1.5.3`（采纳）。
2. `github.com/coder/websocket`（现代、context 友好、零依赖）。

**结论**

- 采用 gorilla：GOST 生产验证、控制帧语义清晰、`WriteControl` 可并发、生态成熟。
- 只允许一个读协程；所有业务写由一个写协程完成；ping/pong 用 `WriteControl`。
- 设置 `ReadLimit`、读超时、写超时；关闭压缩（permessage-deflate）默认关闭，避免 CPU 与侧信道问题。

---

## ADR-011：管理接口

**结论**

- 服务端运行状态通过 Unix Domain Socket 暴露：`/run/netrelay/admin.sock`，权限 `0600`，默认仅本机。
- 不新增任何 TCP 监听端口。
- 管理 API 只读：`/healthz`、`/stats`、`/devices`、`/services`；写操作只允许 SIGHUP 重载配置。
- 若部署环境不需要，可配置 `admin.enabled: false`。

---

## ADR-012：桌面技术栈

**结论**

- Tauri 2 + Rust stable。
- Vue 3 + TypeScript + Vite。
- Pinia 管理状态，Vue Router 管理页面。
- Tailwind CSS 4 + 少量自定义组件；不引入重量级 Admin 模板或大型图表库。
- 页面：首页、设备、服务、端口映射、日志、设置。
- 前端不实现任何 TCP 转发逻辑；只通过 IPC 调用 Go 核心。
- 流量图使用轻量 SVG sparkline；日志使用虚拟列表。

**代价**

- Tauri 的 Linux 构建依赖 WebKitGTK；CI 必须安装系统依赖。
- 安装包签名需要额外证书；v1 先提供未签名构建，文档说明。

---

## ADR-013：日志

**结论**

- 服务端与客户端核心统一使用 `log/slog`。
- 文本格式用于终端/journald；JSON 格式可选。
- 字段：`device_id`、`service_id`、`stream_id`、`remote`、`bytes_in`、`bytes_out`、`duration`、`err`。
- 禁止记录：Token、HMAC proof、完整配置、Authorization 头。
- 客户端核心维护 2000 条环形日志缓冲，供 UI 查询与订阅；同时写 stderr。
- 服务端审计日志单独输出：认证成功/失败、发布/撤销、授权拒绝、限流丢弃。

---

## ADR-014：版本管理

**结论**

- 应用版本：SemVer，Git Tag `v1.2.3`。
- 协议版本：独立整数 `proto=1`，通过 WebSocket 子协议 `netrelay.v1` 与 REGISTER 的 `min_proto/proto` 协商。
- 构建注入：`internal/version.Version/Commit/BuildTime`。
- 二进制 `--version` 输出应用版本、提交、构建时间、Go 版本。
- 协议不兼容变更必须提升 `proto` 主版本并新增子协议，不与应用版本绑定。

---

## 依赖清单（预期）

| 依赖 | 用途 | 备注 |
|---|---|---|
| `github.com/gorilla/websocket` | WSS | 生产验证 |
| `gopkg.in/yaml.v3` | 配置 | 严格解析 |
| 标准库 `log/slog`、`net`、`tls`、`http` | 核心 | 无额外依赖 |
| `github.com/stretchr/testify` | 测试断言（可选） | 仅测试依赖 |

不引入：GOST、Redis、数据库、消息队列、gRPC、Prometheus SDK、大型 UI 组件库。

---

## 待确认事项

1. ~~**ADR-002 多路复用**~~：已确认采用自定义帧协议。
2. **ADR-008 IPC**：stdio NDJSON（推荐）还是本地 HTTP？Phase 2 暂不实现，留待 Phase 4 桌面端接入前确认。
3. **默认服务访问策略**：`allowlist`（推荐，安全）还是 `public`（方便，可信内网）？Phase 2 由每个服务显式声明 `access`，默认 `public`，后续可改为更严格默认。
