<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import Icon from '../components/Icon.vue'
import { clearLogStore, loadLogs, store } from '../store'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import type { LogEntry } from '../types'

const level = ref('all')
const query = ref('')
const paused = ref(false)
// 暂停期间缓存的日志条数
const pausedCount = ref(0)
const pausedBuffer = ref<LogEntry[]>([])
const view = ref<HTMLElement | null>(null)
const loaded = ref(false)


// 用一份本地副本记录"已显示"的日志，暂停时停止同步
const shown = ref<LogEntry[]>([])
watch(
  () => store.logs,
  (logs) => {
    if (paused.value) {
      pausedBuffer.value = logs.slice(shown.value.length)
      pausedCount.value = pausedBuffer.value.length
    } else {
      shown.value = logs
      pausedCount.value = 0
      // 新日志到达时自动滚到底部
      nextTick(() => view.value?.scrollTo({ top: view.value.scrollHeight }))
    }
  },
)

function resume(): void {
  paused.value = false
  shown.value = store.logs
  pausedBuffer.value = []
  pausedCount.value = 0
  nextTick(() => view.value?.scrollTo({ top: view.value.scrollHeight }))
}

function pause(): void {
  paused.value = true
  pausedCount.value = 0
}

const filtered = computed(() => {
  const lv = level.value
  const q = query.value.trim().toLowerCase()
  if (lv === 'all' && !q) return shown.value
  return shown.value.filter((l) => {
    if (lv !== 'all' && l.level !== lv) return false
    if (q && !l.message.toLowerCase().includes(q) && !l.time.includes(q)) return false
    return true
  })
})

// 搜索高亮
function highlight(text: string): (string | { mark: string })[] {
  const q = query.value.trim()
  if (!q) return [text]
  const parts: (string | { mark: string })[] = []
  const lower = text.toLowerCase()
  let i = 0
  while (true) {
    const j = lower.indexOf(q.toLowerCase(), i)
    if (j < 0) {
      parts.push(text.slice(i))
      break
    }
    if (j > i) parts.push(text.slice(i, j))
    parts.push({ mark: text.slice(j, j + q.length) })
    i = j + q.length
  }
  return parts
}

const confirmClear = ref(false)
function clearLogs(): void {
  clearLogStore()
  shown.value = []
  pausedBuffer.value = []
  pausedCount.value = 0
  confirmClear.value = false
}

function exportLogs(): void {
  const lines = filtered.value.map((l) => `${l.time} [${l.level.toUpperCase()}] ${l.message}`)
  const blob = new Blob([lines.join('\n') + '\n'], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `netrelay-${new Date().toISOString().replace(/[:.]/g, '-')}.log`
  a.click()
  URL.revokeObjectURL(url)
}

function timeOnly(iso: string): string {
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleTimeString('zh-CN', { hour12: false }) + '.' + String(d.getMilliseconds()).padStart(3, '0')
}

// 初次加载历史日志
async function init(): Promise<void> {
  await loadLogs(200)
  shown.value = store.logs
  loaded.value = true
  nextTick(() => view.value?.scrollTo({ top: view.value.scrollHeight }))
}
void init()

// 单进程模式下日志通过环形缓冲查询，定时拉取增量。
const poll = window.setInterval(() => {
  if (loaded.value && !paused.value) void loadLogs(200)
}, 2000)
onUnmounted(() => window.clearInterval(poll))
</script>

<template>
  <section class="page" aria-labelledby="log-title">
    <div class="page-head">
      <div>
        <h1 id="log-title">日志</h1>
        <p class="sub">核心进程的历史日志与实时输出</p>
      </div>
      <div class="toolbar">
        <button type="button" class="btn" :disabled="filtered.length === 0" @click="exportLogs">
          <Icon name="download" /> 导出 .log
        </button>
        <button type="button" class="btn" :disabled="shown.length === 0" @click="confirmClear = true">
          <Icon name="trash" /> 清空
        </button>
      </div>
    </div>

    <div class="card">
      <div class="card-head log-toolbar">
        <label class="field" style="flex-direction: row; align-items: center; gap: 6px">
          <span style="font-size: 13px; color: var(--text-2)">级别</span>
          <select v-model="level" aria-label="日志级别">
            <option value="all">全部</option>
            <option value="debug">debug</option>
            <option value="info">info</option>
            <option value="warn">warn</option>
            <option value="error">error</option>
            <option value="stderr">stderr</option>
          </select>
        </label>
        <div class="search" style="flex: 1; min-width: 160px; max-width: 360px">
          <Icon name="search" />
          <input v-model="query" type="text" placeholder="搜索日志内容" aria-label="搜索日志" />
        </div>
        <button type="button" class="btn sm" :class="{ primary: paused }" :aria-pressed="paused" :title="paused ? '继续' : '暂停滚动'" @click="paused ? resume() : pause()">
          <Icon :name="paused ? 'play' : 'pause'" />
          {{ paused ? `继续${pausedCount ? ` (${pausedCount})` : ''}` : '暂停' }}
        </button>
      </div>

      <div ref="view" class="log-view" role="log" aria-live="polite" aria-label="日志列表" tabindex="0">
        <div v-if="!loaded" style="padding: 16px" aria-busy="true">
          <div v-for="i in 6" :key="i" class="skeleton" style="margin-bottom: 10px; height: 12px" />
        </div>
        <div v-else-if="filtered.length === 0" class="empty">
          <Icon name="inbox" :size="28" />
          <div>{{ shown.length === 0 ? '暂无日志' : '没有匹配的日志' }}</div>
        </div>
        <div v-else class="log-rows">
          <div v-for="(l, i) in filtered" :key="i" class="log-row">
            <span class="t">{{ timeOnly(l.time) }}</span>
            <span class="lv" :class="`lv-${l.level}`">{{ l.level.toUpperCase() }}</span>
            <span class="m">
              <template v-for="(p, k) in highlight(l.message)" :key="k">
                <mark v-if="typeof p !== 'string'">{{ p.mark }}</mark>
                <template v-else>{{ p }}</template>
              </template>
            </span>
          </div>
        </div>
      </div>
      <div class="log-count">
        显示 {{ filtered.length }} 条 / 共 {{ shown.length }} 条{{ paused ? ' · 已暂停' : '' }}
      </div>
    </div>

    <ConfirmDialog
      :open="confirmClear"
      title="清空日志"
      message="确定清空当前日志视图？这只影响界面显示，不会删除核心进程的日志文件。"
      confirm-text="清空"
      danger
      @confirm="clearLogs"
      @cancel="confirmClear = false"
    />
  </section>
</template>
