<script setup>
import { computed } from 'vue'
import { NProgress } from 'naive-ui'
import RegionBadge from './RegionBadge.vue'
import Icon from './Icon.vue'
import MiniSparkline from './MiniSparkline.vue'
import UptimeStrip from './UptimeStrip.vue'
import { bytes, rate, pct, dur, ago, daysUntil, latClass, lossText } from '../format'

const props = defineProps({
  server: { type: Object, required: true },
  firing: { type: Number, default: 0 },
  spark: { type: Object, default: null },
  hourStart: { type: Number, default: 0 },
})
const emit = defineEmits(['open', 'latency', 'shell', 'diagnose'])

const CARRIERS = [
  { key: 'telecom', short: '电信' },
  { key: 'unicom', short: '联通' },
  { key: 'mobile', short: '移动' },
]

const s = computed(() => props.server)
const memPct = computed(() => {
  const t = s.value.system?.mem_total
  return t ? (s.value.latest?.mem_used || 0) / t * 100 : null
})
const diskPct = computed(() => {
  const t = s.value.system?.disk_total
  return t ? (s.value.latest?.disk_used || 0) / t * 100 : null
})
const expireDays = computed(() => daysUntil(s.value.expire_at))
const specText = computed(() => {
  const parts = []
  const role = s.value.mode === 'probe'
    ? '探针'
    : [s.value.cap_reality && 'Reality', s.value.cap_landing && 'SS 落地'].filter(Boolean).join(' + ')
  if (role) parts.push(role)
  const sys = s.value.system || {}
  const hw = [sys.cpu_cores ? `${sys.cpu_cores}C` : '', sys.mem_total ? bytes(sys.mem_total, 0).replace(' ', '') : ''].filter(Boolean).join(' ')
  if (hw) parts.push(hw)
  if (sys.congestion) parts.push(sys.congestion.toUpperCase())
  if (s.value.group) parts.push(s.value.group)
  return parts.join(' · ')
})
const statusText = computed(() => {
  if (s.value.blocked) return '疑似被封'
  return { online: '在线', offline: '离线', suspect: '不稳定', pending: '待安装' }[s.value.status] || s.value.status
})
const statusClass = computed(() => (s.value.blocked ? 'bad' : { online: 'ok', offline: 'bad', suspect: 'warn' }[s.value.status] || 'off'))
const cardTone = computed(() => {
  if (s.value.blocked || s.value.status === 'offline') return 'tone-bad'
  if (props.firing > 0) return 'tone-warn'
  return ''
})
const carriers = computed(() => {
  const bh = s.value.backhaul || {}
  return CARRIERS.map((c) => {
    const st = bh[c.key]
    if (!st) return null
    const timeout = st.avg < 0 || st.loss >= 100
    const cls = timeout || st.loss > 20 ? 'bad' : st.loss >= 1 ? 'warn' : latClass(st.avg)
    return {
      key: c.key,
      short: c.short,
      timeout,
      avg: st.avg,
      loss: st.loss,
      jitter: st.jitter,
      cls,
      tip: timeout
        ? `${c.short}：全部超时（丢包 ${lossText(st.loss)}）`
        : `${c.short}：${Math.round(st.avg)} ms · 抖动 ${Math.round(st.jitter || 0)} ms · 丢包 ${lossText(st.loss)}`,
    }
  }).filter(Boolean)
})
const loadHigh = computed(() => {
  const cores = s.value.system?.cpu_cores || 1
  return (s.value.latest?.load1 || 0) >= cores
})
const hasLatSpark = computed(() => (props.spark?.lat || []).some((v) => v >= 0))

function barColor(p) {
  if (p == null) return '#cbd5e1'
  return p >= 90 ? '#b4233a' : p >= 75 ? '#b8650a' : '#0f7b45'
}
function textTone(p) {
  if (p == null) return ''
  return p >= 90 ? 'bad-text' : p >= 75 ? 'warn-text' : ''
}
</script>

<template>
  <article :class="['pcard', cardTone]" tabindex="0" @click="emit('open', s)" @keydown.enter="emit('open', s)">
    <header class="pcard-head">
      <RegionBadge :code="s.country_code" size="md" />
      <div class="pcard-title">
        <div class="pcard-name-row">
          <a :href="$router.resolve({ name: 'server', params: { id: s.id } }).href" class="pcard-name" @click.prevent.stop="emit('open', s)">{{ s.name }}</a>
          <span v-if="firing > 0" class="tag bad mini" :title="`当前 ${firing} 条未恢复告警`">{{ firing }} 告警</span>
          <span v-if="expireDays !== null && expireDays <= 30" :class="['tag', expireDays <= 7 ? 'bad' : 'warn', 'mini']">{{ expireDays < 0 ? '已过期' : `${expireDays}天到期` }}</span>
        </div>
        <div class="muted small pcard-spec">{{ specText }}</div>
      </div>
      <div class="pcard-status">
        <span :class="['tag', statusClass]">{{ statusText }}</span>
        <span v-if="s.mode === 'node' && s.online && !s.xray_running" class="tag bad mini">Xray 停止</span>
        <span v-else-if="s.mode === 'node' && s.xray_drift" class="tag warn mini">配置漂移</span>
      </div>
    </header>

    <div class="pcard-bars">
      <div class="pbar">
        <span class="pbar-lbl">CPU</span>
        <div class="pbar-track"><div class="pbar-fill" :style="{ width: Math.min(100, s.online ? (s.latest?.cpu || 0) : 0) + '%', background: barColor(s.online ? s.latest?.cpu : null) }" /></div>
        <span :class="['mono', 'pbar-val', s.online ? textTone(s.latest?.cpu) : 'muted']">{{ s.online ? pct(s.latest?.cpu) : '—' }}</span>
        <span v-if="s.online && s.latest?.load1 != null" :class="['mono', 'pbar-sub', loadHigh ? 'warn-text' : 'muted']">L {{ Number(s.latest.load1).toFixed(2) }}</span>
        <span v-else class="mono pbar-sub muted">—</span>
      </div>
      <div class="pbar">
        <span class="pbar-lbl">内存</span>
        <div class="pbar-track"><div class="pbar-fill" :style="{ width: Math.min(100, s.online ? (memPct || 0) : 0) + '%', background: barColor(s.online ? memPct : null) }" /></div>
        <span :class="['mono', 'pbar-val', s.online ? textTone(memPct) : 'muted']">{{ s.online ? pct(memPct) : '—' }}</span>
        <span class="mono pbar-sub muted">{{ s.online && s.system?.mem_total ? `${bytes(s.latest?.mem_used, 0)}/${bytes(s.system.mem_total, 0)}` : '—' }}</span>
      </div>
      <div class="pbar">
        <span class="pbar-lbl">磁盘</span>
        <div class="pbar-track"><div class="pbar-fill" :style="{ width: Math.min(100, diskPct || 0) + '%', background: barColor(diskPct) }" /></div>
        <span :class="['mono', 'pbar-val', textTone(diskPct)]">{{ pct(diskPct) }}</span>
        <span class="mono pbar-sub muted">{{ s.system?.disk_total ? `${bytes(s.latest?.disk_used, 0)}/${bytes(s.system.disk_total, 0)}` : '—' }}</span>
      </div>
    </div>

    <div class="pcard-net">
      <span class="mono"><b>↑</b> {{ s.online ? rate(s.latest?.net_out) : '—' }}</span>
      <span class="mono"><b>↓</b> {{ s.online ? rate(s.latest?.net_in) : '—' }}</span>
      <span class="spacer" />
      <span v-if="s.online && s.latest?.uptime" class="muted small">运行 {{ dur(s.latest.uptime) }}</span>
      <span v-else-if="s.status === 'offline'" class="bad-text small">离线 {{ ago(s.last_seen_at).replace('前', '') }}</span>
    </div>

    <div v-if="s.quota_bytes || s.usage?.counted" class="pcard-quota">
      <div class="pcard-quota-row small">
        <span class="muted">本周期流量</span>
        <span class="mono">{{ bytes(s.usage?.counted) }}{{ s.quota_bytes ? ' / ' + bytes(s.quota_bytes, 0) : '' }}</span>
      </div>
      <n-progress v-if="s.quota_bytes" type="line" :percentage="Math.min(100, s.usage?.percent || 0)" :show-indicator="false" :height="4" :color="barColor(s.usage?.percent || 0)" />
    </div>

    <div v-if="spark" class="pcard-trends">
      <div class="ptrend-block">
        <span class="muted xs">24h 心跳</span>
        <UptimeStrip :beats="spark.beats" :hour-start="hourStart" :uptime-pct="spark.uptime_pct" show-pct />
      </div>
      <div class="ptrend-block right" @click.stop="hasLatSpark ? emit('latency', s) : emit('open', s)">
        <span class="muted xs">{{ hasLatSpark ? '6h 延迟趋势' : '6h 带宽趋势' }}</span>
        <MiniSparkline
          :values="hasLatSpark ? spark.lat : spark.net"
          :losses="hasLatSpark ? spark.loss : []"
          :mode="hasLatSpark ? 'latency' : 'net'"
          :width="112"
          :height="18"
        />
      </div>
    </div>

    <footer class="pcard-foot">
      <div class="pcard-lat" @click.stop="emit('latency', s)">
        <template v-if="carriers.length">
          <span v-for="c in carriers" :key="c.key" :class="['lat-pill', c.cls]" :title="c.tip">
            {{ c.short }} {{ c.timeout ? '超时' : Math.round(c.avg) + 'ms' }}<template v-if="!c.timeout && c.loss >= 1"> · {{ lossText(c.loss) }}</template>
          </span>
        </template>
        <span v-else class="muted small">暂无回程延迟</span>
      </div>
      <div class="pcard-acts" @click.stop>
        <button class="qbtn" title="回程延迟曲线" aria-label="回程延迟曲线" @click="emit('latency', s)">
          <Icon d="M3 12h4l3-7 4 14 3-7h4" :size="14" />
        </button>
        <button class="qbtn" title="Web 终端" aria-label="Web 终端" :disabled="!s.online" @click="emit('shell', s)">
          <Icon d="M4 17l6-6-6-6 M12 19h8" :size="14" />
        </button>
        <button class="qbtn" title="一键诊断" aria-label="一键诊断" :disabled="!s.online" @click="emit('diagnose', s)">
          <Icon d="M9 12l2 2 4-4 M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z" :size="14" />
        </button>
      </div>
    </footer>
  </article>
</template>

<style scoped>
.pcard {
  background: #fff;
  border: 1px solid var(--c-border);
  border-radius: 8px;
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 11px;
  cursor: pointer;
  transition: border-color .15s, box-shadow .15s;
}
.pcard:hover { border-color: var(--c-border-strong); box-shadow: 0 2px 10px rgba(15, 23, 42, 0.04); }
.pcard.tone-bad { border-left: 3px solid var(--c-danger); }
.pcard.tone-warn { border-left: 3px solid var(--c-warning); }
.pcard-head { display: flex; align-items: flex-start; gap: 10px; }
.pcard-title { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 3px; }
.pcard-name-row { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.pcard-name { font-weight: 600; font-size: 14px; color: var(--c-text); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pcard-name:hover { color: var(--c-primary); }
.pcard-spec { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pcard-status { display: flex; flex-direction: column; align-items: flex-end; gap: 4px; flex: none; }
.tag.mini { height: 18px; padding: 0 6px; font-size: 11px; }
.pcard-bars { display: flex; flex-direction: column; gap: 6px; }
.pbar { display: grid; grid-template-columns: 32px 1fr 40px 84px; align-items: center; gap: 8px; font-size: 12px; }
.pbar-lbl { color: var(--c-muted); }
.pbar-track { height: 5px; border-radius: 3px; background: var(--c-surface); overflow: hidden; }
.pbar-fill { height: 100%; border-radius: 3px; transition: width .25s ease; }
.pbar-val { text-align: right; font-size: 12px; font-variant-numeric: tabular-nums; }
.pbar-sub { text-align: right; font-size: 11px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.pcard-net { display: flex; align-items: center; gap: 12px; padding-top: 8px; border-top: 1px solid var(--c-border); font-size: 12.5px; font-variant-numeric: tabular-nums; }
.pcard-net b { color: var(--c-muted); font-weight: 500; margin-right: 2px; }
.pcard-quota { display: flex; flex-direction: column; gap: 4px; }
.pcard-quota-row { display: flex; justify-content: space-between; align-items: center; }
.pcard-trends { margin-top: auto; display: flex; align-items: flex-end; justify-content: space-between; gap: 10px; padding-top: 8px; border-top: 1px solid var(--c-border); }
.ptrend-block { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.ptrend-block.right { align-items: flex-end; cursor: pointer; }
.xs { font-size: 11px; line-height: 1.2; }
.pcard-foot { display: flex; align-items: center; gap: 8px; padding-top: 8px; border-top: 1px solid var(--c-border); }
.pcard-lat { flex: 1; min-width: 0; display: flex; align-items: center; gap: 5px; flex-wrap: wrap; }
.lat-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: 4px;
  font-size: 11.5px;
  font-family: var(--mono);
  font-variant-numeric: tabular-nums;
  background: var(--c-surface);
  color: var(--c-text-2);
}
.lat-pill.ok { background: var(--c-primary-soft); color: var(--c-primary); }
.lat-pill.warn { background: var(--c-warning-soft); color: var(--c-warning); }
.lat-pill.bad { background: var(--c-danger-soft); color: var(--c-danger); }
.pcard-acts { display: flex; align-items: center; gap: 4px; flex: none; }
.qbtn {
  width: 26px;
  height: 26px;
  border-radius: 5px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--c-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background .12s, color .12s, border-color .12s;
}
.qbtn:hover:not(:disabled) { background: var(--c-surface); border-color: var(--c-border); color: var(--c-text); }
.qbtn:disabled { opacity: 0.35; cursor: not-allowed; }
.bad-text { color: var(--c-danger); }
.warn-text { color: var(--c-warning); }
</style>
