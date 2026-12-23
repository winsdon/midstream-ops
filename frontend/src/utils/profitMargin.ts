/**
 * 利润率计算与分档（纯函数，便于单测与跨组件复用）。
 *
 * 与 latencyBand 一样是展示决策，但分档阈值来自业务水位而非视觉手感 ——
 * 改阈值前先确认中转业务的实际毛利区间。
 */

/**
 * 利润率（百分点）。收益为 0 时返回 null —— 数学上未定义，不是 0%。
 *
 * 守卫用 `revenue > 0` 而非 `!revenue`：负收益会让符号翻转
 * （-50 / -100 = +50%，亏损显示成盈利）。当前收益是 actual_cost 求和不会为负，
 * 属潜在而非现存缺陷，但收口成公共函数时不该把洞带过去。
 *
 * 返回百分点而非 0~1 比值，与 fmtPct 的入参约定一致。
 */
export function profitMargin(revenue?: number | null, profit?: number | null): number | null {
  if (revenue === null || revenue === undefined || !Number.isFinite(revenue) || revenue <= 0) return null
  if (profit === null || profit === undefined || !Number.isFinite(profit)) return null
  return (profit / revenue) * 100
}

export type MarginBand = 'loss' | 'thin' | 'ok' | 'good' | 'unknown'

/**
 * 分档阈值（百分点）：<0 亏损 / 0-10 薄利 / 10-30 正常 / >30 良好。
 *
 * 薄利档单独拎出来是这个分档的意义所在 —— 8% 和 33% 同样是「盈利」，
 * 但前者只要上游涨一次价就转亏，而利润列的正负着色区分不了这两者。
 */
const MARGIN_BANDS = [0, 10, 30] as const

/** 分档。缺值一律 unknown，绝不落 loss 给出虚假的亏损信号。 */
export function marginBand(pct?: number | null): MarginBand {
  if (pct === null || pct === undefined || !Number.isFinite(pct)) return 'unknown'
  const [zero, thin, good] = MARGIN_BANDS
  if (pct < zero) return 'loss'
  if (pct < thin) return 'thin'
  if (pct < good) return 'ok'
  return 'good'
}

/**
 * 各档的文字着色（MarginCell 与分组倍率页的利润率区间共用）。
 *
 * 必须写完整字面量：Tailwind 扫描源码文本提取类名，拼接出来的会被漏掉。
 *
 * ok 档（10-30%）用中性灰而非绿，沿用 LatencyCell 的反色彩通胀规则 ——
 * 四档里两档给绿色会让绿色泛滥，只有真正高毛利才值得一个正向信号。
 */
export const MARGIN_TONE: Record<MarginBand, string> = {
  loss: 'font-semibold text-red-600 dark:text-red-400',
  thin: 'font-semibold text-amber-600 dark:text-amber-400',
  ok: 'text-gray-700 dark:text-dark-300',
  good: 'font-semibold text-emerald-600 dark:text-emerald-400',
  unknown: 'text-gray-400 dark:text-dark-500'
}

/** 供 tooltip 说明分档区间（百分点）。 */
export function marginBandThresholds(): readonly number[] {
  return MARGIN_BANDS
}
