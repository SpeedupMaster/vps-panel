import { bytes } from './format.js'

export const PROFILES = [
  {
    value: 'conservative',
    label: '保守',
    badge: '低内存稳妥',
    factor: 2,
    rangeText: '4 – 16 MB',
    desc: '按 2× BDP 分配缓冲（有效窗口约 1× BDP），适合小内存或高并发短连接节点。',
  },
  {
    value: 'balanced',
    label: '均衡',
    badge: '推荐',
    factor: 3,
    rangeText: '8 – 32 MB',
    desc: '按 3× BDP 分配缓冲（有效窗口约 1.5× BDP），兼顾跨境单流吞吐与晚高峰抗抖动。',
  },
  {
    value: 'aggressive',
    label: '激进',
    badge: '高吞吐',
    factor: 4,
    rangeText: '16 – 64 MB+',
    desc: '按 4× BDP 分配缓冲并放大默认队列，适合大带宽高延迟线路拉满单流速度。',
  },
]

export const QDISCS = [
  { value: 'fq', label: 'fq', badge: '推荐', desc: '与 BBR 搭配最佳，提供精准的发包步调（Pacing）控制，降低跨境突发丢包。' },
  { value: 'fq_codel', label: 'fq_codel', badge: '', desc: '主动队列管理，抑制缓冲膨胀，适合交互式低延迟场景。' },
  { value: 'cake', label: 'cake', badge: '', desc: '公平队列整形，需要内核支持 sch_cake 模块。' },
]

export const CATEGORIES = [
  { id: 'congestion', label: '拥塞与队列', summary: '开启 BBR、即时切换运行网卡队列、关闭空闲慢启动与历史惩罚缓存' },
  { id: 'buffer', label: 'TCP / UDP 缓冲', summary: '按带宽 × RTT 匹配收发上限，同步优化 UDP / QUIC 默认缓冲与发送水位' },
  { id: 'connection', label: '连接复用与握手', summary: '开启 TFO、TIME_WAIT 复用、缩短孤儿连接回收与保活探测周期' },
  { id: 'queue', label: '抗突发与队列', summary: '放大网卡软中断队列、半连接/全连接队列，开启 SYN Cookie 与 RFC1337 防护' },
]

export const CATEGORY_MAP = Object.fromEntries(CATEGORIES.map((c) => [c.id, c]))

export const PROFILE_LABEL = Object.fromEntries(PROFILES.map((p) => [p.value, p.label]))

export const SYSCTL_META = {
  'net.core.default_qdisc': { name: '默认队列调度器', cat: 'congestion', desc: '新接口与重启后的默认队列算法' },
  'net.ipv4.tcp_congestion_control': { name: 'TCP 拥塞控制', cat: 'congestion', desc: '使用 BBR 提升高延迟丢包线路吞吐' },
  'net.ipv4.tcp_slow_start_after_idle': { name: '空闲后慢启动', cat: 'congestion', desc: '关闭后长连接空闲恢复无需重新爬坡' },
  'net.ipv4.tcp_no_metrics_save': { name: '禁用历史拥塞缓存', cat: 'congestion', desc: '避免晚高峰丢包记录持续拖累新连接' },
  'net.ipv4.tcp_mtu_probing': { name: 'MTU 黑洞探测', cat: 'congestion', desc: '检测到路径 MTU 黑洞时自动降载避障' },
  'net.ipv4.tcp_ecn': { name: 'ECN 协商模式', cat: 'congestion', desc: '被动接受 ECN，不主动发起以免被中间件丢弃' },
  'net.ipv4.tcp_window_scaling': { name: 'TCP 窗口缩放', cat: 'congestion', desc: '启用大窗口扩展（超过 64 KB 的前提）' },
  'net.ipv4.tcp_sack': { name: '选择性确认 SACK', cat: 'congestion', desc: '丢包时只重传缺失分段，降低重传开销' },
  'net.ipv4.tcp_timestamps': { name: 'TCP 时间戳', cat: 'congestion', desc: '支持精准 RTT 采样、PAWS 与连接复用' },

  'net.ipv4.tcp_moderate_rcvbuf': { name: '接收缓冲自动调优', cat: 'buffer', desc: '允许内核按连接速率自动放大接收窗口' },
  'net.core.rmem_max': { name: 'Socket 最大接收缓冲', cat: 'buffer', unit: 'bytes', desc: 'TCP / UDP / QUIC 接收缓冲总上限' },
  'net.core.wmem_max': { name: 'Socket 最大发送缓冲', cat: 'buffer', unit: 'bytes', desc: 'TCP / UDP / QUIC 发送缓冲总上限' },
  'net.core.rmem_default': { name: 'Socket 默认接收缓冲', cat: 'buffer', unit: 'bytes', desc: '直接提升 UDP / QUIC / Hysteria2 初始缓冲' },
  'net.core.wmem_default': { name: 'Socket 默认发送缓冲', cat: 'buffer', unit: 'bytes', desc: '直接提升 UDP / QUIC 出站初始缓冲' },
  'net.ipv4.tcp_rmem': { name: 'TCP 接收缓冲三元组', cat: 'buffer', unit: 'triple', desc: '最小 / 默认 / 最大接收缓冲' },
  'net.ipv4.tcp_wmem': { name: 'TCP 发送缓冲三元组', cat: 'buffer', unit: 'triple', desc: '最小 / 默认 / 最大发送缓冲' },
  'net.ipv4.udp_rmem_min': { name: 'UDP 最小接收缓冲', cat: 'buffer', unit: 'bytes', desc: '内存承压时保障 UDP 收包底线' },
  'net.ipv4.udp_wmem_min': { name: 'UDP 最小发送缓冲', cat: 'buffer', unit: 'bytes', desc: '内存承压时保障 UDP 发包底线' },
  'net.core.optmem_max': { name: '辅助控制缓冲上限', cat: 'buffer', unit: 'bytes', desc: '提升 GSO / QUIC 控制消息承载能力' },
  'net.ipv4.tcp_notsent_lowat': { name: '未发送队列低水位', cat: 'buffer', unit: 'bytes', desc: '避免虚拟化调度下发包饥饿，同时控制排队延迟' },

  'net.ipv4.tcp_fastopen': { name: 'TCP Fast Open', cat: 'connection', desc: '客户端与服务端均启用 TFO，减少握手往返' },
  'net.ipv4.tcp_tw_reuse': { name: 'TIME_WAIT 复用', cat: 'connection', desc: '出站代理连接快速复用 TIME_WAIT 端口' },
  'net.ipv4.tcp_fin_timeout': { name: 'FIN_WAIT_2 超时', cat: 'connection', unit: 'sec', desc: '加快半关闭连接回收' },
  'net.ipv4.tcp_keepalive_time': { name: '保活空闲时长', cat: 'connection', unit: 'sec', desc: '及时清理死连接，释放代理并发资源' },
  'net.ipv4.tcp_keepalive_intvl': { name: '保活探测间隔', cat: 'connection', unit: 'sec', desc: '异常连接探测重试间隔' },
  'net.ipv4.tcp_keepalive_probes': { name: '保活探测次数', cat: 'connection', desc: '连续无响应后断开的探测次数' },
  'net.ipv4.ip_local_port_range': { name: '本地临时端口范围', cat: 'connection', desc: '避开 10085 等面板/Xray 监听端口' },

  'net.core.netdev_max_backlog': { name: '网卡收包队列上限', cat: 'queue', desc: '吸收高带宽突发流量，减少软中断丢包' },
  'net.core.somaxconn': { name: '监听全连接队列', cat: 'queue', desc: '提升高并发建连承载能力' },
  'net.ipv4.tcp_max_syn_backlog': { name: 'SYN 半连接队列', cat: 'queue', desc: '减少并发握手峰值时的 SYN 丢弃' },
  'net.ipv4.tcp_max_tw_buckets': { name: 'TIME_WAIT 桶上限', cat: 'queue', desc: '仅向上扩容，防止高并发下触发连接重置' },
  'net.ipv4.tcp_syncookies': { name: 'SYN Cookie 防护', cat: 'queue', desc: '半连接队列打满时防御 SYN Flood' },
  'net.ipv4.tcp_rfc1337': { name: 'RFC 1337 防护', cat: 'queue', desc: '忽略 TIME_WAIT 状态的伪造 RST 报文' },
}

const MiB = 1024 * 1024
const KiB = 1024
const LOW_RAM = 512 * MiB

function alignUp(v, step) {
  if (!step || v <= 0) return v
  return Math.ceil(v / step) * step
}

// Mirrors internal/agent/tasks/net.go calcTunePlan so the UI preview matches the agent byte-for-byte.
export function calcPlanPreview({ profile = 'balanced', bwMbps = 1000, rttMs = 180, memBytes = 0 } = {}) {
  const bw = Number(bwMbps) > 0 ? Number(bwMbps) : 1000
  const rtt = Number(rttMs) > 0 ? Number(rttMs) : 180
  const mem = Number(memBytes) > 0 ? Number(memBytes) : 0
  const bdp = Math.floor((bw * 1e6) / 8 * rtt / 1000)

  let factor = 3
  let lo = 8 * MiB
  let hi = 32 * MiB
  let rmemDef = 262144
  let wmemDef = 131072
  let coreDef = 524288
  let notsentLowat = 131072
  let backlog = 8192

  if (profile === 'conservative') {
    factor = 2
    lo = 4 * MiB
    hi = 16 * MiB
    rmemDef = 131072
    wmemDef = 65536
    coreDef = 262144
    notsentLowat = 65536
    backlog = 4096
  } else if (profile === 'aggressive') {
    factor = 4
    lo = 16 * MiB
    hi = bw >= 2000 && (mem === 0 || mem >= 4 * 1024 * MiB) ? 128 * MiB : 64 * MiB
    rmemDef = 524288
    wmemDef = 262144
    coreDef = 1048576
    notsentLowat = 262144
    backlog = 16384
  }

  let maxBuf = Math.max(lo, Math.min(hi, alignUp(Math.floor(bdp * factor), MiB)))
  let memCapped = false

  if (mem > 0 && mem < LOW_RAM) {
    const scale = mem / LOW_RAM
    const scaled = Math.floor(maxBuf * scale)
    const memCap = Math.max(MiB, Math.floor(mem / 64))
    let target = Math.max(MiB, Math.min(scaled, memCap))
    target = Math.max(MiB, Math.floor(target / (256 * KiB)) * (256 * KiB))
    if (target < maxBuf) {
      maxBuf = target
      memCapped = true
    }
    rmemDef = Math.min(131072, Math.max(16384, Math.floor(rmemDef * scale)))
    wmemDef = Math.min(65536, Math.max(16384, Math.floor(wmemDef * scale)))
    coreDef = Math.min(262144, Math.max(65536, Math.floor(coreDef * scale)))
    notsentLowat = Math.min(notsentLowat, 65536)
    backlog = Math.min(backlog, 4096)
  } else if (mem >= LOW_RAM) {
    const memCap = Math.floor(mem / 16)
    if (maxBuf > memCap) {
      maxBuf = Math.max(4 * MiB, Math.floor(memCap / MiB) * MiB)
      memCapped = true
    }
  }

  return {
    bdpBytes: bdp,
    maxBufBytes: maxBuf,
    effWinBytes: Math.floor(maxBuf / 2), // Linux tcp_adv_win_scale=1 reserves ~50% for sk_buff overhead
    rmemDef: Math.min(rmemDef, maxBuf),
    wmemDef: Math.min(wmemDef, maxBuf),
    coreDef: Math.min(coreDef, maxBuf),
    notsentLowat,
    backlog,
    memCapped,
  }
}

export function formatSysctlVal(key, val) {
  if (val == null || val === '') return ''
  const s = String(val).trim()
  const meta = SYSCTL_META[key]
  if (!meta?.unit) return ''
  if (meta.unit === 'bytes' && /^\d+$/.test(s)) return bytes(Number(s), 0)
  if (meta.unit === 'triple') {
    const parts = s.split(/\s+/)
    if (parts.length === 3 && parts.every((x) => /^\d+$/.test(x))) {
      return parts.map((x) => bytes(Number(x), 0)).join(' / ')
    }
  }
  if (meta.unit === 'sec' && /^\d+$/.test(s)) return `${s} 秒`
  return ''
}

export function sysctlMeta(key) {
  if (key.startsWith('live_qdisc')) {
    return { name: '运行网卡实时队列', cat: 'congestion', desc: '通过 tc 立即刷新活动网卡队列，无需重启' }
  }
  return SYSCTL_META[key] || { name: key, cat: 'queue', desc: '' }
}

// Normalizes both new structured `data.changes` and legacy `data.diff` arrays into a uniform list.
export function parseTuneChanges(data) {
  if (!data) return []
  if (Array.isArray(data.changes) && data.changes.length) {
    return data.changes.map((c) => {
      const m = sysctlMeta(c.key)
      return {
        key: c.key,
        name: m.name,
        desc: m.desc,
        category: c.category || m.cat || 'queue',
        current: c.current ?? '',
        target: c.target ?? '',
        changed: !!c.changed,
        liveOnly: !!c.live_only,
      }
    })
  }
  if (Array.isArray(data.diff) && data.diff.length) {
    const map = new Map()
    for (const line of data.diff) {
      const m = /^([+-])\s+(.+?)\s*=\s*(.*)$/.exec(line)
      if (!m) continue
      const [, sign, key, val] = m
      if (!map.has(key)) {
        const meta = sysctlMeta(key)
        map.set(key, { key, name: meta.name, desc: meta.desc, category: meta.cat, current: '', target: '', changed: true, liveOnly: key.startsWith('live_qdisc') })
      }
      const item = map.get(key)
      if (sign === '-') item.current = val
      else item.target = val
    }
    return [...map.values()]
  }
  return []
}
