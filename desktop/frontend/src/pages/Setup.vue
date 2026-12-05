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
    <section class="setup-card card">
      <div class="setup-head">
        <div class="logo" aria-hidden="true">
          <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="2.5" />
            <circle cx="5" cy="6" r="2" />
            <circle cx="19" cy="6" r="2" />
            <circle cx="5" cy="18" r="2" />
            <circle cx="19" cy="18" r="2" />
            <path d="M6.7 7.2l3.4 3M17.3 7.2l-3.4 3M6.7 16.8l3.4-3M17.3 16.8l-3.4-3" />
          </svg>
        </div>
        <div>
          <h1>连接 NetRelay 服务器</h1>
          <p class="sub">首次启动需要填写服务器地址与设备 ID；连接凭证可选，保存后立即建立连接。</p>
        </div>
      </div>

      <div v-if="store.coreError" class="notice warn" role="alert">
        <span>{{ store.coreError }}</span>
      </div>

      <ConfigForm :saving="saving" @submit="onSubmit" />
    </section>
  </div>
</template>

<style scoped>
.setup {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 32px 20px;
  background: radial-gradient(1200px 600px at 50% -10%, rgba(64, 120, 255, 0.16), transparent 60%);
}
.setup-card {
  width: min(560px, 100%);
}
.setup-head {
  display: flex;
  gap: 14px;
  align-items: flex-start;
  margin-bottom: 20px;
}
.logo {
  flex: none;
  width: 44px;
  height: 44px;
  display: grid;
  place-items: center;
  border-radius: 12px;
  background: rgba(64, 120, 255, 0.14);
  color: var(--accent, #5b8cff);
}
h1 {
  margin: 0 0 4px;
  font-size: 20px;
}
.sub {
  margin: 0;
  color: var(--muted, #8b93a7);
  font-size: 13px;
  line-height: 1.5;
}
</style>
