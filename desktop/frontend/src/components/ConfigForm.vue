<script setup lang="ts">
import { reactive, ref } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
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

const formRef = ref<FormInstance>()
const rules: FormRules = {
  server_url: [
    { required: true, message: '请输入服务器地址', trigger: 'blur' },
    // 支持简写（example.com），完整 wss:// 地址也可；具体补全由 Go 端完成。
    { pattern: /^\S+$/, message: '地址不能包含空格', trigger: 'blur' },
  ],
}

async function onSubmit(): Promise<void> {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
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
  <el-form ref="formRef" :model="form" :rules="rules" label-position="top" size="default" novalidate @submit.prevent="onSubmit">
    <el-form-item label="服务器地址" prop="server_url">
      <el-input v-model="form.server_url" placeholder="example.com 或 wss://example.com:32920/znet" autocomplete="off" />
      <div class="field-hint">
        可直接填域名或 IP，自动补全为 <code>wss://主机:32920/znet</code>；完整地址原样使用。
      </div>
    </el-form-item>

    <el-form-item label="设备名称（可选）" prop="device_name">
      <el-input v-model="form.device_name" placeholder="留空自动使用本机名称" autocomplete="off" />
      <div class="field-hint">设备 ID 由服务器首次连接时自动分配，名称只需便于识别。</div>
    </el-form-item>

    <el-form-item label="服务端密码（可选）">
      <el-input
        v-model="form.server_password"
        type="password"
        show-password
        autocomplete="new-password"
        :placeholder="tokenMasked ? '留空表示保持现有密码' : '服务端未设置可留空'"
      />
    </el-form-item>

    <el-collapse class="advanced">
      <el-collapse-item title="高级选项" name="advanced">
        <el-form-item label="日志级别">
          <el-select v-model="form.log_level" style="width: 100%">
            <el-option label="debug（最详细）" value="debug" />
            <el-option label="info（默认）" value="info" />
            <el-option label="warn" value="warn" />
            <el-option label="error" value="error" />
          </el-select>
        </el-form-item>
      </el-collapse-item>
    </el-collapse>

    <el-button type="primary" native-type="submit" :loading="saving" style="width: 100%; margin-top: 4px">
      {{ saving ? '保存中…' : submitText }}
    </el-button>
  </el-form>
</template>

<style scoped>
.field-hint {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--nr-text-3);
}
.field-hint code {
  background: rgba(127, 127, 127, 0.12);
  padding: 1px 5px;
  border-radius: 4px;
}
.el-form-item {
  margin-bottom: 16px;
}
.advanced {
  margin-bottom: 12px;
}
</style>
