<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { Delete, Download, Search, VideoPause, VideoPlay } from '@element-plus/icons-vue'
import { ElMessageBox } from 'element-plus'
import { clearLogStore, loadLogs, store } from '../store'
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

async function clearLogs(): Promise<void> {
  try {
    await ElMessageBox.confirm('这只影响界面显示，不会删除核心进程的日志文件。', '清空日志', {
      type: 'warning',
      confirmButtonText: '清空',
      cancelButtonText: '取消',
      confirmButtonClass: 'el-button--danger',
    })
  } catch {
    return
  }
  clearLogStore()
  shown.value = []
  pausedBuffer.value = []
  pausedCount.value = 0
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
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleTimeString('zh-CN', { hour12: false }) + '.' + String(d.getMilliseconds()).padStart(3, '0')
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
  <section class="page logs-page">
    <div class="page-head">
      <div>
        <h1>日志</h1>
        <p class="sub">核心进程的历史日志与实时输出</p>
      </div>
    </div>

    <div class="logs-toolbar">
      <el-select v-model="level" size="small" style="width: 92px" aria-label="日志级别">
        <el-option label="全部" value="all" />
        <el-option label="debug" value="debug" />
        <el-option label="info" value="info" />
        <el-option label="warn" value="warn" />
        <el-option label="error" value="error" />
        <el-option label="stderr" value="stderr" />
      </el-select>
      <el-input v-model="query" class="search" size="small" :prefix-icon="Search" clearable placeholder="搜索日志内容" />
      <el-tooltip :content="paused ? '继续滚动' : '暂停滚动'" placement="top">
        <el-button
          :icon="paused ? VideoPlay : VideoPause"
          circle
          size="small"
          :type="paused ? 'primary' : undefined"
          :aria-label="paused ? '继续滚动' : '暂停滚动'"
          @click="paused ? resume() : pause()"
        />
      </el-tooltip>
      <el-tooltip content="导出 .log" placement="top">
        <el-button :icon="Download" circle size="small" :disabled="filtered.length === 0" aria-label="导出日志" @click="exportLogs" />
      </el-tooltip>
      <el-tooltip content="清空日志" placement="top">
        <el-button :icon="Delete" circle size="small" :disabled="shown.length === 0" aria-label="清空日志" @click="clearLogs" />
      </el-tooltip>
    </div>

    <el-card class="log-card" shadow="never">
      <div ref="view" class="log-view" role="log" aria-live="polite" aria-label="日志列表" tabindex="0">
        <el-skeleton v-if="!loaded" :rows="6" animated style="padding: 12px" />
        <el-empty
          v-else-if="filtered.length === 0"
          :description="shown.length === 0 ? '暂无日志' : '没有匹配的日志'"
          :image-size="56"
        />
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
        显示 {{ filtered.length }} 条 / 共 {{ shown.length }} 条{{ paused ? ` · 已暂停${pausedCount ? ` (${pausedCount} 条新日志)` : ''}` : '' }}
      </div>
    </el-card>
  </section>
</template>
