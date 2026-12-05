import { invoke, isTauri } from '@tauri-apps/api/core'
import { listen, type UnlistenFn } from '@tauri-apps/api/event'
import type { CoreEvent } from './types'

// ---------- 环境检测 ----------

// Tauri 环境下走真实 invoke/listen，否则回退到浏览器 mock

let coreUnlisten: UnlistenFn | null = null

/** 订阅核心事件；非 Tauri 环境下由 mock 事件总线代替 */
export async function subscribeCoreEvents(handler: (ev: CoreEvent) => void): Promise<() => void> {
  if (isTauri()) {
    if (coreUnlisten) {
      coreUnlisten()
      coreUnlisten = null
    }
    const un = await listen<CoreEvent>('core://event', (e) => handler(e.payload))
    coreUnlisten = un
    return () => {
      un()
      coreUnlisten = null
    }
  }
  const { mockBus } = await import('./mock')
  return mockBus.subscribe(handler)
}

/** 重启核心进程 */
export async function coreRestart(): Promise<void> {
  if (isTauri()) await invoke('core_restart')
  else await (await import('./mock')).mockRestart()
}

/** 核心进程是否在运行 */
export async function coreRunning(): Promise<boolean> {
  if (isTauri()) return await invoke<boolean>('core_running')
  return await (await import('./mock')).mockRunning()
}

/** 通用 JSON-RPC 请求 */
export async function coreRequest<T = unknown>(method: string, params?: unknown): Promise<T> {
  if (isTauri()) return await invoke<T>('core_request', { method, params })
  return await (await import('./mock')).mockRequest<T>(method, params)
}

/** 关闭核心 */
export async function coreShutdown(): Promise<void> {
  await coreRequest('core.shutdown')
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
