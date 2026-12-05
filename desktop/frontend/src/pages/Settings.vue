<script setup lang="ts">
import { computed, ref } from 'vue'
import Chip from '../components/Chip.vue'
import ConfigForm from '../components/ConfigForm.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import Icon from '../components/Icon.vue'
import { quitApp } from '../api'
import { restartCore, saveConfig, setError, shutdownCore, store } from '../store'
import type { ConfigInput, CoreConfig } from '../types'

const cfg = computed(() => store.config)
const editing = ref(false)
const saving = ref(false)

const initial = computed<Partial<ConfigInput>>(() => {
  const c = cfg.value as CoreConfig | null
  return {
    server_url: c?.server?.url ?? '',
    device_id: c?.device?.id ?? '',
    device_name: c?.device?.name ?? '',
    log_level: c?.log?.level ?? 'info',
    log_format: c?.log?.format ?? '',
  }
})

// 将配置拍平为键值行（只读展示）
interface Row {
  k: string
  v: string
}
function rows(): Row[] {
  const c = cfg.value as CoreConfig | null
  if (!c) return []
  const pub = c.publish ?? []
  return [
    { k: '设备 ID', v: c.device?.id ?? '—' },
    { k: '设备名称', v: c.device?.name ?? '—' },
    { k: '连接凭证', v: c.device?.token || '未设置' },
    { k: '服务器地址', v: c.server?.url ?? '—' },
    { k: '连接超时', v: c.server?.connect_timeout ?? '—' },
    { k: '心跳间隔', v: c.server?.heartbeat_interval ?? '—' },
    { k: 'TLS CA 文件', v: c.server?.tls?.ca_file || '（系统根证书）' },
    { k: 'TLS 服务器名', v: c.server?.tls?.server_name || '（从地址推导）' },
    { k: '跳过证书校验', v: c.server?.tls?.insecure_skip_verify ? '是（不安全）' : '否' },
    { k: '重连最小延迟', v: c.server?.reconnect?.min_delay ?? '—' },
    { k: '重连最大延迟', v: c.server?.reconnect?.max_delay ?? '—' },
    { k: '重连抖动', v: c.server?.reconnect?.jitter !== undefined ? String(c.server.reconnect.jitter) : '—' },
    { k: '日志级别', v: c.log?.level ?? '—' },
    { k: '日志格式', v: c.log?.format || '（默认）' },
    { k: '发布条目数', v: String(pub.length) },
    { k: '配置文件路径', v: c.config_path ?? store.configPath ?? '—' },
  ]
}

const showRestart = ref(false)
const showShutdown = ref(false)
const showQuit = ref(false)
const busy = ref(false)

async function doRestart(): Promise<void> {
  showRestart.value = false
  busy.value = true
  try {
    await restartCore()
  } finally {
    busy.value = false
  }
}
async function doShutdown(): Promise<void> {
  showShutdown.value = false
  busy.value = true
  try {
    await shutdownCore()
  } finally {
    busy.value = false
  }
}
async function doQuit(): Promise<void> {
  showQuit.value = false
  try {
    await quitApp()
  } catch (err) {
    setError(err)
  }
}

async function onSave(input: ConfigInput): Promise<void> {
  saving.value = true
  try {
    await saveConfig(input)
    editing.value = false
  } catch (err) {
    setError(err)
  } finally {
    saving.value = false
  }
}

const coreStopped = computed(() => store.core === 'stopped')
</script>

<template>
  <section class="page" aria-labelledby="set-title">
    <div class="page-head">
      <div>
        <h1 id="set-title">设置</h1>
        <p class="sub">查看或修改客户端连接配置，保存后立即重新连接</p>
      </div>
      <div style="display: flex; gap: 8px; align-items: center">
        <Chip :tone="coreStopped ? 'err' : 'accent'">{{ coreStopped ? '已停止' : '运行中' }}</Chip>
        <button v-if="!editing" type="button" class="btn sm" :disabled="!cfg" @click="editing = true">
          <Icon name="settings" :size="14" /> 编辑配置
        </button>
      </div>
    </div>

    <div v-if="store.coreError" class="notice warn" role="alert">
      <span>{{ store.coreError }}</span>
    </div>

    <div class="card">
      <div class="card-head">
        <h2>{{ editing ? '编辑配置' : '配置概览' }}</h2>
        <span v-if="!editing && cfg?.config_path" class="mono dim" style="font-size: 12px">{{ cfg.config_path }}</span>
      </div>
      <div v-if="editing" class="card-body">
        <ConfigForm
          :initial="initial"
          :token-masked="!!cfg?.device?.token"
          :saving="saving"
          submit-text="保存并重连"
          @submit="onSave"
        />
        <div class="form-actions" style="margin-top: 4px">
          <button type="button" class="btn ghost" :disabled="saving" @click="editing = false">取消</button>
        </div>
      </div>
      <div v-else-if="!cfg && store.loading" class="card-body" aria-busy="true">
        <div v-for="i in 8" :key="i" class="skeleton" style="margin-bottom: 12px; height: 14px" :style="{ width: `${40 + (i % 4) * 15}%` }" />
      </div>
      <div v-else-if="!cfg" class="empty">未能读取配置</div>
      <div v-else class="kv" role="table" aria-label="配置项">
        <template v-for="r in rows()" :key="r.k">
          <div class="k" role="rowheader">{{ r.k }}</div>
          <div class="v" role="cell">{{ r.v }}</div>
        </template>
      </div>
    </div>

    <div class="card">
      <div class="card-head"><h2>发布条目（来自配置）</h2></div>
      <div class="card-body tight">
        <table v-if="cfg?.publish?.length">
          <thead>
            <tr><th>名称</th><th>目标</th><th>访问</th><th>描述</th></tr>
          </thead>
          <tbody>
            <tr v-for="p in cfg.publish" :key="p.name">
              <td><strong>{{ p.name }}</strong></td>
              <td class="mono">{{ p.target }}</td>
              <td>{{ p.access }}</td>
              <td class="dim">{{ p.description ?? '—' }}</td>
            </tr>
          </tbody>
        </table>
        <div v-else class="empty">配置中没有发布条目</div>
      </div>
    </div>

    <div class="card danger-zone">
      <div class="card-head">
        <h2>连接与进程</h2>
      </div>
      <div class="card-body" style="display: flex; gap: 10px; flex-wrap: wrap; align-items: center">
        <button type="button" class="btn" :disabled="busy" @click="showRestart = true">
          <Icon name="refresh" /> 重新连接
        </button>
        <button type="button" class="btn danger" :disabled="busy || coreStopped" @click="showShutdown = true">
          <Icon name="power" /> 停止连接
        </button>
        <button type="button" class="btn danger" :disabled="busy" @click="showQuit = true">
          <Icon name="close" /> 退出应用
        </button>
        <span class="dim" style="font-size: 12px">退出后托盘与连接都会结束。</span>
      </div>
    </div>

    <ConfirmDialog
      :open="showRestart"
      title="重新连接"
      message="重新连接会短暂断开与服务器的连接，所有活动流将被中断。确定继续？"
      confirm-text="重新连接"
      @confirm="doRestart"
      @cancel="showRestart = false"
    />
    <ConfirmDialog
      :open="showShutdown"
      title="停止连接"
      message="停止连接会中断全部连接与端口映射，直到您重新连接。确定停止？"
      confirm-text="停止连接"
      danger
      @confirm="doShutdown"
      @cancel="showShutdown = false"
    />
    <ConfirmDialog
      :open="showQuit"
      title="退出应用"
      message="退出应用将关闭托盘与所有连接。确定退出？"
      confirm-text="退出"
      danger
      @confirm="doQuit"
      @cancel="showQuit = false"
    />
  </section>
</template>
