// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

import { describe, expect, it } from 'vitest'
import { quotaAmount } from './providerQuota'

describe('平台额度显示', () => {
  it('区分明确的零、未知与无效数字', () => {
    expect(quotaAmount(0, 'credits')).toBe('0 credits')
    for (const value of [null, undefined, NaN, Infinity]) expect(quotaAmount(value, 'credits')).toBe('未知')
  })
  it('保留原单位和小数，不把小额余额舍成零', () => {
    expect(quotaAmount(12.125, 'USD')).toBe('12.125 USD')
    expect(quotaAmount(0.00000001, 'credits')).toBe('0.00000001 credits')
    expect(quotaAmount(7)).toBe('7 （单位未确认）')
  })
})

import { qwenworkExpiryAccount, summarizeQwenWorkExpiry } from './providerQuota'

describe('千问办公额度到期分布', () => {
  const day = 86400000
  const now = 1_000_000
  const at = (ms: number) => new Date(now + ms).toISOString()

  it('按剩余天数聚合、负数与非正余额不进图、无到期时间跳过', () => {
    const list = [
      qwenworkExpiryAccount({ account_id: 'a', name: '甲', quota: { snapshot: { balance: 100, packages: [
        { name: 'Daily refresh', period_type: 'daily_credits', lifecycle: 'active', total: 30, ends_at: at(day) },
        { name: 'Welcome bonus', period_type: 'longterm_credits', lifecycle: 'active', total: 70, ends_at: at(7 * day) },
        { name: 'Agent run', period_type: 'longterm_credits', lifecycle: 'active', total: -5, ends_at: at(day) },
        { name: 'No expiry', period_type: 'longterm_credits', lifecycle: 'active', total: 20 },
      ] } } }, now),
      qwenworkExpiryAccount({ account_id: 'b', name: '乙', quota: { snapshot: { balance: 55, packages: [
        { name: 'Daily refresh', period_type: 'daily_credits', lifecycle: 'active', total: 20, ends_at: at(day) },
        { name: 'Expired bonus', period_type: 'longterm_credits', lifecycle: 'expired', total: 0, ends_at: at(-day) },
      ] } } }, now),
      qwenworkExpiryAccount({ account_id: 'c', name: '丙', quota: { error: '查询失败' } }, now),
    ]
    const out = summarizeQwenWorkExpiry(list, now)
    expect(out.rows.map((r) => ({ days: r.days, credits: r.credits }))).toEqual([
      { days: 1, credits: 50 },
      { days: 7, credits: 70 },
    ])
    expect(out.accountCount).toBe(3)
    expect(out.unavailable).toBe(1)
    expect(out.rows[0].wallets.map((w) => w.accountName).sort()).toEqual(['乙', '甲'])
    expect(out.rows[0].wallets.find((w) => w.accountName === '甲')!.period).toBe('daily_credits')
    expect(out.rows[0].wallets.find((w) => w.accountName === '甲')!.lifecycle).toBe('active')
  })
})
