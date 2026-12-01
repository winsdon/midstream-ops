import { describe, expect, it } from 'vitest'
import { fmtDurationMs } from './format'

describe('fmtDurationMs', () => {
  it('returns empty string for missing or negative values', () => {
    expect(fmtDurationMs(null)).toBe('')
    expect(fmtDurationMs(undefined)).toBe('')
    expect(fmtDurationMs(Number.NaN)).toBe('')
    expect(fmtDurationMs(-5)).toBe('')
  })

  it('formats milliseconds, seconds, and minutes cleanly', () => {
    expect(fmtDurationMs(0)).toBe('0ms')
    expect(fmtDurationMs(420)).toBe('420ms')
    expect(fmtDurationMs(1000)).toBe('1.0s')
    expect(fmtDurationMs(24350)).toBe('24.4s')
    expect(fmtDurationMs(59940)).toBe('59.9s')
    expect(fmtDurationMs(59960)).toBe('1m')
    expect(fmtDurationMs(60000)).toBe('1m')
    expect(fmtDurationMs(75400)).toBe('1m 15s')
    expect(fmtDurationMs(120000)).toBe('2m')
  })
})
