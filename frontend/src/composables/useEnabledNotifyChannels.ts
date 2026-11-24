import { ref, type Ref } from 'vue'
import { settingsApi } from '@/api'

/**
 * 已启用的通知渠道（供对象级渠道选择标出「未启用」）。
 *
 * 模块级缓存：上游页与授信页的弹窗反复打开时只取一次；取失败返回 null，
 * 组件按「全部可用」展示，不阻塞表单。
 */
const cache = ref<string[] | null>(null)
let inflight: Promise<void> | null = null

export function useEnabledNotifyChannels(): { enabled: Ref<string[] | null>; refresh: () => Promise<void> } {
  async function refresh(): Promise<void> {
    if (inflight) return inflight
    inflight = settingsApi
      .getStrategy()
      .then((r) => {
        cache.value = r.available_channels || []
      })
      .catch(() => {
        cache.value = null
      })
      .finally(() => {
        inflight = null
      })
    return inflight
  }
  if (cache.value === null) void refresh()
  return { enabled: cache, refresh }
}
