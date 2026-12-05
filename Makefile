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

.PHONY: help build build-server build-client build-all test test-integration test-soak lint clean version release verify check-single-port check-ipc test-bridge build-ui build-sidecar desktop-dev build-desktop

help: ## 显示可用目标
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
	  | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-24s\033[0m %s\n", $$1, $$2}'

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

test-soak: ## 长时间稳定性测试（默认 10m，可 SOAK=... 覆盖）
	./scripts/soak-test.sh "$(SOAK)"

lint: ## gofmt + go vet + golangci-lint（存在时）
	./scripts/lint.sh

clean: ## 删除构建产物
	rm -rf $(DIST)

version: ## 打印版本信息
	@printf 'version=%s\ncommit=%s\nbuild_time=%s\ngo=%s/%s\n' \
	  "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)" "$(GOOS)" "$(GOARCH)"

release: ## 生成本地 Go 发行包 + SHA256SUMS
	./scripts/release-go.sh "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)"

verify: ## 校验 dist/bin 产物
	./scripts/verify-artifacts.sh "$(DIST)" "$(VERSION)"

check-single-port: build-server ## 断言服务端进程只有一个 TCP 监听
	./scripts/single-port-check.sh "$(DIST)/bin/$(SERVER)-$(GOOS)-$(GOARCH)$(EXE)"

check-ipc: ## 验证 --ipc stdio 的 stdout 只输出 NDJSON JSON-RPC
	./scripts/ipc-smoke.sh

test-bridge: ## 测试 Rust sidecar 桥
	cd desktop/bridge && cargo test

build-ui: ## 构建 Vue 前端
	cd desktop && pnpm build

build-sidecar: ## 为桌面端编译 sidecar 核心二进制
	./scripts/build-sidecar.sh

desktop-dev: ## 开发模式启动桌面端（Tauri dev）
	./scripts/desktop-dev.sh

build-desktop: build-sidecar build-ui ## 打包桌面端安装包
	cd desktop && pnpm tauri build --config '{"bundle":{"externalBin":["binaries/netrelay-core"]}}'
