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
        ⓘ {{ t('reconcile.hint', { hours: summary?.interval_hours ?? 3, tol: displayMoney(summary?.tolerance ?? 0), tolCny: displayMoney((summary?.tolerance ?? 0) * rate) }) }}
      </p>
      <p v-if="summary && !summary.enabled" class="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-400">
        ⚠ {{ t('reconcile.disabled') }}
      </p>

      <div class="flex justify-end">
        <button type="button" class="btn btn-primary text-sm" @click="openForm(null)">
          <Icon name="plus" size="sm" class="mr-1" />{{ t('reconcile.addRecharge') }}
        </button>
      </div>

      <!-- 登记 / 修改充值 -->
      <form v-if="showForm" class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-700" @submit.prevent="submit">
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
        <p v-if="editingId" class="text-xs text-amber-600 dark:text-amber-400">{{ t('reconcile.editResetHint') }}</p>
        <p v-if="formError" class="rounded-lg bg-red-50 px-3 py-2 text-sm text-red-600 dark:bg-red-900/30 dark:text-red-400">{{ formError }}</p>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary text-sm" @click="showForm = false">{{ t('common.cancel') }}</button>
          <button type="submit" class="btn btn-primary text-sm" :disabled="saving">{{ saving ? t('common.loading') : t('common.save') }}</button>
        </div>
      </form>

      <!-- 充值记录（每行可展开对账明细） -->
      <div class="table-wrapper">
        <table class="table">
          <thead>
            <tr>
              <th>{{ t('reconcile.occurredAt') }}</th>
              <th class="text-right">{{ t('reconcile.paidCny') }}</th>
              <th class="text-right">{{ t('reconcile.expected') }}</th>
              <th class="text-right">{{ t('reconcile.balanceBefore') }}</th>
              <th class="text-right">{{ t('reconcile.credited') }}</th>
              <th class="text-right">{{ t('reconcile.anchorBalance') }}</th>
              <th>{{ t('reconcile.status') }}</th>
              <th>{{ t('reconcile.checks') }}</th>
              <th>{{ t('reconcile.note') }}</th>
              <th>{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <TableState :loading="loading" :empty="!recharges.length" :colspan="10" icon="creditCard" />
            <template v-for="(r, idx) in recharges" :key="r.id">
              <tr>
                <td class="whitespace-nowrap text-xs">{{ r.occurred_at }}</td>
                <td class="text-right">¥{{ displayMoney(r.paid_cny) }}</td>
                <td class="text-right">
                  {{ displayMoney(r.credited_expected) }}
                  <p class="text-xs" :class="r.rate_mismatch ? 'text-amber-600 dark:text-amber-400' : 'text-gray-400'" :title="r.rate_mismatch ? t('reconcile.rateMismatch', { rate }) : ''">
                    {{ t('reconcile.actualRate') }} {{ r.actual_rate.toFixed(4) }}<span v-if="r.rate_mismatch"> ⚠</span>
                  </p>
                </td>
                <td class="text-right">{{ r.balance_before == null ? '-' : displayMoney(r.balance_before) }}</td>
                <td class="text-right">
                  <span :class="r.status === 'short' ? 'font-semibold text-red-600 dark:text-red-400' : ''">
                    {{ r.credited_actual == null ? '-' : displayMoney(r.credited_actual) }}
                  </span>
                  <p v-if="r.arrived_at" class="text-xs text-gray-400">{{ r.arrived_at.slice(5, 16) }}</p>
                </td>
                <td class="text-right">{{ r.anchor_balance == null ? '-' : displayMoney(r.anchor_balance) }}</td>
                <td class="whitespace-nowrap">
                  <Badge :variant="rechargeStatusVariant(r.status)">{{ t(`reconcile.statuses.${r.status}`) }}</Badge>
                  <p v-if="r.status === 'short' || r.status === 'missing'" class="mt-1 text-xs font-semibold text-red-600 dark:text-red-400">
                    {{ t('reconcile.shortBy', { amount: displayMoney(r.shortfall) }) }}
                  </p>
                </td>
                <td class="whitespace-nowrap text-xs">
                  <button
                    v-if="r.check_count > 0"
                    type="button"
                    class="flex items-center gap-1 rounded px-1.5 py-0.5 text-primary-600 hover:bg-primary-50 dark:text-primary-400 dark:hover:bg-primary-900/20"
                    @click="toggleChecks(r)"
                  >
                    <Icon :name="expandedId === r.id ? 'chevronUp' : 'chevronDown'" size="xs" />
                    {{ t('reconcile.checkCount', { n: r.check_count }) }}
                  </button>
                  <span
                    v-else-if="isMergedIntoLater(r, idx)"
                    class="text-gray-400"
                    :title="t('reconcile.mergedChecksHint')"
                  >{{ t('reconcile.mergedChecks') }}</span>
                  <span v-else class="text-gray-400">{{ r.arrived_at ? t('reconcile.noChecksYet') : '-' }}</span>
                  <span v-if="r.open_deductions > 0" class="mt-1 block font-semibold text-red-600 dark:text-red-400">
                    {{ t('reconcile.openDeductions', { n: r.open_deductions, amount: displayMoney(r.deduction_total) }) }}
                  </span>
                  <span v-if="r.open_unrecorded > 0" class="mt-1 block text-amber-600 dark:text-amber-400">
                    {{ t('reconcile.openUnrecorded', { n: r.open_unrecorded }) }}
                  </span>
                </td>
                <td class="max-w-[180px] truncate text-sm" :title="r.note">{{ r.note || '-' }}</td>
                <td class="whitespace-nowrap">
                  <button class="rounded-lg px-2 py-1 text-xs text-gray-500 hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700" @click="openForm(r)">{{ t('common.edit') }}</button>
                  <button class="rounded-lg px-2 py-1 text-xs text-gray-500 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20" @click="pendingDelete = r">{{ t('common.delete') }}</button>
                </td>
              </tr>
              <!-- 对账明细 -->
              <tr v-if="expandedId === r.id">
                <td colspan="10" class="bg-gray-50 !p-3 dark:bg-dark-800/50">
                  <table class="table">
                    <thead>
                      <tr>
                        <th>{{ t('reconcile.checkpointAt') }}</th>
                        <th class="text-right">{{ t('reconcile.theoretical') }}</th>
                        <th class="text-right">{{ t('reconcile.actual') }}</th>
                        <th class="text-right">{{ t('reconcile.periodSpend') }}</th>
                        <th class="text-right">{{ t('reconcile.diff') }}</th>
                        <th class="text-right">{{ t('reconcile.periodChange') }}</th>
                        <th>{{ t('reconcile.status') }}</th>
                        <th>{{ t('common.actions') }}</th>
                      </tr>
                    </thead>
                    <tbody>
                      <TableState :loading="checksLoading" :empty="!checks.length" :colspan="8" icon="shield" />
                      <tr v-for="c in checks" :key="c.id">
                        <td class="whitespace-nowrap text-xs" :title="t('reconcile.snapshotAt', { at: c.snapshot_at })">{{ c.checkpoint_at.slice(0, 16) }}</td>
                        <td class="text-right">{{ displayMoney(c.theoretical) }}</td>
                        <td class="text-right">{{ displayMoney(c.actual) }}</td>
                        <td class="text-right">{{ displayMoney(c.period_spend) }}</td>
                        <td class="text-right">{{ displayMoney(c.diff) }}</td>
                        <td class="text-right">
                          <span :class="changeClass(c)">{{ c.period_change > 0 ? '+' : '' }}{{ displayMoney(c.period_change) }}</span>
                          <p v-if="c.status === 'deduction'" class="text-xs text-gray-400">≈¥{{ displayMoney(-c.period_change * rate) }}</p>
                        </td>
                        <td class="whitespace-nowrap text-xs">
                          <Badge :variant="checkStatusVariant(c.status)">{{ t(`reconcile.checkStatuses.${c.status}`) }}</Badge>
                          <span v-if="isAckable(c.status) && c.acked" class="ml-1 text-gray-400">{{ t(ackText(c.status).done) }}</span>
                          <p v-if="c.note" class="mt-1 max-w-[180px] truncate text-gray-500" :title="c.note">{{ c.note }}</p>
                        </td>
                        <td>
                          <button
                            v-if="isAckable(c.status) && !c.acked"
                            class="whitespace-nowrap rounded-lg px-2 py-1 text-xs text-gray-500 hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700"
                            @click="openAck(c)"
                          >{{ t(ackText(c.status).action) }}</button>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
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
      :title="t(ackDialog.title)"
      :message="t(ackDialog.message, { amount: displayMoney(ackTarget?.period_change ?? 0) })"
      @confirm="doAck"
      @cancel="ackTarget = null"
    >
      <input v-model.trim="ackNote" class="input" maxlength="500" :placeholder="t(ackDialog.placeholder)" />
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
  ackText,
  checkStatusVariant,
  expectedFromPaid,
  isAckable,
  isoToLocalInput,
  localInputToRFC3339,
  rechargeStatusVariant,
  toLocalInput
} from '@/utils/reconcileModel'
import type { Provider, RechargeCheck, ReconcileSummary, UpstreamRecharge } from '@/types'

const props = defineProps<{
  show: boolean
  provider: Provider | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
  /** 确认异常 / 增删改充值后通知父组件刷新列表角标 */
  (e: 'changed'): void
}>()

const { t } = useI18n()
const app = useAppStore()
const { displayMoney } = usePrivacyMoney()

const summary = ref<ReconcileSummary | null>(null)
const recharges = ref<UpstreamRecharge[]>([])
const loading = ref(false)

const expandedId = ref<number | null>(null)
const checks = ref<RechargeCheck[]>([])
const checksLoading = ref(false)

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
const ackTarget = ref<RechargeCheck | null>(null)
const ackNote = ref('')

const rate = computed(() => summary.value?.recharge_rate || props.provider?.recharge_rate || 1)

const summaryCards = computed(() => {
  const s = summary.value
  const cny = (v: number) => `≈¥${displayMoney(v * rate.value)}`
  return [
    { key: 'openAnomalies', main: String(s?.open_anomalies ?? 0), sub: '', alert: (s?.open_anomalies ?? 0) > 0 },
    { key: 'deduction', main: displayMoney(s?.deduction_total ?? 0), sub: cny(s?.deduction_total ?? 0), alert: (s?.deduction_total ?? 0) > 0 },
    { key: 'shortfall', main: displayMoney(s?.shortfall_total ?? 0), sub: cny(s?.shortfall_total ?? 0), alert: (s?.shortfall_total ?? 0) > 0 },
    {
      key: 'unrecorded',
      main: displayMoney(s?.unrecorded_credit ?? 0),
      sub: [cny(s?.unrecorded_credit ?? 0), (s?.open_unrecorded ?? 0) > 0 ? t('reconcile.openUnrecorded', { n: s?.open_unrecorded }) : '']
        .filter(Boolean)
        .join(' · '),
      alert: false
    }
  ]
})

// 确认弹窗文案随记录类型切换：不明扣减 = 确认扣减，未登记入账 = 确认入账
const ackDialog = computed(() => ackText(ackTarget.value?.status ?? 'deduction'))

// recharges 按充值时间倒序（最新在上）；若更晚的充值与当前行共享同一到账时刻，
// 说明它们落在同一个同步断档内合并到账，后续定期对账由同批最后一笔接替。
function isMergedIntoLater(r: UpstreamRecharge, idx: number): boolean {
  if (!r.arrived_at) return false
  for (let i = 0; i < idx; i++) {
    if (recharges.value[i].arrived_at === r.arrived_at) return true
  }
  return false
}

// .table td 的全局文字色会盖过 td 上的颜色类，着色放在 span 上
function changeClass(c: RechargeCheck): string {
  if (c.status === 'deduction') return 'font-semibold text-red-600 dark:text-red-400'
  if (c.status === 'unrecorded_credit') return 'text-amber-600 dark:text-amber-400'
  return 'text-gray-500'
}

async function load() {
  const p = props.provider
  if (!p) return
  loading.value = true
  try {
    const res = await reconcileApi.get(p.id)
    summary.value = res.summary
    recharges.value = res.recharges || []
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    loading.value = false
  }
}

async function loadChecks(rechargeId: number) {
  const p = props.provider
  if (!p) return
  checksLoading.value = true
  try {
    checks.value = (await reconcileApi.checks(p.id, rechargeId)).items || []
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    checksLoading.value = false
  }
}

function toggleChecks(r: UpstreamRecharge) {
  if (expandedId.value === r.id) {
    expandedId.value = null
    return
  }
  expandedId.value = r.id
  checks.value = []
  loadChecks(r.id)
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
    expandedId.value = null
    await load()
    emit('changed')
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
    if (expandedId.value === target.id) expandedId.value = null
    await load()
    emit('changed')
  } catch (e) {
    app.showError(errorMessage(e))
  }
}

function openAck(c: RechargeCheck) {
  ackNote.value = ''
  ackTarget.value = c
}

async function doAck() {
  const target = ackTarget.value
  ackTarget.value = null
  if (!target || !props.provider) return
  try {
    await reconcileApi.ackCheck(props.provider.id, target.id, ackNote.value)
    await load()
    if (expandedId.value) await loadChecks(expandedId.value)
    emit('changed')
  } catch (e) {
    app.showError(errorMessage(e))
  }
}

// 换站点或重新打开都要重新拉
watch(
  () => [props.show, props.provider?.id],
  ([show]) => {
    if (!show) return
    showForm.value = false
    expandedId.value = null
    summary.value = null
    recharges.value = []
    load()
  }
)
</script>
