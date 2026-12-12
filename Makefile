SHELL := bash
.DEFAULT_GOAL := help

MODULE      := github.com/zhuyuqinlan/netrelay
SERVER      := netrelay-server
CLIENT      := netrelay-client
DIST        := dist
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT      ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_TIME  ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
GOOS        ?= $(shell go env GOOS)
GOARCH      ?= $(shell go env GOARCH)
EXE         := $(if $(filter windows,$(GOOS)),.exe,)
DESKTOP     := desktop
PNPM        ?= pnpm
WAILS       ?= $(shell command -v wails3 2>/dev/null || echo $(HOME)/go/bin/wails3)

.PHONY: help build build-server build-client build-all test test-integration lint clean version release verify check-single-port build-ui desktop-dev build-desktop package-desktop icons

help: ## 显示可用目标
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
	  | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-24s\033[0m %s\n", $$1, $$2}'

build: build-server ## 构建宿主平台服务端

build-server: ## 构建服务端
	./scripts/build-go.sh server $(GOOS) $(GOARCH) "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)" \
	  "$(DIST)/bin/$(SERVER)-$(GOOS)-$(GOARCH)$(EXE)"

build-client: ## 构建命令行客户端
	./scripts/build-go.sh client $(GOOS) $(GOARCH) "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)" \
	  "$(DIST)/bin/$(CLIENT)-$(GOOS)-$(GOARCH)$(EXE)"

build-all: ## 构建服务端与命令行客户端的全部目标平台
	./scripts/build-all-go.sh "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)"

test: ## Go 单元测试
	go test ./...

test-integration: ## 多客户端集成测试
	./scripts/integration-test.sh

lint: ## gofmt + go vet + golangci-lint（存在时）
	./scripts/lint.sh

clean: ## 删除构建产物
	rm -rf $(DIST) $(DESKTOP)/bin

version: ## 打印版本信息
	@printf 'version=%s\ncommit=%s\nbuild_time=%s\ngo=%s/%s\n' \
	  "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)" "$(GOOS)" "$(GOARCH)"

release: ## 生成本地服务端/命令行客户端发行包（tar.gz + deb/rpm）+ SHA256SUMS
	./scripts/release-go.sh "$(VERSION)" "$(COMMIT)" "$(BUILD_TIME)"

verify: ## 校验 dist/ 产物
	./scripts/verify-artifacts.sh "$(DIST)" "$(VERSION)"

check-single-port: build-server ## 断言服务端进程只有一个 TCP 监听
	./scripts/single-port-check.sh "$(DIST)/bin/$(SERVER)-$(GOOS)-$(GOARCH)$(EXE)"

build-ui: ## 构建 Vue 前端
	$(PNPM) --dir $(DESKTOP)/frontend install
	$(PNPM) --dir $(DESKTOP)/frontend build

desktop-dev: ## 开发模式启动桌面端（Wails dev）
	./scripts/desktop-dev.sh

build-desktop: ## 构建当前平台的桌面客户端二进制
	cd $(DESKTOP) && $(WAILS) task build VERSION="$(VERSION)"

icons: ## 从 SVG 重新生成各平台图标
	./scripts/gen-icons.sh

package-desktop: ## 生成当前平台的桌面安装包（Linux: AppImage/deb/rpm；macOS: 未签名 dmg）
	./scripts/package-desktop.sh "$$(uname -s | tr '[:upper:]' '[:lower:]' | sed 's/darwin/macos/')" "$(GOARCH)" "$(VERSION)"
