import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { calcPlanPreview, formatSysctlVal, parseTuneChanges } from './netTune.js'

const MiB = 1024 * 1024

describe('netTune.js', () => {
  it('computes BDP, buffer ceiling, and memory cap consistently with agent', () => {
    const p500 = calcPlanPreview({ profile: 'balanced', bwMbps: 500, rttMs: 160, memBytes: 2 * 1024 * MiB })
    assert.equal(p500.bdpBytes, 10_000_000)
    assert.equal(p500.maxBufBytes, 29 * MiB)
    assert.equal(p500.memCapped, false)

    const p512 = calcPlanPreview({ profile: 'aggressive', bwMbps: 1000, rttMs: 180, memBytes: 512 * MiB })
    assert.equal(p512.maxBufBytes, 32 * MiB)
    assert.equal(p512.memCapped, true)

    const p256 = calcPlanPreview({ profile: 'aggressive', bwMbps: 1000, rttMs: 180, memBytes: 256 * MiB })
    assert.ok(p256.maxBufBytes >= MiB && p256.maxBufBytes <= 4 * MiB)
    assert.equal(p256.memCapped, true)

    const p10G = calcPlanPreview({ profile: 'aggressive', bwMbps: 10000, rttMs: 150, memBytes: 4 * 1024 * MiB })
    assert.equal(p10G.maxBufBytes, 128 * MiB)
    assert.equal(p10G.memCapped, false)
  })

  it('formats sysctl byte, triple, and second hints cleanly', () => {
    assert.equal(formatSysctlVal('net.core.rmem_max', '33554432'), '32 MB')
    assert.equal(formatSysctlVal('net.ipv4.tcp_rmem', '4096 262144 33554432'), '4 KB / 256 KB / 32 MB')
    assert.equal(formatSysctlVal('net.ipv4.tcp_fin_timeout', '20'), '20 秒')
    assert.equal(formatSysctlVal('net.core.default_qdisc', 'fq'), '')
  })

  it('parses both structured changes and legacy diff arrays', () => {
    const structured = parseTuneChanges({
      changes: [{ key: 'net.core.rmem_max', category: 'buffer', current: '212992', target: '33554432', changed: true }],
    })
    assert.equal(structured.length, 1)
    assert.equal(structured[0].name, 'Socket 最大接收缓冲')
    assert.equal(structured[0].changed, true)

    const legacy = parseTuneChanges({
      diff: [
        '- net.core.default_qdisc = fq_codel',
        '+ net.core.default_qdisc = fq',
        '- net.core.rmem_max = 212992',
        '+ net.core.rmem_max = 16777216',
      ],
    })
    assert.equal(legacy.length, 2)
    assert.equal(legacy[0].key, 'net.core.default_qdisc')
    assert.equal(legacy[0].current, 'fq_codel')
    assert.equal(legacy[0].target, 'fq')
    assert.equal(legacy[1].category, 'buffer')
  })
})
