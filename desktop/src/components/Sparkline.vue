// 流量趋势 sparkline：同时绘制上/下行两条曲线
<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(
  defineProps<{
    /** 数据点：{ in, out } */
    points: { in: number; out: number }[]
    width?: number
    height?: number
  }>(),
  { width: 320, height: 44 },
)

// 取每点相对首点的增量，避免累计值导致曲线只升不降的失真（保留总量差异）
const series = computed(() => {
  const pts = props.points
  if (pts.length < 2) return null
  const max = Math.max(1, ...pts.map((p) => Math.max(p.in, p.out)))
  const n = pts.length
  const toPath = (get: (p: { in: number; out: number }) => number) =>
    pts
      .map((p, i) => {
        const x = (i / (n - 1)) * props.width
        const y = props.height - 3 - (get(p) / max) * (props.height - 6)
        return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`
      })
      .join(' ')
  const area = (path: string) => `${path} L${props.width},${props.height} L0,${props.height} Z`
  const inPath = toPath((p) => p.in)
  return { inPath, outPath: toPath((p) => p.out), inArea: area(inPath) }
})
</script>

<template>
  <svg v-if="series" class="spark" :viewBox="`0 0 ${width} ${height}`" preserveAspectRatio="none" aria-hidden="true">
    <defs>
      <linearGradient id="spark-fill" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#0e8f9c" stop-opacity="0.25" />
        <stop offset="100%" stop-color="#0e8f9c" stop-opacity="0" />
      </linearGradient>
    </defs>
    <path :d="series.inArea" fill="url(#spark-fill)" />
    <path :d="series.inPath" fill="none" stroke="#0e8f9c" stroke-width="1.6" />
    <path :d="series.outPath" fill="none" stroke="#9aa4ab" stroke-width="1.4" stroke-dasharray="3 2" />
  </svg>
  <div v-else class="spark" style="display: grid; place-items: center; color: var(--text-3); font-size: 12px">正在收集趋势…</div>
</template>
