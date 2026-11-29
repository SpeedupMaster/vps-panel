<script>
export default { name: 'Overview' }
</script>
<script setup>
import { ref, computed, watch, onMounted, onActivated, onDeactivated, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { NButton, NInput, NSelect, NProgress } from 'naive-ui'
import { api } from '../api'
import { state, loadServers, on, refreshAlertCount } from '../store'
import { run } from '../helpers'
import { bytes, rate, pct, ago, dur, date, daysUntil, latClass, lossText, sevClass } from '../format'
import AddServer from '../components/AddServer.vue'
import Icon from '../components/Icon.vue'
import RegionBadge from '../components/RegionBadge.vue'
import ServerProbeCard from '../components/ServerProbeCard.vue'
import MiniSparkline from '../components/MiniSparkline.vue'
import UptimeStrip from '../components/UptimeStrip.vue'

const router = useRouter()
const ov = ref(null)
const sparks = ref({ hour_start: 0, servers: {} })
let sparksAt = 0
const q = ref('')
const group = ref('')
const onlyIssue = ref(false)
const sortBy = ref('status')
const sortDir = ref('asc')
const viewMode = ref(loadViewMode())
const rightTab = ref('latency')
const adding = ref(false)
const acking = ref({})

function loadViewMode() {
  try {
    return localStorage.getItem('ov_view') === 'cards' ? 'cards' : 'table'
  } catch { return 'table' }
}
watch(viewMode, (v) => {
  try { localStorage.setItem('ov_view', v) } catch { /* ignore */ }
})

function loadDismissed() {
  try {
    const v = JSON.parse(sessionStorage.getItem('ov_dismissed') || '{}')
    return v && typeof v === 'object' ? v : {}
  } catch { return {} }
}
const dismissed = ref(loadDismissed())

async function loadSparklines(force = false) {
  if (!force && Date.now() - sparksAt < 60000) return
  sparksAt = Date.now()
  try {
    const r = await api.get('/overview/sparklines')
    if (r && r.servers) sparks.value = r
  } catch { /* non-fatal */ }
}
function sparkFor(id) {
  const m = sparks.value?.servers
  return m ? (m[id] || m[String(id)] || null) : null
}

async function load() {
  const r = await run(() => api.get('/overview'))
  if (r) ov.value = r
  loadServers().catch(() => {})
  loadSparklines()
}
let timer = null
let offAlert = null
let alertTimer = null
function startLive() {
  if (!timer) timer = setInterval(() => { if (!document.hidden) load() }, 60000)
  if (!offAlert) offAlert = on('alert', () => { clearTimeout(alertTimer); alertTimer = setTimeout(load, 500) })
}
function stopLive() {
  if (timer) { clearInterval(timer); timer = null }
  if (offAlert) { offAlert(); offAlert = null }
  if (alertTimer) { clearTimeout(alertTimer); alertTimer = null }
}
onMounted(() => { load(); startLive() })
onActivated(() => { startLive(); if (ov.value) load() })
onDeactivated(stopLive)
onBeforeUnmount(stopLive)

const CARRIERS = [
  { key: 'telecom', short: '电', full: '电信' },
  { key: 'unicom', short: '联', full: '联通' },
  { key: 'mobile', short: '移', full: '移动' },
]

const groups = computed(() => [
  { label: '全部分组', value: '' },
  ...[...new Set(state.servers.map((s) => s.group).filter(Boolean))].map((g) => ({ label: g, value: g })),
])
const sorts = [
  { label: '状态优先', value: 'status' },
  { label: '回程延迟', value: 'latency' },
  { label: '实时网速', value: 'net' },
  { label: 'CPU 占用', value: 'cpu' },
  { label: '内存占用', value: 'mem' },
  { label: '磁盘占用', value: 'disk' },
  { label: '本周期流量', value: 'traffic' },
  { label: '名称', value: 'name' },
]
const DEFAULT_DIR = { status: 'asc', name: 'asc', cpu: 'desc', mem: 'desc', disk: 'desc', net: 'desc', latency: 'desc', traffic: 'desc' }

function setSort(key) {
  if (sortBy.value === key) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  } else {
    sortBy.value = key
    sortDir.value = DEFAULT_DIR[key] || 'desc'
  }
}
function onSortSelect(key) {
  sortBy.value = key
  sortDir.value = DEFAULT_DIR[key] || 'desc'
}

const firingByServer = computed(() => ov.value?.firing_by_server || {})
function firingCount(id) { return Number(firingByServer.value[id] || firingByServer.value[String(id)] || 0) }

function memPct(s) { const t = s.system?.mem_total; return t ? (s.latest?.mem_used || 0) / t * 100 : null }
function diskPct(s) { const t = s.system?.disk_total; return t ? (s.latest?.disk_used || 0) / t * 100 : null }
function netTotal(s) { return s.online ? (s.latest?.net_in || 0) + (s.latest?.net_out || 0) : -1 }

function carrierList(s) {
  const bh = s.backhaul || {}
  return CARRIERS.map((c) => {
    const st = bh[c.key]
    if (!st) return null
    const timeout = st.avg < 0 || st.loss >= 100
    const cls = timeout || st.loss > 20 ? 'bad' : st.loss >= 1 ? 'warn' : latClass(st.avg)
    return {
      key: c.key,
      short: c.short,
      full: c.full,
      timeout,
      avg: st.avg,
      loss: st.loss,
      jitter: st.jitter,
      ts: st.ts,
      cls,
    }
  }).filter(Boolean)
}

function backhaulScore(s) {
  const cs = carrierList(s)
  if (!cs.length) return s.backhaul_ms > 0 ? s.backhaul_ms : -1
  let worstLoss = 0
  let sum = 0
  let n = 0
  for (const c of cs) {
    if (c.loss > worstLoss) worstLoss = c.loss
    if (!c.timeout && c.avg > 0) { sum += c.avg; n++ }
  }
  if (n === 0) return 9999 // all timed out
  return sum / n + (worstLoss >= 20 ? 1000 : worstLoss >= 5 ? 200 : 0)
}

function hasIssue(s) {
  if (!s.online || s.blocked || s.status === 'suspect') return true
  if (firingCount(s.id) > 0) return true
  if (s.mode === 'node' && (!s.xray_running || s.xray_drift)) return true
  const cs = carrierList(s)
  return cs.some((c) => c.timeout || c.loss >= 10 || c.avg >= 250)
}

const issueCount = computed(() => state.servers.filter(hasIssue).length)

const rank = { offline: 0, suspect: 1, pending: 2, online: 3 }
const list = computed(() => {
  const kw = q.value.trim().toLowerCase()
  const l = state.servers.filter((s) =>
    (!group.value || s.group === group.value) &&
    (!onlyIssue.value || hasIssue(s)) &&
    (!kw || [s.name, s.ipv4, s.ipv6, s.region, s.tags, s.provider, s.group].join(' ').toLowerCase().includes(kw)))
  const mul = sortDir.value === 'asc' ? 1 : -1
  const by = {
    status: (a, b) => (
      (rank[a.status] ?? 9) - (rank[b.status] ?? 9) ||
      (Number(b.blocked) - Number(a.blocked)) ||
      (firingCount(b.id) - firingCount(a.id)) ||
      (a.sort - b.sort)
    ) * mul,
    name: (a, b) => a.name.localeCompare(b.name) * mul,
    cpu: (a, b) => ((a.online ? (a.latest?.cpu ?? -1) : -1) - (b.online ? (b.latest?.cpu ?? -1) : -1)) * mul,
    mem: (a, b) => ((a.online ? (memPct(a) ?? -1) : -1) - (b.online ? (memPct(b) ?? -1) : -1)) * mul,
    disk: (a, b) => ((diskPct(a) ?? -1) - (diskPct(b) ?? -1)) * mul,
    net: (a, b) => (netTotal(a) - netTotal(b)) * mul,
    latency: (a, b) => (backhaulScore(a) - backhaulScore(b)) * mul,
    traffic: (a, b) => ((a.usage?.counted || 0) - (b.usage?.counted || 0)) * mul,
  }
  return [...l].sort(by[sortBy.value] || by.status)
})

const offline = computed(() => state.servers.filter((s) => s.status === 'offline'))
const blocked = computed(() => state.servers.filter((s) => s.blocked && !dismissed.value['b' + s.id]))
const online = computed(() => state.servers.filter((s) => s.online).length)

// Live cluster-wide telemetry computed directly from SSE-updated state.servers
const liveNet = computed(() => {
  let up = 0, down = 0, tcp = 0, udp = 0
  for (const s of state.servers) {
    if (!s.online || !s.latest) continue
    up += s.latest.net_out || 0
    down += s.latest.net_in || 0
    tcp += s.latest.tcp || 0
    udp += s.latest.udp || 0
  }
  return { up, down, tcp, udp }
})

const sevCount = computed(() => {
  if (ov.value && typeof ov.value.alerts_critical === 'number') {
    return { critical: ov.value.alerts_critical, warning: ov.value.alerts_warning || 0 }
  }
  const c = { critical: 0, warning: 0 }
  for (const a of ov.value?.recent_alerts || []) if (a.status === 'firing' && c[a.severity] !== undefined) c[a.severity]++
  return c
})

const expiringSummary = computed(() => {
  const list = ov.value?.expiring || []
  if (!list.length) return { text: `${state.servers.length} 台 · 无近期到期`, urgent: false }
  const first = list[0]
  const urgent = first.days <= 7
  const suffix = list.length > 1 ? ` 等 ${list.length} 台` : ''
  return {
    text: `${state.servers.length} 台 · ${first.days < 0 ? '已过期' : `${first.days} 天到期`}${suffix}`,
    urgent,
  }
})

// Right-column Backhaul Quality overview (worst latency / loss first)
const backhaulRanking = computed(() => {
  return state.servers
    .filter((s) => s.online && (carrierList(s).length > 0 || s.backhaul_ms > 0))
    .map((s) => {
      const cs = carrierList(s)
      const okVals = cs.filter((c) => !c.timeout && c.avg > 0).map((c) => c.avg)
      const avg = okVals.length ? okVals.reduce((a, b) => a + b, 0) / okVals.length : (s.backhaul_ms > 0 ? s.backhaul_ms : -1)
      const maxLoss = cs.length ? Math.max(...cs.map((c) => c.loss || 0)) : 0
      const allLost = cs.length > 0 && okVals.length === 0
      const cls = allLost || maxLoss > 20 ? 'bad' : maxLoss >= 1 ? 'warn' : latClass(avg)
      return { id: s.id, name: s.name, cc: s.country_code, avg, maxLoss, allLost, cls, score: backhaulScore(s) }
    })
    .sort((a, b) => b.score - a.score)
    .slice(0, 8)
})
const maxLatencyBar = computed(() => Math.max(300, ...backhaulRanking.value.map((x) => (x.avg > 0 ? x.avg : 0))))

const shareTotal = computed(() => (ov.value?.traffic_share || []).reduce((a, b) => a + b.used, 0))

function dismiss(id) {
  dismissed.value['b' + id] = Date.now()
  try { sessionStorage.setItem('ov_dismissed', JSON.stringify(dismissed.value)) } catch { /* ignore */ }
}
function statusText(s) { return { online: '在线', offline: '离线', suspect: '不稳定', pending: '待安装' }[s.status] || s.status }
function statusClass(s) { return s.blocked ? 'bad' : { online: 'ok', offline: 'bad', suspect: 'warn' }[s.status] || 'off' }
function barColor(p) { return p == null ? '#cbd5e1' : p >= 90 ? '#b4233a' : p >= 75 ? '#b8650a' : '#0f7b45' }
function textTone(p) { return p == null ? '' : p >= 90 ? 'bad-text' : p >= 75 ? 'warn-text' : '' }
function latBarColor(cls) { return cls === 'bad' ? '#b4233a' : cls === 'warn' ? '#b8650a' : '#0f7b45' }
const money = (v, cur) => (cur === 'CNY' ? '¥' : cur === 'USD' ? '$' : cur === 'EUR' ? '€' : cur === 'GBP' ? '£' : cur === 'CAD' ? 'C$' : '') + Number(v || 0).toFixed(0)

function specLine(s) {
  const parts = []
  const role = s.mode === 'probe'
    ? '探针'
    : [s.cap_reality && 'Reality', s.cap_landing && 'SS 落地'].filter(Boolean).join(' + ')
  if (role) parts.push(role)
  const sys = s.system || {}
  const hw = [sys.cpu_cores ? `${sys.cpu_cores}C` : '', sys.mem_total ? bytes(sys.mem_total, 0).replace(' ', '') : ''].filter(Boolean).join(' ')
  if (hw) parts.push(hw)
  if (sys.congestion) parts.push(sys.congestion.toUpperCase())
  if (s.group) parts.push(s.group)
  return parts.join(' · ')
}
function nodeTitle(s) {
  const sys = s.system || {}
  const lines = [s.name]
  if (s.ipv4) lines.push(`IPv4: ${s.ipv4}`)
  if (s.ipv6) lines.push(`IPv6: ${s.ipv6}`)
  if (sys.os) lines.push(`系统: ${sys.os}`)
  if (s.mode === 'node') lines.push(`Xray: ${s.xray_running ? (s.xray_version || '运行中') : '未运行'}${s.xray_drift ? '（配置漂移）' : ''}`)
  if (s.expire_at) lines.push(`到期: ${date(s.expire_at)}`)
  return lines.join('\n')
}
function memDiskTitle(s) {
  const lines = []
  if (s.online && s.system?.mem_total) {
    lines.push(`内存 ${bytes(s.latest?.mem_used)} / ${bytes(s.system.mem_total)} (${pct(memPct(s))})`)
    if (s.system.swap_total) lines.push(`Swap ${bytes(s.latest?.swap_used)} / ${bytes(s.system.swap_total)}`)
  }
  if (s.system?.disk_total) {
    lines.push(`磁盘 ${bytes(s.latest?.disk_used)} / ${bytes(s.system.disk_total)} (${pct(diskPct(s))})`)
  }
  return lines.join('\n')
}
function backhaulTitle(s) {
  const cs = carrierList(s)
  if (!cs.length) return '暂无国内三网回程探测数据'
  return cs.map((c) => c.timeout
    ? `${c.full}: 超时 (丢包 ${lossText(c.loss)})`
    : `${c.full}: ${Math.round(c.avg)} ms · 抖动 ${Math.round(c.jitter || 0)} ms · 丢包 ${lossText(c.loss)}`).join('\n') + '\n点击查看完整延迟曲线'
}

function open(s) { router.push({ name: 'server', params: { id: s.id } }) }
function openLatency(s) { router.push({ name: 'latency', query: { server: s.id } }) }
function openShell(s) { router.push({ name: 'tools', query: { server: s.id, tab: 'shell' } }) }
function openDiagnose(s) { router.push({ name: 'tools', query: { server: s.id, tool: 'diagnose' } }) }

function openAlert(a) {
  if (a.server_id) {
    if (a.kind === 'backhaul_latency' || a.kind === 'backhaul_loss') {
      router.push({ name: 'latency', query: { server: a.server_id } })
    } else {
      router.push({ name: 'server', params: { id: a.server_id } })
    }
    return
  }
  router.push({ name: 'alerts' })
}
async function ackAlert(a) {
  if (acking.value[a.id]) return
  acking.value = { ...acking.value, [a.id]: true }
  try {
    const r = await run(() => api.post(`/alerts/events/${a.id}/ack`), '已确认')
    if (r) {
      a.acked = true
      refreshAlertCount()
    }
  } finally {
    const next = { ...acking.value }
    delete next[a.id]
    acking.value = next
  }
}
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div class="ph">
        <div class="row" style="gap: 10px">
          <h1>总览</h1>
          <span :class="['live-pill', state.live ? 'on' : 'off']" :title="state.live ? 'SSE 实时遥测已连接' : '正在重连实时推送'">
            <span :class="['live-dot', state.live ? 'on' : 'off']" />{{ state.live ? '实时' : '连接中' }}
          </span>
        </div>
        <p class="page-desc">实时监控服务器资源、全网带宽、三网回程质量与告警。</p>
      </div>
      <span class="spacer" />
      <n-input v-model:value="q" placeholder="搜索名称 / IP / 标签" clearable class="hide-mobile" style="width: 220px" />
      <n-button type="primary" @click="adding = true">添加服务器</n-button>
    </div>

    <div class="stats">
      <div class="card stat">
        <span class="muted small">在线</span>
        <b>{{ online }}<small> / {{ state.servers.length }}</small></b>
        <span v-if="offline.length" class="small bad-text">{{ offline[0].name }} 离线 {{ ago(offline[0].last_seen_at).replace('前', '') }}{{ offline.length > 1 ? ` 等 ${offline.length} 台` : '' }}</span>
        <span v-else class="muted small">{{ ov ? `${ov.nodes} 节点 · ${ov.probes} 探针` : '' }}</span>
      </div>

      <div class="card stat">
        <span class="muted small">全网实时带宽</span>
        <div class="bw-val mono">
          <span><i>↑</i> {{ rate(liveNet.up) }}</span>
          <span><i>↓</i> {{ rate(liveNet.down) }}</span>
        </div>
        <span class="muted small mono">TCP {{ liveNet.tcp }} · UDP {{ liveNet.udp }}</span>
      </div>

      <div class="card stat">
        <span class="muted small">本周期流量（网卡合计）</span>
        <b>{{ ov ? bytes(ov.traffic_up + ov.traffic_down) : '—' }}</b>
        <span class="muted small" v-if="ov">↑ {{ bytes(ov.traffic_up) }} · ↓ {{ bytes(ov.traffic_down) }}</span>
      </div>

      <div class="card stat clickable" role="button" tabindex="0" @click="router.push({ name: 'alerts' })" @keydown.enter="router.push({ name: 'alerts' })" @keydown.space.prevent="router.push({ name: 'alerts' })">
        <span class="muted small">未处理告警</span>
        <b :class="{ 'bad-text': ov?.alerts_firing }">{{ ov?.alerts_firing ?? '—' }}</b>
        <span class="muted small">{{ sevCount.critical }} 严重 · {{ sevCount.warning }} 警告</span>
      </div>

      <div class="card stat">
        <span class="muted small">月度花费与到期</span>
        <b>{{ ov ? money(ov.monthly_cost, ov.currency) : '—' }}<small> / 月</small></b>
        <span :class="['small', expiringSummary.urgent ? 'bad-text' : 'muted']">{{ expiringSummary.text }}</span>
      </div>
    </div>

    <div v-for="s in blocked" :key="s.id" class="banner" role="alert">
      <span><b>{{ s.name }} 疑似 IP 被封</b>：对国内回程目标连续多轮不可达，同时段其他 VPS 正常。相关线路已从订阅中剔除（如已开启）。</span>
      <span class="spacer" />
      <n-button size="small" @click="openDiagnose(s)">查看诊断</n-button>
      <n-button size="small" quaternary @click="dismiss(s.id)">忽略</n-button>
    </div>

    <section class="l-sec">
      <div class="sec-head">
        <div class="s-head">
          <h2>服务器探针</h2>
          <p>{{ state.serversLoaded ? (q || group || onlyIssue ? `筛选出 ${list.length} 台，共 ${state.servers.length} 台。` : `共 ${state.servers.length} 台。`) : '' }}点击表头排序，点击回程延迟直达延迟曲线。</p>
        </div>
        <span class="spacer" />
        <div class="seg" role="group" aria-label="异常筛选">
          <button type="button" :class="{ on: !onlyIssue }" :aria-pressed="!onlyIssue" @click="onlyIssue = false">全部</button>
          <button type="button" :class="{ on: onlyIssue, 'has-warn': issueCount > 0 }" :aria-pressed="onlyIssue" @click="onlyIssue = true">
            异常<span v-if="issueCount" class="seg-cnt">{{ issueCount }}</span>
          </button>
        </div>
        <n-input v-model:value="q" placeholder="搜索" clearable class="only-mobile" style="width: 112px" />
        <n-select v-model:value="group" :options="groups" aria-label="分组" size="small" style="width: 108px" />
        <n-select :value="sortBy" :options="sorts" aria-label="排序" size="small" style="width: 108px" @update:value="onSortSelect" />
        <div class="seg hide-mobile" role="group" aria-label="视图切换">
          <button type="button" :class="{ on: viewMode === 'table' }" :aria-pressed="viewMode === 'table'" title="表格视图" @click="viewMode = 'table'">表格</button>
          <button type="button" :class="{ on: viewMode === 'cards' }" :aria-pressed="viewMode === 'cards'" title="探针卡片视图" @click="viewMode = 'cards'">卡片</button>
        </div>
      </div>

      <div v-if="!state.serversLoaded" class="card empty">加载中…</div>
      <div v-else-if="!state.servers.length" class="card empty">
        还没有服务器。<button class="link-btn" @click="adding = true">添加第一台</button>
      </div>
      <div v-else-if="!list.length" class="card empty">
        没有符合当前筛选条件的服务器。<button class="link-btn" @click="q = ''; group = ''; onlyIssue = false">重置筛选</button>
      </div>
      <template v-else>
        <!-- Desktop Table View -->
        <div v-if="viewMode === 'table'" class="card s-card hide-mobile">
          <div class="table-wrap">
            <table class="plain hover probe-table">
              <thead>
                <tr>
                  <th class="sortable" @click="setSort('name')">节点<span v-if="sortBy === 'name'" class="s-arr">{{ sortDir === 'asc' ? '▲' : '▼' }}</span></th>
                  <th class="sortable" @click="setSort('status')">状态 / 24h<span v-if="sortBy === 'status'" class="s-arr">{{ sortDir === 'asc' ? '▲' : '▼' }}</span></th>
                  <th class="sortable" @click="setSort('cpu')">CPU / 负载<span v-if="sortBy === 'cpu'" class="s-arr">{{ sortDir === 'asc' ? '▲' : '▼' }}</span></th>
                  <th class="sortable" @click="setSort('mem')">内存 / 磁盘<span v-if="sortBy === 'mem'" class="s-arr">{{ sortDir === 'asc' ? '▲' : '▼' }}</span></th>
                  <th class="sortable" @click="setSort('net')">实时网速<span v-if="sortBy === 'net'" class="s-arr">{{ sortDir === 'asc' ? '▲' : '▼' }}</span></th>
                  <th class="sortable" @click="setSort('latency')">三网回程<span v-if="sortBy === 'latency'" class="s-arr">{{ sortDir === 'asc' ? '▲' : '▼' }}</span></th>
                  <th class="sortable" @click="setSort('traffic')">本周期流量<span v-if="sortBy === 'traffic'" class="s-arr">{{ sortDir === 'asc' ? '▲' : '▼' }}</span></th>
                  <th class="act-col">操作</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="s in list"
                  :key="s.id"
                  :class="{ 'row-bad': s.blocked || s.status === 'offline', 'row-warn': !s.blocked && s.online && firingCount(s.id) > 0 }"
                  tabindex="0"
                  @click="open(s)"
                  @keydown.enter="open(s)"
                >
                  <td :title="nodeTitle(s)">
                    <div class="node-cell">
                      <RegionBadge :code="s.country_code" />
                      <div class="node-info">
                        <div class="node-top">
                          <a :href="$router.resolve({ name: 'server', params: { id: s.id } }).href" class="node-name" @click.prevent.stop="open(s)">{{ s.name }}</a>
                          <span v-if="firingCount(s.id) > 0" class="tag bad mini" :title="`当前 ${firingCount(s.id)} 条未恢复告警`">{{ firingCount(s.id) }} 告警</span>
                          <span v-if="daysUntil(s.expire_at) !== null && daysUntil(s.expire_at) <= 30" :class="['tag', daysUntil(s.expire_at) <= 7 ? 'bad' : 'warn', 'mini']">
                            {{ daysUntil(s.expire_at) < 0 ? '已过期' : `${daysUntil(s.expire_at)}天到期` }}
                          </span>
                        </div>
                        <div class="muted small node-sub">{{ specLine(s) }}</div>
                      </div>
                    </div>
                  </td>

                  <td>
                    <div class="cell-stack">
                      <div class="row nowrap" style="gap: 4px">
                        <span :class="['tag', statusClass(s)]">{{ s.blocked ? '疑似被封' : statusText(s) }}</span>
                        <span v-if="s.mode === 'node' && s.online && !s.xray_running" class="tag bad mini" title="Xray 未运行">Xray 停</span>
                        <span v-else-if="s.mode === 'node' && s.xray_drift" class="tag warn mini" title="本地 Xray 配置已漂移">漂移</span>
                      </div>
                      <span v-if="s.online && s.latest?.uptime" class="muted xs">运行 {{ dur(s.latest.uptime) }}</span>
                      <span v-else-if="s.status === 'offline'" class="bad-text xs">离线 {{ ago(s.last_seen_at).replace('前', '') }}</span>
                      <UptimeStrip v-if="sparkFor(s.id)" :beats="sparkFor(s.id).beats" :hour-start="sparks.hour_start" :uptime-pct="sparkFor(s.id).uptime_pct" compact />
                    </div>
                  </td>

                  <td>
                    <div class="metric-cell">
                      <div class="metric-top mono">
                        <span :class="s.online ? textTone(s.latest?.cpu) : 'muted'">{{ s.online ? pct(s.latest?.cpu) : '—' }}</span>
                        <span v-if="s.online && s.latest?.steal > 5" class="warn-text xs">st {{ pct(s.latest.steal) }}</span>
                      </div>
                      <div class="mbar"><div :style="{ width: Math.min(100, s.online ? (s.latest?.cpu || 0) : 0) + '%', background: barColor(s.online ? s.latest?.cpu : null) }" /></div>
                      <div class="muted xs mono">
                        <template v-if="s.online && s.latest?.load1 != null">
                          <span :class="{ 'warn-text': s.latest.load1 >= (s.system?.cpu_cores || 1) }">L {{ Number(s.latest.load1).toFixed(2) }}</span>
                        </template>
                        <template v-else>—</template>
                      </div>
                    </div>
                  </td>

                  <td :title="memDiskTitle(s)">
                    <div class="metric-cell">
                      <div class="metric-top mono">
                        <span :class="s.online ? textTone(memPct(s)) : 'muted'">{{ s.online ? pct(memPct(s)) : '—' }}</span>
                        <span class="muted xs wide-only" v-if="s.online && s.system?.mem_total">{{ bytes(s.latest?.mem_used, 0) }}/{{ bytes(s.system.mem_total, 0) }}</span>
                      </div>
                      <div class="mbar"><div :style="{ width: Math.min(100, s.online ? (memPct(s) || 0) : 0) + '%', background: barColor(s.online ? memPct(s) : null) }" /></div>
                      <div class="muted xs mono">盘 <span :class="textTone(diskPct(s))">{{ pct(diskPct(s)) }}</span></div>
                    </div>
                  </td>

                  <td>
                    <div class="net-cell mono">
                      <span><i>↑</i> {{ s.online ? rate(s.latest?.net_out) : '—' }}</span>
                      <span><i>↓</i> {{ s.online ? rate(s.latest?.net_in) : '—' }}</span>
                      <MiniSparkline v-if="sparkFor(s.id)" class="tbl-spark-net" :values="sparkFor(s.id).net" mode="net" :width="74" :height="12" />
                    </div>
                  </td>

                  <td class="lat-cell" :title="backhaulTitle(s)" @click.stop="openLatency(s)">
                    <div class="lat-stack">
                      <div v-if="carrierList(s).length" class="lat-pills">
                        <span v-for="c in carrierList(s)" :key="c.key" :class="['lat-pill', c.cls]">
                          {{ c.short }}{{ c.timeout ? '超' : Math.round(c.avg) }}<template v-if="!c.timeout && c.loss >= 1">·{{ Math.round(c.loss) }}%</template>
                        </span>
                      </div>
                      <span v-else-if="s.backhaul_ms > 0" :class="['lat-pill', latClass(s.backhaul_ms)]">{{ Math.round(s.backhaul_ms) }} ms</span>
                      <span v-else class="muted small">—</span>
                      <MiniSparkline v-if="sparkFor(s.id)" class="tbl-spark-lat" :values="sparkFor(s.id).lat" :losses="sparkFor(s.id).loss" mode="latency" :width="124" :height="14" />
                    </div>
                  </td>

                  <td class="quota-col">
                    <div class="xs mono quota-txt">{{ bytes(s.usage?.counted) }}{{ s.quota_bytes ? ' / ' + bytes(s.quota_bytes, 0) : '' }}</div>
                    <n-progress v-if="s.quota_bytes" type="line" :percentage="Math.min(100, s.usage?.percent || 0)" :show-indicator="false" :height="4" :color="barColor(s.usage?.percent || 0)" />
                  </td>

                  <td class="act-col" @click.stop>
                    <div class="row-acts">
                      <button class="qbtn" title="回程延迟曲线" aria-label="回程延迟曲线" @click="openLatency(s)">
                        <Icon d="M3 12h4l3-7 4 14 3-7h4" :size="14" />
                      </button>
                      <button class="qbtn" title="Web 终端" aria-label="Web 终端" :disabled="!s.online" @click="openShell(s)">
                        <Icon d="M4 17l6-6-6-6 M12 19h8" :size="14" />
                      </button>
                      <button class="qbtn" title="一键诊断" aria-label="一键诊断" :disabled="!s.online" @click="openDiagnose(s)">
                        <Icon d="M9 12l2 2 4-4 M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z" :size="14" />
                      </button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <!-- Desktop Card Grid View -->
        <div v-else class="card-grid hide-mobile">
          <ServerProbeCard
            v-for="s in list"
            :key="s.id"
            :server="s"
            :firing="firingCount(s.id)"
            :spark="sparkFor(s.id)"
            :hour-start="sparks.hour_start"
            @open="open"
            @latency="openLatency"
            @shell="openShell"
            @diagnose="openDiagnose"
          />
        </div>

        <!-- Mobile Card List -->
        <div class="m-cards only-mobile">
          <ServerProbeCard
            v-for="s in list"
            :key="s.id"
            :server="s"
            :firing="firingCount(s.id)"
            :spark="sparkFor(s.id)"
            :hour-start="sparks.hour_start"
            @open="open"
            @latency="openLatency"
            @shell="openShell"
            @diagnose="openDiagnose"
          />
        </div>
      </template>
    </section>

    <div class="grid-2">
      <section class="l-sec">
        <div class="sec-head">
          <div class="s-head"><h2>最近告警</h2><p>最近触发和恢复的告警，点击可定位对应服务器。</p></div>
          <span class="spacer" />
          <router-link :to="{ name: 'alerts' }" class="small">全部告警</router-link>
        </div>
        <div class="card s-card">
          <div v-if="!ov?.recent_alerts?.length" class="empty">暂无告警</div>
          <div
            v-for="a in ov?.recent_alerts || []"
            :key="a.id"
            class="alert-row clickable"
            tabindex="0"
            @click="openAlert(a)"
            @keydown.enter="openAlert(a)"
          >
            <span :class="['tag', a.status === 'firing' ? (sevClass[a.severity] || 'bad') : a.status === 'info' ? 'info' : 'ok']">
              {{ a.status === 'firing' ? '告警中' : a.status === 'info' ? '通知' : '已恢复' }}
            </span>
            <span class="alert-text" :title="a.text">{{ a.text }}</span>
            <button
              v-if="a.status === 'firing' && !a.acked"
              type="button"
              class="ack-btn"
              :disabled="acking[a.id]"
              @click.stop="ackAlert(a)"
            >
              {{ acking[a.id] ? '…' : '确认' }}
            </button>
            <span class="muted small nowrap">{{ ago(a.started_at) }}</span>
          </div>
        </div>
      </section>

      <div class="l-col">
        <section class="l-sec">
          <div class="sec-head">
            <div class="s-head">
              <h2>{{ rightTab === 'latency' ? '回程质量排行' : '本周期流量占比' }}</h2>
              <p>{{ rightTab === 'latency' ? '按当前三网回程均延迟与丢包降序，最异常排在最前。' : '按各台的计费口径统计，显示用量最多的 8 台。' }}</p>
            </div>
            <span class="spacer" />
            <div class="seg" role="group" aria-label="排行维度">
              <button type="button" :class="{ on: rightTab === 'latency' }" :aria-pressed="rightTab === 'latency'" @click="rightTab = 'latency'">回程质量</button>
              <button type="button" :class="{ on: rightTab === 'traffic' }" :aria-pressed="rightTab === 'traffic'" @click="rightTab = 'traffic'">流量占比</button>
            </div>
          </div>

          <div class="card s-card">
            <template v-if="rightTab === 'latency'">
              <div v-if="!backhaulRanking.length" class="empty">暂无回程延迟数据</div>
              <div v-else class="s-pad share">
                <div
                  v-for="item in backhaulRanking"
                  :key="item.id"
                  class="share-row clickable"
                  tabindex="0"
                  @click="router.push({ name: 'latency', query: { server: item.id } })"
                  @keydown.enter="router.push({ name: 'latency', query: { server: item.id } })"
                >
                  <span class="share-name">{{ item.name }}</span>
                  <div class="share-bar">
                    <div :style="{ width: (item.allLost ? 100 : Math.min(100, item.avg / maxLatencyBar * 100)) + '%', background: latBarColor(item.cls) }" />
                  </div>
                  <span :class="['mono', 'small', 'nowrap', 'share-val', item.cls === 'bad' ? 'bad-text' : item.cls === 'warn' ? 'warn-text' : '']">
                    {{ item.allLost ? '超时' : Math.round(item.avg) + ' ms' }}<template v-if="!item.allLost && item.maxLoss >= 1"> · {{ Math.round(item.maxLoss) }}%</template>
                  </span>
                </div>
              </div>
            </template>

            <template v-else>
              <div v-if="!shareTotal" class="empty">暂无流量数据</div>
              <div v-else class="s-pad share">
                <div
                  v-for="t in (ov?.traffic_share || []).filter((x) => x.used > 0).slice(0, 8)"
                  :key="t.id"
                  class="share-row clickable"
                  tabindex="0"
                  @click="router.push({ name: 'server', params: { id: t.id } })"
                  @keydown.enter="router.push({ name: 'server', params: { id: t.id } })"
                >
                  <span class="share-name">{{ t.name }}</span>
                  <div class="share-bar"><div :style="{ width: (t.used / shareTotal * 100) + '%' }" /></div>
                  <span class="mono small nowrap share-val">{{ bytes(t.used) }}</span>
                </div>
              </div>
            </template>
          </div>
        </section>

        <section v-if="ov?.expiring?.length" class="l-sec">
          <div class="sec-head"><div class="s-head"><h2>即将到期</h2><p>30 天内到期的服务器，到期日在「资产」里修改。</p></div></div>
          <div class="card s-card">
            <div v-for="e in ov.expiring" :key="e.id" class="field f-inline">
              <div class="f-label"><router-link class="f-name" :to="{ name: 'server', params: { id: e.id } }">{{ e.name }}</router-link></div>
              <div class="f-ctl"><span :class="['small', e.days <= 7 ? 'bad-text' : 'muted']">{{ date(e.at) }} · {{ e.days < 0 ? '已过期' : e.days + ' 天' }}</span></div>
            </div>
          </div>
        </section>
      </div>
    </div>

    <add-server v-model:show="adding" />
    <button class="fab only-mobile" aria-label="添加服务器" @click="adding = true"><Icon d="M12 5v14 M5 12h14" :size="24" :width="2.2" /></button>
  </div>
</template>

<style scoped>
.live-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 500;
  background: var(--c-surface);
  color: var(--c-muted);
}
.live-pill.on { background: var(--c-primary-soft); color: var(--c-primary); }
.live-dot { width: 6px; height: 6px; border-radius: 50%; background: #9aa0a6; }
.live-dot.on { background: #1a9d5b; box-shadow: 0 0 0 3px rgba(26, 157, 91, 0.2); }

.stats { display: grid; grid-template-columns: repeat(5, 1fr); gap: 14px; }
.stat { display: flex; flex-direction: column; gap: 6px; }
.stat b { font-size: 25px; font-weight: 700; font-variant-numeric: tabular-nums; line-height: 1.2; }
.stat b small { font-size: 14px; color: var(--c-muted); font-weight: 500; }
.bw-val { display: flex; flex-direction: column; gap: 2px; font-size: 14px; font-weight: 600; color: var(--c-text); font-variant-numeric: tabular-nums; line-height: 1.25; }
.bw-val i { font-style: normal; color: var(--c-muted); font-weight: 500; margin-right: 2px; }

.clickable { cursor: pointer; }
.bad-text { color: var(--c-danger); }
.warn-text { color: var(--c-warning); }
.xs { font-size: 11.5px; line-height: 1.3; }

.seg {
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border-radius: 6px;
  background: var(--c-surface);
  border: 1px solid var(--c-border);
}
.seg button {
  border: none;
  background: transparent;
  color: var(--c-muted);
  font-size: 12px;
  font-weight: 500;
  padding: 4px 10px;
  border-radius: 4px;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  transition: background .12s, color .12s;
}
.seg button:hover { color: var(--c-text); }
.seg button.on { background: #fff; color: var(--c-text); box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08); }
.seg button.has-warn:not(.on) { color: var(--c-danger); }
.seg-cnt {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--c-danger-soft);
  color: var(--c-danger);
  font-size: 10.5px;
  font-weight: 600;
}

.probe-table th, .probe-table td { padding: 9px 7px; }
.probe-table th.sortable { cursor: pointer; user-select: none; }
.probe-table th.sortable:hover { color: var(--c-text); }
.s-arr { margin-left: 3px; font-size: 10px; color: var(--c-primary); }
table.hover tbody tr { cursor: pointer; transition: background .1s; }
table.hover tbody tr:hover td { background: #fafbfc; }
table.hover tbody tr.row-bad td:first-child { box-shadow: inset 3px 0 0 var(--c-danger); padding-left: 8px; }
table.hover tbody tr.row-warn td:first-child { box-shadow: inset 3px 0 0 var(--c-warning); padding-left: 8px; }

.node-cell { display: flex; align-items: center; gap: 8px; min-width: 0; }
.node-info { min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.node-top { display: flex; align-items: center; gap: 5px; }
.node-name { font-weight: 600; color: var(--c-text); max-width: 170px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.node-name:hover { color: var(--c-primary); }
.node-sub { max-width: 200px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tag.mini { height: 18px; padding: 0 5px; font-size: 10.5px; }

.cell-stack { display: flex; flex-direction: column; gap: 3px; align-items: flex-start; }

.metric-cell { display: flex; flex-direction: column; gap: 3px; min-width: 68px; }
.metric-top { display: flex; align-items: baseline; justify-content: space-between; gap: 4px; font-size: 12.5px; font-variant-numeric: tabular-nums; }
.mbar { height: 4px; width: 100%; background: var(--c-surface); border-radius: 2px; overflow: hidden; }
.mbar div { height: 100%; border-radius: 2px; transition: width .25s ease; }

.net-cell { display: flex; flex-direction: column; gap: 2px; font-size: 12px; font-variant-numeric: tabular-nums; }
.net-cell i { font-style: normal; color: var(--c-muted); margin-right: 2px; }

.lat-cell { cursor: pointer; }
.lat-stack { display: flex; flex-direction: column; gap: 4px; align-items: flex-start; }
.lat-pills { display: flex; align-items: center; gap: 3px; flex-wrap: nowrap; }
.lat-pill {
  display: inline-flex;
  align-items: center;
  padding: 1.5px 5px;
  border-radius: 4px;
  font-size: 11px;
  font-family: var(--mono);
  font-variant-numeric: tabular-nums;
  background: var(--c-surface);
  color: var(--c-text-2);
}
.lat-pill.ok { background: var(--c-primary-soft); color: var(--c-primary); }
.lat-pill.warn { background: var(--c-warning-soft); color: var(--c-warning); }
.lat-pill.bad { background: var(--c-danger-soft); color: var(--c-danger); }

.quota-col { min-width: 112px; }
.quota-txt { margin-bottom: 3px; font-variant-numeric: tabular-nums; }
.act-col { width: 72px; text-align: right; }

.row-acts { display: inline-flex; align-items: center; gap: 1px; opacity: 0.48; transition: opacity .12s; }
table.hover tbody tr:hover .row-acts,
table.hover tbody tr:focus-within .row-acts { opacity: 1; }
.qbtn {
  width: 23px;
  height: 23px;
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
.qbtn:disabled { opacity: 0.3; cursor: not-allowed; }

/* Container-adaptive tightening for 1080p scaled screens (~700px–960px card width) */
@container (max-width: 980px) {
  .wide-only { display: none; }
  .probe-table th, .probe-table td { padding: 8px 5px; }
  .node-name { max-width: 132px; }
  .node-sub { max-width: 150px; }
  .metric-cell { min-width: 58px; }
  .quota-col { min-width: 94px; }
  .lat-pill { padding: 1px 4px; font-size: 10.5px; }
  .tbl-spark-lat { width: 104px !important; }
  .tbl-spark-net { width: 64px !important; }
  .act-col { width: 64px; }
  .qbtn { width: 21px; height: 21px; }
}
@container (max-width: 880px) {
  .probe-table th, .probe-table td { padding: 7px 4px; font-size: 12px; }
  .node-name { max-width: 112px; }
  .node-sub { max-width: 124px; }
  .metric-cell { min-width: 52px; }
  .quota-col { min-width: 84px; }
  .lat-pills { flex-wrap: wrap; max-width: 120px; }
  .tbl-spark-lat { width: 96px !important; }
  .tbl-spark-net { width: 56px !important; }
  .act-col { display: none; }
}

.card-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(360px, 1fr)); gap: 14px; }
.m-cards { display: flex; flex-direction: column; gap: 10px; }

.alert-row { display: flex; align-items: center; gap: 10px; padding: 11px 4px; border-top: 1px solid var(--c-border); font-size: 13px; border-radius: 4px; }
.alert-row:first-child { border-top: none; }
.alert-row:hover { background: #fafbfc; }
.alert-text { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ack-btn {
  border: 1px solid var(--c-border);
  background: #fff;
  color: var(--c-text-2);
  font-size: 11.5px;
  padding: 2px 8px;
  border-radius: 4px;
  cursor: pointer;
  flex: none;
}
.ack-btn:hover:not(:disabled) { border-color: var(--c-primary); color: var(--c-primary); }

.share { display: flex; flex-direction: column; gap: 4px; }
.share-row { display: grid; grid-template-columns: 122px 1fr 86px; gap: 10px; align-items: center; padding: 6px 4px; font-size: 13px; border-radius: 4px; }
.share-row:hover { background: #fafbfc; }
.share-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.share-bar { height: 8px; background: var(--c-surface); border-radius: 4px; overflow: hidden; }
.share-bar div { height: 100%; background: var(--c-primary); border-radius: 4px; transition: width .25s ease; }
.share-val { text-align: right; }

.fab { position: fixed; right: 16px; bottom: calc(72px + var(--safe-bottom)); width: 52px; height: 52px; border-radius: 50%; border: none; background: var(--c-primary); color: #fff; display: flex; align-items: center; justify-content: center; box-shadow: 0 4px 14px rgba(15, 123, 69, .35); z-index: 15; }

@media (max-width: 1260px) {
  .stats { gap: 10px; }
  .stat { padding: 14px 14px; }
  .stat b { font-size: 22px; }
  .bw-val { font-size: 13px; }
}
@media (max-width: 980px) { .stats { grid-template-columns: repeat(3, 1fr); } }
@media (max-width: 767px) {
  .stats { grid-template-columns: 1fr 1fr; gap: 10px; }
  .stat b { font-size: 20px; }
  .bw-val { font-size: 13px; }
  .stats .stat:last-child { grid-column: span 2; }
  .page-head .n-button { display: none; }
}
</style>
