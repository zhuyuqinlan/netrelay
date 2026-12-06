<script setup lang="ts">
import { ref } from 'vue'
import ConfigForm from '../components/ConfigForm.vue'
import { saveConfig, setError, store } from '../store'
import type { ConfigInput } from '../types'

const saving = ref(false)

async function onSubmit(input: ConfigInput): Promise<void> {
  saving.value = true
  try {
    await saveConfig(input)
  } catch (err) {
    setError(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="setup">
    <div class="setup-wrap">
      <div class="setup-brand">
        <span class="brand-mark" aria-hidden="true">
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="2.5" />
            <circle cx="5" cy="6" r="2" />
            <circle cx="19" cy="6" r="2" />
            <circle cx="5" cy="18" r="2" />
            <circle cx="19" cy="18" r="2" />
            <path d="M6.7 7.2l3.4 3M17.3 7.2l-3.4 3M6.7 16.8l3.4-3M17.3 16.8l-3.4-3" />
          </svg>
        </span>
        <span>NetRelay</span>
      </div>

      <el-card class="setup-card" shadow="never">
        <div class="setup-head">
          <h1>连接服务器</h1>
          <p class="sub">首次启动只需填写服务器地址与设备名称，保存后立即建立连接。</p>
        </div>

        <el-alert v-if="store.coreError" type="warning" :closable="false" show-icon :title="store.coreError" style="margin-bottom: 14px" />

        <ConfigForm :saving="saving" @submit="onSubmit" />
      </el-card>
    </div>
  </div>
</template>

<style scoped>
.setup-wrap {
  width: 100%;
  max-width: 460px;
}
</style>
