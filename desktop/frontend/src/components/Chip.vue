// 状态胶囊：ok / warn / err / muted
<script setup lang="ts">
withDefaults(defineProps<{ tone?: 'ok' | 'warn' | 'err' | 'muted' | 'accent'; dot?: boolean }>(), {
  tone: 'muted',
  dot: true,
})
</script>

<template>
  <span class="chip" :class="tone" role="status">
    <span v-if="dot" class="dot" />
    <slot />
  </span>
</template>
