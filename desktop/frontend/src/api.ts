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

// 服务端控制面错误码 → 中文说明
const SERVER_ERROR_TEXT: Record<string, string> = {
  UNAUTHORIZED: '认证失败，请检查服务端密码是否正确',
  FORBIDDEN: '没有权限执行该操作',
  NOT_FOUND: '目标服务不存在或已下线',
  CONFLICT: '操作冲突，请刷新后重试',
  OFFLINE: '目标设备当前离线',
  LIMIT_EXCEEDED: '已达到数量上限',
  TIMEOUT: '操作超时，请稍后重试',
  BAD_REQUEST: '请求参数不正确',
  UNSUPPORTED_VERSION: '客户端与服务端版本不兼容，请升级后重试',
  RATE_LIMITED: '操作过于频繁，请稍后重试',
  INTERNAL: '服务端内部错误，请稍后重试',
  PROTOCOL_ERROR: '协议错误，请确认客户端与服务端版本一致',
}

// 服务端返回的英文细节 → 中文说明
const SERVER_DETAIL_TEXT: Record<string, string> = {
  'target must be host:port': '本地目标地址格式应为 主机:端口，例如 127.0.0.1:8080',
  'invalid target port': '本地目标端口无效，请填写 1-65535',
  'invalid service name': '服务名称不合法',
  'description is too long': '服务描述过长',
  'target is too long': '本地目标地址过长',
  'too many services': '发布的服务数量已达上限',
  'service not found': '目标服务不存在',
  'not service owner': '只能操作自己发布的服务',
  'authentication failed': '认证失败，请检查服务端密码是否正确',
  'device_name is required': '设备名称不能为空',
}

function translateServerError(code: string, detail: string): string {
  const msg = detail.trim()
  if (msg && SERVER_DETAIL_TEXT[msg]) return SERVER_DETAIL_TEXT[msg]
  const base = SERVER_ERROR_TEXT[code] ?? '服务端返回了错误'
  return msg ? `${base}（${msg}）` : base
}

function translateListenError(id: string, detail: string): string {
  const m = /listen tcp ([^\s]+): bind: (.+)/.exec(detail)
  const addr = m?.[1] ?? detail
  const reason = m?.[2] ?? ''
  if (/address already in use/i.test(reason)) return `映射「${id}」的监听地址 ${addr} 已被占用，请更换端口`
  if (/permission denied/i.test(reason)) return `映射「${id}」没有权限监听 ${addr}`
  if (/cannot assign requested address/i.test(reason)) return `映射「${id}」无法监听 ${addr}，请检查本机地址是否可用`
  return `映射「${id}」无法监听 ${addr}`
}

// 已知底层错误文案替换规则（可出现在中文包装前缀之后）
const CORE_TEXT_RULES: [RegExp, string][] = [
  [/config: parse (.+?): .*/g, '配置文件格式有误，请检查 $1'],
  [/config: environment variable\(s\) not set: (.+)/g, '配置引用的环境变量未设置：$1'],
  [/config: device\.name is required/g, '设备名称不能为空'],
  [/config: server\.url must be ws:\/\/ or wss:\/\//g, '服务器地址格式不正确，请填写域名或 wss:// 地址'],
  [/config: duplicate publish name "([^"]+)"/g, '发布名称重复：「$1」'],
  [/config: duplicate mapping id "([^"]+)"/g, '映射 ID 重复：「$1」'],
  [/config: publish\[\d+\]\.name is required/g, '发布条目缺少服务名称'],
  [/config: publish\[\d+\]\.target is required/g, '发布条目缺少本地目标地址'],
  [/config: mappings\[\d+\] requires id, listen and service/g, '映射条目缺少 ID、监听地址或目标服务'],
  [/config: (?:create dir|write|chmod|rename|marshal): .*/g, '保存配置文件失败，请检查目标目录是否可写'],
  [/config: nil client config/g, '配置内容为空'],
  [/clientcore: publish name is required/g, '服务名称不能为空'],
  [/clientcore: publish target is required/g, '本地目标地址不能为空'],
  [/clientcore: mapping id is required/g, '映射 ID 不能为空'],
  [/clientcore: mapping listen and service are required/g, '监听地址和目标服务不能为空'],
  [/clientcore: offline/g, '当前离线，请先恢复与服务器的连接'],
  [/clientcore: mapping already exists/g, '映射 ID 已存在，请更换后重试'],
  [/clientcore: mapping not found/g, '映射不存在或已被删除'],
  [/clientcore: closed/g, '连接已关闭，请重新连接'],
  [/clientcore: service "([^"]+)" is not published/g, '服务「$1」未发布或已被撤销'],
  [/unknown method "[^"]*"/g, '不支持的操作，请升级应用后重试'],
]

/** 把底层错误翻译成适合直接展示给用户的中文提示 */
export function friendlyError(err: unknown): string {
  const raw = errorMessage(err).trim()
  if (!raw) return '操作失败，请稍后重试'

  let text = raw
  // 映射监听端口失败：如 listen tcp 127.0.0.1:18080: bind: address already in use
  text = text.replace(/clientcore: mapping (\S+) listen: ([^\n]+)/g, (_all, id: string, detail: string) =>
    translateListenError(id, detail),
  )
  // 服务端控制面错误：client: server error CODE: detail
  text = text.replace(/client: server error ([A-Z_]+):?\s*(.*)/g, (_all, code: string, detail: string) =>
    translateServerError(code, detail),
  )
  for (const [pattern, replacement] of CORE_TEXT_RULES) {
    text = text.replace(pattern, replacement)
  }
  // 清理残留的内部前缀，并统一中文冒号
  text = text.replace(/^(?:config|clientcore|client):\s*/g, '')
  text = text.replace(/^([\u4e00-\u9fa5]+):\s*/, '$1：')
  return text
}
