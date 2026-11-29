<script setup>
import { ref, shallowRef, computed, watch, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { VueFlow, Handle, Position, MarkerType, useVueFlow } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import '@vue-flow/core/dist/style.css'
import '@vue-flow/core/dist/theme-default.css'
import '@vue-flow/controls/dist/style.css'
import { NButton } from 'naive-ui'
import { api } from '../api'
import { on } from '../store'
import { run } from '../helpers'
import { bytes, latClass } from '../format'
import { isMobile } from '../mobile'
import RegionBadge from '../components/RegionBadge.vue'
import Icon from '../components/Icon.vue'

const router = useRouter()
const { fitView } = useVueFlow()

const topo = shallowRef(null)
const filter = ref('all') // 'all' | 'chain' | 'active'
const hoverNode = ref(null)
const hoverEdge = ref(null)
const dragged = ref(new Map())

watch(isMobile, () => { dragged.value = new Map() })
watch(filter, () => {
  hoverNode.value = null
  hoverEdge.value = null
  nextTick(() => fitView({ padding: 0.14, duration: 240 }))
})

let loadAbort = null
async function load() {
  loadAbort?.abort()
  const ac = new AbortController()
  loadAbort = ac
  const r = await run(() => api.get('/topology', { signal: ac.signal }))
  if (!ac.signal.aborted && r) topo.value = r
}
onMounted(load)
const off = on('route', load)
const timer = setInterval(() => { if (!document.hidden) load() }, 60000)
onBeforeUnmount(() => { off(); clearInterval(timer); loadAbort?.abort() })

function onNodeDragStop({ node }) {
  if (!node?.id || node.type === 'lane' || !node.position) return
  const next = new Map(dragged.value)
  next.set(node.id, { x: node.position.x, y: node.position.y })
  dragged.value = next
}
function resetLayout() {
  dragged.value = new Map()
  nextTick(() => fitView({ padding: 0.14, duration: 260 }))
}

const ROLE_LABELS = { entry: '入口', landing: '落地', direct: '直连' }
function roleTags(roles) {
  return (roles || []).map((r) => ({
    key: r,
    label: ROLE_LABELS[r] || r,
    cls: r === 'entry' ? 'ok' : r === 'landing' ? 'info' : 'neutral',
  }))
}

function markerFor(color, width) {
  const sz = Math.max(8.5, Math.round((13.5 - width * 1.05) * 10) / 10)
  return { type: MarkerType.ArrowClosed, color, width: sz, height: sz }
}

function edgeWidth(b, backup, down) {
  if (down) return 2.4
  if (backup) return 1.4
  if (!b || b <= 0) return 1.5
  // Log scale: 100 KB -> ~2.3px, 10 MB -> ~3.2px, 1 GB -> ~4.1px, 10 GB -> ~4.6px
  return Math.min(4.8, Math.max(1.8, 1.4 + Math.log10(b / 1024 + 1) * 0.46))
}

// Compute filtered nodes/edges and dual-swimlane layout
const layout = computed(() => {
  const tp = topo.value
  if (!tp || !tp.nodes?.length) return { nodes: [], edges: [], meta: { chainCount: 0, directCount: 0, totalBytes: 0 } }

  const rawEdges = (tp.edges || []).filter((e) => {
    if (filter.value === 'chain') return e.to !== 0
    if (filter.value === 'active') return e.today_bytes > 0 || e.down
    return true
  })

  const nodeMap = new Map(tp.nodes.map((n) => [n.id, n]))
  const chainOutSet = new Set()
  const directOutSet = new Set()
  const landingInSet = new Set()
  const nodeBytes = new Map()
  const landingBytes = new Map()

  for (const e of rawEdges) {
    if (e.to === 0) {
      directOutSet.add(e.from)
    } else {
      chainOutSet.add(e.from)
      landingInSet.add(e.to)
      landingBytes.set(e.to, (landingBytes.get(e.to) || 0) + (e.today_bytes || 0))
    }
    nodeBytes.set(e.from, (nodeBytes.get(e.from) || 0) + (e.today_bytes || 0))
    if (e.to !== 0) nodeBytes.set(e.to, (nodeBytes.get(e.to) || 0) + (e.today_bytes || 0))
  }

  const chainEntries = []
  const landings = []
  const directOnly = []
  const idle = []

  for (const n of tp.nodes) {
    const isChainEntry = chainOutSet.has(n.id)
    const isLanding = landingInSet.has(n.id) || (filter.value !== 'active' && (n.roles || []).includes('landing') && !isChainEntry)
    const isDirect = directOutSet.has(n.id)

    if (isChainEntry) {
      chainEntries.push(n)
    } else if (isLanding && (filter.value !== 'active' || landingInSet.has(n.id))) {
      landings.push(n)
    } else if (isDirect) {
      directOnly.push(n)
    } else if (filter.value === 'all') {
      idle.push(n)
    }
  }

  // Sort each lane cleanly: highest traffic first, then original sort
  chainEntries.sort((a, b) => (nodeBytes.get(b.id) || 0) - (nodeBytes.get(a.id) || 0))
  landings.sort((a, b) => (landingBytes.get(b.id) || 0) - (landingBytes.get(a.id) || 0))
  directOnly.sort((a, b) => (nodeBytes.get(b.id) || 0) - (nodeBytes.get(a.id) || 0))

  const vertical = isMobile.value
  const NODE_W = 216
  const NODE_H = 82
  const ROW_GAP = 22
  const ROW_PITCH = NODE_H + ROW_GAP
  const hasChain = chainEntries.length > 0 || landings.length > 0
  const hasDirect = directOnly.length > 0 || chainEntries.some((n) => directOutSet.has(n.id))
  const hasInternet = hasChain || hasDirect

  const COL_ENTRY_X = 0
  const COL_LAND_X = 410
  const COL_NET_X = hasChain ? 800 : 490

  const nodes = []
  const nodePos = new Map()
  const dualHandleOffset = new Map() // nodeId -> pixel offset from node top for out-direct handle

  let cursorY = 44

  // --- Band 1: Chain Swimlane (Entry -> Landing -> Internet) ---
  let band1Top = cursorY
  let band1Bottom = cursorY
  if (hasChain) {
    if (!vertical) {
      nodes.push({
        id: 'lane-chain',
        type: 'lane',
        position: { x: 0, y: band1Top - 34 },
        draggable: false,
        selectable: false,
        focusable: false,
        data: { title: '中转链路', desc: '入口 → 落地 → 互联网' },
      })
    }
    const maxRows = Math.max(chainEntries.length, landings.length, 1)
    const bandH = maxRows * ROW_PITCH - ROW_GAP
    const entryStart = band1Top + (bandH - (chainEntries.length * ROW_PITCH - ROW_GAP)) / 2
    const landStart = band1Top + (bandH - (landings.length * ROW_PITCH - ROW_GAP)) / 2

    chainEntries.forEach((n, i) => {
      const id = String(n.id)
      const isDual = directOutSet.has(n.id)
      // Upper entries exit their direct line from upper-right edge; lower entries from lower-right edge
      const directOffset = i < chainEntries.length / 2 ? 18 : NODE_H - 18
      if (isDual) dualHandleOffset.set(n.id, directOffset)
      const defPos = vertical ? { x: i * 240, y: 0 } : { x: COL_ENTRY_X, y: Math.round(entryStart + i * ROW_PITCH) }
      const pos = dragged.value.get(id) || defPos
      nodePos.set(n.id, pos)
      nodes.push({
        id,
        type: 'server',
        position: pos,
        sourcePosition: vertical ? Position.Bottom : Position.Right,
        targetPosition: vertical ? Position.Top : Position.Left,
        data: {
          ...n,
          _today: nodeBytes.get(n.id) || 0,
          _hasIn: false,
          _hasOut: true,
          _dualDirect: isDual,
          _directTop: directOffset,
          _vertical: vertical,
        },
      })
    })

    landings.forEach((n, i) => {
      const id = String(n.id)
      const defPos = vertical ? { x: i * 240, y: 210 } : { x: COL_LAND_X, y: Math.round(landStart + i * ROW_PITCH) }
      const pos = dragged.value.get(id) || defPos
      nodePos.set(n.id, pos)
      nodes.push({
        id,
        type: 'server',
        position: pos,
        sourcePosition: vertical ? Position.Bottom : Position.Right,
        targetPosition: vertical ? Position.Top : Position.Left,
        data: {
          ...n,
          _today: landingBytes.get(n.id) || 0,
          _hasIn: true,
          _hasOut: true,
          _dualDirect: false,
          _vertical: vertical,
        },
      })
    })

    band1Bottom = band1Top + bandH
    cursorY = band1Bottom + 74
  }

  // --- Band 2: Direct-Only Swimlane (Direct -> Internet) ---
  let band2Top = cursorY
  let band2Bottom = cursorY
  if (directOnly.length > 0) {
    if (!vertical) {
      nodes.push({
        id: 'lane-direct',
        type: 'lane',
        position: { x: 0, y: band2Top - 34 },
        draggable: false,
        selectable: false,
        focusable: false,
        data: { title: '直连出口', desc: '按今日流量降序，直达互联网' },
      })
    }
    directOnly.forEach((n, i) => {
      const id = String(n.id)
      const defPos = vertical
        ? { x: i * 240, y: hasChain ? 420 : 0 }
        : { x: COL_ENTRY_X, y: Math.round(band2Top + i * ROW_PITCH) }
      const pos = dragged.value.get(id) || defPos
      nodePos.set(n.id, pos)
      nodes.push({
        id,
        type: 'server',
        position: pos,
        sourcePosition: vertical ? Position.Bottom : Position.Right,
        targetPosition: vertical ? Position.Top : Position.Left,
        data: {
          ...n,
          _today: nodeBytes.get(n.id) || 0,
          _hasIn: false,
          _hasOut: true,
          _dualDirect: false,
          _vertical: vertical,
        },
      })
    })
    band2Bottom = band2Top + directOnly.length * ROW_PITCH - ROW_GAP
    cursorY = band2Bottom + 64
  }

  // --- Band 3: Idle nodes (not attached to any enabled route) ---
  if (idle.length > 0) {
    if (!vertical) {
      nodes.push({
        id: 'lane-idle',
        type: 'lane',
        position: { x: 0, y: cursorY - 34 },
        draggable: false,
        selectable: false,
        focusable: false,
        data: { title: '未绑定线路', desc: '暂无启用线路的节点' },
      })
    }
    idle.forEach((n, i) => {
      const id = String(n.id)
      const defPos = vertical ? { x: i * 240, y: 620 } : { x: COL_ENTRY_X + (i % 3) * (NODE_W + 24), y: Math.round(cursorY + Math.floor(i / 3) * ROW_PITCH) }
      const pos = dragged.value.get(id) || defPos
      nodePos.set(n.id, pos)
      nodes.push({
        id,
        type: 'server',
        position: pos,
        data: { ...n, _today: 0, _hasIn: false, _hasOut: false, _dualDirect: false, _vertical: vertical },
      })
    })
  }

  // --- Right-hand Vertical Internet Gateway Bus ---
  const netPorts = []
  let totalInternetBytes = 0
  for (const e of rawEdges) if (e.to === 0) totalInternetBytes += (e.today_bytes || 0)
  for (const l of landings) totalInternetBytes += (landingBytes.get(l.id) || 0)

  let busTop = band1Top
  let busH = 140
  if (hasInternet) {
    const connectedYs = []
    for (const l of landings) {
      const p = nodePos.get(l.id)
      if (p) connectedYs.push(p.y + NODE_H / 2)
    }
    for (const d of directOnly) {
      const p = nodePos.get(d.id)
      if (p) connectedYs.push(p.y + NODE_H / 2)
    }
    for (const c of chainEntries) {
      if (!directOutSet.has(c.id)) continue
      const p = nodePos.get(c.id)
      if (p) connectedYs.push(p.y + (dualHandleOffset.get(c.id) || 18))
    }

    const minY = connectedYs.length ? Math.min(...connectedYs) - 36 : 44
    const maxY = connectedYs.length ? Math.max(...connectedYs) + 36 : 184
    busTop = Math.round(Math.max(12, minY))
    busH = Math.max(120, Math.round(maxY - busTop))

    // Helper: pick a clean port Y on the Internet bus avoiding landing card collision for dual-role direct edges
    const landRanges = landings.map((l) => {
      const p = nodePos.get(l.id)
      return p ? [p.y - 10, p.y + NODE_H + 10] : null
    }).filter(Boolean)

    const portFor = (portId, desiredAbsY, avoidLanding) => {
      let y = desiredAbsY
      if (avoidLanding && !vertical) {
        const collides = landRanges.some(([lo, hi]) => y >= lo && y <= hi)
        if (collides) {
          y = desiredAbsY < (band1Top + band1Bottom) / 2 ? band1Top - 10 : band1Bottom + 16
        }
      }
      const rel = Math.max(14, Math.min(busH - 14, Math.round(y - busTop)))
      netPorts.push({ id: portId, top: rel })
      return portId
    }

    const busDefPos = vertical
      ? { x: 0, y: hasChain ? (directOnly.length ? 560 : 380) : 200 }
      : { x: COL_NET_X, y: busTop }
    const busPos = dragged.value.get('0') || busDefPos
    nodes.push({
      id: '0',
      type: 'internet',
      position: busPos,
      targetPosition: vertical ? Position.Top : Position.Left,
      data: {
        height: vertical ? 72 : busH,
        ports: netPorts,
        totalBytes: totalInternetBytes,
        vertical,
      },
    })

    // Build styled edges
    const es = []
    rawEdges.forEach((e, i) => {
      const fromNode = nodeMap.get(e.from)
      const isDirect = e.to === 0
      const isDualDirect = isDirect && chainOutSet.has(e.from)
      const down = Boolean(e.down)
      const backup = Boolean(e.backup)
      const active = !backup && !down && (e.today_bytes || 0) > 0
      const color = down ? '#b4233a' : backup ? '#9aa0a6' : active ? '#0f7b45' : '#94a3b8'
      const width = edgeWidth(e.today_bytes, backup, down)

      let targetHandle = undefined
      if (isDirect && !vertical) {
        const p = nodePos.get(e.from)
        const desiredY = p ? p.y + (isDualDirect ? (dualHandleOffset.get(e.from) || 18) : NODE_H / 2) : busTop + busH / 2
        targetHandle = portFor(`in-d-${e.from}`, desiredY, isDualDirect)
      }

      const label = down
        ? '线路段中断'
        : backup
          ? '备用'
          : isDirect
            ? (e.today_bytes > 0 ? `直连 · ${bytes(e.today_bytes)}` : '直连')
            : `${e.segment_ms ? Math.round(e.segment_ms) + ' ms' : '—'}${e.today_bytes > 0 ? ' · ' + bytes(e.today_bytes) : ''}`

      es.push({
        id: `e-${i}-${e.from}-${e.to}`,
        source: String(e.from),
        target: String(e.to),
        sourceHandle: vertical ? undefined : (isDualDirect ? 'out-direct' : 'out'),
        targetHandle: vertical ? undefined : (isDirect ? targetHandle : 'in'),
        type: isDualDirect ? 'smoothstep' : 'default',
        label,
        animated: down, // calm at rest; hover activates flow!
        style: {
          stroke: color,
          strokeWidth: width,
          strokeDasharray: backup || down ? '6 4' : undefined,
          opacity: active || down ? 0.88 : 0.55,
        },
        labelStyle: {
          fontSize: '11px',
          fontWeight: active ? 600 : 500,
          fill: down ? '#b4233a' : backup ? '#6b7280' : '#334155',
        },
        labelBgStyle: {
          fill: down ? '#fbe7ea' : '#ffffff',
          fillOpacity: 0.94,
          stroke: down ? '#f3b6c0' : '#e4e6ea',
          strokeWidth: 1,
        },
        labelBgPadding: [6, 3],
        labelBgBorderRadius: 4,
        markerEnd: markerFor(color, width),
        data: { ...e, fromName: fromNode?.name || `#${e.from}`, toName: isDirect ? '互联网' : (nodeMap.get(e.to)?.name || `#${e.to}`), isDirect, isExit: false },
      })
    })

    // Landing -> Internet exit edges (carry aggregated landing traffic!)
    landings.forEach((l) => {
      const b = landingBytes.get(l.id) || 0
      const p = nodePos.get(l.id)
      const targetHandle = !vertical ? portFor(`in-l-${l.id}`, p ? p.y + NODE_H / 2 : busTop + busH / 2, false) : undefined
      const color = b > 0 ? '#0f7b45' : '#cbd5e1'
      const w = b > 0 ? edgeWidth(b, false, false) : 1.4
      es.push({
        id: `exit-${l.id}`,
        source: String(l.id),
        target: '0',
        sourceHandle: vertical ? undefined : 'out',
        targetHandle,
        type: 'default',
        label: b > 0 ? `出口 · ${bytes(b)}` : '',
        animated: false,
        style: {
          stroke: color,
          strokeWidth: w,
          opacity: b > 0 ? 0.72 : 0.55,
        },
        labelStyle: { fontSize: '11px', fontWeight: 500, fill: '#475569' },
        labelBgStyle: { fill: '#ffffff', fillOpacity: 0.92, stroke: '#e4e6ea', strokeWidth: 1 },
        labelBgPadding: [6, 3],
        labelBgBorderRadius: 4,
        markerEnd: markerFor(color, w),
        data: { from: l.id, to: 0, fromName: l.name, toName: '互联网', today_bytes: b, isExit: true, names: [] },
      })
    })

    return {
      nodes,
      edges: es,
      meta: { chainCount: chainEntries.length, directCount: directOnly.length, totalBytes: totalInternetBytes },
    }
  }

  return { nodes, edges: [], meta: { chainCount: 0, directCount: 0, totalBytes: 0 } }
})

// Focus-on-hover path tracing (traces full entry -> landing -> internet chain)
const focus = computed(() => {
  const hn = hoverNode.value
  const he = hoverEdge.value
  if (!hn && !he) return null

  const nodes = new Set()
  const edges = new Set()
  const allEdges = layout.value.edges

  if (he) {
    edges.add(he.id)
    nodes.add(he.source)
    nodes.add(he.target)
    // If hovering entry->landing, also light up landing->internet exit
    if (he.target !== '0') {
      for (const e of allEdges) {
        if (e.source === he.target && e.target === '0') {
          edges.add(e.id)
          nodes.add('0')
        }
      }
    }
    return { nodes, edges }
  }

  nodes.add(hn)
  if (hn === '0') {
    for (const e of allEdges) {
      edges.add(e.id)
      nodes.add(e.source)
      nodes.add(e.target)
    }
    return { nodes, edges }
  }

  const touchedLandings = new Set()
  for (const e of allEdges) {
    if (e.source === hn || e.target === hn) {
      edges.add(e.id)
      nodes.add(e.source)
      nodes.add(e.target)
      if (e.source === hn && e.target !== '0') touchedLandings.add(e.target)
    }
  }
  for (const lid of touchedLandings) {
    for (const e of allEdges) {
      if (e.source === lid && e.target === '0') {
        edges.add(e.id)
        nodes.add('0')
      }
    }
  }
  return { nodes, edges }
})

const styledNodes = computed(() => {
  const f = focus.value
  return layout.value.nodes.map((n) => {
    if (n.type === 'lane') return n
    if (!f) return { ...n, class: '' }
    const hit = f.nodes.has(n.id)
    return { ...n, class: hit ? 'is-focused' : 'is-dimmed' }
  })
})

const styledEdges = computed(() => {
  const f = focus.value
  return layout.value.edges.map((e) => {
    if (!f) return { ...e, class: '' }
    const hit = f.edges.has(e.id)
    return {
      ...e,
      class: hit ? 'is-focused' : 'is-dimmed',
      animated: hit ? (!e.data?.backup) : e.animated,
      style: {
        ...e.style,
        opacity: hit ? 1 : 0.1,
        strokeWidth: hit ? Math.max(2.4, (e.style.strokeWidth || 2) + 0.6) : e.style.strokeWidth,
      },
      labelStyle: { ...e.labelStyle, opacity: hit ? 1 : 0.12 },
      labelBgStyle: { ...e.labelBgStyle, opacity: hit ? 1 : 0.12 },
    }
  })
})

const inspectInfo = computed(() => {
  if (hoverEdge.value) {
    const d = hoverEdge.value.data || {}
    return {
      kind: 'edge',
      title: `${d.fromName} → ${d.toName}`,
      badge: d.down ? ['bad', '中断'] : d.backup ? ['off', '备用落地'] : d.isExit ? ['info', '落地出口'] : d.isDirect ? ['ok', '直连'] : ['ok', '中转段'],
      ms: d.segment_ms ? `${Math.round(d.segment_ms)} ms` : null,
      traffic: d.today_bytes > 0 ? bytes(d.today_bytes) : '0 B',
      names: d.names || [],
    }
  }
  if (hoverNode.value && hoverNode.value !== '0') {
    const n = layout.value.nodes.find((x) => x.id === hoverNode.value)?.data
    if (!n) return null
    return {
      kind: 'node',
      title: n.name,
      badge: n.blocked ? ['bad', '疑似被封'] : n.status === 'online' ? ['ok', '在线'] : ['bad', '离线'],
      ms: n.backhaul_ms ? `回程 ${Math.round(n.backhaul_ms)} ms` : null,
      traffic: n._today > 0 ? bytes(n._today) : '0 B',
      names: [],
    }
  }
  return null
})

function onNodeClick({ node }) {
  if (node?.type === 'server') router.push({ name: 'server', params: { id: Number(node.id) } })
}
function onNodeEnter({ node }) {
  if (node?.type === 'lane') return
  hoverEdge.value = null
  hoverNode.value = node.id
}
function clearHover() {
  hoverNode.value = null
  hoverEdge.value = null
}
function onNodeLeave() { hoverNode.value = null }
function onEdgeEnter({ edge }) {
  hoverNode.value = null
  hoverEdge.value = edge
}
function onEdgeLeave() { hoverEdge.value = null }

function nodeAccent(d) {
  if (d.blocked || d.status !== 'online') return 'bad'
  if (d.backhaul_ms >= 250) return 'warn'
  return 'ok'
}
</script>

<template>
  <div class="page topo-page">
    <div class="page-head">
      <div class="ph">
        <h1>拓扑</h1>
        <p class="page-desc">双泳道展示中转链路与直连出口，连线粗细代表今日流量，每分钟自动刷新。</p>
      </div>
      <span class="spacer" />
      <div class="seg" role="group" aria-label="拓扑筛选">
        <button type="button" :class="{ on: filter === 'all' }" :aria-pressed="filter === 'all'" @click="filter = 'all'">全部</button>
        <button type="button" :class="{ on: filter === 'chain' }" :aria-pressed="filter === 'chain'" @click="filter = 'chain'">仅看中转</button>
        <button type="button" :class="{ on: filter === 'active' }" :aria-pressed="filter === 'active'" @click="filter = 'active'">今日有流量</button>
      </div>
      <n-button v-if="dragged.size" size="small" @click="resetLayout">重置布局</n-button>
      <n-button size="small" @click="load">刷新</n-button>
    </div>

    <section class="l-sec flow-sec">
      <div class="card s-card flow-card">
        <div class="s-card-head legend small">
          <span><i class="ln ok" />活跃线路（粗细 = 今日流量）</span>
          <span><i class="ln idle" />低/零流量</span>
          <span><i class="ln back" />备用落地</span>
          <span><i class="ln down" />线路段中断</span>
          <span><span class="dot bad" />疑似被封 / 离线</span>
          <span class="spacer" />
          <span class="muted hide-mobile">悬停节点或连线可聚焦完整路径，点击节点查看详情</span>
        </div>

        <div v-if="topo && !topo.nodes?.length" class="empty">还没有节点</div>
        <div v-else-if="topo && !styledNodes.length" class="empty">
          当前筛选下没有匹配的节点或线路。<button class="link-btn" @click="filter = 'all'">显示全部</button>
        </div>
        <div v-else class="canvas-wrap" @mouseleave="clearHover">
          <vue-flow
            :nodes="styledNodes"
            :edges="styledEdges"
            fit-view-on-init
            :fit-view-options="{ padding: 0.14 }"
            :min-zoom="0.35"
            :max-zoom="1.8"
            :nodes-draggable="true"
            :nodes-connectable="false"
            :elements-selectable="false"
            @pane-click="clearHover"
            @node-click="onNodeClick"
            @node-drag-stop="onNodeDragStop"
            @node-mouse-enter="onNodeEnter"
            @node-mouse-leave="onNodeLeave"
            @edge-mouse-enter="onEdgeEnter"
            @edge-mouse-leave="onEdgeLeave"
          >
            <background pattern-color="#e7e9ee" :gap="22" :size="1.2" />
            <controls :show-interactive="false" />

            <!-- Swimlane Header -->
            <template #node-lane="{ data }">
              <div class="lane-hdr">
                <span class="lane-title">{{ data.title }}</span>
                <span class="lane-desc">{{ data.desc }}</span>
              </div>
            </template>

            <!-- Server Node Card -->
            <template #node-server="{ data }">
              <div :class="['snode', 'acc-' + nodeAccent(data), { blocked: data.blocked, off: data.status !== 'online' }]">
                <Handle
                  v-if="data._hasIn"
                  id="in"
                  type="target"
                  :position="data._vertical ? Position.Top : Position.Left"
                  class="vf-port"
                />
                <Handle
                  v-if="data._hasOut"
                  id="out"
                  type="source"
                  :position="data._vertical ? Position.Bottom : Position.Right"
                  class="vf-port"
                />
                <Handle
                  v-if="data._dualDirect && !data._vertical"
                  id="out-direct"
                  type="source"
                  :position="Position.Right"
                  :style="{ top: data._directTop + 'px' }"
                  class="vf-port secondary"
                />

                <div class="sn-top">
                  <RegionBadge :code="data.country_code" />
                  <b class="sn-name" :title="data.name">{{ data.name }}</b>
                  <span :class="['dot', data.blocked ? 'bad' : data.status === 'online' ? 'ok' : 'off']" />
                </div>

                <div class="sn-mid">
                  <span v-for="r in roleTags(data.roles)" :key="r.key" :class="['role-pill', r.cls]">{{ r.label }}</span>
                  <span v-if="!data.roles?.length" class="role-pill neutral">空闲</span>
                  <span class="spacer" />
                  <span :class="['lat-chip', 'mono', latClass(data.backhaul_ms)]">
                    {{ data.backhaul_ms ? Math.round(data.backhaul_ms) + ' ms' : '—' }}
                  </span>
                </div>

                <div class="sn-foot">
                  <span class="muted xs">今日流量</span>
                  <span class="mono xs">{{ data._today > 0 ? bytes(data._today) : '0 B' }}</span>
                </div>
              </div>
            </template>

            <!-- Vertical Internet Gateway Bus -->
            <template #node-internet="{ data }">
              <div :class="['inet-bus', { vertical: data.vertical }]" :style="{ height: data.height + 'px' }">
                <template v-if="data.vertical">
                  <Handle type="target" :position="Position.Top" class="vf-port" />
                </template>
                <template v-else>
                  <Handle
                    v-for="pt in data.ports"
                    :key="pt.id"
                    :id="pt.id"
                    type="target"
                    :position="Position.Left"
                    :style="{ top: pt.top + 'px' }"
                    class="vf-port bus-port"
                  />
                </template>
                <div class="inet-inner">
                  <span class="inet-ico">
                    <Icon d="M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20z M2 12h20 M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z" :size="18" />
                  </span>
                  <b>互联网</b>
                  <span class="muted xs">目标出口</span>
                  <span v-if="data.totalBytes > 0" class="inet-total mono">{{ bytes(data.totalBytes) }}</span>
                </div>
              </div>
            </template>
          </vue-flow>

          <!-- Floating Hover Inspector -->
          <div v-if="inspectInfo" class="inspector" aria-live="polite">
            <div class="ins-head">
              <b>{{ inspectInfo.title }}</b>
              <span :class="['tag', inspectInfo.badge[0]]">{{ inspectInfo.badge[1] }}</span>
            </div>
            <div class="ins-meta mono small">
              <span v-if="inspectInfo.ms">{{ inspectInfo.ms }}</span>
              <span>今日 {{ inspectInfo.traffic }}</span>
            </div>
            <div v-if="inspectInfo.names.length" class="ins-routes">
              <span v-for="rn in inspectInfo.names.slice(0, 5)" :key="rn" class="ins-chip">{{ rn }}</span>
              <span v-if="inspectInfo.names.length > 5" class="muted xs">+{{ inspectInfo.names.length - 5 }}</span>
            </div>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.topo-page { height: 100vh; height: 100dvh; }
.flow-sec { flex: 1; min-height: 0; }
.flow-card { flex: 1; min-height: 460px; padding: 0; overflow: hidden; display: flex; flex-direction: column; }
.canvas-wrap { position: relative; flex: 1; min-height: 0; display: flex; }
.canvas-wrap > .vue-flow { flex: 1; min-height: 0; height: auto; }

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
  transition: background .12s, color .12s;
}
.seg button:hover { color: var(--c-text); }
.seg button.on { background: #fff; color: var(--c-text); box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08); }

.legend { gap: 8px 16px; color: var(--c-muted); padding: 10px 18px; border-bottom: 1px solid var(--c-border); }
.legend span { display: inline-flex; align-items: center; gap: 6px; }
.ln { display: inline-block; width: 20px; height: 0; border-top: 2.5px solid #0f7b45; border-radius: 2px; }
.ln.idle { border-top: 1.5px solid #94a3b8; }
.ln.back { border-top: 1.8px dashed #9aa0a6; }
.ln.down { border-top: 2px dashed #b4233a; }

.lane-hdr {
  display: inline-flex;
  align-items: baseline;
  gap: 8px;
  pointer-events: none;
  user-select: none;
}
.lane-title {
  font-size: 12px;
  font-weight: 700;
  color: var(--c-text-2);
  letter-spacing: 0.02em;
}
.lane-desc { font-size: 11.5px; color: var(--c-muted); }

.snode {
  position: relative;
  width: 216px;
  background: #fff;
  border: 1px solid var(--c-border-strong);
  border-left: 3px solid var(--c-primary);
  border-radius: 8px;
  padding: 9px 11px 8px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  cursor: pointer;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.05);
  transition: box-shadow .15s, border-color .15s, opacity .15s;
}
.snode:hover { box-shadow: 0 4px 12px rgba(15, 23, 42, 0.09); border-color: var(--c-primary); }
.snode.acc-warn { border-left-color: #d98613; }
.snode.acc-bad { border-left-color: var(--c-danger); }
.snode.blocked { background: var(--c-danger-soft); border-color: var(--c-danger); }
.snode.off { opacity: 0.65; }

.sn-top { display: flex; align-items: center; gap: 7px; min-width: 0; }
.sn-name { flex: 1; min-width: 0; font-size: 13px; font-weight: 600; color: var(--c-text); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sn-mid { display: flex; align-items: center; gap: 4px; }
.sn-foot { display: flex; align-items: center; justify-content: space-between; padding-top: 4px; border-top: 1px solid var(--c-surface); }
.xs { font-size: 11px; line-height: 1.2; }

.role-pill {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 10.5px;
  font-weight: 500;
}
.role-pill.ok { background: var(--c-primary-soft); color: var(--c-primary); }
.role-pill.info { background: #e8f0fb; color: var(--c-info); }
.role-pill.neutral { background: var(--c-surface); color: var(--c-muted); }

.lat-chip {
  font-size: 11px;
  font-weight: 600;
  padding: 1px 5px;
  border-radius: 4px;
  font-variant-numeric: tabular-nums;
  background: var(--c-surface);
  color: var(--c-text-2);
}
.lat-chip.ok { background: var(--c-primary-soft); color: var(--c-primary); }
.lat-chip.warn { background: var(--c-warning-soft); color: var(--c-warning); }
.lat-chip.bad { background: var(--c-danger-soft); color: var(--c-danger); }

.inet-bus {
  position: relative;
  width: 116px;
  background: linear-gradient(180deg, #fafbfc 0%, #f1f4f8 100%);
  border: 1px solid var(--c-border-strong);
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.7);
  cursor: default;
}
.inet-bus.vertical { width: 216px; }
.inet-inner { display: flex; flex-direction: column; align-items: center; gap: 4px; text-align: center; padding: 12px 8px; }
.inet-ico {
  width: 32px;
  height: 32px;
  border-radius: 50%;
  background: #fff;
  border: 1px solid var(--c-border);
  color: var(--c-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.inet-total {
  margin-top: 4px;
  font-size: 11px;
  font-weight: 600;
  color: var(--c-primary);
  background: var(--c-primary-soft);
  padding: 2px 7px;
  border-radius: 999px;
}

:deep(.vf-port) {
  width: 7px;
  height: 7px;
  background: #fff;
  border: 1.5px solid #94a3b8;
  border-radius: 50%;
}
:deep(.vf-port.secondary) { border-color: var(--c-primary); }
:deep(.vf-port.bus-port) { width: 6px; height: 6px; border-color: #94a3b8; background: #f8fafc; }

:deep(.vue-flow__node.is-dimmed) { opacity: 0.2 !important; transition: opacity .15s; }
:deep(.vue-flow__node.is-focused) { opacity: 1 !important; transition: opacity .15s; }
:deep(.vue-flow__node.is-focused .snode) { box-shadow: 0 4px 16px rgba(15, 123, 69, 0.16); border-color: var(--c-primary); }

.inspector {
  position: absolute;
  top: 12px;
  right: 12px;
  z-index: 10;
  max-width: 280px;
  background: rgba(255, 255, 255, 0.96);
  backdrop-filter: blur(6px);
  border: 1px solid var(--c-border-strong);
  border-radius: 8px;
  padding: 10px 12px;
  box-shadow: 0 6px 20px rgba(15, 23, 42, 0.1);
  pointer-events: none;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.ins-head { display: flex; align-items: center; gap: 8px; font-size: 12.5px; }
.ins-meta { display: flex; align-items: center; gap: 10px; color: var(--c-text-2); }
.ins-routes { display: flex; flex-wrap: wrap; gap: 4px; }
.ins-chip {
  font-size: 11px;
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--c-surface);
  color: var(--c-text-2);
}

@media (max-width: 767px) {
  .topo-page { height: calc(100dvh - 52px - var(--safe-top)); }
  .flow-card { min-height: 360px; }
  .legend { padding: 8px 14px; gap: 6px 12px; }
  .inspector { display: none; }
}
</style>
