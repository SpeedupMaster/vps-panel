<script setup>
import { computed } from 'vue'

const props = defineProps({
  beats: { type: Array, default: () => [] },
  hourStart: { type: Number, default: 0 },
  uptimePct: { type: Number, default: -1 },
  compact: { type: Boolean, default: false },
  showPct: { type: Boolean, default: false },
})

const STATUS_LABEL = {
  '-1': '尚未接入',
  '0': '离线 / 无心跳',
  '1': '在线正常',
  '2': '高延迟或轻度丢包',
  '3': '严重丢包或回程中断',
}
const STATUS_CLASS = {
  '-1': 'none',
  '0': 'off',
  '1': 'ok',
  '2': 'warn',
  '3': 'bad',
}

const p2 = (n) => String(n).padStart(2, '0')
function hourLabel(idx) {
  if (!props.hourStart) return `${24 - idx} 小时前`
  const d0 = new Date((props.hourStart + idx * 3600) * 1000)
  const d1 = new Date((props.hourStart + (idx + 1) * 3600) * 1000)
  return `${p2(d0.getHours())}:00–${p2(d1.getHours())}:00`
}

const bars = computed(() => (props.beats || []).map((code, idx) => ({
  idx,
  cls: STATUS_CLASS[String(code)] || 'none',
  tip: `${hourLabel(idx)} · ${STATUS_LABEL[String(code)] || '未知'}`,
})))

const pctText = computed(() => {
  if (props.uptimePct == null || props.uptimePct < 0) return '—'
  return props.uptimePct >= 99.95 ? '100%' : `${props.uptimePct.toFixed(1)}%`
})
const pctTone = computed(() => {
  if (props.uptimePct == null || props.uptimePct < 0) return 'muted'
  if (props.uptimePct < 90) return 'bad-text'
  if (props.uptimePct < 98) return 'warn-text'
  return 'ok-text'
})
</script>

<template>
  <div v-if="bars.length" :class="['ustrip-wrap', { compact }]" :title="uptimePct >= 0 ? `近 24 小时可用率 ${pctText}` : '近 24 小时心跳'">
    <div class="ustrip" role="img" :aria-label="`近 24 小时可用率 ${pctText}`">
      <span v-for="b in bars" :key="b.idx" :class="['ubar', b.cls]" :title="b.tip" />
    </div>
    <span v-if="showPct" :class="['mono', 'upct', pctTone]">{{ pctText }}</span>
  </div>
</template>

<style scoped>
.ustrip-wrap { display: inline-flex; align-items: center; gap: 6px; }
.ustrip { display: inline-flex; align-items: center; gap: 2px; }
.ustrip-wrap.compact .ustrip { gap: 1.5px; }
.ubar {
  width: 4px;
  height: 13px;
  border-radius: 1.5px;
  background: #eef0f2;
  transition: transform .1s ease;
}
.ustrip-wrap.compact .ubar { width: 3px; height: 9px; border-radius: 1px; }
.ubar:hover { transform: scaleY(1.22); }
.ubar.none { background: #eceef2; }
.ubar.ok { background: #1a9d5b; }
.ubar.warn { background: #d98613; }
.ubar.bad { background: #b4233a; }
.ubar.off { background: rgba(180, 35, 58, 0.35); }
.upct { font-size: 11px; font-variant-numeric: tabular-nums; }
.ok-text { color: var(--c-primary); }
.warn-text { color: var(--c-warning); }
.bad-text { color: var(--c-danger); }
</style>
