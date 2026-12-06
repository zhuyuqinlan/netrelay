<script setup lang="ts">
import { computed } from 'vue'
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
const session = computed(() => {
  const id = s.value?.session_id
  return id ? `${id.slice(0, 10)}…` : '无活动会话'
})
</script>

<template>
  <section class="page">
    <div class="page-head">
      <div>
        <h1>仪表盘</h1>
        <p class="sub">本机在 NetRelay 网络中的实时概况</p>
      </div>
      <span v-if="s" class="uptime">已运行 {{ formatUptime(s.uptime_ms) }}</span>
    </div>

    <el-skeleton v-if="!s" :rows="8" animated />

    <template v-else>
      <el-card class="hero-card" shadow="never">
        <div class="dash-device">
          <div>
            <div class="name">{{ s.device_name || '未命名设备' }}</div>
            <div class="id mono">{{ s.device_id || '等待服务器分配设备 ID' }}</div>
          </div>
          <el-tag :type="s.online ? 'success' : 'info'" effect="light" round>
            {{ s.online ? '在线' : '离线' }}
          </el-tag>
        </div>
        <el-divider style="margin: 12px 0" />
        <div class="kv-line">
          <span>服务器</span>
          <code>{{ s.server_url || '—' }}</code>
        </div>
        <div class="kv-line">
          <span>连接时间</span>
          <span>{{ s.connected_at ? formatTime(s.connected_at) : '尚未建立连接' }}</span>
        </div>
        <div class="kv-line">
          <span>会话</span>
          <span class="mono">{{ session }}</span>
        </div>
      </el-card>

      <div class="stat-grid">
        <el-card class="stat-card" shadow="never">
          <div class="stat-label">在线设备</div>
          <div class="stat-value">{{ onlineDevices }}<span class="unit"> / {{ store.devices.length }}</span></div>
        </el-card>
        <el-card class="stat-card" shadow="never">
          <div class="stat-label">已发布服务</div>
          <div class="stat-value">{{ s.published }}</div>
          <div class="stat-foot">可访问 {{ s.services }} 个</div>
        </el-card>
        <el-card class="stat-card" shadow="never">
          <div class="stat-label">端口映射</div>
          <div class="stat-value">{{ s.mappings }}</div>
        </el-card>
        <el-card class="stat-card" shadow="never">
          <div class="stat-label">活动流</div>
          <div class="stat-value">{{ s.streams_open }}</div>
          <div class="stat-foot">累计 {{ s.streams_total }}</div>
        </el-card>
        <el-card class="stat-card" shadow="never">
          <div class="stat-label">重连次数</div>
          <div class="stat-value">{{ s.reconnects }}</div>
        </el-card>
        <el-card class="stat-card" shadow="never">
          <div class="stat-label">流量总量</div>
          <div class="stat-value">{{ formatBytes(s.bytes_in + s.bytes_out) }}</div>
        </el-card>
      </div>

      <el-card shadow="never">
        <div class="card-header" style="margin-bottom: 10px">流量趋势</div>
        <div class="traffic-numbers">
          <div>
            <div class="label">下行 · 接收</div>
            <div class="num in">{{ formatBytes(s.bytes_in) }}</div>
          </div>
          <div>
            <div class="label">上行 · 发送</div>
            <div class="num">{{ formatBytes(s.bytes_out) }}</div>
          </div>
        </div>
        <Sparkline :points="traffic" :width="600" :height="44" />
        <div class="legend">
          <span><i class="line-in" />下行速率</span>
          <span><i class="line-out" />上行速率</span>
        </div>
      </el-card>

      <el-card shadow="never" class="recent-card">
        <template #header>
          <div class="card-header">
            <span>最近日志</span>
            <span class="count">最新 5 条</span>
          </div>
        </template>
        <el-empty v-if="recentLogs.length === 0" description="暂无日志" :image-size="56" />
        <div v-else style="margin: -14px">
          <div v-for="(l, i) in recentLogs" :key="i" class="recent-log">
            <span class="t">{{ formatTime(l.time).slice(-8) }}</span>
            <span class="lv" :class="`lv-${l.level}`">{{ l.level.toUpperCase() }}</span>
            <span class="m">{{ l.message }}</span>
          </div>
        </div>
      </el-card>
    </template>
  </section>
</template>

<style scoped>
.traffic-numbers {
  margin-bottom: 8px;
}
</style>
