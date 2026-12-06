<script setup lang="ts">
import { computed, ref } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { store } from '../store'
import { formatRelative, formatTime } from '../format'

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
  <section class="page">
    <div class="page-head">
      <div>
        <h1>设备</h1>
        <p class="sub">同一服务器下可见的所有设备</p>
      </div>
    </div>

    <div class="toolbar">
      <el-input v-model="query" class="search" :prefix-icon="Search" clearable placeholder="搜索名称或设备 ID" size="default" />
      <label class="toolbar-label">
        <el-switch v-model="onlineOnly" size="small" />
        仅在线
      </label>
    </div>

    <el-card shadow="never">
      <el-skeleton v-if="loading" :rows="4" animated />
      <el-empty
        v-else-if="filtered.length === 0"
        :description="query || onlineOnly ? '没有匹配的设备' : '尚未发现任何设备'"
        :image-size="64"
      />
      <div v-else class="rows" style="margin: -14px">
        <div v-for="d in filtered" :key="d.device_id" class="row">
          <div class="row-main">
            <span class="row-title">{{ d.device_name }}</span>
            <el-tag v-if="d.device_id === store.status?.device_id" size="small" effect="plain">本机</el-tag>
            <el-tag :type="d.online ? 'success' : 'info'" size="small" effect="light" round>
              {{ d.online ? '在线' : '离线' }}
            </el-tag>
          </div>
          <div class="row-sub mono">{{ d.device_id }}</div>
          <div class="row-meta">
            <span>{{ d.published_services }} 个服务</span>
            <span>{{ d.client_version ?? '版本未知' }}</span>
            <span :title="formatTime(d.last_seen)">{{ formatRelative(d.last_seen) }}</span>
          </div>
        </div>
      </div>
    </el-card>
  </section>
</template>
