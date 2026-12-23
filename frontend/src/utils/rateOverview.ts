// 分组倍率页的展示规则（纯函数，见 rateOverview.spec.ts）。

import type { LocalGroupRate } from '@/types'

/** 倍率文本：整数原样，小数最多 4 位并去掉尾零。 */
export function fmtRate(v: number): string {
  return Number.isInteger(v) ? String(v) : v.toFixed(4).replace(/\.?0+$/, '')
}

/** 涨跌幅（百分点）；没有上次倍率或上次为 0 时无法计算。 */
export function deltaPct(rate: number, prev?: number | null): number | null {
  if (prev === null || prev === undefined || prev === 0) return null
  return ((rate - prev) / prev) * 100
}

export interface NumRange {
  min: number
  max: number
}

/** 一组可空数值的区间；全部为空时返回 null。 */
export function rangeOf(values: Array<number | null | undefined>): NumRange | null {
  const nums = values.filter((v): v is number => typeof v === 'number' && Number.isFinite(v))
  if (!nums.length) return null
  return { min: Math.min(...nums), max: Math.max(...nums) }
}

/** 区间文本：两端格式化后相同只显示一个值。 */
export function fmtRange(range: NumRange | null, fmt: (v: number) => string): string {
  if (!range) return '-'
  const lo = fmt(range.min)
  const hi = fmt(range.max)
  return lo === hi ? lo : `${lo} ~ ${hi}`
}

/** 分组各进货渠道的成本倍率区间（自营 / 倍率未知的渠道不参与）。 */
export function costRange(g: LocalGroupRate): NumRange | null {
  return rangeOf(g.suppliers.map((s) => s.cost_rate))
}

/** 分组各进货渠道的利润率区间（百分点）。 */
export function marginRange(g: LocalGroupRate): NumRange | null {
  return rangeOf(g.suppliers.map((s) => (s.margin === null ? null : s.margin * 100)))
}

/** 搜索：命中本站分组名，或它的任一供应商名 / 上游分组名。 */
export function matchesGroup(g: LocalGroupRate, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  if (g.name.toLowerCase().includes(q)) return true
  return g.suppliers.some((s) => s.provider_name.toLowerCase().includes(q) || s.upstream_group.toLowerCase().includes(q))
}

/** 当前倍率已持续的天数（时间串为站点时区的 YYYY-MM-DD HH:mm:ss，按天取整足够）。 */
export function durationDays(since: string | null | undefined, now: number = Date.now()): number | null {
  if (!since) return null
  const first = new Date(since.replace(' ', 'T')).getTime()
  if (Number.isNaN(first)) return null
  return Math.max(0, Math.floor((now - first) / 86400000))
}
