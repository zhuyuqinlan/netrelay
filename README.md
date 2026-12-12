# NetRelay

基于**单个公网 TCP 端口**的内网穿透工具。服务端只监听一个 TLS 端口（默认 `32920`），客户端通过一条 `wss://host:32920/znet` 长连接承载所有逻辑流；设备、服务与本地端口映射都在这一条连接内多路复用，不再动态开放公网业务端口。

## 特性

- **单端口**：公网只暴露 WSS 入口，业务流复用同一条连接。
- **双向**：客户端既可发布本地服务，也可映射其他设备的服务。
- **无 GOST 依赖**：自研帧协议与连接管理，不提供任意目标 CONNECT，避免 SSRF/开放代理。
- **准入控制**：服务端共享密码把关，HMAC 挑战应答；未设置密码则客户端免凭证，密码不落日志。认证后的设备可发现并映射在线设备的服务。
- **健壮性**：每流信用窗口、半关闭（DATA/FIN 有序）、空闲流回收、指数退避重连、断线重连后映射恢复、SIGHUP 热重载证书与连接密码。
- **桌面端**：Vue 3 界面 + Wails v3 单进程应用，Go 直接驱动客户端核心，无 sidecar、无 IPC。紧凑窗口（默认 460×720）并支持系统托盘，关闭窗口时隐藏到托盘而不中断连接。

## 目录

```text
cmd/                 服务端与命令行客户端入口
internal/            协议、会话、认证、配置、客户端核心、中继等实现
tests/integration/   多客户端集成测试
configs/             示例配置
desktop/             Wails v3 应用（Go main + 系统托盘）
desktop/frontend/    Vue 3 前端
docs/                架构、协议、技术决策、发布签名
scripts/             构建、打包、校验与压测脚本
```

## 快速开始

### 1. 构建

```bash
make build          # 生成本机服务端
make build-all      # 交叉编译服务端与命令行客户端目标矩阵
```

### 2. 启动服务端

```bash
cp configs/server.example.yaml configs/server.local.yaml
# 可选：在 server.password 填写共享连接密码；留空则客户端无需凭证
# 启动时可省略 -config：自动查找当前目录 server.yaml / server.local.yaml / configs/server.yaml，
# 然后是 ~/.config/netrelay/server.yaml > /etc/netrelay/server.yaml
./dist/bin/netrelay-server-linux-amd64 -config configs/server.local.yaml
```

### 3. 启动命令行客户端

```bash
make build-client
# 自动查找 client.yaml：当前目录 -> 可执行文件目录 -> ~/.config/netrelay -> /etc/netrelay
# 构建产物名 netrelay-client-linux-*；deb/rpm 安装后的命令为 netrelay-client-cli
./dist/bin/netrelay-client-linux-amd64 -config configs/client.local.yaml
```

配置查找顺序与文件名规则和服务端一致：显式 `-config` > `NETRELAY_CONFIG` > 当前目录 / 可执行文件目录 > `~/.config/netrelay/client.yaml` > `/etc/netrelay/client.yaml`。`-config` 或 `NETRELAY_CONFIG` 指向的文件不存在会直接报错，不做静默回退。

### 4. 安装 deb/rpm（systemd）

发行包包含服务端 systemd 单元、`/etc/netrelay` 默认配置与 MIT 许可证。deb/rpm 均带 GPG 签名，公钥 `netrelay-signing-key.asc` 随 Release 发布：

```bash
gpg --import netrelay-signing-key.asc   # 校验 deb 用
sudo rpm --import netrelay-signing-key.asc   # Fedora/RHEL 安装 rpm 前导入

# 服务端：注册 netrelay-server 服务，默认配置 /etc/netrelay/server.yaml
sudo dpkg -i netrelay-server-<version>-linux-amd64.deb     # Debian/Ubuntu
sudo rpm -i  netrelay-server-<version>-linux-amd64.rpm     # Fedora/RHEL

# 命令行客户端：包/命令 netrelay-client-cli，注册同名 systemd 单元（默认 disable）
sudo dpkg -i netrelay-client-cli-<version>-linux-amd64.deb
sudo rpm -i  netrelay-client-cli-<version>-linux-amd64.rpm
```

deb 可用随包提供的脚本校验 `_gpgorigin` 签名：`./netrelay-verify-deb-signature.sh netrelay-server-<version>-linux-amd64.deb`；rpm 用 `rpm --checksig <file.rpm>`。

服务端包会创建 `netrelay` 系统用户并 `systemctl enable netrelay-server`，但不自动启动。客户端包也创建 `netrelay` 用户、安装 `netrelay-client-cli` systemd 单元，但**默认不 enable、不启动**：

```bash
sudo systemctl start netrelay-server     # 配置 /etc/netrelay/server.yaml 后再启动
journalctl -u netrelay-server -f

sudo systemctl enable --now netrelay-client-cli   # 客户端 system 服务
journalctl -u netrelay-client-cli -f
```

system 服务以 `netrelay` 用户运行（`HOME=/var/lib/netrelay`），因此读取 `/var/lib/netrelay/.config/netrelay/client.yaml`，其次 `/etc/netrelay/client.yaml`；**不会**读取 sudo 调用者（如 `/root` 或 `/home/<user>`）的 `~/.config`。

普通用户不需要 sudo，直接运行 `netrelay-client-cli` 即可，此时读取当前用户的 `~/.config/netrelay/client.yaml`，其次 `/etc/netrelay/client.yaml`。

`~/.config/netrelay/server.yaml`（服务运行用户的主目录）或 `~/.config/netrelay/client.yaml` 存在时优先于 `/etc/netrelay` 下的默认配置。`/etc/netrelay/*.yaml` 是包管理器 conffile，升级不会覆盖本地修改。

### 5. 启动桌面客户端

安装 Wails v3 CLI（版本需与 `desktop/go.mod` 一致）：

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

Linux 需要 GTK3 + WebKit2GTK 4.1 开发库，Fedora：

```bash
sudo dnf install -y webkit2gtk4.1-devel gtk3-devel librsvg2-devel \
  libappindicator-gtk3-devel openssl-devel pkgconf-pkg-config \
  gcc gcc-c++ make patchelf
```

```bash
make desktop-dev     # 开发模式
make build-desktop   # 构建当前平台客户端
make package-desktop # 生成安装包（Linux: AppImage/deb/rpm；macOS: dmg）
```

macOS 本地构建需要 Xcode Command Line Tools（`xcode-select --install`）。macOS 的 dmg 为未签名、未公证的 ad-hoc 签名包，首次打开会被 Gatekeeper 拦截：在 Finder 中右键选择"打开"，或执行
`xattr -dr com.apple.quarantine /Applications/netrelay-client.app`。

首次启动会进入配置引导页，填写服务器地址、设备名称与服务端密码（可选）后保存到
`~/.config/netrelay/client.yaml`（可用 `NETRELAY_CONFIG` 覆盖）。窗口默认 460×720，点击关闭按钮会隐藏到系统托盘；托盘左键显示窗口，右键菜单可显示主窗口、重启连接或彻底退出。

## CI / 发布

GitHub Actions 位于 `.github/workflows/`：

- `ci.yml`：Push 到 `main` 或 Pull Request 时运行 Go lint/test/交叉编译、集成测试、前端类型检查与构建、Wails 桌面构建与 Linux 安装包检查；也可被发布流程复用。
- `release.yml`：推送 `v*` Tag 时运行 CI，构建服务端与命令行客户端（Linux/Windows/macOS，amd64/arm64）的 tar.gz、Linux deb/rpm，以及 Linux amd64/arm64 桌面安装包、Windows amd64/arm64 的 NSIS/绿色版与 macOS amd64/arm64 的 dmg；deb/rpm 由 GPG 签名，Windows 与 macOS 产物不签名（macOS dmg 未公证，首次打开需右键或清除 quarantine 属性）。

```bash
git tag v1.0.0
git push origin v1.0.0
```

本地可用 `make release VERSION=1.0.0` 生成服务端/命令行客户端发行包（tar.gz + deb/rpm）与 `SHA256SUMS`，用 `make verify VERSION=1.0.0` 校验产物。打包依赖 [nfpm](https://nfpm.goreleaser.com)：

```bash
go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.1
```

## 验证

```bash
make test              # Go 单元测试
make test-integration  # 多客户端集成测试
make lint              # gofmt + go vet + golangci-lint
make build-ui          # 前端类型检查与构建
make check-single-port # 服务端只有一个 TCP LISTEN

# 10 分钟稳定性压测（可选）
NETRELAY_SOAK=10m go test ./tests/integration/ -run TestSoak -v -timeout 660s
```

## 文档

- [架构设计](docs/architecture.md)
- [协议规范](docs/protocol.md)
- [技术决策](docs/technical-decisions.md)
- [发布签名](docs/release-signing.md)

## 安全说明

- 连接密码仅通过本地配置文件或环境变量提供；日志与桌面端 `config.get` 均已脱敏。
- 设备身份由服务端在握手时生成，客户端只提供设备名称；服务端不保存任何设备信息，进程重启即清空。
- 服务端不解析任意目标地址，客户端只能发布配置中声明的本地 target。
- 私钥、证书与本地配置（`*.local.yaml`、`*.key`、`*.pem`）默认被 `.gitignore` 忽略。

## 许可证

本项目采用 [MIT 许可证](LICENSE)。
