# AGENTS.md

NetRelay：基于单个公网 TCP 端口的内网穿透工具。服务端只监听一个 TLS 端口（默认 `32920`），客户端通过一条 `wss://host:32920/znet` 长连接多路复用所有逻辑。自研帧协议，不依赖 GOST。

## 两个 Go 模块

- 根模块 `github.com/zhuyuqinlan/netrelay`（go 1.26）：服务端 + `internal/*` 全部核心逻辑。
- `desktop/` 是独立模块 `github.com/zhuyuqinlan/netrelay/desktop`，通过 `replace github.com/zhuyuqinlan/netrelay => ../` 引用根模块。
- 改动根模块的公共 API 时，`desktop/` 也会受影响；两个模块都要能编译。

## 桌面端是 Wails v3，不是 Tauri

- `desktop/` 是 Wails v3 单进程应用：Go 直接 import `internal/clientcore`，无 sidecar、无 IPC、无 Rust。
- `desktop/frontend/README.md` 与 `docs/` 中大量 Tauri / Rust sidecar / `--ipc stdio` / `netrelay-core` 的描述是**旧方案遗留，已过时**，不要据此修改代码。以 `desktop/main.go`、`desktop/service.go`、`desktop/Taskfile.yml` 为准。
- 前端：Vue 3 + Vite + TypeScript，pnpm 管理。类型检查即 `vue-tsc --noEmit`（`pnpm build` 内含）。
- Wails CLI 版本必须与 `desktop/go.mod` 一致：`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`。
- Linux 构建需 WebKit2GTK 4.1 / GTK3 开发库（见 README）。Ubuntu 用 `libayatana-appindicator3-dev`，Fedora 用 `libappindicator-gtk3-devel`。

## 常用命令

以 `Makefile` 为准（根目录）：

```bash
make build              # 构建宿主平台服务端 -> dist/bin/
make build-all          # 交叉编译服务端与命令行客户端目标矩阵
make test               # go test ./...
make test-integration   # go test + tests/integration/ (-race, 120s)
make lint               # gofmt + go vet + golangci-lint（若已安装）
make build-ui           # pnpm install + 前端构建
make desktop-dev        # wails3 dev（前端热更新 + Go 重编译）
make build-desktop      # wails3 task build（当前平台）
make package-desktop    # 生成安装包（Linux: AppImage/deb/rpm）
make check-single-port  # 先 build-server，再断言服务端只有一个 TCP LISTEN
```

单个 Go 测试：`go test -race -run TestXxx ./internal/xxx/`。
集成测试：`go test -race ./tests/integration/ -run TestXxx -count=1 -timeout 120s`。
长时间稳定性测试：`NETRELAY_SOAK=10m go test ./tests/integration/ -run TestSoak -v -timeout 660s`（脚本 `scripts/soak-test.sh`）。

> 注意：根 `README.md` 的「验证」小节列出的 `make test-bridge`、`make check-ipc`、`make test-soak` 在当前 Makefile 中**不存在**（迁移到 Wails 后已移除），别照着跑。

## 服务端构建与运行

- 入口：`cmd/netrelay-server`。构建用 `CGO_ENABLED=0 -trimpath`，通过 ldflags 注入 `internal/version` 的 Version/Commit/BuildTime。
- 二进制有隐藏子命令（在 `-config` 之前解析）：
  - `netrelay-server -version`：打印版本 JSON。
- 运行：`netrelay-server`（自动查找 `server.yaml` / `server.local.yaml` / `configs/*.yaml`）或 `netrelay-server -config <path>`。
- 连接密码配置在服务端 YAML 的 `server.password`；留空表示免凭证。
- `SIGHUP` 热重载证书与 `server.password`，等价管理接口的 `POST /reload`。设备与服务是纯内存态，重启即清空。

## 配置约定

- 服务端/客户端配置中**未知字段会导致启动失败**（严格解析）。
- 环境变量占位符（如 `${NETRELAY_PASSWORD}`）在解析前展开。
- 证书/私钥/`ca_file` 的相对路径**相对于配置文件所在目录**解析，不是工作目录。
- 服务端配置查找顺序：`-config` > `NETRELAY_CONFIG` > 当前目录 `server.yaml` / `server.local.yaml` / `configs/server*.yaml` > 可执行文件同目录 > `~/.config/netrelay/server.yaml` > `/etc/netrelay/server.yaml`。
- 客户端配置查找顺序：`-config` > `NETRELAY_CONFIG` > 当前目录 `client.yaml` / `client.local.yaml` / `configs/client*.yaml` > 可执行文件同目录 > `~/.config/netrelay/client.yaml` > `/etc/netrelay/client.yaml`。
- deb/rpm 包由 `scripts/nfpm.sh`（nfpm v2.49.1）生成：服务端注册 systemd 服务 `netrelay-server`，默认配置写入 `/etc/netrelay/server.yaml`；命令行客户端安装命令 `netrelay-client-cli` 与同名 systemd 单元（默认 disable），默认配置写入 `/etc/netrelay/client.yaml`。两者均标记为 conffile（`config|noreplace`），用户配置优先于系统默认配置。
- Release 的 deb/rpm 由 `scripts/sign-artifacts.sh` 加 GPG 签名（CI 依赖仓库 secret `GPG_PRIVATE_KEY`），Windows exe/NSIS 由 Authenticode 签名（secret `WINDOWS_CERTIFICATE` / `WINDOWS_CERTIFICATE_PASSWORD`）；公钥随 Release 发布。本地 `make release` 不自动签名。详见 `docs/release-signing.md`。
- Go 发行 tar.gz 覆盖 Linux/Windows 的 amd64 与 arm64（Linux 另有 deb/rpm）；桌面端 Linux 覆盖 amd64/arm64，Windows 覆盖 amd64/arm64 的 NSIS 与 portable zip。
- 客户端连接凭证可选；为空表示免凭证，填写时对应服务端 `server.password`。
- 密码不落日志；`config.get` 返回时掩码为 `***`。
- 本地配置与密钥（`configs/*.local.yaml`、`*.key`、`*.pem`）被 `.gitignore` 忽略，别提交。

## CI / 发布

- `.github/workflows/ci.yml`：push `main` 或 PR 时跑 Go lint/test（`-race`）、交叉编译、集成测试、前端类型检查与构建、Wails 桌面构建 + Linux 打包。
- `.github/workflows/release.yml`：推送 `v*` tag 触发，复用 CI 后构建服务端发行包与 Linux/Windows（x64 + ARM64）桌面安装包，校验后创建 GitHub Release。不再发布 macOS 产物。
- 本地归档：`make release` 生成产物 + `SHA256SUMS`，`make verify` 校验。

## 文档参考

`docs/architecture.md`（第 4.6 节桌面端描述为当前 Wails 方案，可信）与 `docs/protocol.md` 是协议权威。`docs/technical-decisions.md`、`docs/roadmap.md`、`docs/build-and-release.md` 含较多旧 Tauri 方案描述，参考时以代码为准。
