// 浏览器环境的 mock：模拟核心进程的数据、通知事件与 stderr 输出
import type {
  ClientStatus,
  ConfigInput,
  CoreConfig,
  CoreEvent,
  DeviceInfo,
  LogEntry,
  MappingAddParams,
  MappingInfo,
  PublishParams,
  ServiceInfo,
} from './types'

type Handler = (ev: CoreEvent) => void

// 简单的事件总线
class MockBus {
  private handlers = new Set<Handler>()
  subscribe(h: Handler): () => void {
    this.handlers.add(h)
    return () => {
      this.handlers.delete(h)
    }
  }
  emit(ev: CoreEvent): void {
    for (const h of this.handlers) h(ev)
  }
}
export const mockBus = new MockBus()

const SELF_ID = 'dev_q2g3octfbmytrpbli2q4cecyau'
const bootTime = Date.now()

let running = true
let online = true
let bytesIn = 1024 * 1024 * 3.2
let bytesOut = 1024 * 1024 * 1.1
let streamsTotal = 17
let reconnects = 0

const devices: DeviceInfo[] = [
  { device_id: SELF_ID, device_name: 'B-laptop', online: true, last_seen: new Date().toISOString(), published_services: 1, client_version: 'v0.3.0' },
  { device_id: 'dev_bgreabmrhp5yjsi2mfqe3f2giy', device_name: 'A-laptop', online: true, last_seen: new Date().toISOString(), published_services: 1, client_version: 'v0.3.0' },
  { device_id: 'dev_3f5kq7m2n4p6r5s2t4v6w7x2y4', device_name: 'C-phone', online: false, last_seen: new Date(Date.now() - 3600e3).toISOString(), published_services: 0, client_version: 'v0.2.4' },
]

const services: ServiceInfo[] = [
  {
    service_id: 'svc_a_web',
    device_id: 'dev_bgreabmrhp5yjsi2mfqe3f2giy',
    device_name: 'A-laptop',
    name: 'web',
    protocol: 'tcp',
    description: 'A 的本地 Web 服务',
    access: 'public',
    online: true,
    updated_at: new Date(Date.now() - 7200e3).toISOString(),
  },
  {
    service_id: 'svc_a_api',
    device_id: 'dev_bgreabmrhp5yjsi2mfqe3f2giy',
    device_name: 'A-laptop',
    name: 'api',
    protocol: 'tcp',
    description: 'A 的内部 API（仅白名单设备）',
    access: 'allowlist',
    online: true,
    updated_at: new Date(Date.now() - 3600e3).toISOString(),
  },
]

const config: CoreConfig = {
  configured: true,
  device: { id: SELF_ID, name: 'B-laptop', token: '***' },
  server: {
    url: 'wss://relay.example.com:32920/znet',
    connect_timeout: '10s',
    tls: { ca_file: '', server_name: '', insecure_skip_verify: false },
    heartbeat_interval: '20s',
    reconnect: { min_delay: '1s', max_delay: '60s', jitter: 0.2 },
  },
  ipc: { mode: 'stdio' },
  publish: [
    { name: 'echo', target: '127.0.0.1:9090', access: 'allowlist', allowed_devices: ['dev_bgreabmrhp5yjsi2mfqe3f2giy'], description: 'B 的本地 echo 服务' },
  ],
  mappings: [
    { id: 'map-home-web', listen: '127.0.0.1:18080', device: 'dev_bgreabmrhp5yjsi2mfqe3f2giy', service: 'web', enabled: true, addr: '127.0.0.1:18080' },
  ],
  log: { level: 'info', format: 'text' },
  config_path: '/home/user/.config/netrelay/config.yaml',
}

const logs: LogEntry[] = []

function pushLog(level: string, message: string): LogEntry {
  const entry: LogEntry = { time: new Date().toISOString(), level, message }
  logs.push(entry)
  if (logs.length > 2000) logs.splice(0, logs.length - 2000)
  return entry
}

function status(): ClientStatus {
  return {
    device_id: SELF_ID,
    device_name: config.device?.name ?? '',
    server_url: config.server?.url ?? '',
    online,
    session_id: online ? 'sess_mock_01' : undefined,
    connected_at: online ? new Date(bootTime).toISOString() : undefined,
    uptime_ms: Date.now() - bootTime,
    services: services.length,
    published: config.publish?.length ?? 0,
    mappings: config.mappings?.length ?? 0,
    bytes_in: Math.round(bytesIn),
    bytes_out: Math.round(bytesOut),
    streams_open: online ? 2 : 0,
    streams_total: streamsTotal,
    reconnects,
  }
}

function slogLine(level: string, msg: string, attrs: string): string {
  return `time=${new Date().toISOString()} level=${level} msg="${msg}" ${attrs}`
}

function notify(method: string, params: unknown): void {
  if (!running) return
  mockBus.emit({ type: 'notification', method, params })
}

// 预填一些历史日志
for (let i = 0; i < 12; i++) {
  const t = new Date(Date.now() - (12 - i) * 60000)
  const e: LogEntry = { time: t.toISOString(), level: i % 5 === 4 ? 'warn' : 'info', message: i === 0 ? '核心启动完成' : i % 5 === 4 ? '心跳延迟略高' : '会话保持正常' }
  logs.push(e)
}

// 定时模拟统计推送与日志
setInterval(() => {
  if (!running) return
  if (online) {
    bytesIn += 1024 * (20 + Math.random() * 200)
    bytesOut += 1024 * (10 + Math.random() * 80)
    if (Math.random() < 0.5) mockBus.emit({ type: 'stderr', line: slogLine('DEBUG', '心跳正常', 'stream_count=2') })
  }
  notify('event.stats', status())
  if (Math.random() < 0.08) mockBus.emit({ type: 'stderr', line: slogLine('WARN', '流控窗口接近上限', 'stream=3') })
  if (Math.random() < 0.06) {
    streamsTotal += 1
    mockBus.emit({ type: 'stderr', line: slogLine('INFO', '新流入连接', 'device=A-laptop service=echo addr=10.0.0.7:51234') })
  }
}, 1500)

// 偶尔切换在线状态，便于观察离线 UI
setInterval(() => {
  if (!running) return
  if (Math.random() < 0.04) {
    online = !online
    if (!online) reconnects += 1
    notify('event.state', status())
  }
  if (Math.random() < 0.1) notify('event.devices', { devices })
}, 5000)

// ---------- 对外接口 ----------

class MockError extends Error {}

export async function mockRequest<T = unknown>(method: string, params?: unknown): Promise<T> {
  // 模拟 IPC 往返延迟
  await new Promise((r) => setTimeout(r, 60))
  if (!running) throw new MockError('核心进程未运行')

  switch (method) {
    case 'status':
      return status() as T
    case 'devices.list':
      return { devices } as T
    case 'services.list':
      return { services } as T
    case 'mappings.list':
      return { mappings: config.mappings ?? [] } as T
    case 'logs.query': {
      const p = (params ?? {}) as { level?: string; limit?: number }
      const level = p.level?.toLowerCase()
      const filtered = level ? logs.filter((l) => l.level.toLowerCase() === level) : logs
      const limit = p.limit ?? 200
      return { logs: filtered.slice(-limit) } as T
    }
    case 'config.get':
      return structuredClone(config) as T
    case 'config.state':
      return { configured: true, path: config.config_path ?? '' } as T
    case 'config.save': {
      const p = params as ConfigInput
      config.device = { id: p.device_id, name: p.device_name, token: p.device_token || '***' }
      config.server = { ...config.server, url: p.server_url }
      config.log = { ...config.log, level: p.log_level ?? config.log?.level }
      notify('event.state', status())
      return { ok: true, state: { configured: true, path: config.config_path ?? '' } } as T
    }
    case 'device.generate':
      return {
        device_id: 'dev_' + Math.random().toString(36).slice(2, 26),
        token: Math.random().toString(36).slice(2) + Math.random().toString(36).slice(2),
      } as T
    case 'services.publish': {
      const pub = params as PublishParams
      const list = config.publish ?? []
      const idx = list.findIndex((x) => x.name === pub.name)
      const entry = { ...pub, allowed_devices: pub.access === 'allowlist' ? pub.allowed_devices ?? [] : undefined }
      if (idx >= 0) list[idx] = entry
      else list.push(entry)
      config.publish = list
      notify('event.services', { services })
      return { ok: true } as T
    }
    case 'services.unpublish': {
      const { name } = params as { name: string }
      config.publish = (config.publish ?? []).filter((x) => x.name !== name)
      notify('event.services', { services })
      return { ok: true } as T
    }
    case 'mappings.add': {
      const m = params as MappingAddParams
      const list = config.mappings ?? []
      if (list.some((x) => x.id === m.id)) throw new MockError(`映射 ID 已存在: ${m.id}`)
      if (list.some((x) => x.listen === m.listen)) throw new MockError(`监听地址已被占用: ${m.listen}`)
      const mapping: MappingInfo = { ...m, enabled: m.enabled ?? true, addr: online ? m.listen : undefined }
      list.push(mapping)
      config.mappings = list
      notify('event.mappings', { mappings: list })
      return { ok: true, mapping } as T
    }
    case 'mappings.update': {
      const { id, enabled } = params as { id: string; enabled: boolean }
      const list = config.mappings ?? []
      const mapping = list.find((x) => x.id === id)
      if (!mapping) throw new MockError(`映射不存在: ${id}`)
      mapping.enabled = enabled
      mapping.addr = enabled && online ? mapping.listen : undefined
      notify('event.mappings', { mappings: list })
      return { ok: true, mapping } as T
    }
    case 'mappings.remove': {
      const { id } = params as { id: string }
      config.mappings = (config.mappings ?? []).filter((x) => x.id !== id)
      notify('event.mappings', { mappings: config.mappings })
      return { ok: true, mappings: config.mappings } as T
    }
    case 'core.shutdown':
      running = false
      mockBus.emit({ type: 'eof' })
      mockBus.emit({ type: 'exited', code: 0 })
      return null as T
    default:
      throw new MockError(`未知方法: ${method}`)
  }
}

export async function mockRestart(): Promise<void> {
  running = true
  online = false
  pushLog('info', '核心启动完成')
  setTimeout(() => {
    online = true
    notify('event.state', status())
  }, 800)
}

export async function mockRunning(): Promise<boolean> {
  return running
}
