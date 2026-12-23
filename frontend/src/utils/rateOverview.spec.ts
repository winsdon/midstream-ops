import { describe, expect, it } from 'vitest'
import type { LocalGroupRate, SupplierGroupRate } from '@/types'
import { costRange, deltaPct, durationDays, fmtRange, fmtRate, marginRange, matchesGroup, rangeOf } from './rateOverview'

function supplier(over: Partial<SupplierGroupRate>): SupplierGroupRate {
  return {
    provider_id: 1,
    provider_name: '甲站',
    upstream_group: 'ccmax',
    upstream_rate: 0.6,
    group_rate: 0.6,
    prev_rate: null,
    rate_since: null,
    deleted: false,
    history_entity_id: 'ccmax',
    settlement_rate: 1,
    recharge_rate: 1,
    self_operated: false,
    cost_rate: 0.6,
    profit: 0.4,
    margin: 0.4,
    account_count: 1,
    ...over
  }
}

function group(suppliers: SupplierGroupRate[]): LocalGroupRate {
  return {
    group_id: 1,
    name: '【ANTHROPIC】CCMax 特价',
    platform: 'anthropic',
    status: 'active',
    rate: 1,
    prev_rate: null,
    rate_since: null,
    account_count: suppliers.length,
    suppliers
  }
}

describe('rateOverview', () => {
  it('倍率去尾零，最多 4 位小数', () => {
    expect(fmtRate(1)).toBe('1')
    expect(fmtRate(0.85)).toBe('0.85')
    expect(fmtRate(0.123456)).toBe('0.1235')
    expect(fmtRate(1.1)).toBe('1.1')
  })

  it('涨跌幅：没有上次倍率或上次为 0 时算不出', () => {
    expect(deltaPct(1.2, 1)).toBeCloseTo(20)
    expect(deltaPct(0.9, 1)).toBeCloseTo(-10)
    expect(deltaPct(1, null)).toBeNull()
    expect(deltaPct(1, undefined)).toBeNull()
    expect(deltaPct(1, 0)).toBeNull()
  })

  it('区间忽略空值，两端相同只显示一个', () => {
    expect(rangeOf([null, 0.4, undefined, 0.6])).toEqual({ min: 0.4, max: 0.6 })
    expect(rangeOf([null, undefined])).toBeNull()
    expect(fmtRange({ min: 0.4, max: 0.6 }, fmtRate)).toBe('0.4 ~ 0.6')
    expect(fmtRange({ min: 0.5, max: 0.5 }, fmtRate)).toBe('0.5')
    expect(fmtRange(null, fmtRate)).toBe('-')
  })

  it('分组的成本倍率 / 利润率区间不含自营与倍率未知的渠道', () => {
    const g = group([
      supplier({ cost_rate: 0.6, margin: 0.4 }),
      supplier({ cost_rate: 1.2, margin: -0.2 }),
      supplier({ self_operated: true, cost_rate: null, profit: null, margin: null })
    ])
    expect(costRange(g)).toEqual({ min: 0.6, max: 1.2 })
    const m = marginRange(g)
    expect(m?.min).toBeCloseTo(-20)
    expect(m?.max).toBeCloseTo(40)
    expect(marginRange(group([]))).toBeNull()
  })

  it('搜索命中分组名、供应商名或上游分组名，不分大小写', () => {
    const g = group([supplier({ provider_name: 'Loomex', upstream_group: 'Claude Max' })])
    expect(matchesGroup(g, '')).toBe(true)
    expect(matchesGroup(g, 'ccmax')).toBe(true)
    expect(matchesGroup(g, 'loomex')).toBe(true)
    expect(matchesGroup(g, ' claude ')).toBe(true)
    expect(matchesGroup(g, 'gemini')).toBe(false)
  })

  it('持续天数按整天算，缺时间返回 null', () => {
    const now = new Date(2026, 11, 23, 12, 0, 0).getTime()
    expect(durationDays('2026-12-20 10:00:00', now)).toBe(3)
    expect(durationDays('2026-12-23 13:00:00', now)).toBe(0)
    expect(durationDays(null, now)).toBeNull()
    expect(durationDays('bogus', now)).toBeNull()
  })
})
