// 上游充值记账 / 余额对账的展示规则（纯函数，见 reconcileModel.spec.ts）。

import type { RechargeCheckStatus, RechargeStatus } from '@/types'

type Variant = 'primary' | 'success' | 'warning' | 'danger' | 'gray' | 'purple'

const STATUS_VARIANT: Record<RechargeStatus, Variant> = {
  ok: 'success',
  over: 'purple',
  pending: 'primary',
  short: 'danger',
  missing: 'danger',
  unknown: 'gray'
}

const CHECK_VARIANT: Record<RechargeCheckStatus, Variant> = {
  ok: 'success',
  deduction: 'danger',
  unrecorded_credit: 'warning',
  gap: 'gray'
}

export function rechargeStatusVariant(status: string): Variant {
  return STATUS_VARIANT[status as RechargeStatus] ?? 'gray'
}

export function checkStatusVariant(status: string): Variant {
  return CHECK_VARIANT[status as RechargeCheckStatus] ?? 'gray'
}

/** 只有异常记录可确认：不明扣减（已核实）与未登记入账（确认入账）。 */
export function isAckable(status: string): boolean {
  return status === 'deduction' || status === 'unrecorded_credit'
}

/** 确认操作的 i18n key：未登记入账用「确认入账」一套文案，其余沿用扣减确认。 */
export function ackText(status: string): { action: string; done: string; title: string; message: string; placeholder: string } {
  if (status === 'unrecorded_credit') {
    return {
      action: 'reconcile.ackCredit',
      done: 'reconcile.ackedCredit',
      title: 'reconcile.ackCreditTitle',
      message: 'reconcile.ackCreditMessage',
      placeholder: 'reconcile.ackCreditPlaceholder'
    }
  }
  return {
    action: 'reconcile.ack',
    done: 'reconcile.acked',
    title: 'reconcile.ackTitle',
    message: 'reconcile.ackMessage',
    placeholder: 'reconcile.ackPlaceholder'
  }
}

/**
 * 按站点充值倍率推算应到账额度（rate = 1 上游单位折多少元，1 元充 10U 填 0.1）。
 * 只作为表单默认值，用户可改成上游实际承诺的额度。
 */
export function expectedFromPaid(paidCny: number | null | undefined, rate: number | null | undefined): number | null {
  if (!paidCny || paidCny <= 0) return null
  const r = rate && rate > 0 ? rate : 1
  return Math.round((paidCny / r) * 10000) / 10000
}

/** datetime-local 的无时区本地时间 → 带偏移的 RFC3339（否则后端会当 UTC 解析）。 */
export function localInputToRFC3339(local: string): string {
  if (!local) return ''
  const d = new Date(local)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

/** Date → datetime-local 输入框的值（YYYY-MM-DDTHH:mm，本地时区）。 */
export function toLocalInput(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/**
 * 后端 RFC3339 → datetime-local 输入框的值（浏览器时区）。
 * 不能用展示串 occurred_at：它是站点时区，浏览器时区不同时每保存一次就偏移一次。
 */
export function isoToLocalInput(iso: string): string {
  const d = new Date(iso)
  return iso && !Number.isNaN(d.getTime()) ? toLocalInput(d) : ''
}
