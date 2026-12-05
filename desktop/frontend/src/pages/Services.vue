<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import Chip from '../components/Chip.vue'
import Icon from '../components/Icon.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import { coreRequest } from '../api'
import { refreshConfigAndLists, setError, store } from '../store'
import type { Access, PublishEntry, PublishParams } from '../types'
import { formatRelative } from '../format'

const accessLabel: Record<string, string> = { public: '公开', allowlist: '白名单', private: '私有' }

// ---------- 我发布的服务：从配置 publish 推导 ----------
interface PublishedRow extends PublishEntry {
  online: boolean
  service_id?: string
}

const published = computed<PublishedRow[]>(() => {
  const cfg = store.config
  const list = cfg?.publish ?? []
  const selfId = store.status?.device_id
  // 用服务列表中的在线状态补充
  return list.map((p) => {
    const svc = store.services.find((s) => s.device_id === selfId && s.name === p.name)
    return { ...p, online: !!svc?.online, service_id: svc?.service_id }
  })
})
// 若配置里没有 publish，用 status.published 数量给出占位提示
const publishedCountOnly = computed(() => published.value.length === 0 && (store.status?.published ?? 0) > 0)

const accessible = computed(() => store.services.filter((s) => s.device_id !== store.status?.device_id))
const offline = computed(() => !store.status?.online)

// ---------- 发布表单 ----------
const form = reactive<PublishParams>({ name: '', target: '', access: 'public', allowed_devices: [], description: '' })
const allowlistText = ref('')
const errors = reactive<{ name?: string; target?: string; allowed_devices?: string }>({})
const submitting = ref(false)

function validate(): boolean {
  errors.name = form.name.trim() ? undefined : '请输入服务名称'
  errors.target = form.target.trim() ? undefined : '请输入本地目标地址'
  if (form.access === 'allowlist') {
    const list = allowlistText.value.split(/[\s,;]+/).filter(Boolean)
    errors.allowed_devices = list.length ? undefined : '白名单模式至少需要一个设备 ID'
  } else {
    errors.allowed_devices = undefined
  }
  return !errors.name && !errors.target && !errors.allowed_devices
}

async function submit(): Promise<void> {
  if (!validate()) return
  submitting.value = true
  try {
    const params: PublishParams = {
      name: form.name.trim(),
      target: form.target.trim(),
      access: form.access,
      description: form.description?.trim() || undefined,
    }
    if (form.access === 'allowlist') params.allowed_devices = allowlistText.value.split(/[\s,;]+/).filter(Boolean)
    await coreRequest('services.publish', params)
    // 刷新配置与服务列表
    await refreshConfigAndLists()
    form.name = ''
    form.target = ''
    form.description = undefined
    allowlistText.value = ''
    form.access = 'public'
  } catch (err) {
    setError(err)
  } finally {
    submitting.value = false
  }
}

// ---------- 撤销发布 ----------
const revokeTarget = ref<PublishedRow | null>(null)
const revoking = ref(false)

async function doRevoke(): Promise<void> {
  if (!revokeTarget.value) return
  revoking.value = true
  try {
    await coreRequest('services.unpublish', { name: revokeTarget.value.name })
    await refreshConfigAndLists()
  } catch (err) {
    setError(err)
  } finally {
    revoking.value = false
    revokeTarget.value = null
  }
}

function selectAccess(a: Access): void {
  form.access = a
}
</script>

<template>
  <section class="page" aria-labelledby="svc-title">
    <div class="page-head">
      <div>
        <h1 id="svc-title">服务</h1>
        <p class="sub">把本地端口发布给其他设备，或访问他人发布的服务</p>
      </div>
    </div>

    <div v-if="offline" class="notice warn" role="status">
      当前离线：发布与撤销操作在重新连接前不可用。
    </div>

    <!-- 可访问服务 -->
    <div class="card">
      <div class="card-head">
        <h2>可访问服务</h2>
        <span class="dim" style="font-size: 12px">{{ accessible.length }} 个</span>
      </div>
      <div class="card-body tight table-wrap">
        <div v-if="store.loading" aria-busy="true" style="padding: 8px 0">
          <div v-for="i in 2" :key="i" style="display: grid; grid-template-columns: 1fr 1fr 1fr; gap: 16px; padding: 12px 16px">
            <div class="skeleton" /><div class="skeleton" /><div class="skeleton" />
          </div>
        </div>
        <table v-else-if="accessible.length">
          <thead>
            <tr>
              <th>名称</th>
              <th>提供设备</th>
              <th>协议</th>
              <th>访问</th>
              <th>状态</th>
              <th>更新时间</th>
              <th>描述</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in accessible" :key="s.service_id">
              <td><strong>{{ s.name }}</strong></td>
              <td>{{ s.device_name }}</td>
              <td class="mono">{{ s.protocol }}</td>
              <td><Chip :tone="s.access === 'public' ? 'accent' : s.access === 'allowlist' ? 'warn' : 'muted'" :dot="false">{{ accessLabel[s.access] ?? s.access }}</Chip></td>
              <td><Chip :tone="s.online ? 'ok' : 'muted'">{{ s.online ? '在线' : '离线' }}</Chip></td>
              <td class="dim">{{ formatRelative(s.updated_at) }}</td>
              <td class="dim">{{ s.description ?? '—' }}</td>
            </tr>
          </tbody>
        </table>
        <div v-else class="empty">
          <Icon name="inbox" :size="28" />
          <div>暂无可访问的服务</div>
        </div>
      </div>
    </div>

    <!-- 我的发布 -->
    <div class="card">
      <div class="card-head">
        <h2>我的发布</h2>
        <span class="dim" style="font-size: 12px">{{ published.length || store.status?.published || 0 }} 个</span>
      </div>
      <div class="card-body tight">
        <table v-if="published.length">
          <thead>
            <tr>
              <th>名称</th>
              <th>本地目标</th>
              <th>访问</th>
              <th>白名单设备</th>
              <th>状态</th>
              <th>描述</th>
              <th><span class="sr">操作</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in published" :key="p.name">
              <td><strong>{{ p.name }}</strong></td>
              <td class="mono">{{ p.target }}</td>
              <td><Chip :tone="p.access === 'public' ? 'accent' : p.access === 'allowlist' ? 'warn' : 'muted'" :dot="false">{{ accessLabel[p.access] ?? p.access }}</Chip></td>
              <td class="mono dim" style="max-width: 260px">
                <template v-if="p.allowed_devices?.length">
                  <code v-for="d in p.allowed_devices" :key="d" class="id-cell" :title="d" style="margin-right: 6px">{{ d }}</code>
                </template>
                <template v-else>—</template>
              </td>
              <td><Chip :tone="offline ? 'muted' : p.online ? 'ok' : 'warn'" :dot="false">{{ offline ? '离线' : p.online ? '在线' : '已发布' }}</Chip></td>
              <td class="dim">{{ p.description ?? '—' }}</td>
              <td style="text-align: right">
                <button type="button" class="btn sm danger" :disabled="offline || revoking" @click="revokeTarget = p">
                  <Icon name="trash" :size="14" /> 撤销
                </button>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-else-if="publishedCountOnly" class="empty">
          核心报告已发布 {{ store.status?.published }} 个服务，但配置中未找到对应条目。
        </div>
        <div v-else class="empty">
          <Icon name="inbox" :size="28" />
          <div>尚未发布任何服务，使用下方表单发布第一个</div>
        </div>
      </div>
    </div>

    <!-- 发布表单 -->
    <div class="card">
      <div class="card-head"><h2>发布新服务</h2></div>
      <form class="card-body" novalidate @submit.prevent="submit">
        <div class="form-grid">
          <div class="field">
            <label for="pub-name">服务名称</label>
            <input id="pub-name" v-model="form.name" type="text" placeholder="如 web" :aria-invalid="!!errors.name" required />
            <span v-if="errors.name" class="invalid">{{ errors.name }}</span>
          </div>
          <div class="field">
            <label for="pub-target">本地目标地址</label>
            <input id="pub-target" v-model="form.target" type="text" placeholder="127.0.0.1:8080" :aria-invalid="!!errors.target" required />
            <span v-if="errors.target" class="invalid">{{ errors.target }}</span>
            <span v-else class="hint">host:port，本机可访问的地址</span>
          </div>
          <div class="field">
            <label>访问控制</label>
            <div class="toolbar" role="radiogroup" aria-label="访问控制">
              <button v-for="a in (['public', 'allowlist', 'private'] as Access[])" :key="a" type="button" class="btn sm" :class="{ primary: form.access === a }" role="radio" :aria-checked="form.access === a" @click="selectAccess(a)">
                {{ accessLabel[a] }}
              </button>
            </div>
          </div>
          <div class="field">
            <label for="pub-desc">描述</label>
            <input id="pub-desc" v-model="form.description" type="text" placeholder="可选" />
          </div>
          <div v-if="form.access === 'allowlist'" class="field" style="grid-column: 1 / -1">
            <label for="pub-allow">允许访问的设备 ID</label>
            <input id="pub-allow" v-model="allowlistText" type="text" placeholder="用逗号或空格分隔，如 dev_xxx dev_yyy" :aria-invalid="!!errors.allowed_devices" />
            <span v-if="errors.allowed_devices" class="invalid">{{ errors.allowed_devices }}</span>
            <span v-else class="hint">仅这些设备可以访问该服务</span>
          </div>
        </div>
        <div class="form-actions">
          <button type="submit" class="btn primary" :disabled="submitting || offline">
            <Icon name="plus" /> {{ submitting ? '发布中…' : '发布服务' }}
          </button>
        </div>
      </form>
    </div>

    <ConfirmDialog
      :open="revokeTarget !== null"
      title="撤销发布"
      :message="`确定撤销「${revokeTarget?.name ?? ''}」？其他设备将立即无法访问该服务。`"
      confirm-text="撤销"
      danger
      @confirm="doRevoke"
      @cancel="revokeTarget = null"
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
