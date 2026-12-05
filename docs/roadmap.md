# NetRelay 开发路线图

> Phase 1 只做检查、调研、架构与协议设计；不写业务代码。
> 每个阶段结束后执行编译、测试与验收，通过后再进入下一阶段。

## 0. 阶段总览

| 阶段 | 目标 | 交付物 | 退出条件 |
|---|---|---|---|
| Phase 1 | 仓库检查、GOST/NetGW 调研、架构与协议 | `docs/` 六份文档 | 本文档与协议通过评审；关键技术选型确认 |
| Phase 2 | 最小可用中继 | Go 服务端 + Go 客户端核心 + CLI + 集成测试 | A 发布、B 映射、B 访问 A；认证/心跳/服务发现可用 |
| Phase 3 | 多路复用与稳定性 | 多流、窗口、半关闭、重连、限流、统计、压力测试 | 多设备/多流/断线/未授权/资源回收全部通过 |
| Phase 4 | Tauri 桌面客户端 | Vue 页面、Rust sidecar 桥、IPC、映射管理 | 桌面端可完成发布/映射/日志/状态查看与打包 |
| Phase 5 | 发布与部署 | CI/CD、安装包、systemd、配置示例、部署文档 | Tag 触发 Release；公网单端口端到端验收 |

---

## Phase 1：项目检查与技术调研（已完成，待确认）

### 任务

1. 检查当前仓库：`/home/zhuyuqinlan/dev/netrelay` 为空目录，无既有代码、无技术栈、无 Git 历史。
2. 实际拉取并阅读 GOST 源码：`gost`、`x`、`core`、`relay`。
3. 分析 Relay / WSS / TCP 转发 / 多路复用 / BIND。
4. 阅读本机 NetGW 的 Makefile、scripts、Release 工作流。
5. 评估 yamux/smux 与 WebSocket 的组合。
6. 设计总体架构、通信协议、模块边界、构建发布体系。
7. 分析风险。
8. 产出六份文档。

### 交付物

- `docs/gost-research.md`
- `docs/architecture.md`
- `docs/protocol.md`
- `docs/technical-decisions.md`
- `docs/build-and-release.md`
- `docs/roadmap.md`（本文）

### 退出条件

- 用户确认以下关键决策：
  1. 多路复用：自定义二进制帧（推荐）vs yamux/smux。
  2. 客户端 IPC：stdio NDJSON（推荐）vs 本地 HTTP。
  3. 默认服务访问策略：`allowlist`（推荐）vs `public`。
  4. TLS 部署模式：直连 32920 vs 反向代理。
- 确认后进入 Phase 2。

### 本阶段验证

- 已实际读取源码与配置，未修改任何代码。
- 未运行项目测试（仓库为空，无代码可测）。
- 文档中的源码路径/行为均可在对应提交中定位。

---

## Phase 2：最小可用中继

### 目标

打通“设备 A 发布服务，设备 B 通过本地映射访问 A”的最小闭环，先 CLI，不做 UI。

> **状态（Go 部分已完成）**：`internal/{protocol,auth,config,session,wsconn,handshake,registry,relay,wsserver,wsclient,clientcore}`、`cmd/netrelay-server`、`cmd/netrelay-core`、示例配置、构建脚本与集成测试均已落地。`go test -race ./...`、`make build`、`make test-integration` 已实际执行通过。桌面端与 stdio IPC 留待 Phase 4。

### 工作包

#### 2.1 协议与配置

- `internal/protocol`：帧头、类型、flags、控制 JSON、DATA、CLOSE、WINDOW_UPDATE 编解码。
- 单元测试：帧 round-trip、非法长度/版本/类型、fuzz。
- `internal/config`：服务端/客户端 YAML、严格校验、`${ENV}` 展开。
- 示例配置：`configs/server.example.yaml`、`configs/client-a.example.yaml`（A 发布）与 `configs/client.example.yaml`（B 映射）。

#### 2.2 服务端

- `wsserver`：TLS/明文（behind_proxy）、`/znet`、Upgrade、超时、连接限制。
- `session`：读循环、写循环、控制请求表、心跳、心跳超时。
- `auth`：REGISTER/CHALLENGE/AUTH/AUTH_OK、HMAC、nonce、失败限流。
- `registry`：设备、服务、ACL、快照。
- `relay`：OPEN_STREAM 校验、向发布者开流、STREAM_ACCEPT/REJECT、双向 `io.Copy`。
- `admin`：Unix Socket `/healthz`、`/stats`（可选做）。
- 优雅关闭：GOODBYE、等待、关闭。

#### 2.3 客户端核心

- `wsclient`：拨号、TLS、子协议、读循环。
- 客户端 session：认证、心跳、发布、服务列表、打开/接收入站流。
- `clientcore`：配置发布服务、启动本地 mapping、接受连接、`OPEN_STREAM`、拷贝。
- CLI：`netrelay-core --config client.yaml`，前台运行，SIGINT 优雅退出。
- 重连：基础指数退避（Phase 3 完善）。

#### 2.4 集成测试（最小）

- 进程内启动服务端（随机端口 + 自签证书）。
- 3 个客户端核心：A 发布 HTTP echo，B/C 建立映射。
- B/C 通过 `http.Client` 访问本地映射，校验响应与并发隔离。
- 未授权设备访问 private 服务 → STREAM_REJECT。
- `ss -ltnp`/进程内 Listener 断言：服务端只监听一个 TCP 端口。

### 交付物

- `cmd/netrelay-server`、`cmd/netrelay-core` 可执行。
- 示例配置与最小集成测试。
- `make build`、`make test`、`make test-integration` 可运行。

### 退出条件

- 验收标准 1、2、3、7、13、14、15（部分）。
- 服务端单端口；无额外业务监听。
- A 的 HTTP 服务可被 B 访问；B/C 并发请求互不干扰。
- 认证失败、未授权访问有明确日志与拒绝。
- 所有 goroutine 在关闭后可退出（`goleak` 或超时检查）。

---

## Phase 3：多路复用与稳定性

### 目标

从“能跑”到“能长期跑”：多流、背压、半关闭、重连、限流、资源回收、压力测试。

> **状态（进行中）**：已完成每流信用窗口与 `WINDOW_UPDATE`、FIN/RST 半关闭、会话发送队列字节预算（控制帧预留余量，含阻塞/关闭唤醒单测）、空闲流超时回收、断线期间 mapping 等待窗口、指数退避重连、接管旧会话、SIGHUP 证书与设备 Token/ACL 热重载、仅本机 Unix Socket `/healthz` 与 `/stats`、协议 fuzz（73.8 万次执行无 panic）、10 路并发 TCP 数据完整性、DATA/FIN 同队列有序（修复半关闭丢尾部数据）、双向发布与一设备多远程服务、离线设备清理、100 流 × 1 MiB 压力、同设备 ID 重连后映射恢复、真实进程 `ss` 单端口检查。10 分钟 soak 实测 189 万次请求、0 失败、goroutine 25→25（`make test-soak`）。待完成：DATA 严格轮转与帧合并、打开速率限制、配置热重载扩展到监听/限流参数（当前需重启）。

### 工作包

#### 3.1 多流与流控

- 每流信用窗口、WINDOW_UPDATE、阈值合并。
- 每流有界队列；超限 RST。
- 写调度：控制帧优先 + DATA 轮转。
- 帧合并（可选）：≤256 KiB 或 1ms。
- 流 ID 奇偶、状态机、FIN/RST 全部路径。
- `session.Stream` 完整 `net.Conn` 语义；`CloseWrite` 支持 TCP 半关闭。
- 每设备/全局流上限、打开速率限制。
- 空闲流超时、会话写超时、停滞检测。

#### 3.2 稳定性

- 完整重连：1s→60s 指数退避 + 抖动；断线期间 mapping 等待窗口。
- 服务端接管重复登录；旧会话清理。
- 设备离线：服务删除、pair RST、事件广播。
- 服务端优雅关闭；客户端优雅关闭。
- 证书热重载（SIGHUP）。
- 配置重载：设备 Token/ACL（可选）。
- 资源回收：定时器、channel、buffer、goroutine 全部释放。
- 单端口与 Unix Socket 管理接口。

#### 3.3 测试

- 流控单测：窗口耗尽、更新、超发、队列满、慢消费者。
- 半关闭单测：HTTP/1.0、双向 FIN、RST、非 TCP 退化。
- 重连单测：主动断开会话、重连后服务 ID 不变、mapping 恢复。
- 并发集成：一服务 20/100 并发连接；1 MiB 随机数据校验和。
- 多服务/多设备/双向发布。
- 未授权矩阵：public/allowlist/private、设备级 allowed_owners。
- 压力：100 流 × 1 MiB、慢消费者、10 分钟 soak；RSS 与 goroutine 上限。
- 单端口：netns + `ss`。

### 退出条件

- 验收标准 4–12、15 全部通过。
- 压力测试无泄漏、无 panic、无死锁；RSS 在预算内。
- 慢流不影响其他流；控制帧不被数据饿死。
- 断线重连后映射自动恢复。
- 服务端退出后无残留状态。

---

## Phase 4：Tauri 桌面客户端

### 目标

把 Go 核心包装成可用的桌面应用；UI 简洁、现代、轻量。

### 工作包

#### 4.1 IPC

- `internal/ipc`：NDJSON JSON-RPC 2.0，stdio。
- 命令：status、devices、services、publish/unpublish、mappings CRUD、logs、config（Token 脱敏）、shutdown。
- 事件：state、devices、services、mappings、stats、log、error。
- 背压：事件合并；日志走 stderr；stdout 只走协议。
- 测试：Rust/Go 双端 NDJSON 编解码；错误与断管。

> **状态（Go 侧已完成）**：`internal/ipc`（编解码、错误码、通知、事件合并、可取消 Serve）、`internal/ipcservice`（上述命令与 `event.state/devices/services/mappings/stats`）、`cmd/netrelay-core --ipc stdio`、日志环形缓冲 `logging.Ring` 均已落地。`go test -race ./...` 与 `make check-ipc`（真实进程断言 stdout 只有 NDJSON）已通过。待完成：Rust 侧桥接与 Vue 界面。

#### 4.2 Rust sidecar 桥

- 启动/停止 `netrelay-core`，读取 stdout、转发事件。
- Tauri command → stdin 写入。
- 子进程崩溃检测与重启。
- 窗口关闭时优雅停止。
- 配置路径、日志路径、权限。

> **状态（桥接库已完成）**：`desktop/bridge`（crate `netrelay-bridge`）实现进程启动、NDJSON 请求/id 关联、事件与 stderr 转发、`core.shutdown` 优雅退出、超时强杀、异常退出检测；4 个 `cargo test` 场景（真实请求、RPC 错误、超时、退出码）通过。Tauri command 包装与 sidecar 打包待系统 WebKit/GTK 依赖具备后完成。

#### 4.3 Vue UI

- 布局：左侧导航 + 顶部状态栏 + 内容区。
- 首页：设备 ID、连接状态、服务器地址、在线设备数、发布服务数、上下行流量、最近事件。
- 设备管理：在线/离线、名称、ID、最后在线、服务数。
- 服务管理：可访问服务、发布者、类型、状态、访问策略；自己的服务可撤销。
- 端口映射：添加/删除/启用/禁用；本地监听地址/端口；选择设备与服务；状态与流量。
- 日志：级别、搜索、暂停、自动滚动、导出；虚拟列表。
- 设置：服务器 URL、设备名、Token（脱敏）、TLS、重连、日志级别、配置路径。
- 设计：中性色 + 单一强调色，卡片/表格/状态 chip，无重型图表；SVG sparkline；响应式；键盘可达。

> **状态（已完成）**：`desktop/src` 实现仪表盘、设备、服务、映射、日志、设置六个页面；`api.ts` 在 Tauri 环境走 invoke/listen，纯浏览器走内置 mock；`pnpm build`（`vue-tsc --noEmit` + Vite）通过，产物约 122 kB JS（gzip 45 kB）。

#### 4.4 打包

- `tauri.conf.json`、capabilities、icons。
- sidecar 命名脚本。
- Linux AppImage/deb、Windows NSIS。
- 开发模式 `pnpm tauri dev`。

> **状态（已完成）**：`desktop/src-tauri` 已实现核心启动/重启/关闭命令、事件桥接、配置与 sidecar 路径解析；`make build-sidecar` 生成三元组命名的核心，`make build-desktop` 产出 deb/rpm/AppImage/pacman 包，sidecar 已确认位于安装包 `usr/bin/netrelay-core`。真实 Tauri 进程启动冒烟：核心以 `--ipc stdio --config ...` 启动，应用退出后核心随 stdin 关闭而退出。

### 退出条件

- 桌面端可完成：连接、查看设备/服务、发布/撤销、增删改映射、查看日志/流量。
- 关闭窗口后核心进程退出；崩溃可提示/重启。
- 前端不包含任何 TCP 转发逻辑。
- `pnpm build`、`cargo check`、`tauri build` 通过。

---

## Phase 5：发布与部署

### 工作包

- `Makefile` 完整目标；`scripts/` 全套。
- `.github/workflows/ci.yml`：Go、前端、Tauri、集成测试、缓存。
- `.github/workflows/release.yml`：Tag → 测试 → 构建 → 校验 → Release。
- 服务端 Linux amd64/arm64 tar.gz。
- 客户端 core：Linux/Windows/macOS zip。
- Tauri：Linux AppImage/deb、Windows NSIS、macOS dmg（条件允许）。
- `SHA256SUMS`、Release notes、预发布。
- `deploy/netrelay-server.service`、Nginx 示例、配置示例。
- 部署文档、使用文档、故障排查。
- 公网 `play.zhuyuqinlan.top:32920/znet` 端到端验收。

### 退出条件

- 验收标准 15、16 通过。
- Tag `v1.0.0` 可自动生成 Release 并上传全部产物。
- 干净机器按文档部署成功；只开 32920。
- 三台设备公网实测通过。

---

## 测试验收标准映射

| # | 验收标准 | 阶段 | 测试方式 |
|---|---|---|---|
| 1 | 三台客户端同时连接同一 WSS | Phase 2 | 集成测试启动 3 个核心，断言 AUTH_OK/在线 |
| 2 | A 发布本地 HTTP 服务 | Phase 2 | `SERVICE_PUBLISH` + 服务列表断言 |
| 3 | B 通过本地映射访问 A | Phase 2 | `http.Get(127.0.0.1:<B port>)` 返回 A 内容 |
| 4 | C 同时访问 A | Phase 2/3 | B/C 并发请求，唯一响应校验 |
| 5 | B/C 数据互不干扰 | Phase 3 | 并发随机 payload + checksum |
| 6 | B/C 也发布服务供 A 访问 | Phase 3 | 反向映射 + 双向发布 |
| 7 | 一设备发布多个服务 | Phase 2 | A 发布 web/echo，B 分别映射 |
| 8 | 一服务多并发访问 | Phase 3 | 20/100 并发连接，全部成功 |
| 9 | 一设备访问多个远端服务 | Phase 3 | B 同时映射 A/C 的多个服务 |
| 10 | 断网自动重连 | Phase 3 | 主动关闭 session，等待退避重连，映射恢复 |
| 11 | 客户端退出后服务端清理 | Phase 3 | 关闭 A，断言 offline、服务删除、流关闭 |
| 12 | 未授权无法访问受保护服务 | Phase 2/3 | private/allowlist 负向测试 |
| 13 | 服务端仅监听 32920 | Phase 2 | netns + `ss -ltnp`，或 Listener 注册表断言 |
| 14 | 不需要额外业务端口 | Phase 2/3 | 同上；检查无动态 `net.Listen` |
| 15 | Makefile 构建/测试 | Phase 2/5 | `make build/test/lint/release/verify` |
| 16 | GitHub Actions CI/Release | Phase 5 | Push/PR + Tag 实测，检查产物 |

### 可重复执行的测试入口

```bash
# 单元测试
go test ./...

# 竞争检测
go test -race ./...

# 协议 fuzz（短时）
go test ./internal/protocol -run=Fuzz -fuzz=FuzzFrameDecode -fuzztime=30s

# 集成测试（进程内服务端 + 3 客户端）
make test-integration

# 单端口断言（Linux，需要 netns 权限）
sudo ./scripts/test-single-port.sh

# 构建与产物
make build-all VERSION=0.0.1-test
make release VERSION=0.0.1-test
make verify VERSION=0.0.1-test
```

集成测试必须使用随机端口与临时证书，不依赖公网、不依赖固定端口，确保 CI 可重复。

---

## 风险登记

| 编号 | 风险 | 影响 | 概率 | 缓解 |
|---|---|---|---|---|
| R1 | 自定义流控实现错误（死锁/超发/泄漏） | 高 | 中 | 先内存 transport 单测 + fuzz；保守窗口；Phase 3 压力测试；必要时回退 smux |
| R2 | WebSocket 代理/中间件缓冲、空闲超时 | 高 | 中 | 20s 心跳；关闭压缩；Nginx/Caddy 实测；`proxy_read_timeout` 文档 |
| R3 | 单端口导致 ACME HTTP-01/ALPN 不可用 | 中 | 高 | 用 DNS-01 或现有反向代理；文档明确 |
| R4 | 服务端内存/流数被耗尽 | 高 | 中 | 每流窗口、全局流上限、写队列上限、每 IP/设备限流、超时 |
| R5 | Tauri sidecar 打包/签名问题 | 中 | 中 | CI 三平台矩阵；sidecar 命名脚本；未签名回退 + 文档 |
| R6 | 重连后 Service ID 不稳定 | 高 | 低 | 确定性 Service ID；映射按 device/name 解析；测试覆盖 |
| R7 | 单 WS 队头阻塞 | 中 | 中 | 控制优先；DATA 轮转；32 KiB 帧；窗口隔离 |
| R8 | 认证重放/时钟偏差 | 高 | 低 | nonce 一次性 + 30s TTL + 服务端时间；失败限流 |
| R9 | 设备 ID/Token 配置繁琐 | 中 | 高 | CLI 生成 + 示例配置；Phase 5 可选注册码 |
| R10 | IPv6/双栈监听差异 | 中 | 中 | 配置 `[::]:32920` + `ipv6only` 说明；CI 覆盖 |
| R11 | WebSocket over HTTP/2 兼容性 | 中 | 低 | 强制 HTTP/1.1；反向代理 `proxy_http_version 1.1` |
| R12 | macOS 签名/公证缺失 | 低 | 高 | 条件构建；未签名文档；不阻塞 Linux/Windows |
| R13 | 半关闭在非 TCP 本地连接退化 | 低 | 低 | 类型断言 + 退化策略 + 测试 |
| R14 | 日志泄露 Token/业务数据 | 高 | 低 | 统一 redact；审计日志白名单；测试扫描 |
| R15 | 单实例限制 | 中 | 中 | v1 明确单实例；不引入 Redis；文档说明 |

---

## 关键待确认项（进入 Phase 2 前）

1. **ADR-002 多路复用**：自定义二进制帧（推荐）还是 smux/yamux？
   - 推荐自定义：协议控制面/数据面统一，半关闭和 ACL 更自然；风险是流控实现。
   - 若选 smux：Phase 2 更快，但需额外业务头、控制通道和单流异常处理。
2. **ADR-008 IPC**：stdio NDJSON（推荐）还是本地 HTTP？
3. **默认服务访问策略**：`allowlist`（推荐）还是 `public`？
4. **TLS 部署模式**：Go 直连 32920，还是由现有 Nginx/Caddy 终止 TLS？
5. **桌面 UI 依赖**：Tailwind + 自定义组件（推荐）还是引入 Element Plus/Naive UI？

确认后开始 Phase 2；在确认前不写业务代码。
