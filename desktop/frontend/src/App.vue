<script setup lang="ts">
import { computed, ref, type Component } from 'vue'
import { Document, Link, Loading, Monitor, Odometer, RefreshRight, Setting, Share } from '@element-plus/icons-vue'
import Dashboard from './pages/Dashboard.vue'
import Devices from './pages/Devices.vue'
import Logs from './pages/Logs.vue'
import Mappings from './pages/Mappings.vue'
import Services from './pages/Services.vue'
import Settings from './pages/Settings.vue'
import Setup from './pages/Setup.vue'
import { dismissError, restartCore, store } from './store'

type PageKey = 'dashboard' | 'devices' | 'services' | 'mappings' | 'logs' | 'settings'

const pages: { key: PageKey; label: string; icon: Component }[] = [
  { key: 'dashboard', label: '仪表盘', icon: Odometer },
  { key: 'devices', label: '设备', icon: Monitor },
  { key: 'services', label: '服务', icon: Share },
  { key: 'mappings', label: '映射', icon: Link },
  { key: 'logs', label: '日志', icon: Document },
  { key: 'settings', label: '设置', icon: Setting },
]

const current = ref<PageKey>('dashboard')
const restarting = ref(false)

const online = computed(() => store.status?.online ?? false)
const coreRunning = computed(() => store.core === 'running')
const conn = computed<{ type: 'success' | 'info' | 'warning' | 'danger'; text: string }>(() => {
  if (store.core === 'stopped') return { type: 'danger', text: '已停止' }
  if (!store.status || store.core === 'starting') return { type: 'info', text: '连接中' }
  return online.value ? { type: 'success', text: '已连接' } : { type: 'warning', text: '离线' }
})

async function onRestart(): Promise<void> {
  restarting.value = true
  try {
    await restartCore()
  } finally {
    restarting.value = false
  }
}
</script>

<template>
  <div v-if="!store.ready" class="boot">
    <el-icon class="is-loading"><Loading /></el-icon>
    <span>正在启动…</span>
  </div>
  <Setup v-else-if="!store.configured" />
  <div v-else class="shell">
    <header class="app-header">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="2.5" />
            <circle cx="5" cy="6" r="2" />
            <circle cx="19" cy="6" r="2" />
            <circle cx="5" cy="18" r="2" />
            <circle cx="19" cy="18" r="2" />
            <path d="M6.7 7.2l3.4 3M17.3 7.2l-3.4 3M6.7 16.8l3.4-3M17.3 16.8l-3.4-3" />
          </svg>
        </span>
        <strong>NetRelay</strong>
      </div>
      <div class="header-right">
        <el-tag :type="conn.type" size="small" effect="light" round>{{ conn.text }}</el-tag>
        <el-tooltip content="重新连接" placement="bottom">
          <el-button :icon="RefreshRight" circle size="small" :loading="restarting" aria-label="重新连接" @click="onRestart" />
        </el-tooltip>
      </div>
    </header>

    <main class="app-main">
      <el-alert v-if="store.error" type="error" :closable="true" show-icon :title="store.error" @close="dismissError" />
      <el-alert v-else-if="store.coreError" type="warning" :closable="false" show-icon title="客户端配置异常" :description="store.coreError" />
      <el-alert
        v-else-if="!coreRunning"
        type="error"
        :closable="false"
        show-icon
        title="连接已停止"
        description="点击右上角 ↻ 或托盘菜单「重启连接」恢复。"
      />
      <el-alert
        v-else-if="!online && store.status"
        type="warning"
        :closable="false"
        show-icon
        title="当前离线"
        description="服务发布与映射变更会在重新连接后生效。"
      />

      <Dashboard v-if="current === 'dashboard'" />
      <Devices v-else-if="current === 'devices'" />
      <Services v-else-if="current === 'services'" />
      <Mappings v-else-if="current === 'mappings'" />
      <Logs v-else-if="current === 'logs'" />
      <Settings v-else />
    </main>

    <nav class="tabbar" aria-label="主导航">
      <button
        v-for="p in pages"
        :key="p.key"
        type="button"
        class="tab"
        :class="{ active: current === p.key }"
        :aria-current="current === p.key ? 'page' : undefined"
        @click="current = p.key"
      >
        <el-icon :size="18"><component :is="p.icon" /></el-icon>
        <span>{{ p.label }}</span>
      </button>
    </nav>
  </div>
</template>
