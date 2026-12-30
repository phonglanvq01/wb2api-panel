// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

const amount = new Intl.NumberFormat('zh-CN', { maximumSignificantDigits: 15 })

export function quotaNumber(value: number | null | undefined): string {
  return value == null || !Number.isFinite(value) ? '未知' : amount.format(value)
}

/** 余额按原单位显示；缺失不能记作零，也不按其他字段倒推。 */
export function quotaAmount(value: number | null | undefined, unit?: string): string {
  if (value == null || !Number.isFinite(value)) return '未知'
  return `${quotaNumber(value)} ${unit || '（单位未确认）'}`
}

// ── 千问办公额度到期分布 ────────────────────────────────────────────────────
// 千问办公钱包是「来源钱包 + 生效窗口」（daily_refresh / user_registration 等），
// 余额为钱包当前余额（可为负，负数不计入），到期时刻取 ends_at（额度包没有 ends_at 时用 expires_at）。
// 口径与积分构成页一致：按剩余天数逐行聚合（同一天合并），无有效到期时间或非正余额不进图。

export interface QwenWorkWalletExpiry {
  name: string
  period: string
  lifecycle: string
  amount: number
  expiresAt: number | null
  days: number | null
}

export interface QwenWorkExpiryAccount {
  accountId: string
  name: string
  remain: number
  unavailable: boolean
  wallets: QwenWorkWalletExpiry[]
}

type QwenWorkQuotaPackage = NonNullable<NonNullable<import('./types').ProviderQuotaStatus>['snapshot']>['packages'] extends (infer P)[] | undefined ? P : never

/** 把单个千问办公账号的 quota snapshot 拆成到期段；余额缺失/查询失败记为 unavailable */
export function qwenworkExpiryAccount(a: {
  account_id: string
  name: string
  quota?: { snapshot?: unknown; error?: string } | null
}, now: number): QwenWorkExpiryAccount {
  const s = a.quota?.snapshot as { packages?: QwenWorkQuotaPackage[]; balance?: number | null } | undefined
  const out: QwenWorkExpiryAccount = { accountId: a.account_id, name: a.name, remain: 0, unavailable: true, wallets: [] }
  if (!s || a.quota?.error) return out
  out.unavailable = false
  const balance = Number(s.balance)
  out.remain = Number.isFinite(balance) ? balance : 0
  for (const p of s.packages || []) {
    const amount = Number(p.total)
    if (!Number.isFinite(amount) || amount <= 0) continue
    const raw = p.ends_at || p.expires_at
    const ms = raw ? Date.parse(raw) : NaN
    const expiresAt = Number.isFinite(ms) && ms > 0 ? ms : null
    out.wallets.push({
      name: p.name || '积分',
      period: p.period_type || '',
      lifecycle: p.lifecycle || '',
      amount,
      expiresAt,
      days: expiresAt == null ? null : Math.max(0, Math.ceil((expiresAt - now) / 86400000)),
    })
  }
  return out
}

export interface QwenWorkExpiryRow {
  days: number
  credits: number
  wallets: (QwenWorkWalletExpiry & { accountName: string; accountId: string })[]
}

/** 按剩余天数聚合千问办公账号的到期段，升序；无到期时间的钱包不进图 */
export function summarizeQwenWorkExpiry(accounts: QwenWorkExpiryAccount[], now: number) {
  const buckets = new Map<number, QwenWorkExpiryRow>()
  for (const a of accounts) {
    if (a.unavailable) continue
    for (const w of a.wallets) {
      if (w.days == null) continue
      let row = buckets.get(w.days)
      if (!row) {
        row = { days: w.days, credits: 0, wallets: [] }
        buckets.set(w.days, row)
      }
      row.credits += w.amount
      row.wallets.push({ ...w, accountName: a.name, accountId: a.accountId })
    }
  }
  const rows = [...buckets.values()].sort((x, y) => x.days - y.days)
  for (const row of rows) {
    row.wallets.sort((x, y) => (x.expiresAt || Infinity) - (y.expiresAt || Infinity) || (x.accountName < y.accountName ? -1 : x.accountName > y.accountName ? 1 : 0))
  }
  return { rows, accountCount: accounts.length, unavailable: accounts.filter((a) => a.unavailable).length, now }
}
