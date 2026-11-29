<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NButton, NSelect, NInput } from 'naive-ui'
import { api } from '../../api'
import { loadServers, ui } from '../../store'
import { run } from '../../helpers'
import { dt, ago } from '../../format'
import TaskLog from '../../components/TaskLog.vue'
import ToolResult from '../../components/ToolResult.vue'

const props = defineProps({
  server: { type: Number, default: null },
  sv: { type: Object, default: null },
  serverOpts: { type: Array, required: true },
})
const route = useRoute()
const router = useRouter()

const toolDefs = [
  { id: 'diagnose', name: '一键诊断', desc: 'Xray、端口、防火墙、三网回程、出站、时钟、DNS 与网络优化' },
  { id: 'unlock', name: '解锁检测', desc: 'Netflix、Disney+、YouTube、ChatGPT、Claude、Gemini、TikTok' },
  { id: 'ip_quality', name: 'IP 质量', desc: 'ASN、ISP、反向解析、风险分、多源信誉与黑名单' },
  { id: 'trace', name: '回程路由', desc: '三网并发回程追踪，识别 CN2 GIA / CMIN2 / 9929 / 4837 与跳点延迟' },
  { id: 'speedtest', name: '测速', desc: 'Cloudflare 单线程 / 多线程上下行带宽、延迟与抖动' },
  { id: 'reality_scan', name: 'Reality 目标扫描', desc: '检测 TLS 1.3 + H2 + X25519 / PQ 握手与 CDN 识别' },
  { id: 'net_status', name: '网络状态', desc: '拥塞控制、运行网卡队列与 30+ 项 sysctl 实时值' },
  { id: 'iperf', name: 'iperf3 互测', desc: '测试两台 VPS 之间多线程下载 / 上传 / 双向吞吐与重传' },
]

const iperfModes = [
  { label: '下载（对端 → 本机）', value: 'download' },
  { label: '上传（本机 → 对端）', value: 'upload' },
  { label: '双向并发', value: 'both' },
]
const iperfStreamsOpts = [
  { label: '1 线程', value: 1 },
  { label: '4 线程', value: 4 },
  { label: '8 线程', value: 8 },
]

const selected = ref(toolDefs.some((t) => t.id === route.query.tool) ? String(route.query.tool) : 'diagnose')
const selectedDef = computed(() => toolDefs.find((t) => t.id === selected.value) || toolDefs[0])
watch(selected, (t) => router.replace({ query: { ...route.query, tool: t, run: undefined } }))

const runs = ref({})
const latest = ref({})
const iperfTo = ref(null)
const iperfMode = ref('download')
const iperfStreams = ref(4)
const realityCands = ref('')
let latestAbort = null

async function loadLatest() {
  latestAbort?.abort()
  if (!props.server) { latest.value = {}; return }
  const ac = new AbortController()
  latestAbort = ac
  const sid = props.server
  const r = await api.get(`/servers/${sid}/tool-results`, { signal: ac.signal }).catch(() => null)
  if (ac.signal.aborted || props.server !== sid) return
  latest.value = r || {}
}
watch(() => props.server, () => { runs.value = {}; loadLatest() }, { immediate: true })
onMounted(() => {
  if (route.query.run && props.sv?.online && selected.value !== 'iperf') runTool(selected.value)
})
onBeforeUnmount(() => latestAbort?.abort())

const isRunning = (tool) => runs.value[tool]?.status === 'running'
function startRun(tool, task) { runs.value = { ...runs.value, [tool]: { task, status: 'running', data: null } } }
async function runTool(tool, args) {
  if (!props.server || isRunning(tool)) return
  const r = await run(() => api.post(`/servers/${props.server}/tools/${tool}`, args || {}))
  if (r) startRun(tool, r.task_id)
}
async function runIperf() {
  if (!iperfTo.value) { ui.message.warning('选择对端'); return }
  if (isRunning('iperf')) return
  const r = await run(() => api.post('/tools/iperf', {
    from: props.server, to: iperfTo.value, mode: iperfMode.value, streams: iperfStreams.value,
  }))
  if (r) startRun('iperf', r.task_id)
}
function execSelected() {
  if (selected.value === 'iperf') runIperf()
  else if (selected.value === 'reality_scan') runTool('reality_scan', realityCands.value.trim() ? { candidates: realityCands.value.trim() } : {})
  else runTool(selected.value)
}
async function onDone(tool, status) {
  const cur = runs.value[tool]
  if (!cur) return
  const task = cur.task
  const t = await api.get(`/tasks/${task}`).catch(() => null)
  if (runs.value[tool]?.task !== task) return
  runs.value = { ...runs.value, [tool]: { ...cur, status, data: t?.data ?? null } }
  if (status === 'success' || status === 'finished') loadLatest()
  if (tool === 'net_status') loadServers().catch(() => {})
}

// Compute a concise status dot ('ok' | 'warn' | 'bad' | 'off') for each tool row.
function toolDot(id) {
  if (isRunning(id)) return 'warn'
  if (id === 'net_status') {
    const cc = props.sv?.system?.congestion
    if (!cc) return 'off'
    return cc === 'bbr' ? 'ok' : 'warn'
  }
  const l = latest.value[id]
  if (!l) return 'off'
  const s = l.summary || ''
  if (id === 'diagnose') return s.startsWith('异常') ? 'bad' : 'ok'
  if (id === 'unlock') return s === '均未解锁' ? 'bad' : 'ok'
  if (id === 'ip_quality') {
    const rm = s.match(/风险\s*(\d+)/)
    const bm = s.match(/黑名单\s*(\d+)/)
    if ((bm && Number(bm[1]) > 0) || (rm && Number(rm[1]) >= 66)) return 'bad'
    if (rm && Number(rm[1]) >= 33) return 'warn'
    return 'ok'
  }
  if (id === 'reality_scan') {
    const m = s.match(/^(\d+)\//)
    return m && Number(m[1]) === 0 ? 'warn' : 'ok'
  }
  return 'ok'
}

function toolSub(t) {
  if (t.id === 'net_status' && props.sv?.system?.congestion) {
    const q = props.sv.system.live_qdisc || props.sv.system.qdisc || '—'
    return `${props.sv.system.congestion} · ${q}${props.sv.system.net_tuned ? ' · 已调优' : ''}`
  }
  if (latest.value[t.id]?.summary) return latest.value[t.id].summary
  return t.id === 'iperf' ? `测 ${props.sv?.name || '本机'} 到另一台 VPS 的吞吐` : t.desc
}

const sel = computed(() => runs.value[selected.value])
const shown = computed(() => {
  const r = sel.value
  if (r?.status === 'running') return null
  if (r?.data) return { data: r.data, fresh: true }
  const l = latest.value[selected.value]
  return l ? { data: l.data, ts: l.ts, failed: !!r } : null
})
</script>

<template>
  <div class="tools-grid">
    <nav class="tool-rail" aria-label="检测工具">
      <button
        v-for="t in toolDefs"
        :key="t.id"
        type="button"
        :class="['t-item', { on: selected === t.id }]"
        @click="selected = t.id"
      >
        <div class="t-row">
          <span :class="['dot', toolDot(t.id)]" />
          <span class="t-name">{{ t.name }}</span>
          <span class="spacer" />
          <span v-if="isRunning(t.id)" class="t-meta warn-text">运行中</span>
          <span v-else-if="latest[t.id]" class="t-meta">{{ ago(latest[t.id].ts) }}</span>
          <span v-else-if="t.id === 'net_status' && sv?.system?.congestion" class="t-meta">实时</span>
        </div>
        <div :class="['t-sub', latest[t.id]?.summary || (t.id === 'net_status' && sv?.system?.congestion) ? 'has-val' : '']">
          {{ toolSub(t) }}
        </div>
      </button>
    </nav>

    <div class="card s-card out">
      <div class="out-head">
        <div class="out-title">
          <div class="out-title-row">
            <h3>{{ selectedDef.name }}</h3>
            <span v-if="sv?.name" class="tag">{{ sv.name }}</span>
            <span v-if="shown && !shown.fresh" class="small muted">
              {{ shown.failed ? '本次失败，显示上次结果' : '上次' }} · {{ dt(shown.ts) }}（{{ ago(shown.ts) }}）
            </span>
            <span v-else-if="shown?.fresh" class="tag ok">刚刚完成</span>
          </div>
          <p class="out-desc">{{ selectedDef.desc }}</p>
        </div>
        <div class="out-acts">
          <n-button
            v-if="selected === 'net_status'"
            size="small"
            @click="router.push({ name: 'tools', query: { server: props.server, tab: 'bbr' } })"
          >
            前往网络优化
          </n-button>
          <n-button
            type="primary"
            size="small"
            :loading="isRunning(selected)"
            :disabled="!sv?.online || isRunning(selected)"
            @click="execSelected"
          >
            {{ isRunning(selected) ? '执行中' : shown ? '重新执行' : '执行' }}
          </n-button>
        </div>
      </div>

      <!-- Contextual options bar for tools that accept parameters -->
      <div v-if="selected === 'iperf'" class="param-bar">
        <n-select
          v-model:value="iperfTo"
          size="small"
          :options="serverOpts.filter((o) => o.value !== server)"
          placeholder="选择对端服务器"
          style="width: 190px"
        />
        <n-select v-model:value="iperfMode" size="small" :options="iperfModes" style="width: 170px" />
        <n-select v-model:value="iperfStreams" size="small" :options="iperfStreamsOpts" style="width: 100px" />
      </div>
      <div v-else-if="selected === 'reality_scan'" class="param-bar">
        <n-input
          v-model:value="realityCands"
          size="small"
          clearable
          placeholder="自定义候选域名（逗号或换行分隔）；留空扫描内置 16 个目标"
          style="flex: 1; min-width: 240px"
          @keyup.enter="execSelected"
        />
      </div>

      <div class="out-body">
        <template v-for="(r, t) in runs" :key="r.task">
          <details v-if="toolDefs.some((d) => d.id === t)" v-show="t === selected" class="log" :open="r.status === 'running' || !r.data">
            <summary class="small muted">执行日志</summary>
            <task-log :task-id="r.task" height="280px" @done="(st) => onDone(t, st)" />
          </details>
        </template>
        <tool-result v-if="shown" :tool="selected" :data="shown.data" />
        <div v-else-if="!sel" class="empty">
          {{
            !sv?.online
              ? '当前服务器离线，恢复在线后可执行检测'
              : selected === 'iperf'
                ? '选择对端服务器与方向后点「执行」'
                : selected === 'net_status'
                  ? '点「执行」读取当前内核与活动网卡网络参数'
                  : '还没有检测记录，点右上角「执行」开始检测'
          }}
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.tools-grid {
  display: grid;
  grid-template-columns: 300px minmax(0, 1fr);
  gap: 16px;
  align-items: start;
}
.tool-rail {
  background: #fff;
  border: 1px solid var(--c-border);
  border-radius: 6px;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}
.t-item {
  text-align: left;
  font: inherit;
  color: inherit;
  background: transparent;
  border: 0;
  border-top: 1px solid var(--c-border);
  padding: 11px 14px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  cursor: pointer;
  transition: background-color .15s;
}
.t-item:first-child { border-top: 0; }
.t-item:hover { background: var(--c-bg); }
.t-item:focus-visible { outline: 2px solid var(--c-primary); outline-offset: -2px; }
.t-item.on {
  background: var(--c-primary-soft);
  box-shadow: inset 3px 0 0 var(--c-primary);
}
.t-row { display: flex; align-items: center; gap: 8px; min-width: 0; }
.t-name { font-size: 13.5px; font-weight: 600; color: var(--c-text); }
.t-item.on .t-name { color: var(--c-primary-hover); }
.t-meta { font-size: 11.5px; color: var(--c-muted); white-space: nowrap; font-variant-numeric: tabular-nums; }
.t-sub {
  font-size: 12px;
  color: var(--c-muted);
  padding-left: 16px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.t-sub.has-val { color: var(--c-text-2); }
.warn-text { color: var(--c-warning); }

.out-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 16px 0 12px;
  border-bottom: 1px solid var(--c-border);
}
.out-title { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.out-title-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.out-title-row h3 { margin: 0; font-size: 16px; font-weight: 600; }
.out-desc { margin: 0; font-size: 12.5px; color: var(--c-muted); line-height: 1.5; }
.out-acts { display: flex; align-items: center; gap: 8px; flex: none; }

.param-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  padding: 12px 0;
  border-bottom: 1px solid var(--c-border);
}
.out-body { display: flex; flex-direction: column; gap: 14px; padding: 14px 0 18px; }
.log > summary { cursor: pointer; user-select: none; padding: 2px 0; }
.log[open] > summary { margin-bottom: 8px; }

@media (max-width: 900px) {
  .tools-grid { grid-template-columns: 1fr; }
  .tool-rail { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .t-item { border-top: 1px solid var(--c-border); border-right: 1px solid var(--c-border); }
  .t-item:nth-child(-n+2) { border-top: 0; }
  .t-item:nth-child(2n) { border-right: 0; }
}
@media (max-width: 520px) {
  .tool-rail { grid-template-columns: 1fr; }
  .t-item { border-right: 0; }
  .t-item:nth-child(2) { border-top: 1px solid var(--c-border); }
}
</style>
