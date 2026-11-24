/**
 * 通知渠道的名字与展示文案（单一来源）。
 *
 * 渠道名与后端 notify.ChannelNames 一一对应；顺序也是 UI 展示顺序（飞书在前：上游默认渠道）。
 */
export const ALL_NOTIFY_CHANNELS = ['feishu', 'dingtalk', 'telegram', 'email'] as const

const LABEL_KEYS: Record<string, string> = {
  feishu: 'settings.channelFeishu',
  dingtalk: 'settings.channelDingtalk',
  email: 'settings.channelEmail'
}

/** 渠道显示名；未知渠道原样返回。t 由调用方注入，避免本模块依赖 i18n 实例。 */
export function channelLabel(ch: string, t: (key: string) => string): string {
  if (ch === 'telegram') return 'Telegram'
  const key = LABEL_KEYS[ch]
  return key ? t(key) : ch
}

/** 不可变地切换某个渠道的选中状态。 */
export function toggleChannelIn(list: readonly string[], ch: string): string[] {
  return list.includes(ch) ? list.filter((c) => c !== ch) : [...list, ch]
}
