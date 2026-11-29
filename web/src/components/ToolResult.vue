<script setup>
// Renders a saved tool result (store.ToolResult) by tool type.
import { computed, ref } from 'vue'
import { bytes, copy } from '../format'
import { ui } from '../store'
import { CATEGORIES, CATEGORY_MAP, PROFILE_LABEL, formatSysctlVal, parseTuneChanges, sysctlMeta } from '../netTune'
import ServiceIcon from './ServiceIcon.vue'

const props = defineProps({ tool: { type: String, required: true }, data: { type: [String, Object, Array], default: null } })
const d = computed(() => {
  if (props.data == null) return null
  if (typeof props.data !== 'string') return props.data
  try { return JSON.parse(props.data) } catch { return props.data }
})
const arr = computed(() => (Array.isArray(d.value) ? d.value : []))
const num = (v, digits = 0) => (v == null || isNaN(v) ? '—' : Number(v).toFixed(digits))

// ---------- diagnose ----------
const lvl = { ok: 'ok', warn: 'warn', fail: 'bad' }
const lvlText = { ok: '正常', warn: '注意', fail: '异常' }
const diagCount = computed(() => {
  const c = { ok: 0, warn: 0, fail: 0 }
  for (const it of arr.value) c[it.level] = (c[it.level] || 0) + 1
  return c
})
// Backhaul detail is "[prefix：]江苏 联通 149ms，广东 电信 超时，…"; split it into chips.
function diagList(it) {
  if (it.name !== '回程' || !it.detail?.includes('，')) return null
  const i = it.detail.indexOf('：')
  const head = i >= 0 ? it.detail.slice(0, i) : ''
  const items = (i >= 0 ? it.detail.slice(i + 1) : it.detail).split('，').map((s) => {
    const m = s.match(/^(.*?)\s*(\d+)ms$/)
    return m ? { name: m[1], ms: Number(m[2]) } : { name: s.replace(/\s*超时$/, ''), ms: null }
  })
  return { head, items }
}
const diagRows = computed(() => arr.value.map((it) => ({ it, list: diagList(it) })))
const msClass = (v) => (v == null ? 'bad' : v >= 250 ? 'warn' : 'ok')

// ---------- unlock ----------
const unlockClass = { yes: 'ok', partial: 'warn', no: 'bad', unknown: '' }
const unlockText = { yes: '解锁', partial: '部分', no: '未解锁', unknown: '未知' }
const unlockCount = computed(() => arr.value.filter((it) => it.status === 'yes').length)

// ---------- ip quality ----------
// "机房" is expected for a VPS; these flags are what services actually block on.
const riskyFlags = new Set(['代理', 'VPN', 'Tor', '滥用', '住宅代理'])
const sourceRisky = (s) => s.flags?.some((f) => riskyFlags.has(f)) || (s.name === 'proxycheck.io' && d.value.risk >= 66)
const riskKnown = computed(() => {
  if (typeof d.value?.risk_known === 'boolean') return d.value.risk_known
  return !d.value?.sources?.length || d.value.sources.some((s) => ['proxycheck.io', 'AbuseIPDB', 'ipapi.is'].includes(s.name) && !s.skipped && !s.error)
})
const riskClass = (r) => (r >= 66 ? 'bad' : r >= 33 ? 'warn' : 'ok')
const ipFlags = computed(() => [...new Set((d.value?.sources || []).flatMap((s) => s.flags || []))])

// ---------- trace ----------
const carrier = { telecom: '电信', unicom: '联通', mobile: '移动' }
const lineGrade = {
  'CN2 GIA': ['ok', '精品'], CMIN2: ['ok', '精品'], 9929: ['ok', '精品'], CMI: ['ok', '优化'],
  'CN2 GT': ['info', '优化'], 163: ['', '普通'], 4837: ['', '普通'], CMNET: ['', '普通'],
}
const hopTags = [
  [/^59\.43\./, 'CN2', 'ok'],
  [/^202\.97\./, '163 骨干', 'info'],
  [/^(218\.105|210\.51)\./, '9929', 'ok'],
  [/^219\.158\./, '4837 骨干', 'info'],
  [/^223\.120\.(17|19)\./, 'CMIN2', 'ok'],
  [/^223\.(118|119|120|121)\./, 'CMI', 'ok'],
  [/^(221\.183|221\.176)\./, 'CMNET 骨干', 'info'],
  [/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.)/, '内网', ''],
]
const asnTags = {
  AS4809: ['CN2', 'ok'], AS23764: ['CTGNet', 'ok'], AS4134: ['163 骨干', 'info'],
  AS9929: ['9929', 'ok'], AS10099: ['CUG', 'ok'], AS4837: ['4837 骨干', 'info'],
  AS58807: ['CMIN2', 'ok'], AS58453: ['CMI', 'ok'], AS9808: ['CMNET', 'info'],
}
const hopTag = (ip, asn) => (asn && asnTags[asn] ? [null, ...asnTags[asn]] : hopTags.find(([re]) => re.test(ip)))
const traceRows = computed(() => arr.value.map((t) => {
  const src = Array.isArray(t.details) && t.details.length
    ? t.details
    : (t.hops || []).map((ip, idx) => ({ hop: idx + 1, ip }))
  return {
    ...t,
    taggedHops: src.map((h) => ({ ...h, tag: hopTag(h.ip, h.asn) })),
  }
}))

// ---------- reality ----------
const realityFilter = ref('all') // 'all' | 'ok' | 'nocdn'
const realitySorted = computed(() => [...arr.value].sort((a, b) => (b.ok - a.ok) || (a.handshake_ms || 1e9) - (b.handshake_ms || 1e9)))
const realityOk = computed(() => arr.value.filter((c) => c.ok).length)
const realityCdn = computed(() => arr.value.filter((c) => c.cdn).length)
const realityFiltered = computed(() => {
  if (realityFilter.value === 'ok') return realitySorted.value.filter((c) => c.ok)
  if (realityFilter.value === 'nocdn') return realitySorted.value.filter((c) => !c.cdn)
  return realitySorted.value
})
// Results from agents before CDN detection have no "cdn" key at all.
const cdnChecked = computed(() => arr.value.some((c) => 'cdn' in c))
const realityVerdict = (c) => (c.ok ? '可用' : c.cdn ? '走 CDN' : c.redirect ? '有跳转' : '不可用')
const realityReason = (c) => (c.ok ? '' : c.cdn ? c.cdn_by || '' : c.redirect ? '→ ' + c.redirect.replace(/^跳转到\s*/, '') : c.error || '')
const hsClass = (v) => (!v ? '' : v < 50 ? 'ok-text' : v < 200 ? '' : 'warn-text')
async function copyDomain(domain) {
  if (await copy(domain)) ui.message.success(`已复制 ${domain}`)
}

// ---------- net status & tune net ----------
const sysctlHint = (k, v) => formatSysctlVal(k, v)
const tuneFilter = ref('changed') // 'changed' | 'all'
const tuneCat = ref('all')

const tuneChanges = computed(() => (props.tool === 'tune_net' ? parseTuneChanges(d.value) : []))
const tuneChangedCount = computed(() => tuneChanges.value.filter((c) => c.changed).length)
const tuneFiltered = computed(() => {
  let list = tuneChanges.value
  if (tuneFilter.value === 'changed') list = list.filter((c) => c.changed)
  if (tuneCat.value !== 'all') list = list.filter((c) => c.category === tuneCat.value)
  return list
})
const netStatusRows = computed(() => {
  if (props.tool !== 'net_status' || !d.value?.values) return []
  return Object.entries(d.value.values).map(([k, v]) => {
    const m = sysctlMeta(k)
    return { key: k, value: v, name: m.name, cat: m.cat, hint: sysctlHint(k, v) }
  })
})
</script>

<template>
  <div v-if="d == null" class="muted small">暂无结果</div>

  <!-- 一键诊断 -->
  <div v-else-if="tool === 'diagnose' && Array.isArray(d)" class="res">
    <div class="sum">
      <span class="tag ok">{{ diagCount.ok }} 项正常</span>
      <span v-if="diagCount.warn" class="tag warn">{{ diagCount.warn }} 项注意</span>
      <span v-if="diagCount.fail" class="tag bad">{{ diagCount.fail }} 项异常</span>
    </div>
    <div class="diag">
      <div v-for="({ it, list }, i) in diagRows" :key="i" class="d-row">
        <span :class="['dot', lvl[it.level] || 'off']" :title="lvlText[it.level]" />
        <b class="d-name">{{ it.name }}</b>
        <div v-if="list" class="d-detail">
          <div v-if="list.head" :class="['small', it.level === 'fail' ? 'bad-text' : 'warn-text']">{{ list.head }}</div>
          <div class="chips">
            <span v-for="p in list.items" :key="p.name" :class="['chip', msClass(p.ms)]">{{ p.name }} <b class="mono">{{ p.ms == null ? '超时' : p.ms + ' ms' }}</b></span>
          </div>
        </div>
        <span v-else :class="['d-detail', it.level === 'fail' ? 'bad-text' : it.level === 'warn' ? 'warn-text' : '']">{{ it.detail }}</span>
      </div>
    </div>
  </div>

  <!-- 解锁检测 -->
  <div v-else-if="tool === 'unlock' && Array.isArray(d)" class="res">
    <div class="sum"><span class="small muted">{{ unlockCount }} / {{ d.length }} 个服务解锁</span></div>
    <div class="tiles">
      <div v-for="it in d" :key="it.name" :class="['tile', 'u-' + (unlockClass[it.status] || 'none')]" :title="[it.name, it.region, it.detail].filter(Boolean).join(' · ')">
        <service-icon :name="it.name" />
        <div class="t-body">
          <b class="t-name">{{ it.name }}</b>
          <span class="small muted t-sub">
            {{ [it.region, it.detail].filter(Boolean).join(' · ') || '—' }}
            <template v-if="it.latency_ms"> · <span class="mono">{{ it.latency_ms }}ms</span></template>
          </span>
        </div>
        <span :class="['tag', unlockClass[it.status]]">{{ unlockText[it.status] || it.status }}</span>
      </div>
    </div>
  </div>

  <!-- IP 质量 -->
  <div v-else-if="tool === 'ip_quality' && d.ip" class="res">
    <div class="stats">
      <div v-if="d.native" class="stat">
        <span class="s-label">IP 属性</span>
        <span :class="['s-val', d.native === 'native' ? 'ok-text' : 'warn-text']">{{ d.native === 'native' ? '原生 IP' : '广播 IP' }}</span>
        <span class="small muted mono">注册 {{ d.reg_country }} · 定位 {{ d.country }}</span>
      </div>
      <div class="stat"><span class="s-label">IP 类型</span><span class="s-val">{{ d.type || '—' }}</span></div>
      <div class="stat"><span class="s-label">综合风险分</span><span v-if="riskKnown" :class="['s-val', riskClass(d.risk) + '-text']">{{ d.risk }}<small> / 100</small></span><span v-else class="s-val muted">未知</span></div>
      <div class="stat"><span class="s-label">黑名单</span>
        <span v-if="d.checked" :class="['s-val', d.blacklist?.length ? 'bad-text' : 'ok-text']">{{ d.blacklist?.length || 0 }}<small> / {{ d.checked }}</small></span>
        <span v-else class="s-val muted small">仅支持 IPv4</span>
      </div>
      <div class="stat"><span class="s-label">风险标记</span>
        <span v-if="ipFlags.length" class="s-val s-flags"><span v-for="f in ipFlags" :key="f" :class="['tag', riskyFlags.has(f) ? 'bad' : '']">{{ f }}</span></span>
        <span v-else :class="['s-val', d.proxy ? 'bad-text' : 'ok-text']">{{ d.proxy ? '代理' : '无' }}</span>
      </div>
    </div>
    <div class="kv">
      <span>IP</span><span class="mono">{{ d.ip }}</span>
      <span>ASN</span><span>{{ [d.asn, d.org].filter(Boolean).join(' · ') || '—' }}</span>
      <template v-if="d.isp && d.isp !== d.org"><span>ISP</span><span>{{ d.isp }}</span></template>
      <template v-if="d.reverse"><span>反向解析</span><span class="mono small">{{ d.reverse }}</span></template>
      <template v-if="d.rir || d.reg_country"><span>注册局 / 注册国</span><span class="mono">{{ [d.rir, d.reg_country].filter(Boolean).join(' · ') }}</span></template>
      <span>位置</span><span>{{ [d.country, d.city].filter(Boolean).join(' ') || '—' }}</span>
      <template v-if="d.blacklist?.length"><span>命中黑名单</span><span class="bad-text">{{ d.blacklist.join('、') }}</span></template>
    </div>
    <div v-if="d.sources?.length" class="table-wrap">
      <table class="plain">
        <thead><tr><th>数据源</th><th>结论</th></tr></thead>
        <tbody>
          <tr v-for="s in d.sources" :key="s.name">
            <td class="nowrap">{{ s.name }}</td>
            <td v-if="s.skipped" class="muted small">跳过：{{ s.skipped }}{{ /API Key/i.test(s.skipped) ? '（在「设置 → Agent 与探测」选填）' : '' }}</td>
            <td v-else-if="s.error" class="warn-text small">查询失败：{{ s.error }}</td>
            <td v-else :class="sourceRisky(s) ? 'bad-text' : ''">{{ [s.type, ...(s.flags || []), s.score].filter(Boolean).join(' · ') || '无标记' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>

  <!-- 回程路由 -->
  <div v-else-if="tool === 'trace' && Array.isArray(d)" class="traces">
    <div v-for="(t, i) in traceRows" :key="i" class="trace">
      <div class="t-head">
        <b>{{ carrier[t.carrier] || t.carrier }}</b>
        <span :class="['tag', (lineGrade[t.line] || [])[0]]">{{ t.line || '未知线路' }}</span>
        <span v-if="lineGrade[t.line]" class="small muted">{{ lineGrade[t.line][1] }}</span>
      </div>
      <div class="small muted mono t-target" :title="t.target">{{ t.target }}</div>
      <ol class="hops">
        <li v-for="(h, j) in t.taggedHops" :key="j">
          <span class="h-no">{{ h.hop || j + 1 }}</span>
          <span class="mono h-ip">{{ h.ip }}</span>
          <span v-if="h.tag" :class="['tag', 'h-tag', h.tag[2]]">{{ h.tag[1] }}</span>
          <span v-else-if="h.asn" class="h-asn mono">{{ h.asn }}</span>
          <span class="spacer" />
          <span v-if="h.rtt_ms" class="h-rtt mono">{{ num(h.rtt_ms, 1) }} ms</span>
        </li>
        <li v-if="!t.taggedHops.length" class="muted small">没有响应的节点</li>
      </ol>
    </div>
  </div>

  <!-- 测速 / iperf -->
  <div v-else-if="tool === 'speedtest' && d.server !== undefined" class="res">
    <div class="stats">
      <div class="stat"><span class="s-label">多线程下载</span><span class="s-val big ok-text">{{ num(d.down_mbps, 1) }}<small> Mbps</small></span></div>
      <div class="stat"><span class="s-label">多线程上传</span><span class="s-val big">{{ num(d.up_mbps, 1) }}<small> Mbps</small></span></div>
      <div v-if="d.single_down_mbps" class="stat"><span class="s-label">单线程下载</span><span class="s-val big">{{ num(d.single_down_mbps, 1) }}<small> Mbps</small></span></div>
      <div class="stat">
        <span class="s-label">延迟{{ d.jitter_ms != null ? ' / 抖动' : '' }}</span>
        <span class="s-val big">{{ num(d.ping_ms, 1) }}<small> ms</small></span>
        <span v-if="d.jitter_ms != null" class="small muted mono">抖动 ±{{ num(d.jitter_ms, 1) }} ms</span>
      </div>
    </div>
    <div class="small muted">测速点：<span class="mono">{{ d.server }}</span><template v-if="d.colo"> · PoP <b class="mono">{{ d.colo }}</b></template></div>
  </div>
  <div v-else-if="tool === 'iperf' && d.mbps !== undefined" class="res">
    <div class="stats">
      <div v-if="d.mode === 'both' || d.mode === 'download' || !d.mode" class="stat">
        <span class="s-label">对端 → 本机（下载）</span>
        <span class="s-val big ok-text">{{ num(d.down_mbps ?? d.mbps, 1) }}<small> Mbps</small></span>
      </div>
      <div v-if="d.mode === 'both' || d.mode === 'upload'" class="stat">
        <span class="s-label">本机 → 对端（上传）</span>
        <span class="s-val big">{{ num(d.up_mbps ?? d.mbps, 1) }}<small> Mbps</small></span>
      </div>
      <div v-if="d.streams" class="stat">
        <span class="s-label">并发线程</span>
        <span class="s-val big">{{ d.streams }}<small> 线程</small></span>
      </div>
      <div v-if="d.retransmits !== undefined" class="stat">
        <span class="s-label">TCP 重传</span>
        <span :class="['s-val', 'big', d.retransmits > 50 ? 'warn-text' : '']">{{ d.retransmits }}<small> 次</small></span>
      </div>
    </div>
    <div class="small muted">iperf3 实测 10 秒平均吞吐。重传偏高时可结合「网络优化」调整缓冲档位。</div>
  </div>

  <!-- Reality 目标扫描 -->
  <div v-else-if="tool === 'reality_scan' && Array.isArray(d)" class="res">
    <div class="sum">
      <span class="tag ok">{{ realityOk }} / {{ d.length }} 个可用</span>
      <span v-if="realityCdn" class="tag warn">{{ realityCdn }} 个走 CDN</span>
      <span v-if="realitySorted[0]?.ok" class="small">
        推荐 <b class="mono">{{ realitySorted[0].domain }}</b>（{{ Math.round(realitySorted[0].handshake_ms) }} ms）
        <button type="button" class="link-btn small" style="margin-left: 4px" @click="copyDomain(realitySorted[0].domain)">复制</button>
      </span>
      <span class="spacer" />
      <div class="pill-tabs">
        <button type="button" :class="['p-tab', { on: realityFilter === 'all' }]" @click="realityFilter = 'all'">全部 ({{ d.length }})</button>
        <button type="button" :class="['p-tab', { on: realityFilter === 'ok' }]" @click="realityFilter = 'ok'">仅可用 ({{ realityOk }})</button>
        <button type="button" :class="['p-tab', { on: realityFilter === 'nocdn' }]" @click="realityFilter = 'nocdn'">排除 CDN ({{ d.length - realityCdn }})</button>
      </div>
    </div>
    <div v-if="!cdnChecked" class="banner warn">这份结果来自旧版 Agent，没有检测目标是否走 CDN。升级 Agent 后重新扫描。</div>
    <div v-else-if="realityCdn && !realityOk" class="banner warn"><span>
      Reality 会把未通过认证的连接原样转发给目标站。目标走 CDN 时，扫描器会把这台 VPS 当成该 CDN 的中转 IP，跑掉流量。可以在上方填入和 VPS 同机房、不走 CDN 的候选域名重新扫描。
    </span></div>
    <div class="table-wrap">
      <table class="plain">
        <thead><tr><th>目标站</th><th title="TLS 1.3、HTTP/2、X25519 三项都要支持；PQ 表示支持后量子 ML-KEM-768">握手特性</th><th>握手</th><th>CDN</th><th>结论</th></tr></thead>
        <tbody>
          <tr v-for="c in realityFiltered" :key="c.domain" :class="{ dim: !c.ok }">
            <td class="mono small">
              <span class="dom-cell">
                <span>{{ c.domain }}</span>
                <button v-if="c.ok" type="button" class="copy-mini" title="复制域名" @click="copyDomain(c.domain)">复制</button>
              </span>
            </td>
            <td class="nowrap feats">
              <span :class="c.tls13 ? 'ok-text' : 'bad-text'">{{ c.tls13 ? '' : '✕' }}TLS1.3</span>
              <span :class="c.h2 ? 'ok-text' : 'bad-text'">{{ c.h2 ? '' : '✕' }}H2</span>
              <span :class="c.x25519 ? 'ok-text' : 'bad-text'">{{ c.x25519 ? '' : '✕' }}X25519</span>
              <span v-if="c.mlkem768" class="pq-badge" title="支持 X25519MLKEM768 后量子密钥交换">PQ</span>
            </td>
            <td :class="['mono', 'nowrap', hsClass(c.handshake_ms)]">{{ c.handshake_ms ? Math.round(c.handshake_ms) + ' ms' : '—' }}</td>
            <td class="nowrap">
              <span v-if="!('cdn' in c)" class="muted small">未检测</span>
              <span v-else-if="c.cdn" class="warn-text" :title="c.cdn_by">{{ c.cdn }}</span>
              <span v-else class="ok-text small">无</span>
            </td>
            <td class="verdict">
              <span :class="['tag', c.ok ? 'ok' : 'bad']">{{ realityVerdict(c) }}</span>
              <span v-if="realityReason(c)" class="small muted reason" :title="realityReason(c)">{{ realityReason(c) }}</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>

  <!-- 网络状态 -->
  <div v-else-if="tool === 'net_status' && d.values" class="res">
    <div v-if="!d.supported" class="banner warn">{{ d.reason || '这台机器不支持修改拥塞控制' }}</div>
    <div v-else-if="d.live_qdisc && d.qdisc && d.live_qdisc !== d.qdisc && d.live_qdisc !== 'noqueue'" class="banner warn">
      运行网卡 {{ d.iface || '' }} 当前队列为 <code class="mono">{{ d.live_qdisc }}</code>，与默认配置 <code class="mono">{{ d.qdisc }}</code> 不一致；在「网络优化」应用一次即可即时刷新，无需重启。
    </div>
    <div class="stats">
      <div class="stat">
        <span class="s-label">拥塞控制</span>
        <span :class="['s-val', d.congestion === 'bbr' ? 'ok-text' : 'warn-text']">{{ d.congestion || '—' }}<small v-if="d.bbr_version && d.congestion === 'bbr'"> {{ d.bbr_version }}</small></span>
      </div>
      <div class="stat">
        <span class="s-label">运行队列</span>
        <span class="s-val">{{ d.live_qdisc || d.qdisc || '—' }}<small v-if="d.iface"> · {{ d.iface }}</small></span>
      </div>
      <div class="stat">
        <span class="s-label">面板优化</span>
        <span :class="['s-val', d.tuned ? 'ok-text' : 'muted']">{{ d.tuned ? (PROFILE_LABEL[d.profile] ? `已应用 (${PROFILE_LABEL[d.profile]})` : '已应用') : '未应用' }}</span>
      </div>
      <div v-if="d.mem_total" class="stat">
        <span class="s-label">主机内存</span>
        <span class="s-val">{{ bytes(d.mem_total, 0) }}</span>
      </div>
    </div>
    <div class="kv">
      <span>内核</span><span class="mono">{{ d.kernel || '—' }}</span>
      <span>虚拟化</span><span>{{ d.virt || '—' }}</span>
      <span>默认队列</span><span class="mono">{{ d.qdisc || '—' }}</span>
      <span>可用算法</span><span class="mono">{{ d.available || '—' }}</span>
    </div>
    <div class="table-wrap">
      <table class="plain">
        <thead><tr><th>参数</th><th>说明</th><th>当前值</th></tr></thead>
        <tbody>
          <tr v-for="row in netStatusRows" :key="row.key">
            <td class="mono small">{{ row.key }}</td>
            <td class="small muted">{{ row.name }}</td>
            <td class="mono small">{{ row.value || '—' }}<span v-if="row.hint" class="muted">（{{ row.hint }}）</span></td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>

  <!-- 网络优化 -->
  <div v-else-if="tool === 'tune_net' && (d.changes || d.diff)" class="res">
    <div class="sum tune-bar">
      <span :class="['tag', d.applied ? 'ok' : 'info']">{{ d.applied ? '已应用生效' : '预览（未写入）' }}</span>
      <span v-if="d.profile" class="tag">{{ PROFILE_LABEL[d.profile] || d.profile }}</span>
      <span v-if="d.qdisc" class="tag">BBR + {{ d.qdisc }}</span>
      <span v-if="d.max_buf_bytes" class="small muted mono">BDP {{ bytes(d.bdp_bytes, 1) }} → 缓冲上限 {{ bytes(d.max_buf_bytes, 0) }}</span>
      <span v-if="d.mem_capped" class="tag warn">已按内存上限收紧</span>
      <span v-if="d.live_qdisc_applied" class="tag ok">网卡队列已实时生效</span>
      <span class="spacer" />
      <span class="small muted">{{ tuneChangedCount }} 项变动<template v-if="tuneChanges.length > tuneChangedCount"> / 共 {{ tuneChanges.length }} 项</template></span>
    </div>

    <div v-if="tuneChanges.length" class="tune-filters">
      <div class="pill-tabs">
        <button type="button" :class="['p-tab', { on: tuneFilter === 'changed' }]" @click="tuneFilter = 'changed'">仅看变动 ({{ tuneChangedCount }})</button>
        <button type="button" :class="['p-tab', { on: tuneFilter === 'all' }]" @click="tuneFilter = 'all'">全部参数 ({{ tuneChanges.length }})</button>
      </div>
      <div class="pill-tabs">
        <button type="button" :class="['p-tab', { on: tuneCat === 'all' }]" @click="tuneCat = 'all'">全部分类</button>
        <button v-for="c in CATEGORIES" :key="c.id" type="button" :class="['p-tab', { on: tuneCat === c.id }]" @click="tuneCat = c.id">{{ c.label }}</button>
      </div>
    </div>

    <div v-if="!tuneChanges.length || (tuneFilter === 'changed' && tuneChangedCount === 0)" class="tune-ok">
      所有受管参数均已符合目标方案，无需修改。
    </div>
    <div v-else-if="!tuneFiltered.length" class="tune-ok">该分类下没有待变动项。</div>
    <div v-else class="table-wrap">
      <table class="plain tune-tbl">
        <thead><tr><th>参数</th><th>当前值</th><th>目标值</th></tr></thead>
        <tbody>
          <tr v-for="c in tuneFiltered" :key="c.key" :class="{ dim: !c.changed }">
            <td>
              <div class="t-key">
                <span class="mono small">{{ c.key }}</span>
                <span v-if="c.liveOnly" class="tag info">实时</span>
                <span v-else-if="tuneCat === 'all'" class="cat-badge">{{ CATEGORY_MAP[c.category]?.label }}</span>
              </div>
              <div v-if="c.name && c.name !== c.key" class="small muted">{{ c.name }}</div>
            </td>
            <td class="mono small">
              <span :class="{ 'del-val': c.changed }">{{ c.current || '—' }}</span>
              <span v-if="sysctlHint(c.key, c.current)" class="muted">（{{ sysctlHint(c.key, c.current) }}）</span>
            </td>
            <td class="mono small">
              <span :class="c.changed ? 'add-val' : 'muted'">{{ c.target || '—' }}</span>
              <span v-if="sysctlHint(c.key, c.target)" class="muted">（{{ sysctlHint(c.key, c.target) }}）</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>

  <pre v-else class="pre light">{{ typeof d === 'string' ? d : JSON.stringify(d, null, 2) }}</pre>
</template>

<style scoped>
.res { display: flex; flex-direction: column; gap: 14px; min-width: 0; }
.sum { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.chips { display: flex; flex-wrap: wrap; gap: 6px; }
.chip { display: inline-flex; align-items: center; gap: 6px; height: 24px; padding: 0 8px; border-radius: 4px; font-size: 12px; background: var(--c-surface); color: var(--c-text-2); white-space: nowrap; }
.chip b { font-weight: 500; font-size: 12px; }
.chip.ok b { color: var(--c-primary); }
.chip.warn b { color: var(--c-warning); }
.chip.bad { background: var(--c-danger-soft); }
.chip.bad b { color: var(--c-danger); }

.diag { display: flex; flex-direction: column; font-size: 13px; }
.d-row { display: grid; grid-template-columns: 8px 96px minmax(0, 1fr); gap: 12px; align-items: baseline; padding: 9px 0; border-top: 1px solid var(--c-border); }
.d-row:first-child { border-top: 0; padding-top: 2px; }
.d-row .dot { align-self: start; margin-top: 6px; }
.d-name { font-weight: 600; }
.d-detail { min-width: 0; word-break: break-word; color: var(--c-text-2); display: flex; flex-direction: column; gap: 6px; }

.tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); grid-auto-rows: 1fr; gap: 10px; }
.tile { border: 1px solid var(--c-border); border-radius: 6px; padding: 12px; display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: center; gap: 12px; min-width: 0; }
.tile.u-bad { background: #fffafa; border-color: #f3d6db; }
.tile.u-bad :deep(.si), .tile.u-none :deep(.si) { filter: grayscale(.6); opacity: .75; }
.t-body { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.t-name, .t-sub { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.t-name { font-size: 14px; }
.t-head { display: flex; align-items: center; gap: 8px; justify-content: space-between; }

.stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 10px; }
.stat { border: 1px solid var(--c-border); border-radius: 6px; padding: 10px 14px; display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.s-label { font-size: 12px; color: var(--c-muted); }
.s-val { font-size: 17px; font-weight: 600; font-family: var(--mono); overflow-wrap: anywhere; }
.s-val.big { font-size: 24px; }
.s-val small { font-size: 12px; font-weight: 400; color: var(--c-muted); }
.s-flags { display: flex; flex-wrap: wrap; gap: 4px; font-family: inherit; }

.traces { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 12px; }
.trace { border: 1px solid var(--c-border); border-radius: 6px; padding: 12px 14px; min-width: 0; }
.trace .t-head { justify-content: flex-start; }
.t-target { margin: 2px 0 8px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.hops { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; }
.hops li { display: flex; align-items: center; gap: 6px; min-height: 24px; font-size: 12px; }
.h-no { width: 18px; text-align: right; color: var(--c-muted); font-family: var(--mono); font-size: 11px; flex: none; font-variant-numeric: tabular-nums; }
.h-ip { font-size: 12px; font-variant-numeric: tabular-nums; }
.h-tag { height: 18px; padding: 0 6px; font-size: 11px; }
.h-asn { font-size: 11px; color: var(--c-muted); }
.h-rtt { font-size: 11.5px; color: var(--c-muted); font-variant-numeric: tabular-nums; white-space: nowrap; }

table.plain tr.dim td { color: var(--c-muted); }
.dom-cell { display: inline-flex; align-items: center; gap: 6px; }
.copy-mini { border: 1px solid var(--c-border); background: #fff; color: var(--c-muted); border-radius: 3px; font: inherit; font-size: 11px; padding: 0 5px; height: 19px; cursor: pointer; opacity: 0; transition: opacity .15s, border-color .15s, color .15s; }
tr:hover .copy-mini, .copy-mini:focus-visible { opacity: 1; }
.copy-mini:hover { border-color: var(--c-primary); color: var(--c-primary); }
.pq-badge { display: inline-block; font-size: 10.5px; padding: 0 4px; border-radius: 3px; background: var(--c-primary-soft); color: var(--c-primary); font-weight: 600; }
.feats { font-family: var(--mono); font-size: 11px; }
.feats span + span { margin-left: 6px; }
.verdict .reason { display: block; margin-top: 3px; max-width: 190px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ok-text { color: var(--c-primary); }
.bad-text { color: var(--c-danger); }
.warn-text { color: var(--c-warning); }

.tune-bar { row-gap: 6px; }
.tune-filters { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; }
.pill-tabs { display: flex; flex-wrap: wrap; gap: 4px; }
.p-tab { height: 26px; padding: 0 10px; border-radius: 4px; border: 1px solid var(--c-border); background: #fff; color: var(--c-text-2); font: inherit; font-size: 12px; cursor: pointer; transition: background-color .15s, border-color .15s, color .15s; }
.p-tab:hover { border-color: var(--c-border-strong); color: var(--c-text); }
.p-tab.on { border-color: var(--c-primary); background: var(--c-primary-soft); color: var(--c-primary); font-weight: 500; }
.tune-ok { padding: 14px 16px; border-radius: 6px; background: var(--c-surface); color: var(--c-text-2); font-size: 13px; }
.tune-tbl td { vertical-align: top; }
.t-key { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.cat-badge { font-size: 11px; color: var(--c-muted); background: var(--c-surface); padding: 1px 6px; border-radius: 3px; }
.del-val { color: var(--c-muted); text-decoration: line-through; }
.add-val { color: var(--c-primary); font-weight: 600; }
</style>
