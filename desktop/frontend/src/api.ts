import { Call, Events } from '@wailsio/runtime'
import type { CoreEvent } from './types'

// ---------- 运行环境检测 ----------

// 单进程 Wails 应用通过绑定直接调用 Go Service；纯浏览器开发回退到 mock。
// 注意：Go 的 main 包在编译为可执行文件后 PkgPath 是 "main"（不是模块路径），
// 因此 Wails 注册的完全限定名固定为 main.Service.*。
const SERVICE = 'main.Service'

// mock 仅用于纯浏览器开发预览；生产构建中该分支会被静态剔除，
// 既不会展示假数据，也不会把演示设备打进安装包。
async function loadMock() {
  if (!import.meta.env.DEV) {
    throw new Error('桌面运行时不可用，请通过 NetRelay 桌面应用启动')
  }
  return await import('./mock')
}

let wailsMode: boolean | undefined
let detecting: Promise<boolean> | null = null

async function detectWails(): Promise<boolean> {
  if (wailsMode !== undefined) return wailsMode
  if (!detecting) {
    detecting = (async () => {
      try {
        await Call.ByName(`${SERVICE}.Running`)
        wailsMode = true
      } catch {
        wailsMode = false
      }
      return wailsMode
    })()
  }
  return detecting
}

/** 订阅客户端事件；浏览器开发环境由 mock 事件总线代替 */
export async function subscribeCoreEvents(handler: (ev: CoreEvent) => void): Promise<() => void> {
  if (await detectWails()) {
    const names = ['event.state', 'event.stats', 'event.devices', 'event.services', 'event.mappings']
    const offs = names.map((name) =>
      Events.On(name, (ev) => {
        handler({ type: 'notification', method: name, params: ev.data })
      }),
    )
    offs.push(
      Events.On('event.error', (ev) => {
        handler({ type: 'error', message: String(ev.data) })
      }),
    )
    return () => {
      for (const off of offs) off()
    }
  }
  const { mockBus } = await loadMock()
  return mockBus.subscribe(handler)
}

/** 重启客户端连接（重新读取配置并重建核心） */
export async function coreRestart(): Promise<void> {
  if (await detectWails()) {
    await Call.ByName(`${SERVICE}.Restart`)
    return
  }
  const mock = await loadMock()
  await mock.mockRestart()
}

/** 客户端是否在运行；单进程模式下恒为 true */
export async function coreRunning(): Promise<boolean> {
  if (await detectWails()) {
    return (await Call.ByName(`${SERVICE}.Running`)) as boolean
  }
  const mock = await loadMock()
  return await mock.mockRunning()
}

/** 通用请求入口，方法名与旧 IPC 协议保持一致 */
export async function coreRequest<T = unknown>(method: string, params?: unknown): Promise<T> {
  if (await detectWails()) {
    return (await Call.ByName(`${SERVICE}.Request`, method, params ?? {})) as T
  }
  const mock = await loadMock()
  return await mock.mockRequest<T>(method, params)
}

/** 停止客户端核心（保留应用进程） */
export async function coreShutdown(): Promise<void> {
  await coreRequest('core.shutdown')
}

/** 退出应用 */
export async function quitApp(): Promise<void> {
  await coreRequest('app.quit')
}

/** 把未知错误转成可读文案 */
export function errorMessage(err: unknown): string {
  if (err instanceof Error) return err.message
  if (typeof err === 'string') return err
  try {
    return JSON.stringify(err)
  } catch {
    return String(err)
  }
}
