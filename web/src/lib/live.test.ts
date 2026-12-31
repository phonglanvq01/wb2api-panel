// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

import { describe, expect, it } from 'vitest'
import { buildLiveTopology, LIVE_MAX_NODES, liveClient, liveClientName, liveStats } from './live'
import type { LiveInFlight, LiveRecent } from './types'

function recent(over: Partial<LiveRecent>): LiveRecent {
  return {
    request_id: 'req', ts_ms: 0, time: '2026-12-31T01:00:00+07:00', path: '/v1/chat/completions',
    status: 200, ok: true, outcome: 'success', duration_ms: 1000, credit_known: false, ...over,
  }
}

function inFlight(over: Partial<LiveInFlight>): LiveInFlight {
  return { request_id: 'live', path: '/v1/chat/completions', started_at: '2026-12-31T01:00:00+07:00', elapsed_ms: 500, ...over }
}

describe('实时路由客户端名', () => {
  it('按 User-Agent 认客户端，认不出取第一个词，空 UA 为空串', () => {
    expect(liveClientName('kimi-code-desktop/1.8.1')).toBe('Kimi Code')
    expect(liveClientName('curl/8.24.0')).toBe('curl')
    expect(liveClientName('Python-urllib/3.14')).toBe('Python urllib')
    expect(liveClientName('Go-http-client/1.1')).toBe('Go HTTP')
    expect(liveClientName('my-bot/2.0')).toBe('my-bot')
    expect(liveClientName('')).toBe('')
    expect(liveClientName(undefined)).toBe('')
  })

  it('客户端身份 = 密钥 + 客户端名/来源，标签优先客户端名再补密钥名', () => {
    expect(liveClient({ api_key: 'ffff', user_agent: 'kimi-code-desktop/1.8.1', client_ip: '10.8.0.14' }))
      .toEqual({ id: 'ffff|Kimi Code', label: 'Kimi Code · ffff' })
    expect(liveClient({ api_key: 's', user_agent: 'curl/8.24.0', client_ip: '10.8.0.2' }))
      .toEqual({ id: 's|curl', label: 'curl · s' })
    expect(liveClient({ api_key: '测活' })).toEqual({ id: '测活|', label: '测活' })
    expect(liveClient({ client_ip: '10.8.0.2' })).toEqual({ id: '|10.8.0.2', label: '10.8.0.2' })
    expect(liveClient({})).toEqual({ id: '未知客户端', label: '未知客户端' })
  })
})

describe('实时路由窗口统计', () => {
  it('汇总请求数（含在途）、Token、平均延迟与首字、成功率、积分', () => {
    const stats = liveStats([
      recent({ request_id: 'a', duration_ms: 1000, ttfb_ms: 400, prompt_tokens: 10, completion_tokens: 5, credit_known: true, credit: 0.01 }),
      recent({ request_id: 'b', duration_ms: 3000, ttfb_ms: 600, total_tokens: 42, credit_known: true, credit: 0.02 }),
      recent({ request_id: 'c', status: 402, ok: false, outcome: 'http_error', duration_ms: 500 }),
    ], [inFlight({ request_id: 'd' })])
    expect(stats.requests).toBe(4)
    expect(stats.inFlight).toBe(1)
    expect(stats.completed).toBe(3)
    expect(stats.tokens).toBe(57)
    expect(stats.prompt).toBe(10)
    expect(stats.completion).toBe(5)
    expect(stats.avgMs).toBe(1500)
    expect(stats.avgTtfbMs).toBe(500)
    expect(stats.ok).toBe(2)
    expect(stats.fail).toBe(1)
    expect(stats.successRate).toBeCloseTo(66.666, 2)
    expect(stats.credit).toBeCloseTo(0.03, 6)
    expect(stats.creditKnown).toBe(2)
  })

  it('窗口内没有完成的请求时成功率为 null', () => {
    const stats = liveStats([], [inFlight({})])
    expect(stats.successRate).toBeNull()
    expect(stats.avgMs).toBe(0)
    expect(stats.requests).toBe(1)
  })
})

describe('实时路由流量拓扑', () => {
  const recents: LiveRecent[] = [
    recent({ request_id: '1', api_key: 'ffff', user_agent: 'kimi-code-desktop/1.8.1', model: 'qwenwork:global:kimi-k3.1-pro', account: 'A', account_id: 'pa_1', duration_ms: 100 }),
    recent({ request_id: '2', api_key: 'ffff', user_agent: 'kimi-code-desktop/1.8.1', model: 'qwenwork:global:kimi-k3.1-pro', account: 'A', account_id: 'pa_1' }),
    recent({ request_id: '3', api_key: 's', user_agent: 'curl/8.24.0', model: 'qwenwork:global:qwen3.8-flash', account: 'B', account_id: 'pa_2', ok: false, outcome: 'http_error', status: 402 }),
  ]
  const lives: LiveInFlight[] = [
    inFlight({ request_id: 'l1', api_key: 'ffff', user_agent: 'kimi-code-desktop/1.8.1', model: 'qwenwork:global:kimi-k3.1-pro', account: 'A', account_id: 'pa_1' }),
  ]

  it('三段节点与连线按在途、请求数排序，含失败计数', () => {
    const t = buildLiveTopology(recents, lives)
    expect(t.total).toBe(4)
    expect(t.clients.map((n) => [n.id, n.count, n.live, n.fail])).toEqual([
      ['ffff|Kimi Code', 3, 1, 0],
      ['s|curl', 1, 0, 1],
    ])
    expect(t.models.map((n) => [n.id, n.count, n.live, n.fail])).toEqual([
      ['qwenwork:global:kimi-k3.1-pro', 3, 1, 0],
      ['qwenwork:global:qwen3.8-flash', 1, 0, 1],
    ])
    expect(t.accounts.map((n) => [n.id, n.label, n.count, n.live, n.fail])).toEqual([
      ['pa_1', 'A', 3, 1, 0],
      ['pa_2', 'B', 1, 0, 1],
    ])
    expect(t.clientLinks).toEqual([
      { from: 'ffff|Kimi Code', to: 'qwenwork:global:kimi-k3.1-pro', count: 3, fail: 0 },
      { from: 's|curl', to: 'qwenwork:global:qwen3.8-flash', count: 1, fail: 1 },
    ])
    expect(t.accountLinks).toEqual([
      { from: 'qwenwork:global:kimi-k3.1-pro', to: 'pa_1', count: 3, fail: 0 },
      { from: 'qwenwork:global:qwen3.8-flash', to: 'pa_2', count: 1, fail: 1 },
    ])
    expect(t.truncated).toEqual({ clients: 0, models: 0, accounts: 0 })
  })

  it('只看失败时排除成功请求与在途请求', () => {
    const t = buildLiveTopology(recents, lives, true)
    expect(t.total).toBe(1)
    expect(t.clients.map((n) => n.id)).toEqual(['s|curl'])
    expect(t.models.map((n) => n.id)).toEqual(['qwenwork:global:qwen3.8-flash'])
    expect(t.accounts.map((n) => n.id)).toEqual(['pa_2'])
    expect(t.clientLinks).toEqual([{ from: 's|curl', to: 'qwenwork:global:qwen3.8-flash', count: 1, fail: 1 }])
  })

  it('每列最多 LIVE_MAX_NODES 个节点，超出折叠并丢弃被折叠节点的连线', () => {
    const many: LiveRecent[] = []
    for (let i = 0; i < LIVE_MAX_NODES + 2; i++) {
      many.push(recent({ request_id: `m${i}`, api_key: `k${i}`, user_agent: 'curl/8.24.0', model: 'm', account: `a${i}`, account_id: `pa_${i}` }))
    }
    const t = buildLiveTopology(many, [])
    expect(t.clients).toHaveLength(LIVE_MAX_NODES)
    expect(t.accounts).toHaveLength(LIVE_MAX_NODES)
    expect(t.truncated).toEqual({ clients: 2, models: 0, accounts: 2 })
    expect(t.clientLinks).toHaveLength(LIVE_MAX_NODES)
    expect(t.accountLinks).toHaveLength(LIVE_MAX_NODES)
  })
})

describe('实时路由流量拓扑：还没选到号的请求', () => {
  it('在途排队等空闲账号时账号列退回目标名，不显示「未知账号」', () => {
    const t = buildLiveTopology([], [
      inFlight({ request_id: 'q1', api_key: 'ffff', user_agent: 'kimi-code-desktop/1.8.1', model: 'qwenwork:global:kimi-k3.1-pro', target: 'qwenwork:global' }),
    ])
    expect(t.accounts.map((n) => [n.id, n.label, n.live])).toEqual([['qwenwork:global', 'qwenwork:global', 1]])
    expect(t.accountLinks).toEqual([{ from: 'qwenwork:global:kimi-k3.1-pro', to: 'qwenwork:global', count: 1, fail: 0 }])
  })

  it('没选中号的失败记录（账号记为 "-"）也退回目标名，没有目标才落到「未知账号」', () => {
    const t = buildLiveTopology([
      recent({ request_id: 'f1', model: 'qwenwork:global:kimi-k3.1-pro', target: 'qwenwork:global', account: '-', ok: false, outcome: 'http_error', status: 503 }),
      recent({ request_id: 'f2', model: 'glm-5.2', account: '-', ok: false, outcome: 'http_error', status: 503 }),
    ], [])
    expect(t.accounts.map((n) => [n.id, n.label, n.count])).toEqual([
      ['qwenwork:global', 'qwenwork:global', 1],
      ['未知账号', '未知账号', 1],
    ])
  })
})
