<script setup lang="ts">
import { computed, ref } from 'vue'
import Chip from '../components/Chip.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import Icon from '../components/Icon.vue'
import { shutdownCore, restartCore, store } from '../store'
import type { CoreConfig } from '../types'

const cfg = computed(() => store.config)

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
    { k: '设备 Token', v: c.device?.token ?? '—' },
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
    { k: '日志格式', v: c.log?.format ?? '—' },
    { k: 'IPC 模式', v: c.ipc?.mode || '（空）' },
    { k: '发布条目数', v: String(pub.length) },
    { k: '配置文件路径', v: c.config_path ?? '—' },
  ]
}

const showRestart = ref(false)
const showShutdown = ref(false)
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

const coreStopped = computed(() => store.core === 'stopped')
</script>

<template>
  <section class="page" aria-labelledby="set-title">
    <div class="page-head">
      <div>
        <h1 id="set-title">设置</h1>
        <p class="sub">当前核心配置的只读视图，修改请编辑配置文件后重启核心</p>
      </div>
      <Chip :tone="coreStopped ? 'err' : 'accent'">{{ coreStopped ? '核心已退出' : '核心运行中' }}</Chip>
    </div>

    <div class="card">
      <div class="card-head">
        <h2>配置概览</h2>
        <span v-if="cfg?.config_path" class="mono dim" style="font-size: 12px">{{ cfg.config_path }}</span>
      </div>
      <div v-if="!cfg && store.loading" class="card-body" aria-busy="true">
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
        <h2>核心进程</h2>
      </div>
      <div class="card-body" style="display: flex; gap: 10px; flex-wrap: wrap; align-items: center">
        <button type="button" class="btn" :disabled="busy" @click="showRestart = true">
          <Icon name="refresh" /> 重启核心
        </button>
        <button type="button" class="btn danger" :disabled="busy || coreStopped" @click="showShutdown = true">
          <Icon name="power" /> 关闭核心
        </button>
        <span class="dim" style="font-size: 12px">关闭后所有连接中断，需手动重启核心才能恢复。</span>
      </div>
    </div>

    <ConfirmDialog
      :open="showRestart"
      title="重启核心"
      message="重启会短暂断开与服务器的连接，所有活动流将被中断。确定继续？"
      confirm-text="重启"
      @confirm="doRestart"
      @cancel="showRestart = false"
    />
    <ConfirmDialog
      :open="showShutdown"
      title="关闭核心"
      message="关闭核心进程将中断全部连接与端口映射，直到您再次启动核心。确定关闭？"
      confirm-text="关闭核心"
      danger
      @confirm="doShutdown"
      @cancel="showShutdown = false"
    />
  </section>
</template>
