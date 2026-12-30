import { describe, expect, it } from 'vitest'
import { sortActiveFirst } from '@/utils/accountState'

describe('sortActiveFirst', () => {
  it('正常账号排最前，其余保持原顺序，且不改动入参', () => {
    const input = [
      { id: 1, state: 'error' as const },
      { id: 2, state: 'active' as const },
      { id: 3 },
      { id: 4, state: 'rate_limited' as const },
      { id: 5, state: 'active' as const }
    ]
    expect(sortActiveFirst(input).map((a) => a.id)).toEqual([2, 5, 1, 3, 4])
    expect(input.map((a) => a.id)).toEqual([1, 2, 3, 4, 5])
  })
})
