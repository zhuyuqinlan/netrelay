# NetRelay 桌面端前端

Vue 3 + Vite + TypeScript，界面由 Wails v3 桌面应用（`desktop/`）内嵌加载。
Go 侧直接 import `internal/clientcore`，前端通过 Wails 绑定调用 `main.Service.Request`
（封装在 `src/api.ts`），没有 sidecar、没有 IPC、没有 Rust。

## 结构

```text
src/
  api.ts           Wails 绑定封装；纯浏览器环境回退到 mock
  store.ts         全局响应式状态与业务动作
  types.ts         与 Go 侧 JSON 字段一一对应
  format.ts        字节/时长/时间格式化
  mock.ts          浏览器开发用的假数据与事件总线（生产构建中静态剔除）
  pages/           仪表盘、设备、服务、映射、日志、设置、首次配置
  components/      ConfigForm、Sparkline
  styles.css       Element Plus 变量覆写与应用布局
```

- 窗口默认 460×720（最小 380×520），关闭按钮只隐藏窗口，核心继续运行。
- 界面使用 Element Plus（全量注册 + 中文 locale），底部标签导航适配窄窗。
- 事件：`event.state` / `event.services` / `event.devices` / `event.mappings` 由 Go 侧推送。

## 开发

```bash
pnpm install
pnpm dev          # 纯浏览器预览，自动使用 src/mock.ts
```

在完整桌面应用中运行时用根目录的 `make desktop-dev`（wails3 dev，前端热更新）。

## 构建

```bash
pnpm build        # vue-tsc --noEmit && vite build，产物在 dist/
```

`make build-desktop` / `make package-desktop` 会在 Wails 构建流程中自动执行前端构建。
