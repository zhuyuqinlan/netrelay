<script setup lang="ts">
import { computed, ref } from 'vue'
import Icon, { type IconName } from './components/Icon.vue'
import Chip from './components/Chip.vue'
import Dashboard from './pages/Dashboard.vue'
import Devices from './pages/Devices.vue'
import Services from './pages/Services.vue'
import Mappings from './pages/Mappings.vue'
import Logs from './pages/Logs.vue'
import Settings from './pages/Settings.vue'
import Setup from './pages/Setup.vue'
import { dismissError, restartCore, store } from './store'

type PageKey = 'dashboard' | 'devices' | 'services' | 'mappings' | 'logs' | 'settings'

const pages: { key: PageKey; label: string; icon: IconName }[] = [
  { key: 'dashboard', label: '仪表盘', icon: 'dashboard' },
  { key: 'devices', label: '设备', icon: 'devices' },
  { key: 'services', label: '服务', icon: 'services' },
  { key: 'mappings', label: '映射', icon: 'mappings' },
  { key: 'logs', label: '日志', icon: 'logs' },
  { key: 'settings', label: '设置', icon: 'settings' },
]

const current = ref<PageKey>('dashboard')
const restarting = ref(false)

const online = computed(() => store.status?.online ?? false)
const coreStopped = computed(() => store.core === 'stopped')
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
  <div v-if="!store.ready" class="boot" role="status">正在启动…</div>
  <Setup v-else-if="!store.configured" />
  <div v-else class="app">
    <aside class="sidebar">
      <div class="brand">
        <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="2.5" />
          <circle cx="5" cy="6" r="2" />
          <circle cx="19" cy="6" r="2" />
          <circle cx="5" cy="18" r="2" />
          <circle cx="19" cy="18" r="2" />
          <path d="M6.7 7.2l3.4 3M17.3 7.2l-3.4 3M6.7 16.8l3.4-3M17.3 16.8l-3.4-3" />
        </svg>
        <strong>NetRelay</strong>
      </div>

      <nav class="nav" aria-label="主导航">
        <button
          v-for="p in pages"
          :key="p.key"
          type="button"
          :class="{ active: current === p.key }"
          :aria-current="current === p.key ? 'page' : undefined"
          @click="current = p.key"
        >
          <Icon :name="p.icon" />
          <span>{{ p.label }}</span>
        </button>
      </nav>

      <div class="sidebar-foot">桌面客户端 · v0.3.0</div>
    </aside>

    <header class="topbar">
      <template v-if="coreStopped">
        <div class="core-exited" role="alert">
          <Icon name="alert" />
          连接已停止
          <button type="button" class="btn sm primary" :disabled="restarting" @click="onRestart">
            <Icon name="refresh" />
            {{ restarting ? '重启中…' : '重新连接' }}
          </button>
        </div>
      </template>
      <template v-else>
        <Chip :tone="online ? 'ok' : 'warn'" class="conn">
          {{ store.status ? (online ? '已连接' : '离线') : '连接中…' }}
        </Chip>
        <div class="meta" v-if="store.status">
          <strong>{{ store.status.device_name }}</strong>
          <span aria-hidden="true">·</span>
          <code :title="store.status.device_id">{{ store.status.device_id }}</code>
        </div>
        <div class="spacer" />
        <div class="meta" v-if="store.status">
          <span>服务器</span>
          <code>{{ store.status.server_url }}</code>
        </div>
        <Chip tone="accent">客户端运行中</Chip>
        <button type="button" class="btn sm ghost" title="重新连接客户端" :disabled="restarting" @click="onRestart">
          <Icon name="refresh" />
          <span class="rb">{{ restarting ? '重启中…' : '重新连接' }}</span>
        </button>
      </template>
    </header>

    <main class="main">
      <div v-if="store.error" class="notice error" role="alert" style="margin-bottom: 16px">
        <span>{{ store.error }}</span>
        <button type="button" @click="dismissError">关闭</button>
      </div>
      <div v-else-if="!online && store.status && store.core === 'running'" class="notice warn" role="status" style="margin-bottom: 16px">
        当前处于离线状态，服务发布与映射变更在重新连接前可能无法生效。
      </div>

      <Dashboard v-if="current === 'dashboard'" />
      <Devices v-else-if="current === 'devices'" />
      <Services v-else-if="current === 'services'" />
      <Mappings v-else-if="current === 'mappings'" />
      <Logs v-else-if="current === 'logs'" />
      <Settings v-else />
    </main>
  </div>
</template>

<style scoped>
.boot {
  min-height: 100vh;
  display: grid;
  place-items: center;
  color: var(--muted, #8b93a7);
  font-size: 14px;
}
.rb {
  font-size: 13px;
}
@media (max-width: 900px) {
  .rb {
    display: none;
  }
  .topbar .meta:last-of-type {
    display: none;
  }
}
</style>
