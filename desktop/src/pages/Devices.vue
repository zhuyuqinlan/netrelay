<script setup lang="ts">
import { computed, ref } from 'vue'
import Chip from '../components/Chip.vue'
import Icon from '../components/Icon.vue'
import { store } from '../store'
import { formatRelative } from '../format'

const query = ref('')
const onlineOnly = ref(false)

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  return store.devices.filter((d) => {
    if (onlineOnly.value && !d.online) return false
    if (!q) return true
    return d.device_name.toLowerCase().includes(q) || d.device_id.toLowerCase().includes(q)
  })
})
const loading = computed(() => store.loading && store.devices.length === 0)
</script>

<template>
  <section class="page" aria-labelledby="dev-title">
    <div class="page-head">
      <div>
        <h1 id="dev-title">设备</h1>
        <p class="sub">同一服务器下可见的所有设备</p>
      </div>
      <div class="toolbar">
        <label class="switch" title="仅显示在线设备">
          <input v-model="onlineOnly" type="checkbox" aria-label="仅显示在线设备" />
          <span />
        </label>
        <span style="font-size: 13px; color: var(--text-2)">仅在线</span>
        <div class="search">
          <Icon name="search" />
          <input v-model="query" type="text" placeholder="搜索名称或设备 ID" aria-label="搜索设备" />
        </div>
      </div>
    </div>

    <div class="card">
      <div class="card-body tight table-wrap">
        <!-- 骨架 -->
        <div v-if="loading" aria-busy="true" aria-label="加载中" style="padding: 8px 0">
          <div v-for="i in 4" :key="i" style="display: grid; grid-template-columns: 1fr 2fr 1fr 1fr; gap: 16px; padding: 12px 16px">
            <div class="skeleton" /><div class="skeleton" /><div class="skeleton" /><div class="skeleton" />
          </div>
        </div>

        <table v-else-if="filtered.length">
          <thead>
            <tr>
              <th>名称</th>
              <th>设备 ID</th>
              <th>状态</th>
              <th>最后在线</th>
              <th style="text-align: right">服务数</th>
              <th>版本</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in filtered" :key="d.device_id">
              <td>
                <strong>{{ d.device_name }}</strong>
                <Chip v-if="d.device_id === store.status?.device_id" tone="accent" :dot="false" style="margin-left: 8px">本机</Chip>
              </td>
              <td><code class="id-cell" :title="d.device_id">{{ d.device_id }}</code></td>
              <td><Chip :tone="d.online ? 'ok' : 'muted'">{{ d.online ? '在线' : '离线' }}</Chip></td>
              <td class="dim" :title="d.last_seen">{{ formatRelative(d.last_seen) }}</td>
              <td style="text-align: right" class="mono">{{ d.published_services }}</td>
              <td class="dim mono">{{ d.client_version ?? '—' }}</td>
            </tr>
          </tbody>
        </table>

        <div v-else class="empty">
          <Icon name="inbox" :size="28" />
          <div>{{ query || onlineOnly ? '没有匹配的设备' : '尚未发现任何设备' }}</div>
        </div>
      </div>
    </div>
  </section>
</template>
