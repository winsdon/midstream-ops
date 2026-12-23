<template>
  <div v-if="editing" class="inline-flex items-center justify-end gap-1">
    <input
      v-model="draft"
      type="number"
      step="any"
      :min="SETTLEMENT_MIN"
      :max="SETTLEMENT_MAX"
      class="input !w-20 !px-2 !py-0.5 text-right text-xs"
      :disabled="saving"
      @keydown.enter.prevent="submit"
      @keydown.esc.prevent="editing = false"
    />
    <button type="button" class="btn btn-primary !px-2 !py-0.5 text-xs" :disabled="saving" @click="submit">{{ t('common.save') }}</button>
    <button
      type="button"
      class="text-xs text-gray-400 hover:text-gray-600 dark:hover:text-dark-200"
      :disabled="saving"
      @click="editing = false"
    >{{ t('common.cancel') }}</button>
  </div>
  <button
    v-else
    type="button"
    class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-xs transition-colors"
    :class="rate !== 1
      ? 'border-amber-300 bg-amber-50 font-semibold text-amber-700 hover:bg-amber-100 dark:border-amber-700/60 dark:bg-amber-900/30 dark:text-amber-300'
      : 'border-transparent text-gray-500 hover:border-gray-200 hover:bg-gray-50 hover:text-primary-600 dark:text-dark-400 dark:hover:border-dark-700 dark:hover:bg-dark-800'"
    :title="t('rates.settlementRateHint')"
    @click="start"
  >
    <span>×{{ fmtRate(rate) }}</span>
    <Icon name="edit" size="xs" />
  </button>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { fmtRate } from '@/utils/rateOverview'
import Icon from '@/components/icons/Icon.vue'

// 与后端 validateGroupSettlementRequest 的取值范围一致：(0, 10000]
const SETTLEMENT_MIN = 0.0001
const SETTLEMENT_MAX = 10000

/** 上游分组结算倍率的行内编辑：校验在这里做，保存交给父组件，成功后由父组件调 done 收起。 */
const props = defineProps<{
  rate: number
  saving: boolean
}>()

const emit = defineEmits<{ (e: 'save', value: number, done: () => void): void }>()

const { t } = useI18n()
const app = useAppStore()
const editing = ref(false)
const draft = ref('1')

function start() {
  draft.value = fmtRate(props.rate)
  editing.value = true
}

function submit() {
  const num = Number(draft.value)
  if (!Number.isFinite(num) || num <= 0 || num > SETTLEMENT_MAX) {
    app.showError(t('provider.settlementRateInvalid'))
    return
  }
  // 保存失败时父组件不调 done：留在编辑态让用户改
  emit('save', num, () => {
    editing.value = false
  })
}
</script>
