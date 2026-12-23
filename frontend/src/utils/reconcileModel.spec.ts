import { describe, expect, it } from 'vitest'
import {
  ackText,
  checkStatusVariant,
  expectedFromPaid,
  isAckable,
  localInputToRFC3339,
  isoToLocalInput,
  rechargeStatusVariant,
  toLocalInput
} from './reconcileModel'

describe('reconcileModel', () => {
  it('到账异常标红，无法核对标灰', () => {
    expect(rechargeStatusVariant('short')).toBe('danger')
    expect(rechargeStatusVariant('missing')).toBe('danger')
    expect(rechargeStatusVariant('ok')).toBe('success')
    expect(rechargeStatusVariant('over')).toBe('purple')
    expect(rechargeStatusVariant('unknown')).toBe('gray')
    expect(rechargeStatusVariant('bogus')).toBe('gray')
  })

  it('对账：不明扣减标红，未登记入账标黄，数据中断标灰', () => {
    expect(checkStatusVariant('deduction')).toBe('danger')
    expect(checkStatusVariant('unrecorded_credit')).toBe('warning')
    expect(checkStatusVariant('gap')).toBe('gray')
    expect(checkStatusVariant('ok')).toBe('success')
  })

  it('只有不明扣减和未登记入账可确认，未登记入账走「确认入账」文案', () => {
    expect(isAckable('deduction')).toBe(true)
    expect(isAckable('unrecorded_credit')).toBe(true)
    expect(isAckable('ok')).toBe(false)
    expect(isAckable('gap')).toBe(false)
    expect(ackText('unrecorded_credit').action).toBe('reconcile.ackCredit')
    expect(ackText('unrecorded_credit').done).toBe('reconcile.ackedCredit')
    expect(ackText('deduction').action).toBe('reconcile.ack')
  })

  it('按充值倍率推算应到账：1 元充 10U → 倍率 0.1', () => {
    expect(expectedFromPaid(100, 0.1)).toBe(1000)
    expect(expectedFromPaid(100, 7.2)).toBe(13.8889)
    expect(expectedFromPaid(100, 0)).toBe(100)
    expect(expectedFromPaid(0, 0.1)).toBeNull()
    expect(expectedFromPaid(null, 0.1)).toBeNull()
  })

  it('本地时间往返', () => {
    const d = new Date(2026, 10, 25, 9, 5)
    const local = toLocalInput(d)
    expect(local).toBe('2026-11-25T09:05')
    expect(new Date(localInputToRFC3339(local)).getTime()).toBe(d.getTime())
    expect(localInputToRFC3339('')).toBe('')
    expect(isoToLocalInput(d.toISOString())).toBe('2026-11-25T09:05')
    expect(isoToLocalInput('')).toBe('')
  })
})
