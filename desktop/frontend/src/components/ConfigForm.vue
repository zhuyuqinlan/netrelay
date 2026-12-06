<script setup lang="ts">
import { reactive } from 'vue'
import Icon from './Icon.vue'
import type { ConfigInput } from '../types'

const props = withDefaults(
  defineProps<{
    initial?: Partial<ConfigInput>
    /** 密码已是掩码时允许留空表示保持不变 */
    tokenMasked?: boolean
    submitText?: string
    saving?: boolean
  }>(),
  { initial: () => ({}), tokenMasked: false, submitText: '保存并连接', saving: false },
)

const emit = defineEmits<{ submit: [input: ConfigInput] }>()

const form = reactive<ConfigInput>({
  server_url: props.initial.server_url ?? '',
  device_name: props.initial.device_name ?? '',
  server_password: '',
  log_level: props.initial.log_level ?? 'info',
  log_format: props.initial.log_format ?? '',
})

const errors = reactive<{ server?: string; name?: string }>({})

function validate(): boolean {
  errors.server = /^wss?:\/\/\S+$/.test(form.server_url.trim()) ? undefined : '格式应为 ws:// 或 wss:// 地址'
  errors.name = form.device_name.trim() ? undefined : '请输入设备名称'
  // 服务端密码可选：服务端未设置密码时留空即可。
  return !errors.server && !errors.name
}

function onSubmit(): void {
  if (!validate()) return
  emit('submit', {
    server_url: form.server_url.trim(),
    device_name: form.device_name.trim(),
    server_password: form.server_password.trim(),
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
        <label for="cfg-name">设备名称</label>
        <input id="cfg-name" v-model="form.device_name" type="text" placeholder="我的电脑" :aria-invalid="!!errors.name" />
        <span v-if="errors.name" class="invalid">{{ errors.name }}</span>
      </div>

      <div class="field span-2">
        <label for="cfg-password">服务端密码（可选）</label>
        <input
          id="cfg-password"
          v-model="form.server_password"
          type="password"
          :placeholder="tokenMasked ? '留空表示保持现有密码' : '服务端配置的密码，未设置可留空'"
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
