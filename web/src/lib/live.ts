// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// 实时路由页的纯数据口径：客户端 → 模型 → 账号 三段流量拓扑、窗口统计与客户端显示名。
import type { LiveInFlight, LiveRecent } from './types'

export interface FlowNode {
  id: string
  label: string
  /** 窗口内请求数（含在途） */
  count: number
  /** 当前在途 */
  live: number
  /** 窗口内失败数 */
  fail: number
}

export interface FlowLink {
  from: string
  to: string
  count: number
  fail: number
}

export interface LiveTopology {
  clients: FlowNode[]
  models: FlowNode[]
  accounts: FlowNode[]
  /** 客户端 → 模型 的连线 */
  clientLinks: FlowLink[]
  /** 模型 → 账号 的连线 */
  accountLinks: FlowLink[]
  /** 每列被折叠掉的节点数 */
  truncated: { clients: number; models: number; accounts: number }
  /** 参与统计的请求数（在途 + 窗口内已完成；只看失败时只数失败） */
  total: number
}

/** 每列最多展示的节点数，其余折叠成一行提示 */
export const LIVE_MAX_NODES = 6

const UA_ALIASES: [RegExp, string][] = [
  [/kimi-code/i, 'Kimi Code'],
  [/claude/i, 'Claude Code'],
  [/codex/i, 'Codex'],
  [/python-urllib/i, 'Python urllib'],
  [/^python/i, 'Python'],
  [/^curl/i, 'curl'],
  [/go-http-client/i, 'Go HTTP'],
  [/^node/i, 'Node'],
  [/okhttp/i, 'OkHttp'],
]

/** User-Agent 对应的客户端显示名；认不出的取 UA 第一个词，空 UA 返回空串 */
export function liveClientName(ua?: string): string {
  const s = (ua || '').trim()
  if (!s) return ''
  for (const [re, name] of UA_ALIASES) if (re.test(s)) return name
  return s.split(/[\s/]+/)[0] || s.slice(0, 24)
}

/** 客户端身份与显示名：同一密钥、同一客户端名算一个客户端；标签优先用客户端名，再补密钥名 */
export function liveClient(r: { api_key?: string; client_ip?: string; user_agent?: string }): { id: string; label: string } {
  const name = liveClientName(r.user_agent)
  const key = (r.api_key || '').trim()
  const ip = (r.client_ip || '').trim()
  const tail = name || ip
  const id = key || tail ? `${key}|${tail}` : '未知客户端'
  const label = [name, key].filter(Boolean).join(' · ') || ip || '未知客户端'
  return { id, label }
}

export interface LiveStats {
  requests: number
  inFlight: number
  tokens: number
  prompt: number
  completion: number
  avgMs: number
  avgTtfbMs: number
  ok: number
  fail: number
  /** 已完成请求的成功率（0–100）；窗口内没有完成的请求时为 null */
  successRate: number | null
  credit: number
  creditKnown: number
  completed: number
}

/** 窗口内统计：请求数（含在途）、Token、平均延迟与首字、成功率、积分合计 */
export function liveStats(recent: LiveRecent[], inFlight: LiveInFlight[]): LiveStats {
  let tokens = 0, prompt = 0, completion = 0, dur = 0, durN = 0, ttfb = 0, ttfbN = 0, ok = 0, credit = 0, creditKnown = 0
  for (const r of recent) {
    const p = Number(r.prompt_tokens || 0), c = Number(r.completion_tokens || 0)
    prompt += p
    completion += c
    tokens += Number(r.total_tokens || 0) || p + c
    if (Number(r.duration_ms) > 0) {
      dur += Number(r.duration_ms)
      durN += 1
    }
    if (Number(r.ttfb_ms || 0) > 0) {
      ttfb += Number(r.ttfb_ms)
      ttfbN += 1
    }
    if (r.ok) ok += 1
    if (r.credit_known) {
      credit += Number(r.credit || 0)
      creditKnown += 1
    }
  }
  const completed = recent.length
  return {
    requests: completed + inFlight.length,
    inFlight: inFlight.length,
    tokens,
    prompt,
    completion,
    avgMs: durN ? dur / durN : 0,
    avgTtfbMs: ttfbN ? ttfb / ttfbN : 0,
    ok,
    fail: completed - ok,
    successRate: completed ? (ok / completed) * 100 : null,
    credit,
    creditKnown,
    completed,
  }
}

/** 构建 客户端 → 模型 → 账号 的流量拓扑；failedOnly 只看窗口内失败的请求（在途不计） */
export function buildLiveTopology(recent: LiveRecent[], inFlight: LiveInFlight[], failedOnly = false): LiveTopology {
  const clients = new Map<string, FlowNode>()
  const models = new Map<string, FlowNode>()
  const accounts = new Map<string, FlowNode>()
  const cLinks = new Map<string, FlowLink>()
  const aLinks = new Map<string, FlowLink>()
  const touch = (m: Map<string, FlowNode>, id: string, label: string, failed: boolean, live: boolean) => {
    let n = m.get(id)
    if (!n) {
      n = { id, label, count: 0, live: 0, fail: 0 }
      m.set(id, n)
    }
    n.count += 1
    if (failed) n.fail += 1
    if (live) n.live += 1
  }
  const link = (m: Map<string, FlowLink>, from: string, to: string, failed: boolean) => {
    const k = from + '\u0000' + to
    let l = m.get(k)
    if (!l) {
      l = { from, to, count: 0, fail: 0 }
      m.set(k, l)
    }
    l.count += 1
    if (failed) l.fail += 1
  }
  const record = (r: { model?: string; target?: string; account?: string; account_id?: string; api_key?: string; client_ip?: string; user_agent?: string }, failed: boolean, live: boolean) => {
    const c = liveClient(r)
    const mId = r.model || r.target || '未知模型'
    // 还没选到号的请求（排队等空闲账号，或没选中号的失败记录，后端把账号记成 "-"）：
    // 账号列退回目标名，不再显示成「未知账号」或一个没有意义的 "-" 节点。
    const account = r.account && r.account !== '-' ? r.account : ''
    const aId = r.account_id || account || r.target || '未知账号'
    const aLabel = account || r.account_id || r.target || '未知账号'
    touch(clients, c.id, c.label, failed, live)
    touch(models, mId, mId, failed, live)
    touch(accounts, aId, aLabel, failed, live)
    link(cLinks, c.id, mId, failed)
    link(aLinks, mId, aId, failed)
  }
  for (const r of recent) {
    if (failedOnly && r.ok) continue
    record(r, !r.ok, false)
  }
  if (!failedOnly) for (const r of inFlight) record(r, false, true)

  const ranked = (m: Map<string, FlowNode>) => [...m.values()].sort((a, b) => b.live - a.live || b.count - a.count || b.fail - a.fail || a.label.localeCompare(b.label))
  const pick = (m: Map<string, FlowNode>) => {
    const all = ranked(m)
    return { visible: all.slice(0, LIVE_MAX_NODES), hidden: Math.max(0, all.length - LIVE_MAX_NODES) }
  }
  const cv = pick(clients), mv = pick(models), av = pick(accounts)
  const ids = (nodes: FlowNode[]) => new Set(nodes.map((n) => n.id))
  const ck = ids(cv.visible), mk = ids(mv.visible), ak = ids(av.visible)
  const keepLinks = (m: Map<string, FlowLink>, from: Set<string>, to: Set<string>) =>
    [...m.values()].filter((l) => from.has(l.from) && to.has(l.to)).sort((a, b) => b.count - a.count)
  return {
    clients: cv.visible,
    models: mv.visible,
    accounts: av.visible,
    clientLinks: keepLinks(cLinks, ck, mk),
    accountLinks: keepLinks(aLinks, mk, ak),
    truncated: { clients: cv.hidden, models: mv.hidden, accounts: av.hidden },
    total: recent.filter((r) => !failedOnly || !r.ok).length + (failedOnly ? 0 : inFlight.length),
  }
}
