<script setup>
import { ref, computed, watch } from 'vue'
import { NButton, NInputNumber, NRadioGroup, NRadioButton } from 'naive-ui'
import { api } from '../../api'
import { loadServers } from '../../store'
import { run, ask } from '../../helpers'
import { bytes, ago } from '../../format'
import { PROFILES, QDISCS, CATEGORIES, PROFILE_LABEL, calcPlanPreview } from '../../netTune'
import TaskLog from '../../components/TaskLog.vue'
import ToolResult from '../../components/ToolResult.vue'

const props = defineProps({
  server: { type: Number, default: null },
  sv: { type: Object, default: null },
})

const bbrTool = ref('tune_net')
const runs = ref({})
const liveStatus = ref(null)
const liveStatusAt = ref(0)
const tuneBusy = ref(false)
const rttManual = ref(false)

const tune = ref({
  profile: 'balanced',
  qdisc: 'fq',
  bandwidth_mbps: null,
  rtt_ms: null,
})

watch(() => props.server, () => {
  runs.value = {}
  liveStatus.value = null
  liveStatusAt.value = 0
  rttManual.value = false
  tune.value.bandwidth_mbps = props.sv?.bandwidth_mbps || null
  tune.value.rtt_ms = props.sv?.backhaul_ms > 0 ? Math.round(props.sv.backhaul_ms) : null
  const savedProfile = props.sv?.system?.net_profile
  if (savedProfile && PROFILES.some((p) => p.value === savedProfile)) {
    tune.value.profile = savedProfile
  } else {
    tune.value.profile = 'balanced'
  }
  const curQ = props.sv?.system?.qdisc
  tune.value.qdisc = QDISCS.some((q) => q.value === curQ) ? curQ : 'fq'
}, { immediate: true })

watch(() => props.sv?.bandwidth_mbps, (bw) => {
  if (tune.value.bandwidth_mbps == null && bw) tune.value.bandwidth_mbps = bw
})

watch(() => props.sv?.backhaul_ms, (bh) => {
  if (!rttManual.value && bh > 0) tune.value.rtt_ms = Math.round(bh)
})

const sys = computed(() => props.sv?.system || {})
const statusView = computed(() => {
  const ls = liveStatus.value
  const s = sys.value
  return {
    congestion: ls?.congestion || s.congestion || '',
    qdisc: ls?.qdisc || s.qdisc || '',
    liveQdisc: ls?.live_qdisc || s.live_qdisc || '',
    iface: ls?.iface || '',
    available: ls?.available || s.avail_cc || '',
    bbrVersion: ls?.bbr_version || '',
    kernel: ls?.kernel || s.kernel || '',
    virt: ls?.virt || s.virt || '',
    memTotal: ls?.mem_total || s.mem_total || 0,
    tuned: ls ? !!ls.tuned : !!s.net_tuned,
    profile: ls?.profile || s.net_profile || '',
    hasBackup: ls ? !!ls.has_backup : null,
    supported: ls ? ls.supported !== false : !(s.virt && ['openvz', 'lxc', 'docker'].includes(s.virt)),
    reason: ls?.reason || '',
  }
})

const bbrLoaded = computed(() => (statusView.value.available || '').split(/\s+/).includes('bbr'))
const liveQdiscMismatch = computed(() => {
  const { qdisc, liveQdisc } = statusView.value
  return !!(qdisc && liveQdisc && liveQdisc !== qdisc && liveQdisc !== 'noqueue')
})
const qdiscDesc = computed(() => QDISCS.find((q) => q.value === tune.value.qdisc)?.desc || '')
const effectiveBw = computed(() => tune.value.bandwidth_mbps || 1000)
const effectiveRtt = computed(() => tune.value.rtt_ms || (props.sv?.backhaul_ms > 0 ? Math.round(props.sv.backhaul_ms) : 180))

const plan = computed(() => calcPlanPreview({
  profile: tune.value.profile,
  bwMbps: effectiveBw.value,
  rttMs: effectiveRtt.value,
  memBytes: statusView.value.memTotal,
}))

const profileCards = computed(() => PROFILES.map((p) => ({
  ...p,
  preview: calcPlanPreview({
    profile: p.value,
    bwMbps: effectiveBw.value,
    rttMs: effectiveRtt.value,
    memBytes: statusView.value.memTotal,
  }),
})))

const shortKernel = computed(() => {
  const k = statusView.value.kernel
  if (!k) return '—'
  return k.split('-').slice(0, 2).join('-')
})

const bbrRun = computed(() => runs.value[bbrTool.value])
const resultTool = computed(() => (bbrTool.value === 'restore_net' ? 'net_status' : bbrTool.value))
const isRunning = (tool) => runs.value[tool]?.status === 'running'
const anyRunning = computed(() => isRunning('tune_net') || isRunning('restore_net') || isRunning('net_status'))
const canTune = computed(() => !!(props.sv?.online && props.sv?.switches?.allow_system_tune && statusView.value.supported))

function tuneArgs(dry) {
  const args = {
    profile: tune.value.profile,
    qdisc: tune.value.qdisc,
    bandwidth_mbps: String(effectiveBw.value),
    dry_run: dry ? '1' : '0',
  }
  if (tune.value.rtt_ms > 0) args.rtt_ms = String(Math.round(tune.value.rtt_ms))
  return args
}

function onRttInput(val) {
  tune.value.rtt_ms = val
  rttManual.value = val != null
}

function resetAutoRtt() {
  rttManual.value = false
  tune.value.rtt_ms = props.sv?.backhaul_ms > 0 ? Math.round(props.sv.backhaul_ms) : null
}

async function start(tool, args) {
  if (!props.server || isRunning(tool)) return
  const r = await run(() => api.post(`/servers/${props.server}/tools/${tool}`, args || {}))
  if (r) runs.value = { ...runs.value, [tool]: { task: r.task_id, status: 'running', data: null } }
}

async function refreshStatus() {
  if (tuneBusy.value || !props.sv?.online) return
  bbrTool.value = 'net_status'
  tuneBusy.value = true
  try { await start('net_status') } finally { tuneBusy.value = false }
}

async function previewTune() {
  if (tuneBusy.value) return
  bbrTool.value = 'tune_net'
  tuneBusy.value = true
  try { await start('tune_net', tuneArgs(true)) } finally { tuneBusy.value = false }
}

async function applyTune() {
  if (tuneBusy.value) return
  bbrTool.value = 'tune_net'
  tuneBusy.value = true
  try {
    const profLabel = PROFILE_LABEL[tune.value.profile] || tune.value.profile
    if (!(await ask(
      '应用网络优化',
      `将按「${profLabel} · BBR + ${tune.value.qdisc}」写入 /etc/sysctl.d/99-vpspanel.conf（缓冲上限 ${bytes(plan.value.maxBufBytes, 0)}），并立即刷新运行网卡队列。原值会自动备份，可随时还原。`,
    ))) return
    await start('tune_net', tuneArgs(false))
  } finally { tuneBusy.value = false }
}

async function restoreTune() {
  if (tuneBusy.value) return
  bbrTool.value = 'restore_net'
  tuneBusy.value = true
  try {
    if (!(await ask('还原网络参数', '把所有优化项改回首次优化前的备份值，刷新活动网卡队列，并删除 /etc/sysctl.d/99-vpspanel.conf。'))) return
    await start('restore_net')
  } finally { tuneBusy.value = false }
}

async function onDone(tool, status) {
  const cur = runs.value[tool]
  if (!cur) return
  const task = cur.task
  const t = await api.get(`/tasks/${task}`).catch(() => null)
  if (runs.value[tool]?.task !== task) return
  const data = t?.data ?? null
  runs.value = { ...runs.value, [tool]: { ...cur, status, data } }
  if (data) {
    if (tool === 'tune_net' && data.status) {
      liveStatus.value = data.status
      liveStatusAt.value = Date.now()
    } else if ((tool === 'net_status' || tool === 'restore_net') && data.values) {
      liveStatus.value = data
      liveStatusAt.value = Date.now()
    }
  }
  loadServers().catch(() => {})
}
</script>

<template>
  <div class="sections">
    <!-- Section 1: Current network stack -->
    <section class="s-group">
      <div class="s-head">
        <h2>当前网络栈</h2>
        <p>实时拥塞控制、活动网卡队列、优化状态与主机内存。应用优化时会按主机内存自动保护上限。</p>
      </div>
      <div class="card s-card">
        <div class="s-card-head">
          <span class="f-name">主机状态</span>
          <span v-if="liveStatusAt" class="f-hint">实时状态 · {{ ago(liveStatusAt) }}</span>
          <span v-else-if="statusView.available" class="f-hint">已加载：{{ statusView.available }}</span>
          <span class="spacer" />
          <n-button size="small" :loading="isRunning('net_status')" :disabled="!sv?.online || anyRunning" @click="refreshStatus">
            刷新实时状态
          </n-button>
        </div>

        <div v-if="sv && !sv.switches?.allow_system_tune" class="banner warn">
          此机器的 Agent 关闭了系统调优：在 VPS 上执行 <code class="mono">vpsagent config set allow_system_tune true</code> 后重启 Agent。
        </div>
        <div v-else-if="!statusView.supported" class="banner warn">
          {{ statusView.reason || `此机器是 ${statusView.virt} 容器，无法修改内核拥塞控制与 sysctl 参数。` }}
        </div>
        <div v-else-if="liveQdiscMismatch" class="banner info">
          活动网卡 {{ statusView.iface || '' }} 当前队列为 <code class="mono">{{ statusView.liveQdisc }}</code>，尚未切换到默认队列 <code class="mono">{{ statusView.qdisc }}</code>。点击「应用优化」后会立即刷新网卡队列，无需重启。
        </div>

        <div class="net-stats">
          <div class="n-stat">
            <span class="n-lbl">拥塞控制</span>
            <div class="n-val-row">
              <span :class="['n-val', 'mono', statusView.congestion === 'bbr' ? 'ok-text' : statusView.congestion ? 'warn-text' : '']">
                {{ statusView.congestion || '—' }}
              </span>
              <span v-if="statusView.bbrVersion && statusView.congestion === 'bbr'" class="tag ok">{{ statusView.bbrVersion }}</span>
              <span v-else-if="statusView.available && !bbrLoaded" class="tag warn">BBR 未加载</span>
            </div>
            <span class="n-sub mono">{{ statusView.available || '等待上报' }}</span>
          </div>

          <div class="n-stat">
            <span class="n-lbl">运行队列</span>
            <div class="n-val-row">
              <span :class="['n-val', 'mono', liveQdiscMismatch ? 'warn-text' : (statusView.liveQdisc || statusView.qdisc) === 'fq' ? 'ok-text' : '']">
                {{ statusView.liveQdisc || statusView.qdisc || '—' }}
              </span>
              <span v-if="liveQdiscMismatch" class="tag warn">未生效</span>
            </div>
            <span class="n-sub">
              <template v-if="statusView.iface">网卡 {{ statusView.iface }} · 默认 {{ statusView.qdisc || '—' }}</template>
              <template v-else>默认队列：{{ statusView.qdisc || '—' }}</template>
            </span>
          </div>

          <div class="n-stat">
            <span class="n-lbl">面板优化</span>
            <div class="n-val-row">
              <span :class="['n-val', statusView.tuned ? 'ok-text' : 'muted']">
                {{ statusView.tuned ? '已应用' : '未应用' }}
              </span>
              <span v-if="statusView.tuned && statusView.profile" class="tag ok">{{ PROFILE_LABEL[statusView.profile] || statusView.profile }}</span>
            </div>
            <span class="n-sub">
              <template v-if="statusView.hasBackup === true">已备份原始参数，可一键还原</template>
              <template v-else-if="statusView.hasBackup === false">尚未写入面板配置</template>
              <template v-else>99-vpspanel.conf</template>
            </span>
          </div>

          <div class="n-stat">
            <span class="n-lbl">内核与内存</span>
            <div class="n-val-row">
              <span class="n-val mono" :title="statusView.kernel">{{ shortKernel }}</span>
            </div>
            <span class="n-sub">
              {{ [statusView.virt, statusView.memTotal ? bytes(statusView.memTotal, 0) + ' 内存' : ''].filter(Boolean).join(' · ') || '—' }}
            </span>
          </div>
        </div>
      </div>
    </section>

    <!-- Section 2: Optimization profile & link tuning -->
    <section class="s-group">
      <div class="s-head">
        <h2>优化方案</h2>
        <p>同步优化 BBR、运行网卡队列、TCP/UDP 缓冲区、连接复用与抗突发队列。改动写入 <code class="mono">/etc/sysctl.d/99-vpspanel.conf</code>，应用前自动备份原值。</p>
      </div>
      <div class="card s-card">
        <div class="field stacked">
          <div class="f-label">
            <span class="f-name">调优档位</span>
            <span class="f-hint">Linux 内核默认保留约一半接收缓冲给 sk_buff 开销，以下倍率已将内核开销计入测算。</span>
          </div>
          <div class="prof-grid" role="radiogroup" aria-label="调优档位">
            <button
              v-for="p in profileCards"
              :key="p.value"
              type="button"
              role="radio"
              :aria-checked="tune.profile === p.value"
              :class="['prof-card', { on: tune.profile === p.value }]"
              @click="tune.profile = p.value"
            >
              <div class="prof-top">
                <span class="prof-name">{{ p.label }}</span>
                <span :class="['tag', p.value === 'balanced' ? 'ok' : '']">{{ p.badge }}</span>
              </div>
              <div class="prof-num mono">
                {{ p.factor }}× BDP · {{ bytes(p.preview.maxBufBytes, 0) }}
              </div>
              <div class="prof-desc">{{ p.desc }}</div>
            </button>
          </div>
        </div>

        <div class="field">
          <div class="f-label">
            <span class="f-name">出口带宽</span>
            <span class="f-hint">
              <template v-if="sv?.bandwidth_mbps">已自动填入服务器设置的 {{ sv.bandwidth_mbps }} Mbps</template>
              <template v-else-if="sv">未设置带宽，默认按 1000 Mbps 测算；可在<router-link :to="`/servers/${sv.id}`">服务器详情</router-link>持久化保存</template>
              <template v-else>默认按 1000 Mbps 测算</template>
            </span>
          </div>
          <div class="f-ctl">
            <n-input-number v-model:value="tune.bandwidth_mbps" :min="10" :max="100000" :step="100" :show-button="false" placeholder="1000">
              <template #suffix><span class="f-unit">Mbps</span></template>
            </n-input-number>
          </div>
        </div>

        <div class="field">
          <div class="f-label">
            <span class="f-name">回程 RTT</span>
            <span class="f-hint">
              <template v-if="sv?.backhaul_ms > 0">
                已自动读取回程均值 <b class="mono">{{ Math.round(sv.backhaul_ms) }} ms</b>
                <button v-if="rttManual" type="button" class="link-btn small" style="margin-left: 6px" @click="resetAutoRtt">恢复自动</button>
              </template>
              <template v-else>当前无近期回程样本，默认按 180 ms 测算；落地/中转机可按实际链路延迟手动填写</template>
            </span>
          </div>
          <div class="f-ctl">
            <n-input-number :value="tune.rtt_ms" :min="5" :max="1000" :step="10" :show-button="false" :placeholder="String(effectiveRtt)" @update:value="onRttInput">
              <template #suffix><span class="f-unit">ms</span></template>
            </n-input-number>
          </div>
        </div>

        <div class="field">
          <div class="f-label">
            <span class="f-name">队列调度算法</span>
            <span class="f-hint">{{ qdiscDesc }}</span>
          </div>
          <div class="f-ctl">
            <n-radio-group v-model:value="tune.qdisc" class="seg">
              <n-radio-button v-for="q in QDISCS" :key="q.value" :value="q.value">
                {{ q.label }}{{ q.badge ? ' · ' + q.badge : '' }}
              </n-radio-button>
            </n-radio-group>
          </div>
        </div>

        <!-- Live BDP & buffer calculation bar -->
        <div class="calc-wrap">
          <div class="calc-bar">
            <div class="c-item">
              <span class="c-lbl">带宽时延积 (BDP)</span>
              <span class="c-val mono">{{ bytes(plan.bdpBytes, 1) }}</span>
              <span class="c-sub mono">{{ effectiveBw }} Mbps × {{ effectiveRtt }} ms</span>
            </div>
            <div class="c-item">
              <span class="c-lbl">目标缓冲上限</span>
              <span class="c-val mono ok-text">
                {{ bytes(plan.maxBufBytes, 0) }}
                <span v-if="plan.memCapped" class="tag warn" style="margin-left: 4px">内存保护</span>
              </span>
              <span class="c-sub">rmem_max / wmem_max</span>
            </div>
            <div class="c-item">
              <span class="c-lbl">有效 TCP 窗口</span>
              <span class="c-val mono">{{ bytes(plan.effWinBytes, 1) }}</span>
              <span class="c-sub">扣除内核 sk_buff 开销后</span>
            </div>
            <div class="c-item">
              <span class="c-lbl">UDP / 默认缓冲</span>
              <span class="c-val mono">{{ bytes(plan.coreDef, 0) }}</span>
              <span class="c-sub">优化 QUIC / Hysteria2</span>
            </div>
          </div>
        </div>

        <div class="f-actions">
          <n-button
            :loading="tuneBusy && bbrTool === 'restore_net'"
            :disabled="!canTune || tuneBusy || anyRunning"
            @click="restoreTune"
          >
            还原到优化前
          </n-button>
          <span class="spacer" />
          <n-button
            :disabled="!sv?.online || tuneBusy || anyRunning"
            @click="previewTune"
          >
            预览改动
          </n-button>
          <n-button
            type="primary"
            :loading="tuneBusy && bbrTool === 'tune_net'"
            :disabled="!canTune || tuneBusy || anyRunning"
            @click="applyTune"
          >
            应用优化
          </n-button>
        </div>
        <p class="f-note">「预览改动」仅读取当前内核参数进行比对，不修改任何配置；「还原」把所有项改回首次优化前的数值并删除配置文件。</p>
      </div>
    </section>

    <!-- Section 3: Parameter comparison / execution output -->
    <section class="s-group">
      <div class="s-head">
        <h2>参数对比</h2>
        <p>按分类列出当前值与目标值的精确对比，以及实时网卡队列切换状态。</p>
      </div>
      <div class="card s-card">
        <div v-if="!bbrRun" class="scope-box">
          <div class="scope-head">
            <span class="f-name">本次优化将覆盖 4 个维度（共 30+ 项内核参数）</span>
            <span class="f-hint">点击上方「预览改动」查看逐项差异，或点「刷新实时状态」读取当前值</span>
          </div>
          <div class="scope-grid">
            <div v-for="c in CATEGORIES" :key="c.id" class="scope-item">
              <span class="scope-title">{{ c.label }}</span>
              <span class="scope-desc">{{ c.summary }}</span>
            </div>
          </div>
        </div>
        <div v-else class="out-body">
          <details class="log" :open="bbrRun.status === 'running' || !bbrRun.data">
            <summary class="small muted">执行日志</summary>
            <task-log :key="bbrRun.task" :task-id="bbrRun.task" height="220px" @done="(st) => onDone(bbrTool, st)" />
          </details>
          <tool-result v-if="bbrRun.data" :tool="resultTool" :data="bbrRun.data" />
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.ok-text { color: var(--c-primary); }
.warn-text { color: var(--c-warning); }
.f-hint a { color: var(--c-primary); }
.mono { font-variant-numeric: tabular-nums; }

.net-stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
  padding: 4px 0 16px;
}
.n-stat {
  border: 1px solid var(--c-border);
  border-radius: 6px;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
  background: #fff;
}
.n-lbl { font-size: 12px; color: var(--c-muted); }
.n-val-row { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; min-height: 24px; }
.n-val { font-size: 16px; font-weight: 600; line-height: 1.3; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.n-sub { font-size: 12px; color: var(--c-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.prof-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  margin-top: 6px;
}
.prof-card {
  text-align: left;
  font: inherit;
  color: var(--c-text);
  background: #fff;
  border: 1px solid var(--c-border);
  border-radius: 6px;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  cursor: pointer;
  transition: border-color .15s, background-color .15s;
}
.prof-card:hover { border-color: var(--c-border-strong); background: var(--c-bg); }
.prof-card.on { border-color: var(--c-primary); background: var(--c-primary-soft); }
.prof-card:focus-visible { outline: 2px solid var(--c-primary); outline-offset: 2px; }
.prof-top { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.prof-name { font-size: 14px; font-weight: 600; }
.prof-num { font-size: 13px; font-weight: 600; color: var(--c-primary); }
.prof-desc { font-size: 12px; line-height: 1.5; color: var(--c-muted); }

.seg { display: flex; }
.seg :deep(.n-radio-button) { flex: 1; text-align: center; }

.calc-wrap { padding: 12px 0; border-top: 1px solid var(--c-border); }
.calc-bar {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  background: var(--c-surface);
  border: 1px solid var(--c-border);
  border-radius: 6px;
  padding: 12px 14px;
}
.c-item { display: flex; flex-direction: column; gap: 3px; min-width: 0; }
.c-lbl { font-size: 12px; color: var(--c-muted); }
.c-val { font-size: 15px; font-weight: 600; display: flex; align-items: center; flex-wrap: wrap; gap: 4px; }
.c-sub { font-size: 11.5px; color: var(--c-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.scope-box { padding: 16px 0 18px; display: flex; flex-direction: column; gap: 14px; }
.scope-head { display: flex; flex-direction: column; gap: 3px; }
.scope-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.scope-item {
  border: 1px solid var(--c-border);
  border-radius: 6px;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  background: var(--c-bg);
}
.scope-title { font-size: 13px; font-weight: 600; color: var(--c-text); }
.scope-desc { font-size: 12px; line-height: 1.55; color: var(--c-muted); }

.out-body { display: flex; flex-direction: column; gap: 14px; padding: 14px 0 18px; }
.log > summary { cursor: pointer; user-select: none; padding: 2px 0; }
.log[open] > summary { margin-bottom: 8px; }

@container (max-width: 680px) {
  .net-stats, .calc-bar { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .prof-grid { grid-template-columns: 1fr; }
}
@container (max-width: 480px) {
  .scope-grid { grid-template-columns: 1fr; }
}
</style>
