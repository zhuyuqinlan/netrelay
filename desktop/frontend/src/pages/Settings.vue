<script setup lang="ts">
import { computed, ref } from 'vue'
import { Close, Edit, RefreshRight, SwitchButton } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import ConfigForm from '../components/ConfigForm.vue'
import { quitApp } from '../api'
import { restartCore, saveConfig, setError, shutdownCore, store } from '../store'
import type { ConfigInput, CoreConfig } from '../types'

const cfg = computed(() => store.config)
const editing = ref(false)
const saving = ref(false)
const busy = ref(false)

const initial = computed<Partial<ConfigInput>>(() => {
  const c = cfg.value as CoreConfig | null
  return {
    server_url: c?.server?.url ?? '',
    device_name: c?.device?.name ?? '',
    log_level: c?.log?.level ?? 'info',
    log_format: c?.log?.format ?? '',
  }
})
const coreStopped = computed(() => store.core === 'stopped')

async function onSave(input: ConfigInput): Promise<void> {
  saving.value = true
  try {
    await saveConfig(input)
    editing.value = false
    ElMessage.success('配置已保存，正在重新连接')
  } catch (err) {
    setError(err)
  } finally {
    saving.value = false
  }
}

async function confirmRestart(): Promise<void> {
  try {
    await ElMessageBox.confirm('重新连接会短暂断开与服务器的连接，所有活动流将被中断。', '重新连接', {
      type: 'warning',
      confirmButtonText: '重新连接',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  busy.value = true
  try {
    await restartCore()
  } finally {
    busy.value = false
  }
}

async function confirmShutdown(): Promise<void> {
  try {
    await ElMessageBox.confirm('停止连接会中断全部连接与端口映射，直到重新连接。', '停止连接', {
      type: 'warning',
      confirmButtonText: '停止连接',
      cancelButtonText: '取消',
      confirmButtonClass: 'el-button--danger',
    })
  } catch {
    return
  }
  busy.value = true
  try {
    await shutdownCore()
  } finally {
    busy.value = false
  }
}

async function confirmQuit(): Promise<void> {
  try {
    await ElMessageBox.confirm('退出应用将关闭托盘与所有连接。', '退出应用', {
      type: 'warning',
      confirmButtonText: '退出',
      cancelButtonText: '取消',
      confirmButtonClass: 'el-button--danger',
    })
  } catch {
    return
  }
  try {
    await quitApp()
  } catch (err) {
    setError(err)
  }
}
</script>

<template>
  <section class="page">
    <div class="page-head">
      <div>
        <h1>设置</h1>
        <p class="sub">查看或修改客户端连接配置，保存后立即重新连接</p>
      </div>
      <div style="display: flex; align-items: center; gap: 8px">
        <el-tag :type="coreStopped ? 'danger' : 'success'" size="small" effect="light" round>
          {{ coreStopped ? '已停止' : '运行中' }}
        </el-tag>
        <el-button :icon="Edit" size="small" :disabled="!cfg" @click="editing = true">编辑</el-button>
      </div>
    </div>

    <el-alert v-if="store.coreError" type="warning" :closable="false" show-icon :title="store.coreError" />

    <el-card shadow="never">
      <template #header>
        <div class="card-header">
          <span>连接配置</span>
          <span v-if="cfg?.config_path" class="count" :title="cfg.config_path">{{ cfg.config_path }}</span>
        </div>
      </template>
      <el-skeleton v-if="!cfg && store.loading" :rows="6" animated />
      <el-empty v-else-if="!cfg" description="未能读取配置" :image-size="64" />
      <el-descriptions v-else :column="1" size="small" border>
        <el-descriptions-item label="设备名称">{{ cfg.device?.name || '—' }}</el-descriptions-item>
        <el-descriptions-item label="服务器地址">
          <span class="desc-value">{{ cfg.server?.url || '—' }}</span>
        </el-descriptions-item>
        <el-descriptions-item label="服务端密码">{{ cfg.device?.password ? '已设置' : '未设置' }}</el-descriptions-item>
        <el-descriptions-item label="连接超时">{{ cfg.server?.connect_timeout || '—' }}</el-descriptions-item>
        <el-descriptions-item label="心跳间隔">{{ cfg.server?.heartbeat_interval || '—' }}</el-descriptions-item>
        <el-descriptions-item label="日志级别">{{ cfg.log?.level || '—' }}</el-descriptions-item>
      </el-descriptions>
    </el-card>

    <el-card shadow="never">
      <template #header>
        <div class="card-header">
          <span>发布条目</span>
          <span class="count">{{ cfg?.publish?.length ?? 0 }} 个</span>
        </div>
      </template>
      <el-empty v-if="!cfg?.publish?.length" description="配置中没有发布条目" :image-size="56" />
      <div v-else class="rows" style="margin: -14px">
        <div v-for="p in cfg.publish" :key="p.name" class="row">
          <div class="row-main"><span class="row-title">{{ p.name }}</span></div>
          <div class="row-sub mono">{{ p.target }}</div>
          <div v-if="p.description" class="row-desc">{{ p.description }}</div>
        </div>
      </div>
    </el-card>

    <el-card shadow="never">
      <template #header>
        <div class="card-header"><span>连接与进程</span></div>
      </template>
      <div class="settings-actions">
        <el-button :icon="RefreshRight" :loading="busy" @click="confirmRestart">重新连接</el-button>
        <el-button :icon="SwitchButton" type="danger" plain :disabled="busy || coreStopped" @click="confirmShutdown">停止连接</el-button>
        <el-button :icon="Close" type="danger" plain :disabled="busy" @click="confirmQuit">退出应用</el-button>
      </div>
      <p class="dim" style="font-size: 12px; margin-top: 10px">关闭窗口只会隐藏到托盘，连接继续运行。</p>
    </el-card>

    <el-dialog v-model="editing" title="编辑配置" width="420px" align-center destroy-on-close :close-on-click-modal="false">
      <ConfigForm
        :initial="initial"
        :token-masked="!!cfg?.device?.password"
        :saving="saving"
        submit-text="保存并重连"
        @submit="onSave"
      />
    </el-dialog>
  </section>
</template>
