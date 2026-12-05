// 全局共享状态：集中处理与核心的通信、事件分发与错误提示
import { reactive, readonly } from 'vue'
import { coreRequest, coreRestart, coreRunning, subscribeCoreEvents, errorMessage } from './api'
import type {
  ClientStatus,
  ConfigInput,
  ConfigState,
  CoreConfig,
  CoreEvent,
  DeviceCredentials,
  DeviceInfo,
  LogEntry,
  MappingInfo,
  ServiceInfo,
} from './types'

export type CoreState = 'starting' | 'running' | 'stopped'

export interface Store {
  core: CoreState
  /** 首次数据加载是否完成 */
  ready: boolean
  /** 是否已经具备可用客户端配置 */
  configured: boolean
  configPath: string
  coreError: string | null
  status: ClientStatus | null
  devices: DeviceInfo[]
  services: ServiceInfo[]
  mappings: MappingInfo[]
  config: CoreConfig | null
  logs: LogEntry[]
  /** 最近若干次统计，用于 sparkline */
  history: { bytes_in: number; bytes_out: number }[]
  loading: boolean
  error: string | null
}

const MAX_LOGS = 2000
const MAX_HISTORY = 60

const state = reactive<Store>({
  core: 'starting',
  ready: false,
  configured: false,
  configPath: '',
  coreError: null,
  status: null,
  devices: [],
  services: [],
  mappings: [],
  config: null,
  logs: [],
  history: [],
  loading: false,
  error: null,
})

let clearErrorTimer: number | undefined

export function setError(err: unknown): void {
  state.error = errorMessage(err)
  window.clearTimeout(clearErrorTimer)
  clearErrorTimer = window.setTimeout(() => {
    state.error = null
  }, 6000)
}

export function dismissError(): void {
  state.error = null
}

export function addLog(entry: LogEntry): void {
  state.logs.push(entry)
  if (state.logs.length > MAX_LOGS) state.logs.splice(0, state.logs.length - MAX_LOGS)
}

/** 尽量解析 slog text 格式的 stderr 行，失败则按原文记录 */
export function parseStderr(line: string): LogEntry {
  // 形如 time=2025-... level=INFO msg="xxx" k=v
  const m = /^time=(\S+)\s+level=(\w+)\s+msg="((?:[^"\\]|\\.)*)"/.exec(line)
  if (m) {
    const time = m[1] ?? ''
    const level = m[2] ?? 'info'
    const msg = m[3] ?? line
    const attrs: Record<string, unknown> = {}
    const rest = line.slice(m[0].length).trim()
    for (const kv of rest.split(/\s+/)) {
      const i = kv.indexOf('=')
      if (i > 0) attrs[kv.slice(0, i)] = kv.slice(i + 1).replace(/^"|"$/g, '')
    }
    return { time: new Date(time).toISOString(), level: level.toLowerCase(), message: msg.replace(/\\"/g, '"'), attrs }
  }
  // 形如 2025/01/02 15:04:05 INFO xxx 或 2025-01-02T15:04:05Z INF xxx
  const m2 = /^(\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?Z?)\s+(\w+)\s+(.*)$/.exec(line)
  if (m2) {
    const time = m2[1] ?? ''
    const level = m2[2] ?? 'info'
    const msg = m2[3] ?? line
    const lv = level.toLowerCase().startsWith('i') ? 'info' : level.toLowerCase().startsWith('w') ? 'warn' : level.toLowerCase().startsWith('e') ? 'error' : level.toLowerCase()
    return { time: new Date(time.replace('/', '-')).toISOString(), level: lv, message: msg, attrs: { raw: line } }
  }
  return { time: new Date().toISOString(), level: 'stderr', message: line, attrs: { raw: line } }
}

function applyStatus(s: ClientStatus): void {
  state.status = s
  state.history.push({ bytes_in: s.bytes_in, bytes_out: s.bytes_out })
  if (state.history.length > MAX_HISTORY) state.history.shift()
}

async function handleNotification(method: string, params: unknown): Promise<void> {
  try {
    switch (method) {
      case 'event.state':
      case 'event.stats':
        if (params && typeof params === 'object') applyStatus(params as ClientStatus)
        break
      case 'event.devices': {
        const r = await coreRequest<{ devices: DeviceInfo[] }>('devices.list')
        state.devices = r.devices ?? []
        break
      }
      case 'event.services': {
        const r = await coreRequest<{ services: ServiceInfo[] }>('services.list')
        state.services = r.services ?? []
        break
      }
      case 'event.mappings': {
        const r = await coreRequest<{ mappings: MappingInfo[] }>('mappings.list')
        state.mappings = r.mappings ?? []
        break
      }
      default:
        break
    }
  } catch (err) {
    setError(err)
  }
}

async function onCoreEvent(ev: CoreEvent): Promise<void> {
  switch (ev.type) {
    case 'notification':
      await handleNotification(ev.method, ev.params)
      break
    case 'error':
      setError(ev.message)
      addLog({ time: new Date().toISOString(), level: 'error', message: ev.message })
      break
    case 'stderr':
      addLog(parseStderr(ev.line))
      break
    case 'invalid':
      addLog({ time: new Date().toISOString(), level: 'warn', message: `无法解析的核心输出: ${ev.line}` })
      break
    case 'eof':
      break
    case 'exited':
      state.core = 'stopped'
      if (state.status) state.status = { ...state.status, online: false }
      addLog({ time: new Date().toISOString(), level: 'error', message: `核心进程已退出${ev.code !== null ? `，退出码 ${ev.code}` : ''}` })
      break
  }
}

/** 拉取全部基础数据 */
export async function refreshAll(): Promise<void> {
  state.loading = true
  try {
    const [status, devices, services, mappings, config] = await Promise.all([
      coreRequest<ClientStatus>('status'),
      coreRequest<{ devices: DeviceInfo[] }>('devices.list'),
      coreRequest<{ services: ServiceInfo[] }>('services.list'),
      coreRequest<{ mappings: MappingInfo[] }>('mappings.list'),
      coreRequest<CoreConfig>('config.get'),
    ])
    applyStatus(status)
    state.devices = devices.devices ?? []
    state.services = services.services ?? []
    state.mappings = mappings.mappings ?? []
    state.config = config
    state.configPath = config.config_path ?? state.configPath
    if (config.configured !== undefined) state.configured = config.configured
    if (config.error) state.coreError = config.error
  } catch (err) {
    setError(err)
  } finally {
    state.loading = false
  }
}

export async function loadLogs(limit = 200): Promise<void> {
  try {
    const r = await coreRequest<{ logs: LogEntry[] }>('logs.query', { limit })
    // 以时间合并，避免重复
    const existing = new Set(state.logs.map((l) => `${l.time}|${l.message}`))
    const merged = [...r.logs.filter((l) => !existing.has(`${l.time}|${l.message}`)), ...state.logs]
    merged.sort((a, b) => a.time.localeCompare(b.time))
    state.logs = merged.slice(-MAX_LOGS)
  } catch (err) {
    setError(err)
  }
}

export async function restartCore(): Promise<void> {
  state.core = 'starting'
  try {
    await coreRestart()
    state.core = 'running'
    await refreshAll()
  } catch (err) {
    state.core = 'stopped'
    setError(err)
  }
}

export async function shutdownCore(): Promise<void> {
  try {
    await coreRequest('core.shutdown')
    state.core = 'stopped'
    if (state.status) state.status = { ...state.status, online: false }
  } catch (err) {
    setError(err)
  }
}

/** 保存首次配置或设置页修改，并重建核心连接 */
export async function saveConfig(input: ConfigInput): Promise<void> {
  await coreRequest('config.save', input)
  const cs = await coreRequest<ConfigState>('config.state')
  state.configured = cs.configured
  state.configPath = cs.path
  state.coreError = cs.error ?? null
  state.core = 'running'
  await Promise.all([refreshAll(), loadLogs()])
}

/** 生成新的设备 ID；连接凭证由服务端配置决定 */
export async function generateDevice(): Promise<DeviceCredentials> {
  return await coreRequest<DeviceCredentials>('device.generate')
}

/** 应用启动：订阅事件、检测核心状态、加载数据 */
export async function bootstrap(): Promise<void> {
  try {
    await subscribeCoreEvents((ev) => {
      void onCoreEvent(ev)
    })
  } catch (err) {
    setError(err)
  }
  try {
    state.core = (await coreRunning()) ? 'running' : 'stopped'
  } catch (err) {
    setError(err)
    state.core = 'stopped'
  }
  try {
    const cs = await coreRequest<ConfigState>('config.state')
    state.configured = cs.configured
    state.configPath = cs.path
    state.coreError = cs.error ?? null
  } catch (err) {
    setError(err)
  }
  if (state.core === 'running') await Promise.all([refreshAll(), loadLogs()])
  state.ready = true
}

export const store = readonly(state) as Store

/** 供页面在操作成功后局部刷新 */
export function applyConfig(cfg: CoreConfig): void {
  state.config = cfg
}
export function applyServices(services: ServiceInfo[]): void {
  state.services = services
}
export function applyMappings(mappings: MappingInfo[]): void {
  state.mappings = mappings
}
export function clearLogStore(): void {
  state.logs = []
}
/** 操作成功后重新拉取配置与服务/映射列表 */
export async function refreshConfigAndLists(): Promise<void> {
  const [cfg, svc, maps] = await Promise.all([
    coreRequest<CoreConfig>('config.get'),
    coreRequest<{ services: ServiceInfo[] }>('services.list'),
    coreRequest<{ mappings: MappingInfo[] }>('mappings.list'),
  ])
  applyConfig(cfg)
  applyServices(svc.services ?? [])
  applyMappings(maps.mappings ?? [])
}
