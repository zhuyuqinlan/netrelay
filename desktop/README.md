# NetRelay 桌面端

Vue 3 + Vite 前端，Tauri 2 外壳，Go 核心作为 sidecar 以 `--ipc stdio` 运行。

## 结构

```text
src/                 Vue 界面（页面、组件、mock、API 封装）
src-tauri/           Tauri 外壳：启动核心、命令转发、事件桥接、系统托盘
bridge/              纯 Rust stdio 桥（crate netrelay-bridge，可独立测试）
```

窗口默认 420×640（最小 360×480），适配小窗口工具形态。关闭按钮只隐藏窗口，核心继续运行；托盘左键显示窗口，托盘菜单提供显示主窗口、重启核心、退出。

## 数据流

```text
Vue  ──invoke core_request(method, params)──▶  Tauri 命令
                                                 │
                                                 ▼
                                        netrelay-bridge
                                          │ stdin  NDJSON JSON-RPC
                                          ▼
                                  netrelay-core --ipc stdio
                                          │ stdout
                                          ▼
                         Tauri 事件 core://event ──▶ Vue 界面
```

- `core_request`：通用 JSON-RPC 调用，按 `id` 关联响应。
- `core_restart` / `core_running` / `core_shutdown`：核心生命周期。
- 事件载荷：`notification`、`stderr`、`eof`、`exited`、`invalid`。
- 配置路径：`NETRELAY_CONFIG` > `--config <path>` > 可执行文件/当前目录的 `client.yaml`。
- 核心路径：`NETRELAY_CORE_BIN` > 开发模式 `src-tauri/binaries/netrelay-core-<triple>` > 应用同目录 > `PATH`。

## 开发

```bash
pnpm install
../../scripts/build-sidecar.sh   # 或 make build-sidecar
pnpm tauri dev
```

无 Tauri 环境时 `pnpm dev` 会使用前端内置 mock，便于纯浏览器开发界面。

## 构建

```bash
pnpm build
../../scripts/build-sidecar.sh
pnpm tauri build
```

sidecar 通过 `--config '{"bundle":{"externalBin":["binaries/netrelay-core"]}}'` 传入（见根目录 `make build-desktop`），因此未构建 sidecar 时普通 `cargo check` 不受影响。
