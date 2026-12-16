// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

import type { Plugin } from 'vite'

export function i18nPlugin(): Plugin
export function collectKeysFromDir(dir?: string): Map<string, string[]>
export function collect(
  code: string,
  filename: string,
  options?: Record<string, unknown>,
): { code: string; keys: Set<string>; changed: boolean }
