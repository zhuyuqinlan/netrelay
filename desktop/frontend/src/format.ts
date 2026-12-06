// 通用格式化工具

/** 时间戳转 Date：Go 侧为 unix 秒，mock/日志可能为 ISO 字符串或毫秒 */
function toDate(v: string | number): Date {
  if (typeof v === 'number') {
    // 小于 1e12 视为 unix 秒，否则视为毫秒
    return new Date(v < 1e12 ? v * 1000 : v)
  }
  return new Date(v)
}

/** 字节数转为可读文本 */
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v < 10 && i > 0 ? v.toFixed(1) : Math.round(v)} ${units[i]}`
}

/** 毫秒转为可读时长 */
export function formatUptime(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '—'
  const s = Math.floor(ms / 1000)
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = s % 60
  if (d > 0) return `${d} 天 ${h} 小时`
  if (h > 0) return `${h} 小时 ${m} 分`
  if (m > 0) return `${m} 分 ${sec} 秒`
  return `${sec} 秒`
}

/** 时间戳转为本地短格式；无效值显示占位 */
export function formatTime(v: string | number | undefined | null): string {
  if (v === undefined || v === null || v === '') return '—'
  const d = toDate(v)
  if (Number.isNaN(d.getTime())) return String(v)
  return d.toLocaleString('zh-CN', { hour12: false })
}

/** 相对时间（如"3 分钟前"） */
export function formatRelative(v: string | number | undefined | null): string {
  if (v === undefined || v === null || v === '') return '—'
  const d = toDate(v)
  const ms = d.getTime()
  if (Number.isNaN(ms)) return String(v)
  const diff = Date.now() - ms
  if (diff < 0) return formatTime(v)
  const s = Math.floor(diff / 1000)
  if (s < 10) return '刚刚'
  if (s < 60) return `${s} 秒前`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m} 分钟前`
  const h = Math.floor(m / 60)
  if (h < 24) return `${h} 小时前`
  return `${Math.floor(h / 24)} 天前`
}

export function clamp(v: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, v))
}
