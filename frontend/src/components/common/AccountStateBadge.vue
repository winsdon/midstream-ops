<template>
  <span v-if="state" class="flex shrink-0 flex-col items-end gap-0.5" :title="errorMessage || undefined">
    <Badge :variant="pelicanAccountStateVariant(state)">{{ t(`pelican.accountStates.${state}`) }}</Badge>
    <span v-if="until" class="text-[11px] text-gray-400 dark:text-dark-500">{{ t('pelican.accountStateUntil', { time: fmtDateTime(until) }) }}</span>
  </span>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Badge from '@/components/common/Badge.vue'
import type { PelicanAccountState } from '@/types/pelican'
import { fmtDateTime } from '@/utils/format'
import { pelicanAccountStateVariant } from '@/utils/pelican'

/** 账号的 sub2api 当前状态徽章：模型检测与鹈鹕测试的账号选择列表共用。 */
defineProps<{ state?: PelicanAccountState; until?: string; errorMessage?: string }>()
const { t } = useI18n()
</script>
