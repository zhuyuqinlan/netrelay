<script setup lang="ts">
import { reactive, ref } from 'vue'
import Icon from './Icon.vue'
import { generateDevice, setError } from '../store'
import type { ConfigInput, DeviceCredentials } from '../types'

const props = withDefaults(
  defineProps<{
    initial?: Partial<ConfigInput>
    /** token 已是掩码时允许留空表示保持不变 */
    tokenMasked?: boolean
    submitText?: string
    saving?: boolean
  }>(),
  { initial: () => ({}), tokenMasked: false, submitText: '保存并连接', saving: false },
)

const emit = defineEmits<{ submit: [input: ConfigInput] }>()

const form = reactive<ConfigInput>({
  server_url: props.initial.server_url ?? '',
  device_id: props.initial.device_id ?? '',
  device_name: props.initial.device_name ?? '',
  device_token: '',
  log_level: props.initial.log_level ?? 'info',
  log_format: props.initial.log_format ?? '',
})

const errors = reactive<{ server?: string; id?: string }>({})
const generating = ref(false)

function validate(): boolean {
  errors.server = /^wss?:\/\/\S+$/.test(form.server_url.trim()) ? undefined : '格式应为 ws:// 或 wss:// 地址'
  errors.id = /^dev_[a-z0-9]{8,}$/.test(form.device_id.trim()) ? undefined : '设备 ID 需以 dev_ 开头'
  // 连接凭证可选：服务端未设置密码时留空即可。
  return !errors.server && !errors.id
}

async function onGenerate(): Promise<void> {
  generating.value = true
  try {
    const cred: DeviceCredentials = await generateDevice()
    form.device_id = cred.device_id
    // 客户端不生成密码；若服务端启用了密码，由用户填写相同密码。
    if (cred.token) form.device_token = cred.token
    if (!form.device_name.trim()) form.device_name = '我的设备'
  } catch (err) {
    setError(err)
  } finally {
    generating.value = false
  }
}

function onSubmit(): void {
  if (!validate()) return
  emit('submit', {
    server_url: form.server_url.trim(),
    device_id: form.device_id.trim(),
    device_name: form.device_name.trim(),
    device_token: form.device_token.trim(),
    log_level: form.log_level,
    log_format: form.log_format,
  })
}
</script>

<template>
  <form class="cfg-form" novalidate @submit.prevent="onSubmit">
    <div class="form-grid">
      <div class="field span-2">
        <label for="cfg-server">服务器地址</label>
        <input id="cfg-server" v-model="form.server_url" type="text" placeholder="wss://example.com:32920/znet" :aria-invalid="!!errors.server" />
        <span v-if="errors.server" class="invalid">{{ errors.server }}</span>
      </div>

      <div class="field">
        <label for="cfg-id">设备 ID</label>
        <input id="cfg-id" v-model="form.device_id" type="text" placeholder="dev_xxxxxxxx" :aria-invalid="!!errors.id" />
        <span v-if="errors.id" class="invalid">{{ errors.id }}</span>
      </div>
      <div class="field">
        <label for="cfg-name">设备名称</label>
        <input id="cfg-name" v-model="form.device_name" type="text" placeholder="我的电脑" />
      </div>

      <div class="field span-2">
        <label for="cfg-token">连接凭证（可选）</label>
        <input
          id="cfg-token"
          v-model="form.device_token"
          type="password"
          :placeholder="tokenMasked ? '留空表示保持现有凭证' : '服务端配置的密码，未设置可留空'"
        />
        <span class="hint">
          对应服务端配置文件的 <code>server.password</code>；若未设置，这里留空即可。
        </span>
      </div>

      <div class="field">
        <label for="cfg-level">日志级别</label>
        <select id="cfg-level" v-model="form.log_level">
          <option value="debug">debug</option>
          <option value="info">info</option>
          <option value="warn">warn</option>
          <option value="error">error</option>
        </select>
      </div>

      <div class="field actions">
        <button type="button" class="btn" :disabled="generating" @click="onGenerate">
          <Icon name="refresh" :size="14" />
          {{ generating ? '生成中…' : '生成设备 ID' }}
        </button>
      </div>
    </div>

    <div class="form-actions">
      <button type="submit" class="btn primary" :disabled="saving">
        <Icon name="check" :size="14" />
        {{ saving ? '保存中…' : submitText }}
      </button>
    </div>
  </form>
</template>

<style scoped>
.cfg-form {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.span-2 {
  grid-column: 1 / -1;
}
.actions {
  justify-content: flex-end;
}
.hint {
  font-size: 12px;
  color: var(--muted, #8b93a7);
  line-height: 1.5;
}
.hint code {
  background: rgba(127, 127, 127, 0.12);
  padding: 1px 5px;
  border-radius: 4px;
}
</style>
