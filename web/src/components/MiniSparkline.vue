<script setup>
import { computed } from 'vue'
import { rate } from '../format'

const props = defineProps({
  values: { type: Array, default: () => [] },
  losses: { type: Array, default: () => [] },
  mode: { type: String, default: 'latency' }, // 'latency' | 'net'
  width: { type: Number, default: 96 },
  height: { type: Number, default: 18 },
})

const padX = 2
const padY = 2

const parsed = computed(() => {
  const vals = props.values || []
  const n = vals.length
  const valid = []
  for (let i = 0; i < n; i++) {
    const v = vals[i]
    if (typeof v === 'number' && !isNaN(v) && v >= 0) valid.push({ i, v })
  }
  if (!valid.length) return { n, valid, segments: [], dots: [], lossDots: [], min: 0, max: 0, last: null }

  const rawMin = Math.min(...valid.map((p) => p.v))
  const rawMax = Math.max(...valid.map((p) => p.v))
  const lo = props.mode === 'net' ? 0 : Math.max(0, rawMin * 0.85)
  const hi = Math.max(lo + 1, rawMax * 1.05)

  const iw = Math.max(1, props.width - padX * 2)
  const ih = Math.max(1, props.height - padY * 2)
  const xAt = (i) => (n <= 1 ? props.width / 2 : padX + (i / (n - 1)) * iw)
  const yAt = (v) => padY + ih - ((v - lo) / (hi - lo)) * ih
  const baseY = props.height - padY

  const segments = []
  const dots = []
  let cur = []
  const flush = () => {
    if (!cur.length) return
    if (cur.length === 1) {
      dots.push(cur[0])
    } else {
      const line = cur.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ')
      const area = `${cur[0].x.toFixed(1)},${baseY.toFixed(1)} ${line} ${cur[cur.length - 1].x.toFixed(1)},${baseY.toFixed(1)}`
      segments.push({ line, area })
    }
    cur = []
  }

  for (let i = 0; i < n; i++) {
    const v = vals[i]
    if (typeof v === 'number' && !isNaN(v) && v >= 0) {
      cur.push({ x: xAt(i), y: yAt(v), v })
    } else {
      flush()
    }
  }
  flush()

  const lossDots = []
  if (props.mode === 'latency' && props.losses?.length) {
    for (let i = 0; i < props.losses.length; i++) {
      const l = props.losses[i]
      if (typeof l === 'number' && l >= 20) {
        lossDots.push({ x: xAt(i), y: padY + 1.5, severe: l >= 50 })
      }
    }
  }

  return { n, valid, segments, dots, lossDots, min: rawMin, max: rawMax, last: valid[valid.length - 1].v }
})

const strokeColor = computed(() => {
  if (props.mode === 'net') return '#2f6fd0'
  const losses = props.losses || []
  const maxLoss = losses.reduce((m, v) => (typeof v === 'number' && v > m ? v : m), 0)
  if (maxLoss > 20 || (parsed.value.last != null && parsed.value.last >= 250) || parsed.value.max >= 300) return '#b4233a'
  if (maxLoss >= 5 || (parsed.value.last != null && parsed.value.last >= 120)) return '#b8650a'
  return '#0f7b45'
})

const fillColor = computed(() => {
  if (strokeColor.value === '#b4233a') return 'rgba(180, 35, 58, 0.12)'
  if (strokeColor.value === '#b8650a') return 'rgba(184, 101, 10, 0.12)'
  if (strokeColor.value === '#2f6fd0') return 'rgba(47, 111, 208, 0.12)'
  return 'rgba(15, 123, 69, 0.12)'
})

const tip = computed(() => {
  const p = parsed.value
  if (!p.valid.length) return props.mode === 'latency' ? '近 6 小时暂无回程延迟采样' : '近 6 小时暂无带宽采样'
  if (props.mode === 'net') {
    return `近 6 小时总带宽：峰值 ${rate(p.max)} · 最近 ${rate(p.last)}`
  }
  const maxLoss = (props.losses || []).reduce((m, v) => (typeof v === 'number' && v > m ? v : m), 0)
  let s = `近 6 小时回程延迟：${Math.round(p.min)}–${Math.round(p.max)} ms（最近 ${Math.round(p.last)} ms）`
  if (maxLoss >= 1) s += ` · 峰值丢包 ${Math.round(maxLoss)}%`
  return s
})
</script>

<template>
  <svg
    class="spark"
    :viewBox="`0 0 ${width} ${height}`"
    :style="{ width: width + 'px', height: height + 'px' }"
    preserveAspectRatio="none"
    role="img"
    :aria-label="tip"
  >
    <title>{{ tip }}</title>
    <template v-if="parsed.valid.length">
      <polygon v-for="(seg, idx) in parsed.segments" :key="'a' + idx" :points="seg.area" :fill="fillColor" />
      <polyline
        v-for="(seg, idx) in parsed.segments"
        :key="'l' + idx"
        :points="seg.line"
        fill="none"
        :stroke="strokeColor"
        stroke-width="1.4"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
      <circle v-for="(d, idx) in parsed.dots" :key="'d' + idx" :cx="d.x" :cy="d.y" r="1.7" :fill="strokeColor" />
      <circle v-for="(d, idx) in parsed.lossDots" :key="'ld' + idx" :cx="d.x" :cy="d.y" :r="d.severe ? 1.8 : 1.3" fill="#b4233a" />
    </template>
    <line v-else :x1="padX" :y1="height / 2" :x2="width - padX" :y2="height / 2" stroke="#e4e6ea" stroke-width="1" stroke-dasharray="2 2" />
  </svg>
</template>

<style scoped>
.spark { display: block; overflow: visible; }
</style>
