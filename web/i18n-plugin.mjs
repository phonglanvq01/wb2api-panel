// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel
//
// English UI fork: build-time transform that wraps user-facing Chinese copy in
// __wbT(...) so the runtime can switch between Chinese and English without
// touching the upstream source text.

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const SRC_DIR = path.join(HERE, 'src')
const I18N_MODULE = path.join(SRC_DIR, 'lib', 'i18n')
const ZH = /[\u4e00-\u9fff]/

function hasZh(s) {
  return ZH.test(s)
}

function normalizeSpace(s) {
  return s.replace(/[\t\r\n ]+/g, ' ')
}

function isPlainNoZhString(node) {
  if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) return !hasZh(node.text)
  return false
}

function containsJsx(node) {
  if (!node) return false
  if (ts.isJsxElement(node) || ts.isJsxFragment(node)) return true
  let found = false
  ts.forEachChild(node, (child) => {
    if (!found && containsJsx(child)) found = true
  })
  return found
}

function isJsxBoundary(node) {
  if (!ts.isJsxExpression(node)) return false
  const e = node.expression
  if (!e) return true
  return containsJsx(e)
}

export function collect(code, filename, options = {}) {
  const sf = ts.createSourceFile(filename, code, ts.ScriptTarget.Latest, true, filename.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS)
  const keys = new Set()
  const replacements = []

  function textOfExpression(expr, sf, replacements) {
    const start = expr.getStart(sf)
    const end = expr.getEnd()
    const inner = []
    collectNode(expr, sf, inner, new Set())
    return applyReplacements(code.slice(start, end), inner, start)
  }

  function applyReplacements(text, reps, baseStart) {
    const sorted = [...reps].sort((a, b) => b.start - a.start)
    let out = text
    for (const r of sorted) {
      const s = r.start - baseStart
      const e = r.end - baseStart
      if (s < 0 || e > text.length || s > e) continue
      out = out.slice(0, s) + r.text + out.slice(e)
    }
    return out
  }

  function collectNode(node, sf, out, seen) {
    if (!node || seen.has(node)) return
    seen.add(node)

    // JSX attribute string initializer: wrap in expression container
    if (ts.isJsxAttribute(node) && node.initializer && ts.isStringLiteral(node.initializer) && hasZh(node.initializer.text)) {
      const lit = node.initializer
      keys.add(lit.text)
      out.push({ start: lit.getStart(sf), end: lit.getEnd(), text: `{__wbT(${JSON.stringify(lit.text)})}` })
      return
    }

    if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) {
      if (!hasZh(node.text)) return
      const p = node.parent
      if (p && (ts.isImportDeclaration(p) || ts.isExportDeclaration(p))) return
      if (p && ts.isLiteralTypeNode(p)) return
      if (p && (ts.isPropertyAssignment(p) || ts.isPropertySignature(p) || ts.isPropertyDeclaration(p) || ts.isMethodDeclaration(p)) && p.name === node && !p.computed) return
      if (p && ts.isImportSpecifier(p)) return
      keys.add(node.text)
      out.push({ start: node.getStart(sf), end: node.getEnd(), text: `__wbT(${JSON.stringify(node.text)})` })
      return
    }

    if (ts.isTemplateExpression(node)) {
      let key = node.head.text
      const exprs = []
      node.templateSpans.forEach((span, i) => {
        key += `{${i}}` + span.literal.text
        exprs.push(span.expression)
      })
      if (!hasZh(key)) {
        // still recurse into expressions for nested strings
        exprs.forEach((e) => collectNode(e, sf, out, seen))
        return
      }
      keys.add(key)
      const args = exprs.map((e) => textOfExpression(e, sf, out))
      out.push({ start: node.getStart(sf), end: node.getEnd(), text: `__wbT(${JSON.stringify(key)}${args.length ? ', ' + args.join(', ') : ''})` })
      return
    }

    if (ts.isJsxAttribute(node)) {
      if (node.initializer) collectNode(node.initializer, sf, out, seen)
      return
    }
    if (ts.isJsxExpression(node)) {
      if (node.expression) collectNode(node.expression, sf, out, seen)
      return
    }
    if (ts.isJsxElement(node)) {
      for (const attr of node.openingElement.attributes.properties) collectNode(attr, sf, out, seen)
      collectJsxChildren(node.children, sf, out, seen)
      return
    }
    if (ts.isJsxSelfClosingElement(node)) {
      for (const attr of node.attributes.properties) collectNode(attr, sf, out, seen)
      return
    }
    if (ts.isJsxFragment(node)) {
      collectJsxChildren(node.children, sf, out, seen)
      return
    }

    // normal recursion
    ts.forEachChild(node, (child) => collectNode(child, sf, out, seen))
  }

  function collectJsxChildren(children, sf, out, seen) {
    let i = 0
    while (i < children.length) {
      const c = children[i]
      if (ts.isJsxText(c)) {
        // gather run of JSXText / simple JSXExpression (non-JSX-element)
        const run = []
        let j = i
        while (j < children.length) {
          const x = children[j]
          if (ts.isJsxText(x)) { run.push(x); j++; continue }
          if (ts.isJsxExpression(x) && !isJsxBoundary(x)) { run.push(x); j++; continue }
          break
        }
        const runHasZh = run.some((x) => ts.isJsxText(x) && hasZh(x.text))
        if (runHasZh) {
          let pattern = ''
          const args = []
          let argIdx = 0
          for (const x of run) {
            if (ts.isJsxText(x)) {
              pattern += normalizeSpace(x.text)
            } else {
              const e = x.expression
              if (!e) continue
              if (isPlainNoZhString(e)) {
                pattern += normalizeSpace(e.text)
              } else {
                const src = textOfExpression(e, sf, out)
                pattern += `{${argIdx++}}`
                args.push(src)
              }
            }
          }
          pattern = pattern.replace(/^ +| +$/g, '')
          keys.add(pattern)
          const first = run[0], last = run[run.length - 1]
          out.push({
            start: first.getStart(sf),
            end: last.getEnd(),
            text: `{__wbT(${JSON.stringify(pattern)}${args.length ? ', ' + args.join(', ') : ''})}`,
          })
        } else {
          for (const x of run) {
            if (ts.isJsxExpression(x) && x.expression) collectNode(x.expression, sf, out, seen)
          }
        }
        i = j
        continue
      }
      if (ts.isJsxExpression(c)) {
        if (c.expression && !ts.isJsxElement(c.expression) && !ts.isJsxFragment(c.expression)) collectNode(c.expression, sf, out, seen)
        else if (c.expression) collectNode(c.expression, sf, out, seen)
        i++
        continue
      }
      collectNode(c, sf, out, seen)
      i++
    }
  }

  // Walk top-level statements; for each node use collectNode (which handles JSX elements/fragments)
  const seen = new Set()
  for (const stmt of sf.statements) {
    if (ts.isImportDeclaration(stmt) || ts.isExportDeclaration(stmt)) continue
    collectNode(stmt, sf, replacements, seen)
  }

  const rel = path.relative(path.dirname(filename), I18N_MODULE).split(path.sep).join('/')
  const importPath = rel.startsWith('.') ? rel : './' + rel
  let transformed = code
  if (replacements.length) {
    transformed = applyReplacements(transformed, replacements, 0)
    transformed = `import { t as __wbT } from ${JSON.stringify(importPath)};\n` + transformed
  }
  return { code: transformed, keys, changed: replacements.length > 0 }
}

export function i18nPlugin() {
  return {
    name: 'wb2api-i18n',
    enforce: 'pre',
    transform(code, id) {
      if (process.env.VITEST) return null
      const clean = id.split('?')[0]
      if (!/\.(ts|tsx)$/.test(clean)) return null
      if (clean.includes('/node_modules/')) return null
      if (clean.includes('/src/lib/i18n.ts') || clean.includes('/src/lib/i18n-dict.ts') || clean.includes('/src/lib/i18n-server.ts')) return null
      if (!clean.startsWith(SRC_DIR)) return null
      if (/\.test\./.test(clean)) return null
      if (!hasZh(code)) return null
      try {
        const r = collect(code, clean)
        if (!r.changed) return null
        return { code: r.code, map: null }
      } catch (e) {
        this.error(`i18n transform failed for ${clean}: ${e && e.stack ? e.stack : e}`)
      }
    },
  }
}

export function collectKeysFromDir(dir = SRC_DIR) {
  const keys = new Map()
  function walk(d) {
    for (const ent of fs.readdirSync(d, { withFileTypes: true })) {
      const p = path.join(d, ent.name)
      if (ent.isDirectory()) walk(p)
      else if (/\.(ts|tsx)$/.test(ent.name) && !/\.test\./.test(ent.name)) {
        if (p.endsWith('/lib/i18n.ts') || p.endsWith('/lib/i18n-dict.ts') || p.endsWith('/lib/i18n-server.ts')) continue
        const code = fs.readFileSync(p, 'utf8')
        if (!hasZh(code)) continue
        const r = collect(code, p)
        for (const k of r.keys) {
          if (!keys.has(k)) keys.set(k, [])
          keys.get(k).push(path.relative(path.dirname(dir), p))
        }
      }
    }
  }
  walk(dir)
  return keys
}
