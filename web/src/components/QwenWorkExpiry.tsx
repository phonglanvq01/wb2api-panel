// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// 千问办公积分到期分布：按钱包到期时间（剩余天数）聚合，颜色区分账号。
// 数据来自各账号最近一次官方额度查询的钱包明细（daily_refresh / user_registration 等钱包），
// 只统计未禁用账号；负数与非正余额不进图，无到期时间的钱包不进图。
import { memo, useCallback, useMemo, useRef } from 'react'
import type { RefObject } from 'react'
import { useReducedMotion } from 'motion/react'
import { Bar, BarChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { fmtTok } from '../lib/format'
import type { TipProps } from '../lib/chart'
import { expiryTone, pkAccountColorMap, pkExpiryDateTime, pkExpiryText, VIZ_OTHER } from '../lib/packages'
import { summarizeQwenWorkExpiry, type QwenWorkExpiryAccount, type QwenWorkExpiryRow } from '../lib/providerQuota'
import { ChartTooltipCard, ChartTooltipPortal, ChartTooltipRow } from './ChartTooltip'
import { Empty } from './Feedback'

const OTHER_SERIES_KEY = '__other__'
const CHART_MAX_INDIVIDUAL_SERIES = 12

interface ExpiryRow {
  label: string
  total: string
  days: number
  row: QwenWorkExpiryRow
  [key: string]: unknown
}

function DaysTick({ x = 0, y = 0, payload, tones }: {
  x?: string | number
  y?: string | number
  payload?: { value?: string }
  tones: Map<string, string>
}) {
  const label = payload?.value ?? ''
  const tone = tones.get(label)
  const cls = tone === 'danger' ? 'fill-current font-semibold text-danger'
    : tone === 'warning' ? 'fill-current font-semibold text-warning'
    : 'fill-current text-muted'
  return (
    <text x={Number(x) - 6} y={Number(y)} dy={4} textAnchor="end" fontSize={11} className={cls}>
      {label}
    </text>
  )
}

function ExpiryTip({ active, payload, coordinate, colors, chartRef, scrollRef }: TipProps & {
  colors: Map<string, string>
  chartRef: RefObject<HTMLDivElement | null>
  scrollRef: RefObject<HTMLDivElement | null>
}) {
  const r = payload?.[0]?.payload as ExpiryRow | undefined
  if (!active || !r) return null
  const wallets = r.row.wallets
  return (
    <ChartTooltipPortal chartRef={chartRef} scrollRef={scrollRef} coordinate={coordinate}>
      <ChartTooltipCard
        title={`${r.label} · 共 ${r.total} 积分`}
        footer={wallets.length > 8 ? `…另有 ${wallets.length - 8} 段` : undefined}
        className="max-w-80"
      >
        {wallets.slice(0, 8).map((w, i) => (
          <ChartTooltipRow
            key={i}
            color={colors.get(w.accountId) ?? VIZ_OTHER}
            label={`${w.accountName} · ${w.name}`}
            value={fmtTok(w.amount)}
            sub={`到期 ${pkExpiryDateTime(w.expiresAt)}（${pkExpiryText(w.expiresAt)}）`}
          />
        ))}
      </ChartTooltipCard>
    </ChartTooltipPortal>
  )
}

export const QwenWorkExpiryDistribution = memo(function QwenWorkExpiryDistribution({ list, now, disabledCount = 0 }: {
  list: QwenWorkExpiryAccount[]
  now: number
  disabledCount?: number
}) {
  const reducedMotion = useReducedMotion()
  const scrollRef = useRef<HTMLDivElement>(null)
  const chartRef = useRef<HTMLDivElement>(null)
  const summary = useMemo(() => summarizeQwenWorkExpiry(list, now), [list, now])
  const colors = useMemo(() => pkAccountColorMap(list.map((a) => ({ uid: a.accountId }))), [list])
  const activeIds = useMemo(() => {
    const s = new Set<string>()
    for (const r of summary.rows) for (const w of r.wallets) s.add(w.accountId)
    return s
  }, [summary])
  const ids = useMemo(() => [...colors.keys()].filter((id) => activeIds.has(id)), [colors, activeIds])
  const foldOther = ids.length > CHART_MAX_INDIVIDUAL_SERIES
  const { seriesKeys, foldedCount } = useMemo(() => {
    if (!foldOther) return { seriesKeys: ids, foldedCount: 0 }
    const primary = ids.filter((id) => colors.get(id) !== VIZ_OTHER)
    const restCount = ids.length - primary.length
    return { seriesKeys: restCount > 0 ? [...primary, OTHER_SERIES_KEY] : primary, foldedCount: restCount }
  }, [foldOther, ids, colors])
  const data = useMemo<ExpiryRow[]>(() => summary.rows.map((row) => {
    const d: ExpiryRow = { label: row.days === 0 ? '已到期' : row.days + ' 天', total: fmtTok(row.credits), days: row.days, row }
    for (const w of row.wallets) {
      const key = foldOther && (colors.get(w.accountId) ?? VIZ_OTHER) === VIZ_OTHER ? OTHER_SERIES_KEY : w.accountId
      d[key] = ((d[key] as number | undefined) ?? 0) + w.amount
    }
    return d
  }), [summary, foldOther, colors])
  const renderTip = useCallback(
    (props: TipProps) => <ExpiryTip {...props} colors={colors} chartRef={chartRef} scrollRef={scrollRef} />,
    [colors],
  )
  const dayTones = useMemo(() => new Map(data.map((r) => [r.label, expiryTone(r.days)])), [data])
  const legend = useMemo(() => {
    const items = list
      .filter((a) => activeIds.has(a.accountId) && (!foldOther || colors.get(a.accountId) !== VIZ_OTHER))
      .map((a) => ({ id: a.accountId, name: a.name, color: colors.get(a.accountId) ?? VIZ_OTHER }))
    if (foldedCount > 0) items.push({ id: OTHER_SERIES_KEY, name: `其余 ${foldedCount} 个账号`, color: VIZ_OTHER })
    return items
  }, [list, activeIds, foldOther, foldedCount, colors])
  const foot = summary.accountCount + ' 个账号' +
    (disabledCount > 0 ? `（不含 ${disabledCount} 个已禁用）` : '') +
    (summary.unavailable ? ' · ' + summary.unavailable + ' 个未获取余额' : '')
  if (!data.length) return <><Empty title="暂无可汇总积分" /><p className="text-xs text-muted">{foot}</p></>
  const tick = { fill: 'var(--muted)', fontSize: 11 }
  return (
    <div className="flex flex-col gap-2">
      <div className="flex text-xs text-muted">
        <span className="w-16 shrink-0">剩余天数</span>
        <span className="flex-1 text-center">各账号该批剩余</span>
        <span className="w-16 shrink-0 text-right">剩余积分</span>
      </div>
      <div ref={scrollRef} className="max-h-72 overflow-x-hidden overflow-y-auto overscroll-contain">
        <div ref={chartRef}>
          <ResponsiveContainer width="100%" height={data.length * 30 + 8}>
            <BarChart data={data} layout="vertical" margin={{ top: 4, right: 0, bottom: 4, left: 0 }} barCategoryGap={9}>
              <XAxis type="number" hide />
              <YAxis
                yAxisId="days"
                type="category"
                dataKey="label"
                width={64}
                tick={(props) => <DaysTick {...props} tones={dayTones} />}
                tickLine={false}
                axisLine={false}
              />
              <YAxis yAxisId="total" type="category" dataKey="total" orientation="right" width={64} tick={{ ...tick, fontFamily: 'ui-monospace, monospace' }} tickLine={false} axisLine={false} />
              <Tooltip axisId="days" content={renderTip} cursor={{ fill: 'var(--surface-secondary)' }} wrapperStyle={{ display: 'none' }} isAnimationActive={false} />
              {seriesKeys.map((key) => (
                <Bar key={key} yAxisId="days" dataKey={key} stackId="c" fill={key === OTHER_SERIES_KEY ? VIZ_OTHER : (colors.get(key) ?? VIZ_OTHER)} stroke="var(--surface)" strokeWidth={1.5} radius={[3, 3, 3, 3]} isAnimationActive={!reducedMotion} animationDuration={420} />
              ))}
            </BarChart>
          </ResponsiveContainer>
        </div>
      </div>
      {legend.length > 0 && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted">
          {legend.map((l) => (
            <span key={l.id} className="flex items-center gap-1.5">
              <span className="size-2.5 rounded-sm" style={{ background: l.color }} />
              {l.name}
            </span>
          ))}
        </div>
      )}
      <p className="border-t border-separator pt-2 text-xs text-muted">{foot}</p>
    </div>
  )
})
