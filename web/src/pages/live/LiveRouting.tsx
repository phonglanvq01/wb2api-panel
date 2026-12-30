// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// 实时路由：客户端 → 模型 → 账号 的流量图 + 窗口统计 + 在途请求 + 冷却 + 最近完成 + 池子。
// 数据来自 GET /panel/api/live（在途请求由网关内存实时视图提供，最近请求取窗口内完成记录）。
// 2 秒轮询，页面隐藏或暂停时停。
import { useMemo, useState, type ReactNode } from 'react'
import { Button, Chip, Table, useMediaQuery } from '@heroui/react'
import { useQueryClient } from '@tanstack/react-query'
import {
  ArrowRotateRight, ChartColumn, CircleCheck, Clock, Cube, Flame, Layers, Pause, Person, Play, Pulse, Route as RouteIcon, ShieldCheck, Thunderbolt,
} from '@gravity-ui/icons'
import { dayClock, fmtMs, fmtTok } from '../../lib/format'
import { useNow } from '../../lib/hooks'
import { buildLiveTopology, LIVE_MAX_NODES, liveClient, liveStats, type FlowNode, type LiveTopology } from '../../lib/live'
import { qk, useLiveRouting } from '../../lib/queries'
import { OUTCOME_LABEL, outcomeLevel, requestCreditCell } from '../../lib/requests'
import type { LiveCooldown, LiveInFlight, LivePoolRow, LiveRecent } from '../../lib/types'
import { Empty, ErrorBox, Loaded } from '../../components/Feedback'
import { MetricStrip, Panel, Stat } from '../../components/Panel'

const WINDOWS = [30, 60, 120, 300] as const

/** 流量图节点尺寸与列间距（百分比，和网格 gap-x-[6%] 对齐，连线端点落在列边界上） */
const NODE_H = 56
const NODE_GAP = 8
const COL_GAP = 6
const COL_W = (100 - COL_GAP * 2) / 3

const POOL_STATUS: Record<string, string> = {
  healthy: '健康', active: '活跃', cooling: '冷却中', disabled: '已禁用', paused: '已暂停', proxy_blocked: '代理不可用',
}

function FlowNodeBox({ node, icon }: { node: FlowNode; icon: ReactNode }) {
  return (
    <div className="relative z-10 flex h-14 items-center gap-2.5 rounded-xl border border-separator bg-surface-secondary px-3 transition-colors hover:border-accent/40">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-default text-muted" aria-hidden="true">{icon}</span>
      <div className="min-w-0 flex-1">
        <div className="truncate text-xs font-medium" title={node.label}>{node.label}</div>
        <div className="mt-0.5 flex items-center gap-2 text-[11px] text-muted tabular-nums">
          <span>{fmtTok(node.count)} 次</span>
          {node.live > 0 && <span className="text-accent">{node.live} 在途</span>}
          {node.fail > 0 && <span className="text-danger">{node.fail} 失败</span>}
        </div>
      </div>
      {node.live > 0 && <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-accent" aria-hidden="true" />}
    </div>
  )
}

function FlowColumn({ title, nodes, icon, empty }: { title: string; nodes: FlowNode[]; icon: ReactNode; empty: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <span className="text-[11px] font-medium tracking-wider text-muted uppercase sm:hidden">{title}</span>
      {nodes.length === 0
        ? <div className="flex h-14 items-center justify-center rounded-xl border border-dashed border-separator text-xs text-muted">{empty}</div>
        : nodes.map((n) => <FlowNodeBox key={n.id} node={n} icon={icon} />)}
    </div>
  )
}

function FlowMap({ topology, failedOnly }: { topology: LiveTopology; failedOnly: boolean }) {
  const rows = Math.max(topology.clients.length, topology.models.length, topology.accounts.length, 1)
  const height = rows * NODE_H + (rows - 1) * NODE_GAP
  const y = (i: number) => i * (NODE_H + NODE_GAP) + NODE_H / 2
  const idx = (nodes: FlowNode[]) => new Map(nodes.map((n, i) => [n.id, i]))
  const labelOf = (nodes: FlowNode[]) => new Map(nodes.map((n) => [n.id, n.label]))
  const ci = idx(topology.clients), mi = idx(topology.models), ai = idx(topology.accounts)
  const cl = labelOf(topology.clients), ml = labelOf(topology.models), al = labelOf(topology.accounts)
  const x = (pct: number) => pct * 10
  const cRight = x(COL_W)
  const mLeft = x(COL_W + COL_GAP)
  const mRight = x(COL_W * 2 + COL_GAP)
  const aLeft = x(COL_W * 2 + COL_GAP * 2)
  const curve = (xa: number, ya: number, xb: number, yb: number) => {
    const mx = (xa + xb) / 2
    return `M ${xa} ${ya} C ${mx} ${ya}, ${mx} ${yb}, ${xb} ${yb}`
  }
  const stroke = (count: number) => Math.min(4, 1 + Math.log2(1 + count) * 0.75)
  const opacity = (count: number) => (failedOnly ? 0.75 : Math.min(0.75, 0.28 + Math.log2(1 + count) * 0.12))
  const lineColor = failedOnly ? 'var(--danger)' : 'var(--accent)'
  const linkTitle = (from: string, to: string, count: number, fail: number) =>
    `${from} → ${to} · ${count} 次${fail > 0 ? `（${fail} 失败）` : ''}`
  return (
    <div className="flex flex-col">
      <div className="mb-2 hidden grid-cols-3 gap-x-[6%] text-[11px] font-medium tracking-wider text-muted uppercase sm:grid">
        <span>客户端</span><span>模型</span><span>账号</span>
      </div>
      <div className="relative">
        <svg
          className="pointer-events-none absolute inset-0 z-0 hidden h-full w-full sm:block"
          viewBox={`0 0 1000 ${height}`}
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          {topology.clientLinks.map((l) => {
            const a = ci.get(l.from), b = mi.get(l.to)
            if (a == null || b == null) return null
            return (
              <path
                key={`c-${l.from}-${l.to}`}
                d={curve(cRight, y(a), mLeft, y(b))}
                fill="none"
                stroke={lineColor}
                strokeWidth={stroke(l.count)}
                strokeOpacity={opacity(l.count)}
                strokeLinecap="round"
              >
                <title>{linkTitle(cl.get(l.from) ?? l.from, ml.get(l.to) ?? l.to, l.count, l.fail)}</title>
              </path>
            )
          })}
          {topology.accountLinks.map((l) => {
            const a = mi.get(l.from), b = ai.get(l.to)
            if (a == null || b == null) return null
            return (
              <path
                key={`a-${l.from}-${l.to}`}
                d={curve(mRight, y(a), aLeft, y(b))}
                fill="none"
                stroke={lineColor}
                strokeWidth={stroke(l.count)}
                strokeOpacity={opacity(l.count)}
                strokeLinecap="round"
              >
                <title>{linkTitle(ml.get(l.from) ?? l.from, al.get(l.to) ?? l.to, l.count, l.fail)}</title>
              </path>
            )
          })}
        </svg>
        <div className="relative z-10 grid grid-cols-1 gap-4 sm:grid-cols-3 sm:gap-x-[6%] sm:gap-y-0">
          <FlowColumn title="客户端" nodes={topology.clients} icon={<Person className="size-4" />} empty="暂无客户端" />
          <FlowColumn title="模型" nodes={topology.models} icon={<Cube className="size-4" />} empty="暂无模型" />
          <FlowColumn title="账号" nodes={topology.accounts} icon={<Layers className="size-4" />} empty="暂无账号" />
        </div>
      </div>
    </div>
  )
}

function InFlightRow({ r, now }: { r: LiveInFlight; now: number }) {
  const elapsed = Math.max(0, (now - Date.parse(r.started_at)) || r.elapsed_ms || 0)
  const client = liveClient(r)
  return (
    <Table.Row id={r.request_id}>
      <Table.Cell className="whitespace-nowrap font-mono text-xs tabular-nums text-accent">{fmtMs(elapsed)}</Table.Cell>
      <Table.Cell className="max-w-40 truncate text-xs"><span title={[client.label, r.user_agent, r.client_ip].filter(Boolean).join(' · ')}>{client.label}</span></Table.Cell>
      <Table.Cell className="max-w-48 truncate font-mono text-xs">{r.model || '—'}</Table.Cell>
      <Table.Cell className="whitespace-nowrap text-xs">{r.account || r.account_id || '—'}</Table.Cell>
      <Table.Cell className="whitespace-nowrap text-xs">{r.api_key || '—'}</Table.Cell>
      <Table.Cell>
        {r.stream
          ? <span className="rounded-md bg-accent/12 px-1.5 py-0.5 text-[10px] font-medium text-accent">stream</span>
          : <span className="rounded-md bg-default px-1.5 py-0.5 text-[10px] text-muted">sync</span>}
      </Table.Cell>
      <Table.Cell className="max-w-36 truncate font-mono text-[11px] text-muted">{r.path}</Table.Cell>
    </Table.Row>
  )
}

function RecentRow({ r }: { r: LiveRecent }) {
  const level = outcomeLevel(r.outcome)
  const color = level === 'ok' ? 'success' : level === 'warn' ? 'warning' : 'danger'
  const tokens = (r.total_tokens || (r.prompt_tokens || 0) + (r.completion_tokens || 0)) || null
  return (
    <Table.Row id={r.request_id}>
      <Table.Cell className="whitespace-nowrap font-mono text-xs tabular-nums text-muted">{dayClock(r.time)}</Table.Cell>
      <Table.Cell className="max-w-44 truncate font-mono text-xs">{r.model || '—'}</Table.Cell>
      <Table.Cell className="whitespace-nowrap text-xs">{r.account || r.account_id || '—'}</Table.Cell>
      <Table.Cell className="whitespace-nowrap text-xs">{r.api_key || '—'}</Table.Cell>
      <Table.Cell>
        <Chip size="sm" variant="soft" color={color}>{r.status || '—'} {OUTCOME_LABEL[r.outcome] || r.outcome || ''}</Chip>
      </Table.Cell>
      <Table.Cell className="whitespace-nowrap text-right font-mono text-xs tabular-nums">{fmtMs(r.duration_ms)}</Table.Cell>
      <Table.Cell className="whitespace-nowrap text-right font-mono text-xs tabular-nums">{tokens == null ? '未知' : fmtTok(tokens)}</Table.Cell>
      <Table.Cell className="whitespace-nowrap text-right font-mono text-xs tabular-nums">{requestCreditCell({ ...r, time: r.time, request_id: r.request_id, path: r.path, status: r.status, ok: r.ok, outcome: r.outcome, duration_ms: r.duration_ms, credit_known: r.credit_known })}</Table.Cell>
      <Table.Cell className="max-w-48 truncate text-xs text-danger">{r.error || ''}</Table.Cell>
    </Table.Row>
  )
}

function CooldownCard({ c, now }: { c: LiveCooldown; now: number }) {
  const left = Math.max(0, c.until_ms - now)
  const sec = Math.ceil(left / 1000)
  const text = sec >= 60 ? `${Math.floor(sec / 60)}分${String(sec % 60).padStart(2, '0')}秒` : `${sec}秒`
  return (
    <div className="rounded-xl border border-warning/30 bg-warning/5 px-3 py-2 text-xs">
      <div className="flex items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-1.5">
          <span className="size-1.5 shrink-0 rounded-full bg-warning" aria-hidden="true" />
          <span className="truncate font-medium">{c.label || c.account_id}</span>
        </span>
        <span className="shrink-0 font-mono tabular-nums text-warning">{text}</span>
      </div>
      <div className="mt-0.5 truncate text-muted">{c.reason || c.cool_kind || '冷却中'}</div>
      {(c.in_flight ?? 0) > 0 && <div className="mt-0.5 text-[11px] text-muted">{c.in_flight} 在途</div>}
    </div>
  )
}

function PoolCard({ p, now }: { p: LivePoolRow; now: number }) {
  const cooling = !!p.until_ms && p.until_ms > now
  const status = cooling ? 'cooling' : p.status
  const color = status === 'cooling' ? 'warning' : status === 'disabled' || status === 'proxy_blocked' ? 'danger' : status === 'paused' ? 'default' : 'success'
  return (
    <div className="rounded-xl border border-separator bg-surface-secondary px-3 py-2 text-xs">
      <div className="flex items-center gap-2">
        <span className={`size-1.5 shrink-0 rounded-full ${status === 'cooling' ? 'bg-warning' : status === 'disabled' || status === 'proxy_blocked' ? 'bg-danger' : status === 'paused' ? 'bg-muted' : 'bg-success'}`} aria-hidden="true" />
        <span className="min-w-0 flex-1 truncate font-medium">{p.label || p.note || p.id}</span>
        <Chip size="sm" variant="soft" color={color}>{POOL_STATUS[status] || status}</Chip>
      </div>
      <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-[11px] text-muted">
        <span className={p.in_flight > 0 ? 'text-accent' : ''}>{p.in_flight} 在途</span>
        {p.ok != null && <span>成功 {p.ok}</span>}
        {p.fail != null && p.fail > 0 && <span className="text-danger">失败 {p.fail}</span>}
        {p.credits != null && <span>余额 {fmtTok(p.credits)}</span>}
        {p.realm && <span>{p.realm}</span>}
      </div>
    </div>
  )
}

function StatCard({ label, value, tone, icon, sub }: { label: string; value: ReactNode; tone?: 'success' | 'warning' | 'danger'; icon: ReactNode; sub?: ReactNode }) {
  return <Stat bare label={label} value={value} tone={tone} icon={icon} sub={sub} />
}

export function LiveRouting() {
  const [windowS, setWindowS] = useState<number>(300)
  const [paused, setPaused] = useState(false)
  const [failedOnly, setFailedOnly] = useState(false)
  const [streamOnly, setStreamOnly] = useState(false)
  const query = useLiveRouting(windowS, !paused)
  const queryClient = useQueryClient()
  const now = useNow(1000)
  const isDesktop = useMediaQuery('(min-width: 1024px)')
  const data = query.data
  const inFlight = useMemo(() => data?.in_flight ?? [], [data])
  const recent = useMemo(() => data?.recent ?? [], [data])
  const cooldowns = useMemo(() => data?.cooldowns ?? [], [data])
  const pool = useMemo(() => data?.pool ?? [], [data])
  const stats = useMemo(() => liveStats(recent, inFlight), [recent, inFlight])
  const topology = useMemo(() => buildLiveTopology(recent, inFlight, failedOnly), [recent, inFlight, failedOnly])
  const shownInFlight = useMemo(() => (streamOnly ? inFlight.filter((r) => r.stream) : inFlight), [inFlight, streamOnly])
  const updatedAt = data?.as_of ? dayClock(new Date(data.as_of).toISOString()) : '—'
  const successText = stats.successRate == null ? '—' : stats.successRate.toFixed(1) + '%'
  const successTone = stats.successRate == null ? undefined : stats.successRate >= 99 ? 'success' : stats.successRate >= 90 ? 'warning' : 'danger'
  const creditText = stats.creditKnown > 0 ? fmtCreditNumber(stats.credit) : '—'
  const folded = [
    topology.truncated.clients > 0 ? `${topology.truncated.clients} 个客户端` : '',
    topology.truncated.models > 0 ? `${topology.truncated.models} 个模型` : '',
    topology.truncated.accounts > 0 ? `${topology.truncated.accounts} 个账号` : '',
  ].filter(Boolean)

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-end gap-x-3 gap-y-2">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <h1 className="text-xl font-semibold tracking-tight">实时路由</h1>
            {paused ? (
              <span className="inline-flex items-center gap-1 rounded-full bg-warning/12 px-2 py-0.5 text-[10px] font-semibold tracking-wide text-warning">已暂停</span>
            ) : (
              <span className="inline-flex items-center gap-1.5 rounded-full bg-success/12 px-2 py-0.5 text-[10px] font-semibold tracking-wide text-success">
                <span className="relative flex size-1.5" aria-hidden="true">
                  <span className="absolute inline-flex size-full animate-ping rounded-full bg-success opacity-75" />
                  <span className="relative inline-flex size-1.5 rounded-full bg-success" />
                </span>
                LIVE
              </span>
            )}
          </div>
          <p className="mt-0.5 text-xs text-muted">客户端 + 模型 + 账号 · 最近 {windowS} 秒窗口 · 更新于 {updatedAt}</p>
        </div>
        <div className="flex flex-wrap items-center gap-1.5 sm:ml-auto">
          <div className="flex items-center gap-0.5 rounded-xl border border-separator bg-surface-secondary p-0.5" role="group" aria-label="统计窗口">
            {WINDOWS.map((w) => (
              <button
                key={w}
                type="button"
                aria-pressed={windowS === w}
                onClick={() => setWindowS(w)}
                className={`cursor-pointer rounded-lg px-2 py-1 text-xs tabular-nums transition-colors ${windowS === w ? 'bg-accent/12 font-medium text-accent' : 'text-muted hover:text-foreground'}`}
              >
                {w}s
              </button>
            ))}
          </div>
          <Button size="sm" variant="secondary" onPress={() => setPaused((v) => !v)}>
            {paused ? <Play className="size-3.5" /> : <Pause className="size-3.5" />}
            {paused ? '继续' : '暂停'}
          </Button>
          <Button isIconOnly size="sm" variant="secondary" aria-label="立即刷新" onPress={() => void queryClient.invalidateQueries({ queryKey: qk.live(windowS) })}>
            <ArrowRotateRight className={`size-4 ${query.isFetching && !paused ? 'animate-spin' : ''}`} />
          </Button>
        </div>
      </div>

      {query.error && <ErrorBox title="读取实时路由失败" error={query.error instanceof Error ? query.error.message : String(query.error)} onRetry={() => void query.refetch()} />}
      <Loaded query={query} rows={6}>
        {() => (
          <>
            <MetricStrip className="grid-cols-2 sm:grid-cols-3 xl:grid-cols-5">
              <StatCard
                label="窗口内请求"
                value={fmtTok(stats.requests)}
                icon={<Pulse className="size-4" />}
                sub={stats.inFlight > 0 ? `${stats.inFlight} 个在途 · ${stats.completed} 个已完成` : `${stats.completed} 个已完成`}
              />
              <StatCard
                label="窗口内 Token"
                value={stats.tokens > 0 ? fmtTok(stats.tokens) : '—'}
                icon={<ChartColumn className="size-4" />}
                sub={`prompt ${fmtTok(stats.prompt)} · completion ${fmtTok(stats.completion)}`}
              />
              <StatCard
                label="平均延迟"
                value={fmtMs(stats.avgMs)}
                icon={<Thunderbolt className="size-4" />}
                sub={stats.avgTtfbMs > 0 ? `首字均值 ${fmtMs(stats.avgTtfbMs)}` : '暂无首字样本'}
              />
              <StatCard
                label="成功率"
                value={successText}
                tone={successTone}
                icon={<ShieldCheck className="size-4" />}
                sub={stats.completed > 0 ? `${stats.ok} 成功 · ${stats.fail} 失败` : '窗口内还没有完成的请求'}
              />
              <StatCard
                label="窗口内积分"
                value={creditText}
                icon={<Flame className="size-4" />}
                sub={stats.completed > 0 ? `${stats.creditKnown}/${stats.completed} 次已回传积分` : '暂无积分样本'}
              />
            </MetricStrip>

            <Panel
              title={<span className="flex items-center gap-2"><RouteIcon className="size-4 text-muted" />流量图</span>}
              desc={`客户端 → 模型 → 账号 · 最近 ${windowS} 秒 · 共 ${fmtTok(topology.total)} 次请求`}
              actions={
                <>
                  <span className="flex items-center gap-1.5 text-xs text-muted">
                    <span className={`h-0.5 w-4 rounded-full ${failedOnly ? 'bg-danger' : 'bg-accent'}`} aria-hidden="true" />流量
                  </span>
                  <button
                    type="button"
                    aria-pressed={failedOnly}
                    onClick={() => setFailedOnly((v) => !v)}
                    className={`flex cursor-pointer items-center gap-1.5 rounded-lg border px-2 py-1 text-xs transition-colors ${failedOnly ? 'border-danger/50 bg-danger/10 text-danger' : 'border-separator text-muted hover:text-foreground'}`}
                  >
                    <span className={`h-0.5 w-4 rounded-full ${failedOnly ? 'bg-danger' : 'bg-danger/40'}`} aria-hidden="true" />只看失败
                  </button>
                </>
              }
              contentClassName="flex flex-col gap-3"
            >
              {topology.total === 0 ? (
                <Empty title={failedOnly ? '窗口内没有失败的请求' : '窗口内还没有流量'}>
                  {failedOnly ? '关掉「只看失败」查看全部流量。' : '等客户端发来请求，或把窗口调大一些。'}
                </Empty>
              ) : (
                <>
                  <FlowMap topology={topology} failedOnly={failedOnly} />
                  {folded.length > 0 && (
                    <p className="text-[11px] text-muted">每列最多显示 {LIVE_MAX_NODES} 个节点，已折叠：{folded.join('、')}</p>
                  )}
                </>
              )}
            </Panel>

            <div className="grid gap-4 xl:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)]">
              <Panel
                title={<span className="flex items-center gap-2"><Pulse className="size-4 text-accent" />在途请求</span>}
                desc={`${inFlight.length} 个在途${streamOnly ? ` · 仅流式 ${shownInFlight.length} 个` : ''} · 每 2 秒刷新${paused ? '（已暂停）' : ''}`}
                actions={
                  <button
                    type="button"
                    aria-pressed={streamOnly}
                    onClick={() => setStreamOnly((v) => !v)}
                    className={`flex cursor-pointer items-center gap-1.5 rounded-lg border px-2 py-1 text-xs transition-colors ${streamOnly ? 'border-accent/50 bg-accent/10 text-accent' : 'border-separator text-muted hover:text-foreground'}`}
                  >
                    <span className={`size-1.5 rounded-full ${streamOnly ? 'bg-accent' : 'bg-accent/40'}`} aria-hidden="true" />streaming
                  </button>
                }
              >
                {shownInFlight.length === 0 ? (
                  <Empty title={streamOnly && inFlight.length > 0 ? '当前没有流式在途请求' : '当前没有在途请求'} />
                ) : isDesktop ? (
                  <Table variant="secondary">
                    <Table.ScrollContainer className="max-h-72 overflow-y-auto">
                      <Table.Content aria-label="在途请求" className="min-w-[820px]">
                        <Table.Header className="sticky top-0 z-10 bg-surface">
                          <Table.Column isRowHeader>已用</Table.Column>
                          <Table.Column>客户端</Table.Column>
                          <Table.Column>模型</Table.Column>
                          <Table.Column>账号</Table.Column>
                          <Table.Column>密钥</Table.Column>
                          <Table.Column>流式</Table.Column>
                          <Table.Column>路径</Table.Column>
                        </Table.Header>
                        <Table.Body>{shownInFlight.map((r) => <InFlightRow key={r.request_id} r={r} now={now} />)}</Table.Body>
                      </Table.Content>
                    </Table.ScrollContainer>
                  </Table>
                ) : (
                  <ul className="flex flex-col gap-1.5 text-xs">
                    {shownInFlight.map((r) => (
                      <li key={r.request_id} className="rounded-xl border border-separator bg-surface-secondary px-3 py-2">
                        <div className="flex items-center justify-between gap-2">
                          <span className="font-mono tabular-nums text-accent">{fmtMs(Math.max(0, (now - Date.parse(r.started_at)) || r.elapsed_ms || 0))}</span>
                          <span className="truncate font-mono text-muted">{r.path}</span>
                        </div>
                        <div className="mt-0.5 truncate font-mono">{r.model || '—'}</div>
                        <div className="truncate text-muted">{liveClient(r).label} · {r.account || r.account_id || '—'}</div>
                      </li>
                    ))}
                  </ul>
                )}
              </Panel>

              <Panel
                title={<span className="flex items-center gap-2"><Clock className="size-4 text-warning" />冷却中</span>}
                desc={`${cooldowns.length} 个账号`}
              >
                {cooldowns.length === 0 ? (
                  <div className="flex flex-col items-center justify-center gap-1.5 py-10 text-center text-xs text-muted">
                    <CircleCheck className="size-5 text-success/70" aria-hidden="true" />
                    <span>没有冷却中的账号</span>
                  </div>
                ) : (
                  <div className="flex flex-col gap-1.5">{cooldowns.map((c) => <CooldownCard key={`${c.kind}-${c.account_id}-${c.until_ms}`} c={c} now={now} />)}</div>
                )}
              </Panel>
            </div>

            <Panel
              title={<span className="flex items-center gap-2"><Clock className="size-4 text-muted" />最近完成</span>}
              desc={`最近 ${windowS} 秒完成 ${recent.length} 次${stats.fail > 0 ? ` · 其中失败 ${stats.fail} 次` : ''}`}
            >
              {recent.length === 0 ? <Empty title={`最近 ${windowS} 秒没有完成的请求`} /> : isDesktop ? (
                <Table variant="secondary">
                  <Table.ScrollContainer className="max-h-80 overflow-y-auto">
                    <Table.Content aria-label="最近请求" className="min-w-[960px]">
                      <Table.Header className="sticky top-0 z-10 bg-surface">
                        <Table.Column isRowHeader>时间</Table.Column>
                        <Table.Column>模型</Table.Column>
                        <Table.Column>账号</Table.Column>
                        <Table.Column>密钥</Table.Column>
                        <Table.Column>结果</Table.Column>
                        <Table.Column className="text-right">耗时</Table.Column>
                        <Table.Column className="text-right">Token</Table.Column>
                        <Table.Column className="text-right">积分</Table.Column>
                        <Table.Column>错误</Table.Column>
                      </Table.Header>
                      <Table.Body>{recent.map((r) => <RecentRow key={r.request_id} r={r} />)}</Table.Body>
                    </Table.Content>
                  </Table.ScrollContainer>
                </Table>
              ) : (
                <ul className="flex flex-col gap-1.5 text-xs">
                  {recent.slice(0, 50).map((r) => (
                    <li key={r.request_id} className="rounded-xl border border-separator bg-surface-secondary px-3 py-2">
                      <div className="flex justify-between gap-2"><span className="font-mono text-muted">{dayClock(r.time)}</span><span>{r.status} {OUTCOME_LABEL[r.outcome] || r.outcome}</span></div>
                      <div className="truncate font-mono">{r.model || '—'} · {r.account || r.account_id || '—'}</div>
                    </li>
                  ))}
                </ul>
              )}
            </Panel>

            <Panel
              title={<span className="flex items-center gap-2"><Layers className="size-4 text-muted" />账号池</span>}
              desc={`${pool.length} 个账号 · 每 2 秒刷新`}
            >
              {pool.length === 0 ? <Empty title="账号池是空的" /> : (
                <div className="grid gap-1.5 sm:grid-cols-2 xl:grid-cols-3">
                  {pool.map((p) => <PoolCard key={`${p.kind}-${p.id}`} p={p} now={now} />)}
                </div>
              )}
            </Panel>
          </>
        )}
      </Loaded>
    </div>
  )
}

/** 积分合计：最多四位小数，去掉末尾 0 */
function fmtCreditNumber(v: number): string {
  const n = Number(v || 0)
  if (!Number.isFinite(n)) return '—'
  const s = n.toFixed(4)
  return s.includes('.') ? s.replace(/0+$/, '').replace(/\.$/, '') : s
}
