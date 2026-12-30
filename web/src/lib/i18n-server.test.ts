// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

import { afterEach, describe, expect, it } from 'vitest'
import { localized, translateDeep, translateServerText } from './i18n-server'

const originalWindow = (globalThis as { window?: unknown }).window

function useEnglish(): void {
  ;(globalThis as { window?: unknown }).window = {
    localStorage: { getItem: () => 'en' },
  }
}

afterEach(() => {
  if (originalWindow === undefined) delete (globalThis as { window?: unknown }).window
  else (globalThis as { window?: unknown }).window = originalWindow
})

describe('backend message translation', () => {
  it('translates exact backend messages', () => {
    useEnglish()
    expect(translateServerText('没有可用账号：请先在面板添加账号再查询')).toBe(
      'No available accounts: please add accounts in the panel before querying',
    )
  })

  it('translates Go fmt templates and nested wrapped errors', () => {
    useEnglish()
    expect(translateServerText('优先级要在 0～99 之间')).toBe('Priority must be between 0 and 99')
    expect(translateServerText('对话请求: 没有可用账号：请先在面板添加账号再查询')).toBe(
      'Chat request: No available accounts: please add accounts in the panel before querying',
    )
  })

  it('translates proxy pool gate messages and wrapped proxy errors', () => {
    useEnglish()
    expect(translateServerText('等代理：池「wb」里没有可用的空位')).toBe(
      'Waiting for a proxy: pool "wb" has no free slot',
    )
    expect(translateServerText('代理「x」已到期')).toBe('Proxy "x" has expired')
    expect(translateServerText('代理 abc 不存在')).toBe('Proxy abc: Not found')
  })

  it('translates proxy parse errors', () => {
    useEnglish()
    expect(translateServerText('不支持的协议 ftp（只认 http、https、socks5、socks5h）')).toBe(
      'Unsupported protocol ftp (only http, https, socks5, socks5h)',
    )
    expect(translateServerText('端口不对（要 1～65535 的数字）')).toBe(
      'Invalid port (must be a number from 1 to 65535)',
    )
  })

  it('leaves messages untouched in Chinese mode', () => {
    delete (globalThis as { window?: unknown }).window
    expect(translateServerText('没有可用账号：请先在面板添加账号再查询')).toBe(
      '没有可用账号：请先在面板添加账号再查询',
    )
  })

  it('translates nested JSON payloads in English mode', () => {
    useEnglish()
    expect(translateDeep({ error: '失败', items: ['模型'] })).toEqual({
      error: 'Failed',
      items: ['Model'],
    })
  })
})

describe('localized helper and upstream content', () => {
  it('prefers upstream English content in English mode, falls back to dictionary', () => {
    useEnglish()
    expect(localized('Latest flagship model', '最新旗舰模型')).toBe('Latest flagship model')
    expect(localized('', '限时免费')).toBe('Free for a limited time')
    expect(localized(undefined, '夜间折扣')).toBe('Night discount')
  })

  it('returns Chinese as-is in Chinese mode', () => {
    delete (globalThis as { window?: unknown }).window
    expect(localized('Latest flagship model', '最新旗舰模型')).toBe('最新旗舰模型')
    expect(localized('only en', '')).toBe('')
  })

  it('translates promo date ranges and descriptions', () => {
    useEnglish()
    expect(translateServerText('12月1日–12月31日，限时免费使用。')).toBe('12/1–12/31, Free for a limited time.')
    expect(translateServerText('最新旗舰模型，Agent与多模专长')).toBe(
      'Latest flagship model, strong at agent workflows and multimodal tasks',
    )
    expect(translateServerText('DeepSeek 旗舰模型，支持 1M 上下文窗口，原生多模态')).toBe(
      'DeepSeek flagship model with a 1M context window and native multimodality',
    )
  })
})

describe('runtime log translation (DEBUG prefix + log templates)', () => {
  it('translates debug log lines with the DEBUG: prefix intact', () => {
    useEnglish()
    expect(translateServerText('DEBUG: [upstream] idle watchdog fired: 已静默 30s（idle_timeout=5m），取消派生的上游 ctx')).toBe(
      'DEBUG: [upstream] idle watchdog fired: silent for 30s (idle_timeout=5m), cancelling the derived upstream ctx',
    )
  })

  it('translates common scheduler/panel log lines', () => {
    useEnglish()
    expect(translateServerText('checkin u1(nick): 签到成功')).toBe('checkin u1(nick): check-in succeeded')
    expect(translateServerText('panel: 队列扫描完成：全部账号待办 7 项')).toBe(
      'panel: queue scan finished: 7 pending items across all accounts',
    )
    expect(translateServerText('scheduler: 槽位 09:00 随机延迟 12s 后启动')).toBe(
      'scheduler: slot 09:00 starting after a random delay of 12s',
    )
  })
})

describe('english log coverage expanded', () => {
  it('translates nested error arguments inside ASCII log skeletons', () => {
    useEnglish()
    expect(translateServerText('travel u1(nick): depart: 代理「p」连不上（12-29 15:00 起）')).toBe(
      'travel u1(nick): depart: Proxy "p" unreachable since 12-29 15:00',
    )
    expect(translateServerText('checkin u1(nick): 优先级必须在 -99～99 之间')).toBe(
      'checkin u1(nick): priority must be between -99 and 99',
    )
  })

  it('translates proxy, announcement, update and CLI strings', () => {
    useEnglish()
    expect(translateServerText('proxy 池内重新均分：3 个号换了代理')).toBe('proxy pool rebalanced: 3 accounts switched proxies')
    expect(translateServerText('解析公告源 JSON 失败: boom')).toBe('failed to parse announcement source JSON: boom')
    expect(translateServerText('下载 abc 失败：HTTP 502')).toBe('failed to download abc: HTTP 502')
    expect(translateServerText('账号: 12/15\n')).toBe('accounts: 12/15\n')
    expect(translateServerText('代理池 "x" 不存在')).toBe('Proxy pool "x" not found')
  })
})

describe('prefix fallback for concatenated backend messages', () => {
  it('strips colon-ended prefixes like the Go translator', () => {
    useEnglish()
    expect(translateServerText('代理池不存在：nope')).toBe('Proxy pool not found: nope')
    expect(translateServerText('请求格式不对：bad')).toBe('Invalid request format: bad')
    expect(translateServerText('号不在池里：u1')).toBe('Account not in pool: u1')
  })

  it('translates cache miss reasons built from fragments', () => {
    useEnglish()
    expect(
      translateServerText(
        'INFO: [server] cache miss: model=m acct=a(1) 这一轮大前缀未命中（prompt=1234 miss=1234）：换了号（上一轮在 b(2)），部分模型按号缓存，属预期',
      ),
    ).toBe(
      'INFO: [server] cache miss: model=m acct=a(1) large prefix missed this turn (prompt=1234 miss=1234): Switched account (previous round on b(2)); some models are cached per account, expected',
    )
    expect(translateServerText('换了模型（上一轮是 gpt-5）')).toBe('Switched model (previous was gpt-5)')
  })
})
