<template>
  <span v-if="pct === null" class="text-gray-300 dark:text-dark-600">—</span>
  <span v-else class="whitespace-nowrap">
    <span v-if="!hidePrev" class="mr-1.5 text-xs text-gray-400">×{{ fmtRate(prev ?? 0) }}</span>
    <!-- 涨价标红、降价标绿：对进价是坏 / 好消息，本站售价沿用同一套颜色保持一致 -->
    <span :class="pct > 0 ? 'text-red-600 dark:text-red-400' : 'text-emerald-600 dark:text-emerald-400'">
      {{ pct > 0 ? '↑' : '↓' }} {{ Math.abs(pct).toFixed(1) }}%
    </span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { deltaPct, fmtRate } from '@/utils/rateOverview'

/** 相对上次倍率的涨跌：上次倍率 + 涨跌幅；没有上次倍率时显示占位。 */
const props = defineProps<{
  rate: number
  prev?: number | null
  /** 只显示涨跌幅（上次倍率已在别的列里时用） */
  hidePrev?: boolean
}>()

const pct = computed(() => deltaPct(props.rate, props.prev))
</script>
