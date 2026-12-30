import type { PelicanAccountState } from '@/types/pelican'

/** 状态正常的账号排最前，其余在后；两段内部都保持原顺序。返回新数组。 */
export function sortActiveFirst<T extends { state?: PelicanAccountState }>(accounts: readonly T[]): T[] {
  return [
    ...accounts.filter((a) => a.state === 'active'),
    ...accounts.filter((a) => a.state !== 'active')
  ]
}
