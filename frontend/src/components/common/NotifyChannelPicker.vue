<template>
  <div>
    <p v-if="!options.length" class="py-1 text-sm italic text-gray-400">
      {{ t('settings.noChannelsConfigured') }}
    </p>
    <div v-else class="flex flex-wrap gap-2">
      <button
        v-for="ch in options" :key="ch"
        type="button"
        class="inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors"
        :class="[
          modelValue.includes(ch)
            ? 'border-primary-500 bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
            : 'border-gray-200 bg-gray-50 text-gray-500 hover:bg-gray-100 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-400',
          isDisabled(ch) ? 'opacity-60' : ''
        ]"
        :title="isDisabled(ch) ? t('settings.channelNotEnabled') : ''"
        @click="emit('update:modelValue', toggleChannelIn(modelValue, ch))"
      >
        <Icon :name="ch === 'email' ? 'mail' : 'chat'" size="sm" />
        {{ channelLabel(ch, t) }}
        <Icon v-if="isDisabled(ch)" name="exclamationTriangle" size="xs" class="text-amber-500" />
      </button>
    </div>
    <p v-if="required && options.length && !modelValue.length" class="mt-1 text-xs text-red-500">
      {{ t('settings.mustSelectChannel') }}
    </p>
    <p v-else-if="followGlobal && !modelValue.length" class="mt-1 text-xs text-gray-400">
      {{ t('settings.channelFollowGlobal') }}
    </p>
  </div>
</template>

<script setup lang="ts">
/**
 * 通知渠道多选（胶囊按钮）。
 *
 * 两种用法：
 *  - 全局告警设置：options = 已启用渠道，required 时空选给出红字提示；
 *  - 对象级（上游 / 授信客户）：options = 全部渠道，enabled 标出哪些已启用，
 *    followGlobal 时空选提示「跟随全局」。未启用的渠道仍可选（先选好再去配置），但会加警示。
 */
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { channelLabel, toggleChannelIn } from '@/utils/notifyChannels'

const props = withDefaults(defineProps<{
  modelValue: string[]
  options: readonly string[]
  /** 已启用的渠道；不传表示 options 全部可用 */
  enabled?: readonly string[] | null
  required?: boolean
  followGlobal?: boolean
}>(), { enabled: null, required: false, followGlobal: false })

const emit = defineEmits<{ 'update:modelValue': [value: string[]] }>()
const { t } = useI18n()

function isDisabled(ch: string): boolean {
  return props.enabled !== null && !props.enabled.includes(ch)
}
</script>
