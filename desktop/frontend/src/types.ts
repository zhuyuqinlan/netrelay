// 与 Go 核心交互的数据类型（字段名即 Go 侧 JSON 名）

export interface ClientStatus {
  device_id: string
  device_name: string
  server_url: string
  online: boolean
  session_id?: string
  connected_at?: string
  uptime_ms: number
  services: number
  published: number
  mappings: number
  bytes_in: number
  bytes_out: number
  streams_open: number
  streams_total: number
  reconnects: number
}

export interface DeviceInfo {
  device_id: string
  device_name: string
  online: boolean
  last_seen: string
  published_services: number
  client_version?: string
}

export type ServiceAccess = 'public' | 'allowlist' | 'private'

export interface ServiceInfo {
  service_id: string
  device_id: string
  device_name: string
  name: string
  protocol: string
  description?: string
  access: ServiceAccess | string
  online: boolean
  updated_at: string
}

export interface MappingInfo {
  id: string
  listen: string
  device: string
  service: string
  enabled: boolean
  addr?: string
}

export type LogLevel = 'debug' | 'info' | 'warn' | 'error' | string

export interface LogEntry {
  time: string
  level: LogLevel
  message: string
  attrs?: Record<string, unknown>
}

/** 配置文件（config.get 返回），字段均为可选以兼容不同配置 */
export interface CoreConfig {
  configured?: boolean
  error?: string
  device?: { id?: string; name?: string; token?: string }
  server?: {
    url?: string
    connect_timeout?: string
    tls?: { ca_file?: string; server_name?: string; insecure_skip_verify?: boolean }
    heartbeat_interval?: string
    reconnect?: { min_delay?: string; max_delay?: string; jitter?: number }
  }
  ipc?: { mode?: string }
  publish?: PublishEntry[]
  mappings?: MappingInfo[]
  log?: { level?: string; format?: string }
  config_path?: string
  [key: string]: unknown
}

/** 配置是否可用的状态快照 */
export interface ConfigState {
  configured: boolean
  path: string
  error?: string
}

/** 首次配置/设置页保存所需的输入 */
export interface ConfigInput {
  server_url: string
  device_id: string
  device_name: string
  device_token: string
  log_level?: string
  log_format?: string
}

/** 新生成的设备凭据 */
export interface DeviceCredentials {
  device_id: string
  token: string
}

export interface PublishEntry {
  name: string
  target: string
  access: ServiceAccess | string
  allowed_devices?: string[]
  description?: string
}

export type Access = 'public' | 'allowlist' | 'private'

export interface PublishParams {
  name: string
  target: string
  access: Access
  allowed_devices?: string[]
  description?: string
}

export interface MappingAddParams {
  id: string
  listen: string
  device: string
  service: string
  enabled?: boolean
}

/** 客户端事件（Wails 事件或浏览器 mock 的 payload） */
export type CoreEvent =
  | { type: 'notification'; method: string; params: unknown }
  | { type: 'error'; message: string }
  | { type: 'stderr'; line: string }
  | { type: 'eof' }
  | { type: 'exited'; code: number | null }
  | { type: 'invalid'; line: string }

export interface LogsResult {
  logs: LogEntry[]
}
export interface DevicesResult {
  devices: DeviceInfo[]
}
export interface ServicesResult {
  services: ServiceInfo[]
}
export interface MappingsResult {
  mappings: MappingInfo[]
}
export interface MappingResult {
  ok: true
  mapping: MappingInfo
}
export interface OkResult {
  ok: true
}
