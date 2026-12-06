<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { Delete, Plus } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import { coreRequest } from '../api'
import { applyMappings, setError, store } from '../store'
import type { MappingAddParams, MappingInfo, MappingResult } from '../types'

const offline = computed(() => !store.status?.online)
const otherDevices = computed(() => store.devices.filter((d) => d.device_name !== store.status?.device_name))
const remoteServices = computed(() => store.services.filter((s) => s.device_name !== store.status?.device_name))

// ---------- 新建表单（弹窗） ----------
const showAdd = ref(false)
const submitting = ref(false)
const formRef = ref<FormInstance>()
const form = reactive<MappingAddParams>({ id: '', listen: '', device: '', service: '', enabled: true })
const rules: FormRules = {
  id: [
    { required: true, message: '请输入映射 ID', trigger: 'blur' },
    { pattern: /^[a-zA-Z0-9_-]{1,64}$/, message: '仅允许字母、数字、- 和 _', trigger: 'blur' },
  ],
  listen: [
    { required: true, message: '请输入本机监听地址', trigger: 'blur' },
    { pattern: /^[\w.\-\[\]:]+:\d{1,5}$/, message: '格式应为 host:port', trigger: 'blur' },
  ],
  device: [{ required: true, message: '请选择目标设备', trigger: 'change' }],
  service: [{ required: true, message: '请选择目标服务', trigger: 'change' }],
}

function openAdd(): void {
  form.id = ''
  form.listen = ''
  form.device = ''
  form.service = ''
  form.enabled = true
  showAdd.value = true
}

// 选择设备后，若该设备只有一个服务则自动选中
function onPickDevice(): void {
  const list = remoteServices.value.filter((s) => s.device_name === form.device)
  if (list.length === 1) form.service = list[0]!.name
  else if (!list.some((s) => s.name === form.service)) form.service = ''
}

async function submit(): Promise<void> {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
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
    showAdd.value = false
    ElMessage.success('已创建映射')
  } catch (err) {
    setError(err)
  } finally {
    submitting.value = false
  }
}

// ---------- 启用/禁用 ----------
const toggling = ref<string | null>(null)

/** 返回是否允许切换；失败时开关保持原位 */
async function toggle(m: MappingInfo): Promise<boolean> {
  const next = !m.enabled
  toggling.value = m.id
  try {
    const r = await coreRequest<MappingResult>('mappings.update', { id: m.id, enabled: next })
    applyMappings(store.mappings.map((x) => (x.id === r.mapping.id ? r.mapping : x)))
    return true
  } catch (err) {
    setError(err)
    return false
  } finally {
    toggling.value = null
  }
}

function statusText(m: MappingInfo): string {
  if (!m.enabled) return '已禁用'
  return m.addr ? '已启用' : '等待连接'
}
function statusType(m: MappingInfo): 'success' | 'warning' | 'info' {
  if (!m.enabled) return 'info'
  return m.addr ? 'success' : 'warning'
}

// ---------- 删除 ----------
async function remove(m: MappingInfo): Promise<void> {
  try {
    await ElMessageBox.confirm(`本机 ${m.listen} 将停止监听。`, '删除映射', {
      type: 'warning',
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      confirmButtonClass: 'el-button--danger',
    })
  } catch {
    return
  }
  try {
    const r = await coreRequest<{ ok: true; mappings: MappingInfo[] }>('mappings.remove', { id: m.id })
    applyMappings(r.mappings ?? [])
    ElMessage.success('已删除映射')
  } catch (err) {
    setError(err)
  }
}
</script>

<template>
  <section class="page">
    <div class="page-head">
      <div>
        <h1>映射</h1>
        <p class="sub">把远程设备上的服务映射到本机监听地址</p>
      </div>
      <el-button type="primary" :icon="Plus" :disabled="offline" @click="openAdd">新建映射</el-button>
    </div>

    <el-alert v-if="offline" type="warning" :closable="false" show-icon title="当前离线，映射将无法建立连接。" />

    <el-card shadow="never">
      <template #header>
        <div class="card-header">
          <span>已有映射</span>
          <span class="count">{{ store.mappings.length }} 个</span>
        </div>
      </template>
      <el-skeleton v-if="store.loading && store.mappings.length === 0" :rows="3" animated />
      <el-empty v-else-if="store.mappings.length === 0" description="暂无映射，点击右上角新建" :image-size="64" />
      <div v-else class="rows" style="margin: -14px">
        <div v-for="m in store.mappings" :key="m.id" class="row with-action">
          <div class="row-body">
            <div class="row-main">
              <span class="row-title">{{ m.id }}</span>
              <el-tag :type="statusType(m)" size="small" effect="light" round>{{ statusText(m) }}</el-tag>
            </div>
            <div class="row-sub mono">{{ m.listen }} → {{ m.device || '本机' }} / {{ m.service }}</div>
            <div v-if="m.addr" class="row-meta"><span>实际地址 {{ m.addr }}</span></div>
          </div>
          <div class="row-actions">
            <el-switch
              :model-value="m.enabled"
              :loading="toggling === m.id"
              size="small"
              :aria-label="`${m.enabled ? '禁用' : '启用'}映射 ${m.id}`"
              :before-change="() => toggle(m)"
            />
            <el-button text type="danger" :icon="Delete" :aria-label="`删除映射 ${m.id}`" @click="remove(m)" />
          </div>
        </div>
      </div>
    </el-card>

    <el-dialog v-model="showAdd" title="新建映射" width="420px" align-center destroy-on-close :close-on-click-modal="false">
      <el-alert
        v-if="otherDevices.length === 0"
        type="info"
        :closable="false"
        show-icon
        title="暂无可映射的其他设备，请先让对端发布服务。"
        style="margin-bottom: 14px"
      />
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent="submit">
        <el-form-item label="映射 ID" prop="id">
          <el-input v-model="form.id" placeholder="map-home-web" autocomplete="off" />
        </el-form-item>
        <el-form-item label="本机监听地址" prop="listen">
          <el-input v-model="form.listen" placeholder="127.0.0.1:18080" autocomplete="off" />
        </el-form-item>
        <el-form-item label="目标设备" prop="device">
          <el-select v-model="form.device" placeholder="请选择设备" style="width: 100%" @change="onPickDevice">
            <el-option
              v-for="d in otherDevices"
              :key="d.device_id"
              :label="`${d.device_name}${d.online ? '' : '（离线）'}`"
              :value="d.device_name"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="目标服务" prop="service">
          <el-select v-model="form.service" placeholder="请选择服务" style="width: 100%">
            <el-option
              v-for="s in remoteServices.filter((x) => !form.device || x.device_name === form.device)"
              :key="s.service_id"
              :label="`${s.name} · ${s.device_name}`"
              :value="s.name"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="创建后立即启用">
          <el-switch v-model="form.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="showAdd = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submit">创建</el-button>
      </template>
    </el-dialog>
  </section>
</template>
