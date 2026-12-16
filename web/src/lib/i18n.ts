// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

import { EN } from './i18n-dict'

export type Lang = 'en' | 'zh'

const STORAGE_KEY = 'wb2api.lang'

function readStored(): Lang | null {
  try {
    const v = window.localStorage.getItem(STORAGE_KEY)
    return v === 'en' || v === 'zh' ? v : null
  } catch {
    return null
  }
}

/** 当前界面语言。测试（node 环境）与没有 window 时保持中文，保证纯函数测试不受影响。 */
export function currentLang(): Lang {
  if (typeof window === 'undefined') return 'zh'
  const stored = readStored()
  if (stored) return stored
  const nav = typeof navigator !== 'undefined' ? navigator.language : ''
  return nav.toLowerCase().startsWith('zh') ? 'zh' : 'en'
}

/** 首次渲染前设置 <html lang>，避免读屏与字体匹配用错语言。 */
export function initI18n(): void {
  if (typeof document === 'undefined') return
  document.documentElement.lang = currentLang() === 'zh' ? 'zh-CN' : 'en'
}

export function setLang(lang: Lang): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, lang)
  } catch {
    // 隐私模式或存储被禁：仍然重载，仅本次不记住选择
  }
  document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en'
  location.reload()
}

export function toggleLang(): void {
  setLang(currentLang() === 'en' ? 'zh' : 'en')
}

/**
 * 取翻译文案。key 是源码里的中文原文（模板里的表达式写作 {0}、{1}…），
 * 英文界面查 EN 词典，中文界面原样返回 key；两种语言都会替换占位符。
 */
export function t(key: string, ...args: (string | number | null | undefined)[]): string {
  const lang = currentLang()
  let out = lang === 'en' ? (EN[key] ?? key) : key
  if (args.length > 0) {
    out = out.replace(/\{(\d+)\}/g, (_match, i: string) => {
      const v = args[Number(i)]
      return v == null ? '' : String(v)
    })
  }
  return out
}
