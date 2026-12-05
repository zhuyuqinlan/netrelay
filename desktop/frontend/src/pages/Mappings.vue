<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import Chip from '../components/Chip.vue'
import Icon from '../components/Icon.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import { coreRequest } from '../api'
import { applyMappings, setError, store } from '../store'
import type { MappingAddParams, MappingInfo, MappingResult } from '../types'

const offline = computed(() => !store.status?.online)
const remoteServices = computed(() => store.services.filter((s) => s.device_id !== store.status?.device_id))

// ---------- 新建表单 ----------
const form = reactive<MappingAddParams>({ id: '', listen: '', device: '', service: '', enabled: true })
const errors = reactive<{ id?: string; listen?: string; device?: string; service?: string }>({})
const submitting = ref(false)

function validate(): boolean {
  errors.id = /^[a-zA-Z0-9_-]{1,64}$/.test(form.id.trim()) ? undefined : 'ID 仅允许字母、数字、- 和 _'
  errors.listen = /^[\w.\-\[\]:]+:\d{1,5}$/.test(form.listen.trim()) ? undefined : '格式应为 host:port，如 127.0.0.1:18080'
  errors.device = form.device ? undefined : '请选择目标设备'
  errors.service = form.service ? undefined : '请选择目标服务'
  return !errors.id && !errors.listen && !errors.device && !errors.service
}

// 选择设备后，若该设备只有一个服务则自动选中
function onPickDevice(): void {
  const list = remoteServices.value.filter((s) => s.device_id === form.device)
  if (list.length === 1) form.service = list[0]!.name
  else if (!list.some((s) => s.name === form.service)) form.service = ''
}

async function submit(): Promise<void> {
  if (!validate()) return
  submitting.value = true
  try {
    const r = await coreRequest<MappingResult>('mappings.add', {
      id: form.id.trim(),
      listen: form.listen.trim(),
      device: form.device,
      service: form.service,
      enabled: form.enabled,
    })
    applyMappings([...store.mappings.filter((m) => m.id !== r.mapping.id), r.mapping])
    Object.assign(form, { id: '', listen: '', device: '', service: '', enabled: true })
  } catch (err) {
    setError(err)
  } finally {
    submitting.value = false
  }
}

// ---------- 启用/禁用 ----------
const toggling = ref<string | null>(null)
async function toggle(m: MappingInfo, enabled: boolean): Promise<void> {
  toggling.value = m.id
  try {
    const r = await coreRequest<MappingResult>('mappings.update', { id: m.id, enabled })
    applyMappings(store.mappings.map((x) => (x.id === r.mapping.id ? r.mapping : x)))
  } catch (err) {
    setError(err)
  } finally {
    toggling.value = null
  }
}

// ---------- 删除 ----------
const removeTarget = ref<MappingInfo | null>(null)
const removing = ref(false)
async function doRemove(): Promise<void> {
  if (!removeTarget.value) return
  removing.value = true
  try {
    const r = await coreRequest<{ ok: true; mappings: MappingInfo[] }>('mappings.remove', { id: removeTarget.value.id })
    applyMappings(r.mappings ?? [])
  } catch (err) {
    setError(err)
  } finally {
    removing.value = false
    removeTarget.value = null
  }
}
</script>

<template>
  <section class="page" aria-labelledby="map-title">
    <div class="page-head">
      <div>
        <h1 id="map-title">映射</h1>
        <p class="sub">把远程设备上的服务映射到本机监听地址</p>
      </div>
    </div>

    <div v-if="offline" class="notice warn" role="status">
      当前离线：映射将无法建立连接，新建操作已停用。
    </div>

    <div class="card">
      <div class="card-head">
        <h2>已有映射</h2>
        <span class="dim" style="font-size: 12px">{{ store.mappings.length }} 个</span>
      </div>
      <div class="card-body tight table-wrap">
        <div v-if="store.loading" aria-busy="true" style="padding: 8px 0">
          <div v-for="i in 3" :key="i" style="display: grid; grid-template-columns: 1fr 1fr 1fr 1fr 1fr 80px; gap: 16px; padding: 12px 16px">
            <div v-for="j in 6" :key="j" class="skeleton" />
          </div>
        </div>
        <table v-else-if="store.mappings.length">
          <thead>
            <tr>
              <th>ID</th>
              <th>监听地址</th>
              <th>目标设备</th>
              <th>服务</th>
              <th>状态</th>
              <th>实际地址</th>
              <th><span class="sr">操作</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in store.mappings" :key="m.id">
              <td><strong>{{ m.id }}</strong></td>
              <td class="mono">{{ m.listen }}</td>
              <td><code class="id-cell" :title="m.device">{{ store.devices.find((d) => d.device_id === m.device)?.device_name ?? m.device }}</code></td>
              <td>{{ m.service }}</td>
              <td>
                <Chip :tone="m.enabled && m.addr ? 'ok' : m.enabled ? 'warn' : 'muted'">
                  {{ !m.enabled ? '已禁用' : m.addr ? '已启用' : '等待连接' }}
                </Chip>
              </td>
              <td class="mono dim">{{ m.addr ?? '—' }}</td>
              <td style="white-space: nowrap; text-align: right">
                <label class="switch" :title="m.enabled ? '禁用' : '启用'">
                  <input
                    type="checkbox"
                    :checked="m.enabled"
                    :aria-label="`${m.enabled ? '禁用' : '启用'}映射 ${m.id}`"
                    :disabled="toggling === m.id"
                    @change="toggle(m, ($event.target as HTMLInputElement).checked)"
                  />
                  <span />
                </label>
                <button type="button" class="btn sm ghost danger" style="margin-left: 8px" :aria-label="`删除映射 ${m.id}`" @click="removeTarget = m">
                  <Icon name="trash" :size="14" />
                </button>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-else class="empty">
          <Icon name="inbox" :size="28" />
          <div>暂无映射，使用下方表单创建</div>
        </div>
      </div>
    </div>

    <div class="card">
      <div class="card-head"><h2>新建映射</h2></div>
      <form class="card-body" novalidate @submit.prevent="submit">
        <div class="form-grid">
          <div class="field">
            <label for="map-id">映射 ID</label>
            <input id="map-id" v-model="form.id" type="text" placeholder="map-home-web" :aria-invalid="!!errors.id" />
            <span v-if="errors.id" class="invalid">{{ errors.id }}</span>
          </div>
          <div class="field">
            <label for="map-listen">本机监听地址</label>
            <input id="map-listen" v-model="form.listen" type="text" placeholder="127.0.0.1:18080" :aria-invalid="!!errors.listen" />
            <span v-if="errors.listen" class="invalid">{{ errors.listen }}</span>
          </div>
          <div class="field">
            <label for="map-device">目标设备</label>
            <select id="map-device" v-model="form.device" :aria-invalid="!!errors.device" @change="onPickDevice">
              <option value="" disabled>请选择设备</option>
              <option v-for="d in store.devices.filter((x) => x.device_id !== store.status?.device_id)" :key="d.device_id" :value="d.device_id">
                {{ d.device_name }}{{ d.online ? '' : '（离线）' }}
              </option>
            </select>
            <span v-if="errors.device" class="invalid">{{ errors.device }}</span>
          </div>
          <div class="field">
            <label for="map-service">目标服务</label>
            <select id="map-service" v-model="form.service" :aria-invalid="!!errors.service">
              <option value="" disabled>请选择服务</option>
              <option v-for="s in remoteServices.filter((x) => !form.device || x.device_id === form.device)" :key="s.service_id" :value="s.name">
                {{ s.name }} · {{ s.device_name }}
              </option>
            </select>
            <span v-if="errors.service" class="invalid">{{ errors.service }}</span>
          </div>
          <div class="field" style="justify-content: flex-end">
            <label for="map-enabled">创建后立即启用</label>
            <label class="switch" style="align-self: flex-start">
              <input id="map-enabled" v-model="form.enabled" type="checkbox" />
              <span />
            </label>
          </div>
        </div>
        <div class="form-actions">
          <button type="submit" class="btn primary" :disabled="submitting || offline">
            <Icon name="plus" /> {{ submitting ? '创建中…' : '创建映射' }}
          </button>
        </div>
      </form>
    </div>

    <ConfirmDialog
      :open="removeTarget !== null"
      title="删除映射"
      :message="`确定删除映射「${removeTarget?.id ?? ''}」？本机 ${removeTarget?.listen ?? ''} 将停止监听。`"
      confirm-text="删除"
      danger
      @confirm="doRemove"
      @cancel="removeTarget = null"
    />
  </section>
</template>

<style scoped>
.sr {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
}
</style>
