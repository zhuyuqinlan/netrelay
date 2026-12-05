# NetRelay

基于**单个公网 TCP 端口**的内网穿透工具。服务端只监听一个 TLS 端口（默认 `32920`），客户端通过一条 `wss://host:32920/znet` 长连接承载所有逻辑流；设备、服务与本地端口映射都在这一条连接内多路复用，不再动态开放公网业务端口。

## 特性

- **单端口**：公网只暴露 WSS 入口，业务流复用同一条连接。
- **双向**：客户端既可发布本地服务，也可映射其他设备的服务。
- **无 GOST 依赖**：自研帧协议与连接管理，不提供任意目标 CONNECT，避免 SSRF/开放代理。
- **认证**：设备 ID + Token，HMAC 挑战应答，Token 不落日志。
- **可控访问**：服务支持 `public` / `allowlist` / `private` 三种访问级别。
- **健壮性**：每流信用窗口、半关闭（DATA/FIN 有序）、空闲流回收、指数退避重连、断线重连后映射恢复、SIGHUP 热重载证书与设备配置。
- **桌面端**：Vue 3 界面 + Rust sidecar 桥 + Tauri 2；Go 核心以 `--ipc stdio` 运行，stdout 只输出 NDJSON JSON-RPC 2.0。紧凑窗口（默认 420×640）并支持系统托盘，关闭窗口时隐藏到托盘而不中断核心。

## 目录

```text
cmd/                 服务端与客户端核心入口
internal/            协议、会话、认证、配置、IPC、中继等实现
tests/integration/   多客户端集成测试
configs/             示例配置
desktop/             Vue 前端 + Tauri 外壳
desktop/bridge/      与核心通信的 Rust stdio 桥（不依赖 Tauri）
docs/                架构、协议、决策、路线图
scripts/             构建、校验、冒烟与压测脚本
```

## 快速开始

### 1. 构建

```bash
make build          # 生成本机服务端与客户端核心
make build-all      # 交叉编译目标矩阵
```

### 2. 启动服务端

```bash
export NETRELAY_TOKEN_A="$(openssl rand -hex 32)"
cp configs/server.example.yaml configs/server.local.yaml
# 编辑 devices 中的设备 ID 与 Token
./dist/bin/netrelay-server-linux-amd64 -config configs/server.local.yaml
```

### 3. 启动客户端核心

```bash
export NETRELAY_TOKEN_A="..."
./dist/bin/netrelay-core-linux-amd64 -config configs/client-a.example.yaml
```

发布服务与映射的配置写法见 `configs/client.example.yaml`。

### 4. 桌面端

Linux 需要 WebKitGTK/GTK 开发库，Fedora：

```bash
sudo dnf install -y webkit2gtk4.1-devel gtk3-devel librsvg2-devel \
  libappindicator-gtk3-devel openssl-devel pkgconf-pkg-config \
  gcc gcc-c++ make patchelf
pnpm --dir desktop install
make desktop-dev     # 开发模式
make build-desktop   # 打包安装包
```

窗口默认 420×640，可自由缩放。点击关闭按钮会隐藏到系统托盘；托盘左键显示窗口，右键菜单可显示主窗口、重启核心或彻底退出。

## CI / 发布

GitHub Actions 位于 `.github/workflows/`：

- `ci.yml`：Push 到 `main` 或 Pull Request 时运行 Go lint/test/交叉编译、集成测试、前端类型检查与构建、Tauri（含托盘）编译检查；也可被发布流程复用。
- `release.yml`：推送 `v*` Tag 时运行 CI，构建服务端/客户端核心发行包与 Linux、Windows 桌面安装包，校验后创建或更新 GitHub Release。macOS 安装包默认跳过，可在仓库 Actions Variables 设置 `NETRELAY_BUILD_MACOS=true` 启用（未签名）。

```bash
git tag v1.0.0
git push origin v1.0.0
```

本地可用 `make release` 生成归档与 `SHA256SUMS`，用 `make verify` 校验产物。

## 验证

```bash
make test              # Go 单元测试
make test-integration  # 多客户端集成测试
make test-bridge       # Rust sidecar 桥测试
make build-ui          # 前端类型检查与构建
make check-ipc         # 真实进程断言 stdout 只有 NDJSON
make check-single-port # 服务端只有一个 TCP LISTEN
make test-soak         # 10 分钟稳定性压测（可选）
```

## 文档

- [架构设计](docs/architecture.md)
- [协议规范](docs/protocol.md)
- [技术决策](docs/technical-decisions.md)
- [构建与发布](docs/build-and-release.md)
- [路线图](docs/roadmap.md)

## 安全说明

- 配置中的 Token 仅通过环境变量或本地文件提供；日志与 IPC `config.get` 均已脱敏。
- 服务端不解析任意目标地址，客户端只能发布配置中声明的本地 target。
- 私钥、证书与本地配置（`*.local.yaml`、`*.key`、`*.pem`）默认被 `.gitignore` 忽略。
