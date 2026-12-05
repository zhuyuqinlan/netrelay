// 确认对话框：遮罩 + 焦点管理（Esc / 点击遮罩关闭）
<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'

const props = defineProps<{
  open: boolean
  title: string
  message: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
}>()
const emit = defineEmits<{ confirm: []; cancel: [] }>()

const cancelBtn = ref<HTMLButtonElement | null>(null)

function onKey(e: KeyboardEvent): void {
  if (e.key === 'Escape') {
    e.stopPropagation()
    emit('cancel')
  }
}

watch(
  () => props.open,
  async (v) => {
    if (v) {
      window.addEventListener('keydown', onKey)
      // 等待渲染后把焦点放到"取消"，避免误按回车触发危险操作
      requestAnimationFrame(() => cancelBtn.value?.focus())
    } else {
      window.removeEventListener('keydown', onKey)
    }
  },
)

onBeforeUnmount(() => window.removeEventListener('keydown', onKey))
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="confirm-backdrop" @mousedown.self="emit('cancel')">
      <div class="confirm-box" role="dialog" aria-modal="true" :aria-label="title">
        <h3>{{ title }}</h3>
        <p>{{ message }}</p>
        <div class="form-actions">
          <button ref="cancelBtn" type="button" class="btn" @click="emit('cancel')">{{ cancelText ?? '取消' }}</button>
          <button type="button" class="btn" :class="danger ? 'danger' : 'primary'" @click="emit('confirm')">
            {{ confirmText ?? '确定' }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.confirm-backdrop {
  position: fixed;
  inset: 0;
  z-index: 50;
  display: flex;
  align-items: flex-start;
  justify-content: center;
  padding-top: 18vh;
  background: rgba(15, 25, 30, 0.45);
  backdrop-filter: blur(2px);
  animation: fade 0.15s ease-out both;
}
.confirm-box {
  width: min(420px, calc(100vw - 32px));
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 10px;
  box-shadow: 0 20px 50px -20px rgba(0, 0, 0, 0.4);
  padding: 20px 22px;
  animation: rise 0.2s ease-out both;
}
.confirm-box p {
  margin-top: 8px;
  color: var(--text-2);
}
@keyframes fade {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}
</style>
