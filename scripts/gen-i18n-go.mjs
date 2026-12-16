// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// 把 web/src/lib/i18n-server.ts 的 SERVER_EN 与 SERVER_TEMPLATES 生成到
// internal/i18n/en_gen.go，Go 侧（/agent/* 等接口）用同一份词典翻译中文文案。
// 用法：node scripts/gen-i18n-go.mjs（改完词典重新跑一次，输出是确定性的）。
import { spawnSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const tsPath = join(root, 'web/src/lib/i18n-server.ts')
const outPath = join(root, 'internal/i18n/en_gen.go')

// 词法扫描：跳过空白与注释，识别字符串字面量与标点。
function tokenize(src) {
  const tokens = []
  let i = 0
  const n = src.length
  while (i < n) {
    const c = src[i]
    if (/\s/.test(c)) {
      i++
      continue
    }
    if (c === '/' && src[i + 1] === '/') {
      while (i < n && src[i] !== '\n') i++
      continue
    }
    if (c === '/' && src[i + 1] === '*') {
      const end = src.indexOf('*/', i + 2)
      i = end === -1 ? n : end + 2
      continue
    }
    if (c === '"' || c === "'" || c === '`') {
      const quote = c
      i++
      let out = ''
      while (i < n && src[i] !== quote) {
        const ch = src[i]
        if (ch === '\\') {
          const e = src[i + 1]
          i += 2
          switch (e) {
            case 'n': out += '\n'; break
            case 'r': out += '\r'; break
            case 't': out += '\t'; break
            case 'b': out += '\b'; break
            case 'f': out += '\f'; break
            case 'v': out += '\v'; break
            case '0': out += '\0'; break
            case 'x': {
              const hex = src.slice(i, i + 2)
              out += String.fromCharCode(parseInt(hex, 16))
              i += 2
              break
            }
            case 'u': {
              if (src[i] === '{') {
                const end = src.indexOf('}', i)
                if (end === -1) throw new Error(`未闭合的 \\u{...} 转义`)
                out += String.fromCodePoint(parseInt(src.slice(i + 1, end), 16))
                i = end + 1
              } else {
                const hex = src.slice(i, i + 4)
                out += String.fromCharCode(parseInt(hex, 16))
                i += 4
              }
              break
            }
            case '\r':
              if (src[i] === '\n') i++
              break
            case '\n':
              break
            default:
              out += e
          }
          continue
        }
        out += ch
        i++
      }
      if (i >= n) throw new Error('字符串字面量未闭合')
      i++
      tokens.push({ kind: 'string', value: out })
      continue
    }
    if (/[A-Za-z_$]/.test(c)) {
      let j = i + 1
      while (j < n && /[A-Za-z0-9_$]/.test(src[j])) j++
      tokens.push({ kind: 'ident', value: src.slice(i, j) })
      i = j
      continue
    }
    tokens.push({ kind: 'punct', value: c })
    i++
  }
  return tokens
}

// 在 token 流里找到顶层常量声明，跳过类型标注后取第一个指定开括号开始的字面量。
function literalStart(tokens, name, open) {
  for (let i = 0; i < tokens.length; i++) {
    if (tokens[i].kind === 'ident' && tokens[i].value === name) {
      let j = i + 1
      if (j >= tokens.length || tokens[j].value !== ':') continue
      // 找 `=`，类型标注里不会出现等号
      while (j < tokens.length && tokens[j].value !== '=') j++
      if (j >= tokens.length) continue
      for (let k = j + 1; k < tokens.length; k++) {
        if (tokens[k].value === open) return k
        if (tokens[k].kind === 'string') break
      }
    }
  }
  throw new Error(`找不到 ${name} 的${open === '{' ? '对象' : '数组'}字面量`)
}

function expect(tokens, i, value) {
  if (!tokens[i] || tokens[i].value !== value) {
    throw new Error(`期望 ${value}，实际 ${tokens[i] && tokens[i].value}`)
  }
  return i + 1
}

function parseString(tokens, i) {
  if (!tokens[i] || tokens[i].kind !== 'string') {
    throw new Error(`期望字符串，实际 ${tokens[i] && tokens[i].value}`)
  }
  return [tokens[i].value, i + 1]
}

function parseServerEN(tokens) {
  let i = expect(tokens, literalStart(tokens, 'SERVER_EN', '{'), '{')
  const out = new Map()
  while (tokens[i] && tokens[i].value !== '}') {
    let key
    ;[key, i] = parseString(tokens, i)
    i = expect(tokens, i, ':')
    let val
    ;[val, i] = parseString(tokens, i)
    out.set(key, val)
    if (tokens[i] && tokens[i].value === ',') i++
  }
  return out
}

function parseTemplates(tokens) {
  let i = expect(tokens, literalStart(tokens, 'SERVER_TEMPLATES', '['), '[')
  const out = []
  while (tokens[i] && tokens[i].value !== ']') {
    i = expect(tokens, i, '[')
    let src
    ;[src, i] = parseString(tokens, i)
    i = expect(tokens, i, ',')
    let en
    ;[en, i] = parseString(tokens, i)
    i = expect(tokens, i, ']')
    out.push([src, en])
    if (tokens[i] && tokens[i].value === ',') i++
  }
  return out
}

// Go 双引号字面量：保留可打印的非 ASCII 字符，转义引号、反斜杠和控制字符。
function goQuote(s) {
  let out = '"'
  for (const ch of s) {
    const cp = ch.codePointAt(0)
    switch (ch) {
      case '\\': out += '\\\\'; break
      case '"': out += '\\"'; break
      case '\n': out += '\\n'; break
      case '\r': out += '\\r'; break
      case '\t': out += '\\t'; break
      default:
        if (cp < 0x20 || cp === 0x7f) out += `\\x${cp.toString(16).padStart(2, '0')}`
        else out += ch
    }
  }
  return out + '"'
}

function main() {
  const tokens = tokenize(readFileSync(tsPath, 'utf8'))
  const en = parseServerEN(tokens)
  const templates = parseTemplates(tokens)

  // 确定性排序：与 Go 侧无关，按键的码点顺序排一遍即可。
  const sorted = [...en.entries()].sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0))

  const lines = []
  lines.push('// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）')
  lines.push('// SPDX-License-Identifier: AGPL-3.0-only')
  lines.push('// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel')
  lines.push('')
  lines.push('// 本文件由 scripts/gen-i18n-go.mjs 从 web/src/lib/i18n-server.ts 生成，不要手工修改；')
  lines.push('// 改完词典后在仓库根目录执行 `node scripts/gen-i18n-go.mjs` 重新生成。')
  lines.push('')
  lines.push('package i18n')
  lines.push('')
  lines.push('// exactEN 与 TS 侧 SERVER_EN 一一对应：整串精确匹配的英文译文。')
  lines.push('var exactEN = map[string]string{')
  for (const [k, v] of sorted) lines.push(`\t${goQuote(k)}: ${goQuote(v)},`)
  lines.push('}')
  lines.push('')
  lines.push('// templates 与 TS 侧 SERVER_TEMPLATES 顺序一致：Go fmt 模板与英文译文。')
  lines.push('var templates = []template{')
  for (const [src, text] of templates) {
    lines.push(`\t{src: ${goQuote(src)}, en: ${goQuote(text)}},`)
  }
  lines.push('}')
  lines.push('')

  const raw = lines.join('\n')
  // 交给 gofmt 排版（map 对齐等），这样 `gofmt -l` 总是干净的。
  // gofmt 不一定在 PATH 里（例如只装在 /tmp/go/bin）：依次试 PATH、GOROOT/bin、常见位置。
  const gofmtCandidates = [
    'gofmt',
    process.env.GOROOT ? join(process.env.GOROOT, 'bin', 'gofmt') : '',
    join(dirname(process.execPath), '..', 'go', 'bin', 'gofmt'),
    '/usr/local/go/bin/gofmt',
    '/tmp/go/bin/gofmt',
  ].filter(Boolean)
  let output = raw
  for (const bin of gofmtCandidates) {
    const res = spawnSync(bin, [], { input: raw, encoding: 'utf8' })
    if (res.status === 0 && !res.error) {
      output = res.stdout
      break
    }
  }
  writeFileSync(outPath, output)
  console.log(`已生成 internal/i18n/en_gen.go：exact ${en.size} 条，template ${templates.length} 条`)
}

main()
