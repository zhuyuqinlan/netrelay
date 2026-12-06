<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { Delete, Plus } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import { coreRequest } from '../api'
import { refreshConfigAndLists, setError, store } from '../store'
import type { PublishEntry, PublishParams } from '../types'
import { formatRelative } from '../format'

// ---------- 我发布的服务：从配置 publish 推导 ----------
interface PublishedRow extends PublishEntry {
  online: boolean
  service_id?: string
}

const published = computed<PublishedRow[]>(() => {
  const list = store.config?.publish ?? []
  const selfId = store.status?.device_id
  return list.map((p) => {
    const svc = store.services.find((s) => s.device_id === selfId && s.name === p.name)
    return { ...p, online: !!svc?.online, service_id: svc?.service_id }
  })
})
const publishedCountOnly = computed(() => published.value.length === 0 && (store.status?.published ?? 0) > 0)
const accessible = computed(() => store.services.filter((s) => s.device_id !== store.status?.device_id))
const offline = computed(() => !store.status?.online)

// ---------- 发布表单（弹窗） ----------
const showPublish = ref(false)
const submitting = ref(false)
const formRef = ref<FormInstance>()
const form = reactive<PublishParams>({ name: '', target: '', description: '' })
const rules: FormRules = {
  name: [{ required: true, message: '请输入服务名称', trigger: 'blur' }],
  target: [{ required: true, message: '请输入本地目标地址', trigger: 'blur' }],
}

function openPublish(): void {
  form.name = ''
  form.target = ''
  form.description = ''
  showPublish.value = true
}

async function submit(): Promise<void> {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
  submitting.value = true
  try {
    await coreRequest('services.publish', {
      name: form.name.trim(),
      target: form.target.trim(),
      description: form.description?.trim() || undefined,
    })
    await refreshConfigAndLists()
    showPublish.value = false
    ElMessage.success('已发布服务')
  } catch (err) {
    setError(err)
  } finally {
    submitting.value = false
  }
}

// ---------- 撤销发布 ----------
async function revoke(row: PublishedRow): Promise<void> {
  try {
    await ElMessageBox.confirm(`撤销后其他设备将立即无法访问「${row.name}」。`, '撤销发布', {
      type: 'warning',
      confirmButtonText: '撤销',
      cancelButtonText: '取消',
      confirmButtonClass: 'el-button--danger',
    })
  } catch {
    return
  }
  try {
    await coreRequest('services.unpublish', { name: row.name })
    await refreshConfigAndLists()
    ElMessage.success('已撤销发布')
  } catch (err) {
    setError(err)
  }
}
</script>

<template>
  <section class="page">
    <div class="page-head">
      <div>
        <h1>服务</h1>
        <p class="sub">把本地端口发布给其他设备，或访问他人发布的服务</p>
      </div>
      <el-button type="primary" :icon="Plus" :disabled="offline" @click="openPublish">发布服务</el-button>
    </div>

    <el-alert v-if="offline" type="warning" :closable="false" show-icon title="当前离线，发布与撤销会在重新连接后生效。" />

    <el-card shadow="never">
      <template #header>
        <div class="card-header">
          <span>可访问服务</span>
          <span class="count">{{ accessible.length }} 个</span>
        </div>
      </template>
      <el-skeleton v-if="store.loading && accessible.length === 0" :rows="3" animated />
      <el-empty v-else-if="accessible.length === 0" description="暂无可访问的服务" :image-size="64" />
      <div v-else class="rows" style="margin: -14px">
        <div v-for="s in accessible" :key="s.service_id" class="row">
          <div class="row-main">
            <span class="row-title">{{ s.name }}</span>
            <el-tag v-if="s.protocol" size="small" effect="plain">{{ s.protocol }}</el-tag>
            <el-tag :type="s.online ? 'success' : 'info'" size="small" effect="light" round>
              {{ s.online ? '在线' : '离线' }}
            </el-tag>
          </div>
          <div class="row-sub">{{ s.device_name }} · {{ formatRelative(s.updated_at) }}</div>
          <div v-if="s.description" class="row-desc">{{ s.description }}</div>
        </div>
      </div>
    </el-card>

    <el-card shadow="never">
      <template #header>
        <div class="card-header">
          <span>我的发布</span>
          <span class="count">{{ published.length || store.status?.published || 0 }} 个</span>
        </div>
      </template>
      <el-empty v-if="publishedCountOnly" description="核心报告已有发布，但配置中未找到对应条目。" :image-size="64" />
      <el-empty v-else-if="published.length === 0" description="尚未发布任何服务" :image-size="64" />
      <div v-else class="rows" style="margin: -14px">
        <div v-for="p in published" :key="p.name" class="row with-action">
          <div class="row-body">
            <div class="row-main">
              <span class="row-title">{{ p.name }}</span>
              <el-tag :type="offline ? 'info' : p.online ? 'success' : 'warning'" size="small" effect="light" round>
                {{ offline ? '离线' : p.online ? '在线' : '已发布' }}
              </el-tag>
            </div>
            <div class="row-sub mono">{{ p.target }}</div>
            <div v-if="p.description" class="row-desc">{{ p.description }}</div>
          </div>
          <div class="row-actions">
            <el-tooltip content="撤销发布" placement="left">
              <el-button text type="danger" :icon="Delete" :disabled="offline" aria-label="撤销发布" @click="revoke(p)" />
            </el-tooltip>
          </div>
        </div>
      </div>
    </el-card>

    <el-dialog v-model="showPublish" title="发布本地服务" width="420px" align-center destroy-on-close :close-on-click-modal="false">
      <el-alert type="info" :closable="false" show-icon title="发布后，其他设备可通过设备名称访问这个本地地址。" style="margin-bottom: 14px" />
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent="submit">
        <el-form-item label="服务名称" prop="name">
          <el-input v-model="form.name" placeholder="如 web" autocomplete="off" />
        </el-form-item>
        <el-form-item label="本地目标地址" prop="target">
          <el-input v-model="form.target" placeholder="127.0.0.1:8080" autocomplete="off" />
        </el-form-item>
        <el-form-item label="描述（可选）">
          <el-input v-model="form.description" placeholder="便于识别的说明" autocomplete="off" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="showPublish = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submit">发布</el-button>
      </template>
    </el-dialog>
  </section>
</template>
