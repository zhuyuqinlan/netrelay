# 构建与发布体系

> Phase 1 产出。参考 `zhuyuqinlan/netgw` 的实际 Makefile、脚本与 Release 工作流，但按 NetRelay 的 Go + Tauri 双端结构调整。

## 1. NetGW 工程化分析

检查对象：本机 `/home/zhuyuqinlan/dev/netgw`（提交 `91b05ba`，最新 Tag `v1.3.0`）。

### 1.1 结构

```text
netgw/
├── Makefile
├── go.mod                 # module netgw, go 1.23
├── cmd/gateway/main.go
├── internal/config|gateway|proxy
├── scripts/
│   ├── build.sh           # 单平台构建
│   ├── pack-zip.sh        # 便携 ZIP
│   ├── pack-linux-pkg.sh  # DEB/RPM
│   ├── verify-artifacts.sh# 产物校验
│   └── run-local.sh       # 本地运行
├── config.yaml            # 默认配置模板
├── deploy/netgw.service
└── .github/workflows/release.yml
```

### 1.2 Makefile 的可取之处

- 变量集中在顶部：`BINARY`、`CMD`、`VERSION`。
- `VERSION ?= dev`，允许 `make build VERSION=1.2.3`。
- 构建统一使用 `-trimpath -ldflags "-X main.version=..."`。
- 交叉编译使用 `CGO_ENABLED=0`，Linux 产物可直接部署到无 Go 环境的服务器。
- 构建/打包逻辑放在 `scripts/`，Makefile 只做编排，避免重复命令。
- `make clean` 明确删除二进制与 `netgw-*` 产物。
- `make release-zip` 调用脚本完成本机便携包。

不足（NetRelay 需要补）：

- 没有 `help` 目标。
- 没有统一的 `build-all` 矩阵；平台目标逐条手写，新增平台要复制命令。
- 版本注入只到 `main.version`，多二进制时每个 main 都要重复。
- 没有前端/Rust 构建，也没有 Tauri sidecar 命名处理。
- 没有 `lint`、集成测试目标。
- `release` 只是本机 ZIP，不包含多平台产物校验。

### 1.3 GitHub Actions 的可取之处

`.github/workflows/release.yml` 的结构：

```text
test (ubuntu, go vet + go test -race)
  → build (matrix: windows/linux/darwin × amd64/arm64；ZIP/DEB/RPM)
  → verify (下载全部产物，校验文件名/架构/包元数据/ZIP 结构/权限)
  → release (生成 release notes，创建或更新 GitHub Release)
```

细节值得沿用：

- 触发：`push.tags: v*`。
- `permissions: contents: write` 只给 release 作业。
- `fail-fast: false`，保留单平台失败日志。
- 版本从 Tag 推导：`${GITHUB_REF_NAME#v}`。
- 构建后 `file` 校验真实架构。
- 产物统一命名：`netgw-<version>-<os>-<arch>.<ext>`。
- `verify-artifacts.sh` 校验 ZIP 内部结构、DEB/RPM 元数据、systemd unit、`conffiles`/`noreplace`、可执行权限。
- Release notes 自动汇总上个 Tag 以来的提交。
- 已存在 Release 时用 `gh release upload --clobber` 更新。
- 预发布：Tag 含 `-`（如 `v1.0.0-rc1`）标记 prerelease。

不足（NetRelay 需要补）：

- 只有 Release 工作流，没有 PR/Push 的 CI。
- 没有 Go module 缓存配置（`setup-go` 默认缓存依赖 `go.sum`，但未显式声明）。
- 没有 Node/pnpm/Rust 缓存与 Tauri 构建。
- 没有 Linux/Windows 系统依赖区分。
- 没有 macOS Tauri 签名/未签名策略。
- 没有 `SHA256SUMS`。
- 没有 `workflow_call` 复用测试，Release 与 CI 会重复跑测试。

### 1.4 NetGW 的配置解析

NetGW 为了“只依赖标准库”，在 `internal/config/yaml.go` 实现了 YAML 子集解析器。NetRelay **不照搬**：

- NetRelay 配置有嵌套设备列表、ACL、限流、TLS、映射，手写解析器易错。
- NetRelay 已经需要 `gorilla/websocket` 依赖，增加 `yaml.v3` 的边际成本低。
- 使用 `KnownFields(true)` 可以在启动时发现拼写错误，而不是静默使用零值。

## 2. 版本注入

统一放在 `internal/version`：

```go
package version

var (
    Version   = "dev"
    Commit    = "none"
    BuildTime = "unknown"
)

func String() string { ... }
```

构建参数：

```text
-X github.com/zhuyuqinlan/netrelay/internal/version.Version=<version>
-X github.com/zhuyuqinlan/netrelay/internal/version.Commit=<commit>
-X github.com/zhuyuqinlan/netrelay/internal/version.BuildTime=<RFC3339>
```

- `VERSION` 默认取 `git describe --tags --always --dirty`，无 Git 时用 `dev`。
- `COMMIT` 默认 `git rev-parse --short HEAD`，无 Git 时用 `none`。
- `BUILD_TIME` 使用 UTC RFC3339；可用 `SOURCE_DATE_EPOCH` 固定以提升可复现性。
- 两个二进制都从同一包读取，不再用 `main.version`。
- `--version` 输出：

```json
{"name":"netrelay-server","version":"1.2.3","commit":"abc1234","build_time":"2026-12-05T00:00:00Z","go":"go1.26.x"}
```

## 3. Makefile

### 3.1 目标

必须提供：

```text
make help
make build
make build-server
make build-client
make build-all
make test
make lint
make clean
make version
make release
```

建议增加：

```text
make test-integration
make build-desktop
make build-desktop-installers
make release-desktop
make verify
```

### 3.2 设计原则

- Makefile 只做编排；实际构建/打包/校验放 `scripts/`。
- 所有平台共用 `scripts/build-go.sh`，不复制 `go build` 命令。
- 变量可覆盖：`VERSION`、`GOOS`、`GOARCH`、`DIST`、`TAURI_TARGET`。
- `build` 默认构建宿主平台的 server + core。
- `build-all` 构建 Go 目标矩阵；Tauri 安装包必须在对应 OS 原生构建，不放进 `build-all`。
- `release` 生成本地发行目录与 `SHA256SUMS`；真正上传由 GitHub Actions 完成。
- `clean` 只删除 `dist/` 与已知产物，不删除用户配置。

### 3.3 建议骨架

```makefile
SHELL := bash
.DEFAULT_GOAL := help

MODULE      := github.com/zhuyuqinlan/netrelay
SERVER      := netrelay-server
CORE        := netrelay-core
DIST        := dist
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT      ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_TIME  ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
GOOS        ?= $(shell go env GOOS)
GOARCH      ?= $(shell go env GOARCH)
EXE         := $(if $(filter windows,$(GOOS)),.exe,)
PNPM        ?= pnpm
DESKTOP     := desktop
TAURI_DIR   := $(DESKTOP)/src-tauri

GO_LDFLAGS := -s -w \
  -X $(MODULE)/internal/version.Version=$(VERSION) \
  -X $(MODULE)/internal/version.Commit=$(COMMIT) \
  -X $(MODULE)/internal/version.BuildTime=$(BUILD_TIME)

.PHONY: help build build-server build-client build-all test test-integration lint clean version release verify build-desktop build-desktop-installers

help: ## 显示可用目标
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
	  | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-28s\033[0m %s\n", $$1, $$2}'

build: build-server build-client ## 构建宿主平台服务端 + 客户端核心

build-server: ## 构建服务端
	./scripts/build-go.sh server $(GOOS) $(GOARCH) "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)" \
	  "$(DIST)/bin/$(SERVER)-$(GOOS)-$(GOARCH)$(EXE)"

build-client: ## 构建客户端 Go 核心
	./scripts/build-go.sh core $(GOOS) $(GOARCH) "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)" \
	  "$(DIST)/bin/$(CORE)-$(GOOS)-$(GOARCH)$(EXE)"

build-all: ## 构建全部 Go 目标平台
	./scripts/build-all-go.sh "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)"

test: ## Go 单元测试
	go test ./...

test-integration: ## 多客户端集成测试
	./scripts/integration-test.sh

lint: ## gofmt + vet + golangci-lint（存在时）
	./scripts/lint.sh

clean: ## 删除构建产物
	rm -rf $(DIST)

version: ## 打印版本信息
	@printf 'version=%s\ncommit=%s\nbuild_time=%s\ngo=%s/%s\n' \
	  "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)" "$(GOOS)" "$(GOARCH)"

release: ## 生成本地发行包 + SHA256SUMS
	./scripts/release-go.sh "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)"

verify: ## 校验 dist/ 产物
	./scripts/verify-artifacts.sh "$(DIST)" "$(VERSION)"

build-desktop: ## 构建当前平台桌面安装包（需 Node/Rust）
	$(PNPM) --dir $(DESKTOP) install --frozen-lockfile
	$(PNPM) --dir $(DESKTOP) tauri build

build-desktop-installers: ## 只生成安装包（不运行前端构建缓存步骤）
	$(PNPM) --dir $(DESKTOP) tauri build
```

### 3.4 `scripts/build-go.sh`

```bash
#!/usr/bin/env bash
# 用法: build-go.sh <server|core> <os> <arch> <version> <commit> <build_time> <outfile>
set -euo pipefail

component="$1"; os="$2"; arch="$3"; version="$4"; commit="$5"; build_time="$6"; outfile="$7"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

case "$component" in
  server) pkg="./cmd/netrelay-server" ;;
  core)   pkg="./cmd/netrelay-core" ;;
  *) echo "unknown component: $component" >&2; exit 2 ;;
esac

mkdir -p "$(dirname "$outfile")"
CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
  -trimpath -buildvcs=false \
  -ldflags "-s -w \
    -X github.com/zhuyuqinlan/netrelay/internal/version.Version=$version \
    -X github.com/zhuyuqinlan/netrelay/internal/version.Commit=$commit \
    -X github.com/zhuyuqinlan/netrelay/internal/version.BuildTime=$build_time" \
  -o "$outfile" "$pkg"

echo "built: $outfile ($os/$arch, version=$version)"
```

要点：

- `-trimpath`：去掉本地路径，提升可复现性与隐私。
- `-buildvcs=false`：避免在无 `.git` 的 CI 容器里嵌入 VCS 信息导致失败；版本信息已显式注入。
- `CGO_ENABLED=0`：服务端与核心都不依赖 cgo，便于交叉编译和静态部署。

### 3.5 Go 目标矩阵

| 目标 | 用途 |
|---|---|
| linux/amd64 | 公网服务器（主） |
| linux/arm64 | ARM VPS/服务器 |
| windows/amd64 | 客户端核心 |
| darwin/amd64 | 客户端核心（可选） |
| darwin/arm64 | 客户端核心 |

服务端默认只发 Linux；Windows/macOS 服务端不作为 v1 交付物。`build-all` 可以构建全部，但 Release 只上传需要的。

### 3.6 Tauri sidecar

Tauri 2 的 `externalBin` 需要目标三元组后缀：

```text
desktop/src-tauri/binaries/netrelay-core-x86_64-unknown-linux-gnu
desktop/src-tauri/binaries/netrelay-core-x86_64-pc-windows-msvc.exe
desktop/src-tauri/binaries/netrelay-core-aarch64-apple-darwin
```

流程：

1. `rustc -vV` 读取 `host:` 得到目标三元组。
2. `scripts/build-go.sh core <goos> <goarch> ...` 构建到对应文件名。
3. `pnpm tauri build` 打包，Tauri 自动把 sidecar 放入安装包。
4. `.gitignore` 忽略 `desktop/src-tauri/binaries/` 与 `desktop/src-tauri/target/`。

`tauri.conf.json` 片段：

```json
{
  "bundle": {
    "externalBin": ["binaries/netrelay-core"],
    "targets": ["nsis", "msi", "appimage", "deb", "rpm", "dmg"],
    "identifier": "top.zhuyuqinlan.netrelay"
  }
}
```

Windows 建议 NSIS 作为默认（体积小、无需 WiX）；MSI 可选。Linux 发 AppImage + deb + rpm；macOS 发 dmg（未签名时标注）。

Linux 编译 Tauri 需要 WebKitGTK/GTK 开发库。Fedora：

```bash
sudo dnf install -y webkit2gtk4.1-devel gtk3-devel librsvg2-devel \
  libappindicator-gtk3-devel openssl-devel pkgconf-pkg-config \
  gcc gcc-c++ make patchelf
```

本地命令：

```bash
pnpm --dir desktop install
make build-sidecar        # 生成 desktop/src-tauri/binaries/netrelay-core-<triple>
make build-desktop        # 前端 + Tauri 安装包
make desktop-dev          # 开发模式（需先执行 pnpm --dir desktop install）
```

## 4. 产物命名

统一格式：

```text
netrelay-server-<version>-linux-<arch>.tar.gz
netrelay-server-<version>-linux-<arch>.deb
netrelay-server-<version>-linux-<arch>.rpm
netrelay-server-<version>-windows-<arch>.tar.gz
netrelay-client-cli-<version>-linux-<arch>.tar.gz
netrelay-client-cli-<version>-linux-<arch>.deb
netrelay-client-cli-<version>-linux-<arch>.rpm
netrelay-client-cli-<version>-windows-<arch>.tar.gz
netrelay-client-<version>-linux-<arch>.AppImage
netrelay-client-<version>-linux-<arch>.deb
netrelay-client-<version>-linux-<arch>.rpm
netrelay-client-<version>-windows-<arch>-setup.exe
netrelay-client-<version>-windows-<arch>-portable.zip
SHA256SUMS
```

归档内部统一顶层目录：

```text
netrelay-server/
  netrelay-server
  config.example.yaml
  README.md
  LICENSE
  netrelay-server.service
```

```text
netrelay-client-cli/
  netrelay-client-cli
  netrelay-client-cli.service
  config.example.yaml
  README.md
  LICENSE
```

deb/rpm 包内布局：

```text
/usr/sbin/netrelay-server                  # 服务端
/usr/bin/netrelay-client-cli             # 命令行客户端
/etc/netrelay/server.yaml                  # conffile，服务端默认配置
/etc/netrelay/client.yaml                  # conffile，客户端默认配置
/usr/lib/systemd/system/netrelay-server.service
/usr/lib/systemd/system/netrelay-client-cli.service
/usr/share/doc/netrelay-server/LICENSE     # 客户端为 netrelay-client-cli
```

Tauri 安装包不额外套 ZIP；直接上传安装器。

版本号不带 `v` 前缀（Tag 带 `v`，产物不带）。

## 5. 打包脚本

| 脚本 | 职责 |
|---|---|
| `scripts/build-go.sh` | 单组件单平台构建 |
| `scripts/build-all-go.sh` | Go 目标矩阵 |
| `scripts/package-server.sh` | 服务端 tar.gz（二进制、配置、unit、文档） |
| `scripts/package-core.sh` | 客户端核心 zip |
| `scripts/package-tauri.sh` | 收集 Tauri 安装包并重命名 |
| `scripts/verify-artifacts.sh` | 校验文件、架构、版本、归档内容、SHA256 |
| `scripts/release-go.sh` | 调 package + 生成 `SHA256SUMS` |
| `scripts/integration-test.sh` | 运行单元测试与 `go test -race ./tests/integration/` |
| `scripts/soak-test.sh` | 长时间稳定性测试（默认 10m，`NETRELAY_SOAK` 控制时长） |
| `scripts/single-port-check.sh` | 启动服务端二进制，用 `ss` 断言只有一个 TCP LISTEN |
| `scripts/ipc-smoke.sh` | 启动真实 server/core 进程，断言 `--ipc stdio` 的 stdout 只有 NDJSON |
| `scripts/lint.sh` | gofmt 检查、go vet、golangci-lint、前端 typecheck |
| `scripts/sidecar-name.sh` | 读取 Rust host triple，输出 sidecar 文件名 |

### 5.1 校验项

- 所有期望文件存在且非空。
- `--version` 输出包含期望版本。
- `file` 检查架构（linux amd64/arm64）。
- 服务端 `ldd` 确认静态（`not a dynamic executable`）。
- 归档内包含二进制、配置模板、README、LICENSE、unit。
- 归档内无 `.git`、`_test.go`、源码、密钥。
- Tauri 安装包大小 > 阈值（防止空包）。
- `SHA256SUMS` 覆盖所有产物，且可校验。
- 版本号在文件名与 `--version` 中一致。

## 6. CI（`.github/workflows/ci.yml`）

### 6.1 触发

```yaml
on:
  push:
    branches: [main]
  pull_request:
  workflow_call:   # 供 release.yml 复用
```

### 6.2 作业

| 作业 | Runner | 内容 |
|---|---|---|
| `go` | ubuntu-latest | `gofmt -l`、`go vet`、`golangci-lint`、`go test -race ./...`、`go build` |
| `go-matrix` | ubuntu-latest | 交叉编译 server/core：linux/amd64、linux/arm64、windows/amd64、darwin/arm64 |
| `integration` | ubuntu-latest | `go test -race -tags=integration ./tests/integration/...` |
| `frontend` | ubuntu-latest | pnpm install、`vue-tsc --noEmit`、`vite build` |
| `tauri-check` | ubuntu-22.04 | 安装 WebKitGTK 依赖、`cargo fmt --check`、`cargo clippy`、`cargo check`、`tauri build --no-bundle` |
| `tauri-windows-check` | windows-latest | `cargo check` + `tauri build --no-bundle`（可选，PR 上可跳过） |

### 6.3 缓存

```yaml
- uses: actions/setup-go@v5
  with:
    go-version: "1.26"
    cache: true
    cache-dependency-path: go.sum

- uses: pnpm/action-setup@v4
  with:
    version: 10

- uses: actions/setup-node@v4
  with:
    node-version: 22
    cache: pnpm
    cache-dependency-path: desktop/pnpm-lock.yaml

- uses: Swatinem/rust-cache@v2
  with:
    workspaces: desktop/src-tauri -> target
    key: ${{ runner.os }}-${{ hashFiles('desktop/src-tauri/Cargo.lock') }}
```

Linux 系统依赖：

```bash
sudo apt-get update
sudo apt-get install -y \
  libwebkit2gtk-4.1-dev libgtk-3-dev libayatana-appindicator3-dev \
  librsvg2-dev patchelf
```

Windows：Rust 默认 MSVC 工具链；Tauri 需要 WebView2（Windows 10/11 自带）。macOS：Xcode Command Line Tools。

### 6.4 并发与权限

```yaml
concurrency:
  group: ci-${{ github.ref }}
  cancel-in-progress: true

permissions:
  contents: read
```

Release 作业单独 `contents: write`。

## 7. Release（`.github/workflows/release.yml`）

### 7.1 触发与结构

```yaml
on:
  push:
    tags: ["v*"]
```

```text
ci (uses .github/workflows/ci.yml)
  → build-server (linux amd64/arm64)
  → build-core (linux/windows/darwin)
  → build-tauri-linux (ubuntu-22.04)
  → build-tauri-windows (windows-latest)
  → build-tauri-macos (macos-14, 可选/允许失败)
  → verify (下载全部产物，SHA256/架构/内容/版本)
  → release (生成 notes，创建/更新 Release，上传)
```

### 7.2 平台矩阵

| 作业 | Runner | 产物 |
|---|---|---|
| server | ubuntu-latest | `netrelay-server-<v>-linux-{amd64,arm64}.tar.gz` |
| core | ubuntu-latest | `netrelay-core-<v>-{linux,windows,darwin}-<arch>.zip` |
| tauri-linux | ubuntu-22.04 | AppImage、deb、rpm |
| tauri-windows | windows-latest | NSIS `.exe`、可选 MSI |
| tauri-macos | macos-14 | `.dmg`（未签名，`continue-on-error: true`） |

macOS 说明：

- 需求是“条件允许时”构建。v1 用 `macos-14` 生成 arm64 dmg，未签名/未公证；文档标注 Gatekeeper 需手动放行。
- 该作业 `continue-on-error: true`，不阻塞 Linux/Windows 发布；但必须在日志中明确“macOS 未签名/可选”。
- 若配置了 Apple 证书 secrets，则启用签名与公证；否则跳过。

### 7.3 Tauri 构建命令

```bash
# Linux
pnpm --dir desktop install --frozen-lockfile
rustup target add x86_64-unknown-linux-gnu aarch64-unknown-linux-gnu || true
./scripts/build-sidecar.sh
pnpm --dir desktop tauri build --bundles appimage,deb,rpm

# Windows
pnpm --dir desktop install --frozen-lockfile
./scripts/build-sidecar.sh
pnpm --dir desktop tauri build --bundles nsis
```

Linux arm64 的 Tauri 构建需要交叉工具链与 WebKitGTK arm64，成本高；v1 只发 linux amd64 桌面安装包，Go core 提供 linux arm64（供无 UI/服务器侧使用）。如果后续需要，使用 `cross`/Docker 或 arm64 runner。

### 7.4 版本与 Release Notes

- `version=${GITHUB_REF_NAME#v}`。
- notes 汇总上一个 Tag 以来的非 merge 提交。
- Tag 含 `-` → prerelease。
- 首次发布无上一个 Tag → 列全部提交。
- 已存在 Release → `gh release upload --clobber` 并更新 notes。
- 上传 `SHA256SUMS`。

### 7.5 签名与密钥

- 不在仓库写入任何密钥。
- 可选 secrets：
  - `TAURI_SIGNING_PRIVATE_KEY` / `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`（Tauri updater 签名）。
  - `WINDOWS_CERTIFICATE` / `WINDOWS_CERTIFICATE_PASSWORD`（Authenticode）。
  - `APPLE_CERTIFICATE` / `APPLE_CERTIFICATE_PASSWORD` / `APPLE_ID` / `APPLE_PASSWORD` / `APPLE_TEAM_ID`。
- 未配置时：
  - Windows 构建未签名安装包，文档提示 SmartScreen。
  - macOS 构建未签名 dmg，文档提示 Gatekeeper。
  - 不因缺少签名而让整个 Release 失败（签名作业条件化）。
- 日志中禁止 `echo` 密钥；使用 GitHub 的 secret masking。

## 8. 可复现性

- Go：`-trimpath -buildvcs=false`，固定 Go 版本，`go mod verify`。
- 前端：`pnpm install --frozen-lockfile`，提交 `pnpm-lock.yaml`。
- Rust：提交 `Cargo.lock`，`cargo build --locked`。
- 构建时间：CI 使用 Tag 提交时间或 `SOURCE_DATE_EPOCH`，避免每次构建时间不同；本地可用当前时间。
- 依赖缓存不得替代锁文件校验；缓存 miss 时必须能完整构建。
- 产物校验在 `verify` 作业独立执行，不复用构建作业的文件系统。
- deb/rpm 由 `scripts/sign-artifacts.sh` 签名并在发布前校验，详见 [发布签名](release-signing.md)。

## 9. 部署

### 9.1 服务端 systemd

```ini
[Unit]
Description=NetRelay Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=netrelay
Group=netrelay
ExecStart=/usr/sbin/netrelay-server
Restart=on-failure
RestartSec=3
LimitNOFILE=65536
RuntimeDirectory=netrelay
RuntimeDirectoryMode=0750
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
EnvironmentFile=-/etc/netrelay/server.env

[Install]
WantedBy=multi-user.target
```

- 端口 32920 不需要 `CAP_NET_BIND_SERVICE`。
- 不传 `-config`：服务启动时按 `~/.config/netrelay/server.yaml` > `/etc/netrelay/server.yaml` 查找，用户配置存在时覆盖包的默认配置。
- `/etc/netrelay/server.yaml` 由 deb/rpm 作为 conffile 安装，postinstall 调整为 0640 root:netrelay（升级不覆盖本地修改）。
- `/etc/netrelay/server.env` 放密码类环境变量，权限 0600；TLS 私钥权限 0600 且属主 `netrelay`。

### 9.2 防火墙

```bash
# 只开放 32920/tcp
ufw default deny incoming
ufw allow 32920/tcp
ufw enable
```

- 不开放 80/443（除非反向代理自身需要，但需求约束是只有 32920；若用反向代理，代理也监听 32920）。
- 不开放管理端口（Unix Socket）。

### 9.3 TLS

- 直连模式：`server.yaml` 指向证书/私钥；用 DNS-01 签发；SIGHUP 重载。
- 反向代理模式：代理终止 TLS；Go 只监听 127.0.0.1；`trusted_proxies` 配置代理 IP。
- 证书过期监控：服务端启动/每日检查 `NotAfter`，少于 14 天告警日志。
- 客户端默认校验系统根证书与域名；`insecure_skip_verify` 仅开发使用并打印警告。

### 9.4 反向代理示例（Nginx）

```nginx
server {
    listen 32920 ssl;
    server_name relay.example.com;

    ssl_certificate     /etc/letsencrypt/live/relay.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/relay.example.com/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;

    location /znet {
        proxy_pass http://127.0.0.1:32920;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        proxy_buffering off;
    }
}
```

要点：

- `proxy_read_timeout` 必须大于心跳周期；否则代理会主动断开。
- 关闭缓冲，避免 WebSocket 数据被聚合延迟。
- 只信任本机代理地址；Go 侧 `trusted_proxies: ["127.0.0.1/32"]`。

## 10. 本地开发命令

```bash
make help
make build
make test
make test-integration
make lint
make version

# 指定版本/平台
make build-server VERSION=1.2.3 GOOS=linux GOARCH=arm64
make build-all VERSION=1.2.3

# 本地发布包
make release VERSION=1.2.3
make verify VERSION=1.2.3

# 桌面端
pnpm --dir desktop install
make build-desktop
```

## 11. 验收清单

- [ ] `make help` 输出所有目标与说明。
- [ ] `make build` 生成 `dist/bin/netrelay-server-<os>-<arch>` 与 `netrelay-core-<os>-<arch>`。
- [ ] `--version` 包含注入的版本、提交、构建时间。
- [ ] `make test` 通过 `go test ./...`。
- [ ] `make test-integration` 通过多客户端场景。
- [ ] `make lint` 通过 gofmt/vet/golangci（安装时）。
- [ ] `make build-all` 可交叉编译目标矩阵。
- [ ] `make release` 生成归档与 `SHA256SUMS`。
- [ ] `make verify` 校验文件、架构、内容、版本。
- [ ] CI 在 Push/PR 上执行 Go、前端、Tauri 检查。
- [ ] Release 在 `v*` Tag 上生成 Linux/Windows 产物与 Tauri 安装包。
- [ ] 缓存命中时构建时间明显下降；缓存 miss 时仍可完整构建。
- [ ] 仓库中没有密钥；日志中没有 Token/proof。
