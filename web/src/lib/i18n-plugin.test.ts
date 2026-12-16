// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

import { describe, expect, it } from 'vitest'
import { collect } from '../../i18n-plugin.mjs'

describe('i18n plugin JSX boundaries', () => {
  it('does not interpolate JSX expressions into a translated string', () => {
    const src = 'export function X({ d }: { d?: boolean }) { return <span>用量总览{d && <b>用量账本信息</b>}</span> }'
    const r = collect(src, '/tmp/X.tsx')
    expect(r.code).toContain('__wbT("用量总览")')
    expect(r.code).not.toContain('用量总览 {0}')
    expect(r.code).toContain('__wbT("用量账本信息")')
  })

  it('still interpolates plain text expressions', () => {
    const src = 'export function X({ n }: { n: number }) { return <span>共 {n} 个账号</span> }'
    const r = collect(src, '/tmp/X.tsx')
    expect(r.code).toContain('__wbT("共 {0} 个账号", n)')
  })
})
