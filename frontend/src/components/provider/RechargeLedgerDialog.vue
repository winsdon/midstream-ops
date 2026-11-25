<template>
  <BaseDialog
    :show="show"
    :title="provider ? `${provider.name} · ${t('reconcile.title')}` : t('reconcile.title')"
    width="full"
    @close="emit('close')"
  >
    <div class="space-y-4">
      <!-- 汇总：上游单位主显，¥ 副显（按站点充值倍率折算） -->
      <div class="grid grid-cols-2 gap-3 md:grid-cols-4">
        <div v-for="c in summaryCards" :key="c.key" class="rounded-lg border px-3 py-2" :class="c.alert ? 'border-red-200 bg-red-50 dark:border-red-900/40 dark:bg-red-900/20' : 'border-gray-200 dark:border-dark-700'">
          <p class="text-xs text-gray-500">{{ t(`reconcile.summary.${c.key}`) }}</p>
          <p class="text-lg font-bold" :class="c.alert ? 'text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-white'">{{ c.main }}</p>
          <p v-if="c.sub" class="text-xs text-gray-400">{{ c.sub }}</p>
        </div>
      </div>

      <p class="rounded-lg bg-blue-50 px-3 py-2 text-xs text-blue-700 dark:bg-blue-900/20 dark:text-blue-400">
        ⓘ {{ t('reconcile.hint', { tol: displayMoney(summary?.tolerance ?? 0), tolCny: displayMoney((summary?.tolerance ?? 0) * rate) }) }}
      </p>

      <!-- Tab + 操作 -->
      <div class="flex flex-wrap items-center gap-2">
        <button
          v-for="tb in TABS" :key="tb"
          type="button"
          class="rounded-lg px-3 py-1.5 text-sm font-medium transition-colors"
          :class="tab === tb ? 'bg-primary-600 text-white' : 'text-gray-600 hover:bg-gray-100 dark:text-dark-300 dark:hover:bg-dark-700'"
          @click="tab = tb"
        >
          {{ t(`reconcile.tabs.${tb}`) }}
          <span v-if="tb === 'events' && (summary?.open_anomalies ?? 0) > 0" class="ml-1 rounded-full bg-red-500 px-1.5 text-xs text-white">{{ summary?.open_anomalies }}</span>
        </button>
        <div class="ml-auto flex items-center gap-2">
          <button type="button" class="btn btn-secondary text-sm" :disabled="rescanning" :title="t('reconcile.rescanHint')" @click="rescan">
            <Icon name="sync" size="sm" class="mr-1" />{{ rescanning ? t('common.loading') : t('reconcile.rescan') }}
          </button>
          <button v-if="tab === 'recharges'" type="button" class="btn btn-primary text-sm" @click="openForm(null)">
            <Icon name="plus" size="sm" class="mr-1" />{{ t('reconcile.addRecharge') }}
          </button>
        </div>
      </div>

      <!-- 登记 / 修改充值 -->
      <form v-if="tab === 'recharges' && showForm" class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-700" @submit.prevent="submit">
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div>
            <label class="input-label">{{ t('reconcile.paidCny') }}</label>
            <input v-model.number="form.paid_cny" type="number" step="0.01" min="0.01" class="input" required @input="onPaidInput" />
          </div>
          <div>
            <label class="input-label">{{ t('reconcile.creditedExpected') }}</label>
            <input v-model.number="form.credited_expected" type="number" step="0.0001" min="0.0001" class="input" required @input="expectedTouched = true" />
            <p class="mt-1 text-xs text-gray-400">{{ t('reconcile.expectedHint', { rate }) }}</p>
          </div>
          <div>
            <label class="input-label">{{ t('reconcile.occurredAt') }}</label>
            <input v-model="form.occurred_local" type="datetime-local" class="input" required />
            <p class="mt-1 text-xs text-gray-400">{{ t('reconcile.occurredHint') }}</p>
          </div>
        </div>
        <div>
          <label class="input-label">{{ t('reconcile.note') }}</label>
          <input v-model.trim="form.note" class="input" maxlength="500" :placeholder="t('reconcile.notePlaceholder')" />
        </div>
        <p v-if="formError" class="rounded-lg bg-red-50 px-3 py-2 text-sm text-red-600 dark:bg-red-900/30 dark:text-red-400">{{ formError }}</p>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary text-sm" @click="showForm = false">{{ t('common.cancel') }}</button>
          <button type="submit" class="btn btn-primary text-sm" :disabled="saving">{{ saving ? t('common.loading') : t('common.save') }}</button>
        </div>
      </form>

      <!-- 充值记录 -->
      <div v-if="tab === 'recharges'" class="table-wrapper">
        <table class="table">
          <thead>
            <tr>
              <th>{{ t('reconcile.occurredAt') }}</th>
              <th class="text-right">{{ t('reconcile.paidCny') }}</th>
              <th class="text-right">{{ t('reconcile.expected') }}</th>
              <th class="text-right">{{ t('reconcile.credited') }}</th>
              <th class="text-right">{{ t('reconcile.shortfall') }}</th>
              <th>{{ t('reconcile.status') }}</th>
              <th class="text-right">{{ t('reconcile.actualRate') }}</th>
              <th>{{ t('reconcile.note') }}</th>
              <th>{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <TableState :loading="loading" :empty="!recharges.length" :colspan="9" icon="creditCard" />
            <tr v-for="r in recharges" :key="r.id">
              <td class="whitespace-nowrap text-xs">{{ r.occurred_at }}</td>
              <td class="text-right">¥{{ displayMoney(r.paid_cny) }}</td>
              <td class="text-right">{{ displayMoney(r.credited_expected) }}</td>
              <td class="text-right">{{ r.status === 'unknown' ? '-' : displayMoney(r.credited) }}</td>
              <!-- .table td 的全局文字色会盖过 td 上的颜色类，着色放在 span 上 -->
              <td class="text-right">
                <span :class="r.status === 'short' || r.status === 'missing' ? 'font-semibold text-red-600 dark:text-red-400' : 'text-gray-400'">
                  {{ r.status === 'unknown' || r.shortfall <= 0 ? '-' : displayMoney(r.shortfall) }}
                </span>
              </td>
              <td>
                <Badge :variant="rechargeStatusVariant(r.status)">{{ t(`reconcile.statuses.${r.status}`) }}</Badge>
              </td>
              <td class="text-right text-xs" :class="r.rate_mismatch ? 'text-amber-600 dark:text-amber-400' : 'text-gray-500'" :title="r.rate_mismatch ? t('reconcile.rateMismatch', { rate }) : ''">
                {{ r.actual_rate.toFixed(4) }}<span v-if="r.rate_mismatch"> ⚠</span>
              </td>
              <td class="max-w-[200px] truncate text-sm" :title="r.note">{{ r.note || '-' }}</td>
              <td class="whitespace-nowrap">
                <button class="rounded-lg px-2 py-1 text-xs text-gray-500 hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700" @click="openForm(r)">{{ t('common.edit') }}</button>
                <button class="rounded-lg px-2 py-1 text-xs text-gray-500 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20" @click="pendingDelete = r">{{ t('common.delete') }}</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- 余额异动 -->
      <div v-else class="space-y-2">
        <label class="flex items-center gap-2 text-sm text-gray-600 dark:text-dark-300">
          <input v-model="anomaliesOnly" type="checkbox" class="rounded" />
          {{ t('reconcile.anomaliesOnly') }}
        </label>
        <div class="table-wrapper">
          <table class="table">
            <thead>
              <tr>
                <th>{{ t('reconcile.window') }}</th>
                <th>{{ t('reconcile.kind') }}</th>
                <th class="text-right">{{ t('reconcile.amount') }}</th>
                <th class="text-right">{{ t('reconcile.balanceChange') }}</th>
                <th class="text-right">{{ t('reconcile.consumedChange') }}</th>
                <th>{{ t('reconcile.status') }}</th>
                <th>{{ t('common.actions') }}</th>
              </tr>
            </thead>
            <tbody>
              <TableState :loading="loading" :empty="!visibleEvents.length" :colspan="7" icon="shield" />
              <tr v-for="e in visibleEvents" :key="e.id">
                <td class="whitespace-nowrap text-xs">{{ e.from_at }}<br />~ {{ e.to_at }}</td>
                <td><Badge :variant="eventKindVariant(e.kind)">{{ t(`reconcile.kinds.${e.kind}`) }}</Badge></td>
                <td class="text-right">
                  <span class="font-semibold" :class="e.kind === 'credit' ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'">
                    {{ e.kind === 'credit' ? '+' : '-' }}{{ displayMoney(e.amount) }}
                  </span>
                  <p class="text-xs text-gray-400">≈¥{{ displayMoney(e.amount * rate) }}</p>
                </td>
                <td class="whitespace-nowrap text-right text-xs">{{ displayMoney(e.balance_before) }} → {{ displayMoney(e.balance_after) }}</td>
                <td class="whitespace-nowrap text-right text-xs">{{ displayMoney(e.consumed_before) }} → {{ displayMoney(e.consumed_after) }}</td>
                <td class="text-xs">
                  <template v-if="e.kind === 'credit'">
                    <span v-if="e.unclaimed > 0" class="text-amber-600 dark:text-amber-400">{{ t('reconcile.unclaimed', { amount: displayMoney(e.unclaimed) }) }}</span>
                    <span v-else class="text-gray-400">{{ t('reconcile.claimed') }}</span>
                  </template>
                  <template v-else>
                    <Badge :variant="e.status === 'open' ? 'danger' : 'gray'">{{ t(`reconcile.eventStatus.${e.status}`) }}</Badge>
                    <p v-if="e.note" class="mt-1 max-w-[180px] truncate text-gray-500" :title="e.note">{{ e.note }}</p>
                  </template>
                </td>
                <td>
                  <button
                    v-if="e.kind !== 'credit' && e.status === 'open'"
                    class="rounded-lg px-2 py-1 text-xs text-gray-500 hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700"
                    @click="openAck(e)"
                  >{{ t('reconcile.ack') }}</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <ConfirmDialog
      :show="!!pendingDelete"
      :title="t('reconcile.deleteTitle')"
      :message="t('reconcile.deleteConfirm', { amount: displayMoney(pendingDelete?.paid_cny) })"
      danger
      @confirm="doDelete"
      @cancel="pendingDelete = null"
    />
    <ConfirmDialog
      :show="!!ackTarget"
      :title="t('reconcile.ackTitle')"
      :message="t('reconcile.ackMessage')"
      @confirm="doAck"
      @cancel="ackTarget = null"
    >
      <input v-model.trim="ackNote" class="input" maxlength="500" :placeholder="t('reconcile.ackPlaceholder')" />
    </ConfirmDialog>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { reconcileApi } from '@/api'
import { errorMessage } from '@/api/client'
import { usePrivacyMoney } from '@/composables/usePrivacyMoney'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import TableState from '@/components/common/TableState.vue'
import Badge from '@/components/common/Badge.vue'
import Icon from '@/components/icons/Icon.vue'
import {
  eventKindVariant,
  expectedFromPaid,
  localInputToRFC3339,
  isoToLocalInput,
  rechargeStatusVariant,
  toLocalInput
} from '@/utils/reconcileModel'
import type { BalanceEvent, Provider, ReconcileSummary, UpstreamRecharge } from '@/types'

const props = defineProps<{
  show: boolean
  provider: Provider | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
  /** 异常确认 / 回扫后通知父组件刷新列表角标 */
  (e: 'changed'): void
}>()

const TABS = ['recharges', 'events'] as const
type Tab = (typeof TABS)[number]

const { t } = useI18n()
const app = useAppStore()
const { displayMoney } = usePrivacyMoney()

const tab = ref<Tab>('recharges')
const summary = ref<ReconcileSummary | null>(null)
const recharges = ref<UpstreamRecharge[]>([])
const events = ref<BalanceEvent[]>([])
const loading = ref(false)
const rescanning = ref(false)
const anomaliesOnly = ref(true)

const showForm = ref(false)
const saving = ref(false)
const formError = ref('')
const editingId = ref<number | null>(null)
const expectedTouched = ref(false)
const form = reactive<{ paid_cny: number | null; credited_expected: number | null; occurred_local: string; note: string }>({
  paid_cny: null,
  credited_expected: null,
  occurred_local: '',
  note: ''
})

const pendingDelete = ref<UpstreamRecharge | null>(null)
const ackTarget = ref<BalanceEvent | null>(null)
const ackNote = ref('')

const rate = computed(() => summary.value?.recharge_rate || props.provider?.recharge_rate || 1)

const visibleEvents = computed(() =>
  anomaliesOnly.value ? events.value.filter((e) => e.kind !== 'credit') : events.value
)

const summaryCards = computed(() => {
  const s = summary.value
  const cny = (v: number) => `≈¥${displayMoney(v * rate.value)}`
  return [
    { key: 'openAnomalies', main: String(s?.open_anomalies ?? 0), sub: '', alert: (s?.open_anomalies ?? 0) > 0 },
    { key: 'deduction', main: displayMoney(s?.deduction_total ?? 0), sub: cny(s?.deduction_total ?? 0), alert: (s?.deduction_total ?? 0) > 0 },
    { key: 'shortfall', main: displayMoney(s?.shortfall_total ?? 0), sub: cny(s?.shortfall_total ?? 0), alert: (s?.shortfall_total ?? 0) > 0 },
    { key: 'unclaimed', main: displayMoney(s?.unclaimed_total ?? 0), sub: cny(s?.unclaimed_total ?? 0), alert: false }
  ]
})

async function load() {
  const p = props.provider
  if (!p) return
  loading.value = true
  try {
    const res = await reconcileApi.get(p.id)
    summary.value = res.summary
    recharges.value = res.recharges || []
    events.value = res.events || []
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    loading.value = false
  }
}

function openForm(r: UpstreamRecharge | null) {
  editingId.value = r?.id ?? null
  form.paid_cny = r?.paid_cny ?? null
  form.credited_expected = r?.credited_expected ?? null
  form.occurred_local = r ? isoToLocalInput(r.occurred_at_iso) : toLocalInput(new Date())
  form.note = r?.note ?? ''
  expectedTouched.value = !!r
  formError.value = ''
  showForm.value = true
}

// 应到账默认按充值倍率推算；用户手动改过就不再覆盖
function onPaidInput() {
  if (!expectedTouched.value) form.credited_expected = expectedFromPaid(form.paid_cny, rate.value)
}

async function submit() {
  const p = props.provider
  if (!p || !form.paid_cny || !form.credited_expected) return
  const occurred = localInputToRFC3339(form.occurred_local)
  if (!occurred) {
    formError.value = t('reconcile.occurredInvalid')
    return
  }
  saving.value = true
  formError.value = ''
  const payload = { paid_cny: form.paid_cny, credited_expected: form.credited_expected, occurred_at: occurred, note: form.note }
  try {
    if (editingId.value) await reconcileApi.updateRecharge(p.id, editingId.value, payload)
    else await reconcileApi.createRecharge(p.id, payload)
    showForm.value = false
    await load()
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function doDelete() {
  const target = pendingDelete.value
  pendingDelete.value = null
  if (!target || !props.provider) return
  try {
    await reconcileApi.removeRecharge(props.provider.id, target.id)
    await load()
  } catch (e) {
    app.showError(errorMessage(e))
  }
}

function openAck(e: BalanceEvent) {
  ackNote.value = ''
  ackTarget.value = e
}

async function doAck() {
  const target = ackTarget.value
  ackTarget.value = null
  if (!target || !props.provider) return
  try {
    await reconcileApi.ackEvent(props.provider.id, target.id, ackNote.value)
    await load()
    emit('changed')
  } catch (e) {
    app.showError(errorMessage(e))
  }
}

async function rescan() {
  const p = props.provider
  if (!p) return
  rescanning.value = true
  try {
    const res = await reconcileApi.rescan(p.id)
    app.showSuccess(t('reconcile.rescanDone', { n: res.added }))
    await load()
    emit('changed')
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    rescanning.value = false
  }
}

// 换站点或重新打开都要重新拉；有未确认异常时直接落在异动页
watch(
  () => [props.show, props.provider?.id],
  ([show]) => {
    if (!show) return
    showForm.value = false
    summary.value = null
    recharges.value = []
    events.value = []
    tab.value = (props.provider?.open_anomalies ?? 0) > 0 ? 'events' : 'recharges'
    load()
  }
)
</script>
