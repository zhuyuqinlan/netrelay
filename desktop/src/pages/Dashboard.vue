<script setup lang="ts">
import { computed } from 'vue'
import Chip from '../components/Chip.vue'
import Sparkline from '../components/Sparkline.vue'
import { store } from '../store'
import { formatBytes, formatTime, formatUptime } from '../format'

const s = computed(() => store.status)
const onlineDevices = computed(() => store.devices.filter((d) => d.online).length)
const recentLogs = computed(() => store.logs.slice(-5).reverse())
const traffic = computed(() =>
  store.history.map((h, i) => {
    const prev = store.history[i - 1]
    return prev ? { in: Math.max(0, h.bytes_in - prev.bytes_in), out: Math.max(0, h.bytes_out - prev.bytes_out) } : { in: 0, out: 0 }
  }),
)
</script>

<template>
  <section class="page" aria-labelledby="dash-title">
    <div class="page-head">
      <div>
        <h1 id="dash-title">仪表盘</h1>
        <p class="sub">本机在 NetRelay 网络中的实时概况</p>
      </div>
      <span v-if="s" class="mono dim" style="font-size: 12px">运行时长 {{ formatUptime(s.uptime_ms) }}</span>
    </div>

    <!-- 首次加载骨架 -->
    <div v-if="!s" class="stats-grid" aria-busy="true" aria-label="加载中">
      <div v-for="i in 6" :key="i" class="card stat">
        <div class="skeleton" style="width: 40%; margin-bottom: 10px" />
        <div class="skeleton" style="width: 70%; height: 28px" />
      </div>
    </div>

    <template v-else>
      <div class="stats-grid">
        <div class="card stat hero">
          <span class="accent-bar" />
          <div class="hero-row">
            <Chip :tone="s.online ? 'ok' : 'warn'">{{ s.online ? '在线' : '离线' }}</Chip>
            <Chip tone="muted" :dot="false">{{ s.session_id ? `会话 ${s.session_id.slice(0, 12)}…` : '无活动会话' }}</Chip>
          </div>
          <div>
            <div class="label">本机设备</div>
            <div class="value small">{{ s.device_name }}</div>
            <div class="mono dim" style="margin-top: 4px; font-size: 12px; word-break: break-all">{{ s.device_id }}</div>
          </div>
          <div>
            <div class="label">服务器</div>
            <div class="mono" style="font-size: 12.5px; word-break: break-all">{{ s.server_url }}</div>
            <div class="dim" style="font-size: 12px; margin-top: 2px">
              {{ s.connected_at ? `连接于 ${formatTime(s.connected_at)}` : '尚未建立连接' }}
            </div>
          </div>
        </div>

        <div class="card stat">
          <div class="label">在线设备</div>
          <div class="value">{{ onlineDevices }}<span class="dim" style="font-size: 15px"> / {{ store.devices.length }}</span></div>
        </div>
        <div class="card stat">
          <div class="label">已发布服务</div>
          <div class="value">{{ s.published }}</div>
          <div class="dim" style="font-size: 12px">可访问 {{ s.services }} 个</div>
        </div>
        <div class="card stat">
          <div class="label">端口映射</div>
          <div class="value">{{ s.mappings }}</div>
        </div>
        <div class="card stat">
          <div class="label">活动流</div>
          <div class="value">{{ s.streams_open }}</div>
          <div class="dim" style="font-size: 12px">累计 {{ s.streams_total }}</div>
        </div>
        <div class="card stat">
          <div class="label">重连次数</div>
          <div class="value">{{ s.reconnects }}</div>
        </div>

        <div class="card stat hero">
          <div class="traffic">
            <div>
              <div class="label">下行 · 接收</div>
              <div class="num" style="color: var(--accent-strong)">{{ formatBytes(s.bytes_in) }}</div>
            </div>
            <div>
              <div class="label">上行 · 发送</div>
              <div class="num">{{ formatBytes(s.bytes_out) }}</div>
            </div>
          </div>
          <Sparkline :points="traffic" :width="600" :height="44" />
          <div class="dim" style="font-size: 12px; display: flex; gap: 16px">
            <span><i style="display: inline-block; width: 14px; height: 2px; background: var(--accent); vertical-align: middle; margin-right: 4px" />下行速率</span>
            <span><i style="display: inline-block; width: 14px; border-top: 2px dashed #9aa4ab; vertical-align: middle; margin-right: 4px" />上行速率</span>
          </div>
        </div>
      </div>

      <div class="card">
        <div class="card-head">
          <h2>最近日志</h2>
          <span class="dim" style="font-size: 12px">最新 5 条</span>
        </div>
        <div v-if="recentLogs.length === 0" class="empty">暂无日志</div>
        <div v-else>
          <div v-for="(l, i) in recentLogs" :key="i" class="log-line">
            <span class="t">{{ formatTime(l.time).slice(-8) }}</span>
            <span class="lv" :class="`lv-${l.level}`">{{ l.level.toUpperCase() }}</span>
            <span class="m">{{ l.message }}</span>
          </div>
        </div>
      </div>
    </template>
  </section>
</template>
