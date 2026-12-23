<template>
  <div class="space-y-5">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p class="flex max-w-3xl items-start gap-1.5 text-xs text-gray-500 dark:text-dark-400">
        <Icon name="infoCircle" size="sm" class="mt-px shrink-0" />
        <span>{{ t('rates.hint') }}</span>
      </p>
      <div class="flex items-center gap-2">
        <input v-model.trim="search" class="input !w-56 !py-1.5 text-sm" :placeholder="t('rates.searchPlaceholder')" />
        <button class="btn btn-secondary text-sm" :disabled="loading" @click="load()">{{ t('common.refresh') }}</button>
      </div>
    </div>

    <!-- 本站分组倍率：每行可展开各供应商对应的上游分组 -->
    <div class="card overflow-hidden">
      <div class="table-wrapper">
        <table class="table">
          <thead>
            <tr>
              <th class="w-8"></th>
              <SortableTh sort-key="name" :active-key="sortKey" :order="sortOrder" :label="t('rates.group')" @sort="sortBy" />
              <SortableTh
                class="whitespace-nowrap text-right" align="right"
                sort-key="rate" :active-key="sortKey" :order="sortOrder" :label="t('rates.currentRate')" @sort="sortBy"
              />
              <SortableTh
                class="whitespace-nowrap text-right" align="right"
                sort-key="delta" :active-key="sortKey" :order="sortOrder" :label="t('rates.lastChange')" @sort="sortBy"
              />
              <SortableTh class="whitespace-nowrap" sort-key="since" :active-key="sortKey" :order="sortOrder" :label="t('rates.effectiveSince')" @sort="sortBy" />
              <SortableTh
                class="whitespace-nowrap text-right" align="right"
                sort-key="suppliers" :active-key="sortKey" :order="sortOrder" :label="t('rates.suppliers')" @sort="sortBy"
              />
              <SortableTh
                class="whitespace-nowrap text-right" align="right"
                sort-key="cost" :active-key="sortKey" :order="sortOrder" :label="t('rates.costRate')" @sort="sortBy"
              />
              <SortableTh
                class="whitespace-nowrap text-right" align="right"
                sort-key="margin" :active-key="sortKey" :order="sortOrder" :label="t('rates.margin')" @sort="sortBy"
              />
              <th>{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <TableState :loading="loading && !items.length" :empty="!rows.length" :colspan="9" icon="trendingUp" />
            <template v-for="g in rows" :key="g.group_id">
              <tr class="cursor-pointer" :class="{ 'opacity-60': g.status !== 'active' }" @click="toggle(g.group_id)">
                <td class="!pr-0 text-gray-400">
                  <Icon :name="expanded.has(g.group_id) ? 'chevronDown' : 'chevronRight'" size="sm" />
                </td>
                <td>
                  <span class="font-medium text-gray-900 dark:text-white">{{ g.name }}</span>
                  <span class="ml-2 badge badge-gray !text-[10px]">{{ platformLabel(g.platform) }}</span>
                  <span v-if="g.status !== 'active'" class="ml-1 badge badge-warning !text-[10px]">{{ t('rates.inactive') }}</span>
                </td>
                <td class="whitespace-nowrap text-right font-semibold">×{{ fmtRate(g.rate) }}</td>
                <td class="text-right">
                  <RateDelta :rate="g.rate" :prev="g.prev_rate" />
                </td>
                <td class="whitespace-nowrap text-xs text-gray-500">
                  <template v-if="g.rate_since">
                    {{ g.rate_since }}
                    <div class="text-gray-400">{{ t('rates.duration', { d: durationDays(g.rate_since) }) }}</div>
                  </template>
                  <span v-else class="text-gray-300 dark:text-dark-600">—</span>
                </td>
                <td class="whitespace-nowrap text-right">
                  <span v-if="g.suppliers.length">{{ t('rates.supplierCount', { n: g.suppliers.length }) }}</span>
                  <span v-else class="text-gray-400">{{ t('rates.noSuppliers') }}</span>
                </td>
                <td class="whitespace-nowrap text-right text-gray-600 dark:text-dark-300">{{ costText(g) }}</td>
                <td class="whitespace-nowrap text-right">
                  <span :class="marginTone(g)">{{ marginText(g) }}</span>
                </td>
                <td class="whitespace-nowrap" @click.stop>
                  <button class="text-xs text-gray-500 hover:underline dark:text-dark-400" @click="openLocalHistory(g)">
                    {{ t('rates.viewHistory') }}
                  </button>
                </td>
              </tr>

              <!-- 各供应商对应的上游分组 -->
              <tr v-if="expanded.has(g.group_id)" class="!bg-transparent">
                <td colspan="9" class="bg-gray-50 !p-3 dark:bg-dark-800/50">
                  <p v-if="!g.suppliers.length" class="px-2 py-3 text-sm text-gray-400">{{ t('rates.noSuppliersHint') }}</p>
                  <table v-else class="table whitespace-nowrap">
                    <thead>
                      <tr>
                        <th>{{ t('rates.provider') }}</th>
                        <th>{{ t('rates.upstreamGroup') }}</th>
                        <th class="text-right">{{ t('rates.upstreamRate') }}</th>
                        <th class="text-right">{{ t('rates.lastChange') }}</th>
                        <th class="text-right">{{ t('rates.settlementRate') }}</th>
                        <th class="text-right">{{ t('rates.rechargeRate') }}</th>
                        <th class="text-right">{{ t('rates.costRate') }}</th>
                        <th class="text-right">{{ t('rates.profit') }}</th>
                        <th class="text-right">{{ t('rates.margin') }}</th>
                        <th class="text-right">{{ t('rates.accounts') }}</th>
                        <th>{{ t('common.actions') }}</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="s in g.suppliers" :key="s.provider_id + '|' + s.upstream_group">
                        <td class="whitespace-normal text-gray-700 dark:text-dark-200">
                          {{ s.provider_name }}
                          <span v-if="s.self_operated" class="ml-1 badge badge-purple !text-[10px]" :title="t('rates.selfOperatedHint')">{{ t('rates.selfOperated') }}</span>
                        </td>
                        <td class="whitespace-normal">
                          <span v-if="s.upstream_group" class="font-medium text-gray-900 dark:text-white">{{ s.upstream_group }}</span>
                          <span v-else class="text-gray-400" :title="t('rates.unknownGroupHint')">{{ t('rates.unknownGroup') }}</span>
                          <span v-if="s.deleted" class="ml-1 badge badge-gray !text-[10px]">{{ t('rates.gone') }}</span>
                        </td>
                        <td class="text-right font-semibold">
                          <template v-if="s.upstream_rate !== null">
                            ×{{ fmtRate(s.upstream_rate) }}
                            <p
                              v-if="s.group_rate !== null && s.group_rate !== s.upstream_rate"
                              class="text-xs font-normal text-gray-400"
                              :title="t('rates.groupRateHint')"
                            >{{ t('rates.groupRate', { rate: fmtRate(s.group_rate) }) }}</p>
                          </template>
                          <span v-else class="font-normal text-gray-300 dark:text-dark-600">—</span>
                        </td>
                        <td class="text-right">
                          <RateDelta v-if="s.group_rate !== null" :rate="s.group_rate" :prev="s.prev_rate" />
                          <span v-else class="text-gray-300 dark:text-dark-600">—</span>
                        </td>
                        <td class="text-right">
                          <SettlementRateEditor
                            v-if="s.upstream_group"
                            :rate="s.settlement_rate"
                            :saving="savingKeys.has(supplierKey(s))"
                            @save="(v, done) => saveSettlement(s, v, done)"
                          />
                          <span v-else class="text-gray-300 dark:text-dark-600">—</span>
                        </td>
                        <td class="text-right text-gray-500">{{ fmtRate(s.recharge_rate) }}</td>
                        <td class="text-right">
                          <span v-if="s.cost_rate !== null">×{{ fmtRate(s.cost_rate) }}</span>
                          <span v-else class="text-gray-300 dark:text-dark-600">—</span>
                        </td>
                        <td class="text-right">
                          <span v-if="s.profit !== null" :class="profitClass(s.profit)">{{ profitText(s.profit) }}</span>
                          <span v-else class="text-gray-300 dark:text-dark-600">—</span>
                        </td>
                        <td>
                          <MarginCell :pct="s.margin === null ? null : s.margin * 100" />
                        </td>
                        <td class="text-right text-gray-500">{{ s.account_count }}</td>
                        <td>
                          <button
                            v-if="s.history_entity_id"
                            class="text-xs text-gray-500 hover:underline dark:text-dark-400"
                            @click="openUpstreamHistory(s)"
                          >{{ t('rates.viewHistory') }}</button>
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

    <!-- 倍率调整历史：只列真正调整过的记录 -->
    <BaseDialog :show="showHistory" :title="historyTitle" width="wide" @close="showHistory = false">
      <LoadingState v-if="historyLoading" />
      <EmptyState v-else-if="!historyItems.length" icon="clock" :title="t('rates.noHistory')" :description="t('rates.noHistoryDesc')" />
      <div v-else class="table-wrapper max-h-96 overflow-y-auto">
        <p v-if="historyTotal > historyItems.length" class="px-3 py-2 text-xs text-amber-600 dark:text-amber-400">
          {{ t('rates.historyTruncated', { total: historyTotal, n: historyItems.length }) }}
        </p>
        <table class="table">
          <thead>
            <tr>
              <th>{{ t('rates.changedAt') }}</th>
              <th class="text-right">{{ t('rate.oldRate') }}</th>
              <th class="text-right">{{ t('rate.newRate') }}</th>
              <th class="text-right">{{ t('rates.delta') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="h in historyItems" :key="h.id">
              <td class="text-xs">{{ h.first_seen_at }}</td>
              <td class="text-right text-gray-400">×{{ fmtRate(h.prev_rate ?? 0) }}</td>
              <td class="text-right font-semibold">×{{ fmtRate(h.rate) }}</td>
              <td class="text-right">
                <RateDelta :rate="h.rate" :prev="h.prev_rate" hide-prev />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { providerApi, rateApi } from '@/api'
import { errorMessage } from '@/api/client'
import { useAppStore } from '@/stores/app'
import { usePrivacyMoney } from '@/composables/usePrivacyMoney'
import { useTableSort } from '@/composables/useTableSort'
import { platformLabel } from '@/utils/plazaModel'
import { MARGIN_TONE, marginBand } from '@/utils/profitMargin'
import { costRange, deltaPct, durationDays, fmtRange, fmtRate, marginRange, matchesGroup } from '@/utils/rateOverview'
import type { LocalGroupRate, RateSnapshotItem, SupplierGroupRate } from '@/types'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import TableState from '@/components/common/TableState.vue'
import SortableTh from '@/components/common/SortableTh.vue'
import LoadingState from '@/components/common/LoadingState.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import MarginCell from '@/components/stats/MarginCell.vue'
import RateDelta from '@/components/rates/RateDelta.vue'
import SettlementRateEditor from '@/components/rates/SettlementRateEditor.vue'

const { t } = useI18n()
const app = useAppStore()
const { privacyMode, displayMargin } = usePrivacyMoney()

const search = ref('')
const loading = ref(false)
const items = ref<LocalGroupRate[]>([])
const expanded = ref<Set<number>>(new Set())

const filtered = computed(() => items.value.filter((g) => matchesGroup(g, search.value)))

/**
 * 默认顺序跟随后端（与 sub2api 后台的分组排序一致），点表头才切到本地排序。
 * 成本 / 利润率按区间下界排：最便宜的进价、最差的利润率最值得先看。
 * 隐私模式下利润率不参与排序：数字打了码，排出来的先后顺序却还是盈亏排名。
 */
const { sortKey, sortOrder, sorted: rows, toggle: sortBy } = useTableSort<LocalGroupRate>(filtered, {
  name: (g) => g.name,
  rate: (g) => g.rate,
  delta: (g) => deltaPct(g.rate, g.prev_rate),
  since: (g) => g.rate_since,
  suppliers: (g) => g.suppliers.length,
  cost: (g) => costRange(g)?.min ?? null,
  margin: (g) => (privacyMode.value ? null : marginRange(g)?.min ?? null)
})

function toggle(id: number) {
  const next = new Set(expanded.value)
  if (!next.delete(id)) next.add(id)
  expanded.value = next
}

function costText(g: LocalGroupRate): string {
  return fmtRange(costRange(g), (v) => '×' + fmtRate(v))
}

// 利润率与利润是财务数据：隐私模式下打码且不着色
function marginText(g: LocalGroupRate): string {
  const range = marginRange(g)
  if (!range) return '-'
  return privacyMode.value ? displayMargin(range.min) : fmtRange(range, (v) => displayMargin(v))
}

// 区间按最差的一端着色：只要有一家亏损就该标红
function marginTone(g: LocalGroupRate): string {
  if (privacyMode.value) return ''
  return MARGIN_TONE[marginBand(marginRange(g)?.min)]
}

function profitText(v: number): string {
  if (privacyMode.value) return '****'
  return (v > 0 ? '+' : '') + fmtRate(v)
}

function profitClass(v: number): string {
  if (privacyMode.value) return ''
  if (v < 0) return 'font-semibold text-red-600 dark:text-red-400'
  return v > 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-gray-500'
}

// 只认最后一次发出的请求：连续保存两个结算倍率时，先发后到的响应不能把新数据盖回旧的
let loadSeq = 0

async function load(silent = false) {
  const seq = ++loadSeq
  if (!silent) loading.value = true
  try {
    const res = await rateApi.groups()
    if (seq === loadSeq) items.value = res.items
  } catch (e) {
    if (seq === loadSeq) app.showError(errorMessage(e))
  } finally {
    // 静默重载不碰 loading：它可能与一次手动刷新并行，提前收起转圈会让人以为刷新已完成
    if (!silent) loading.value = false
  }
}

// 结算倍率（跑付结算覆盖）：保存后成本与利润由后端重算，静默重载即可。
// 用集合记保存中的行：两行先后保存时，先完成的不能把后一行的「保存中」提前解除
const savingKeys = ref<Set<string>>(new Set())

function setSaving(key: string, on: boolean) {
  const next = new Set(savingKeys.value)
  if (on) next.add(key)
  else next.delete(key)
  savingKeys.value = next
}

function supplierKey(s: SupplierGroupRate): string {
  return s.provider_id + '|' + s.upstream_group
}

async function saveSettlement(s: SupplierGroupRate, value: number, done: () => void) {
  const key = supplierKey(s)
  setSaving(key, true)
  try {
    const res = await providerApi.saveGroupSettlement(s.provider_id, s.upstream_group, value)
    app.showSuccess(t('provider.settlementRateSaved', { group: s.upstream_group, rate: fmtRate(res.settlement_rate) }))
    done()
    await load(true)
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    setSaving(key, false)
  }
}

// 调整历史弹窗
const showHistory = ref(false)
const historyLoading = ref(false)
const historyItems = ref<RateSnapshotItem[]>([])
const historyTotal = ref(0)
const historyTitle = ref('')
const HISTORY_PAGE_SIZE = 100
// 连续点开两个分组的历史时只认后一次：否则标题是 B、内容却是晚到的 A
let historySeq = 0

async function openHistory(title: string, params: { scope: string; provider_id?: number; entity_id: string }) {
  const seq = ++historySeq
  historyTitle.value = title + ' · ' + t('rates.historyTitle')
  showHistory.value = true
  historyLoading.value = true
  historyItems.value = []
  historyTotal.value = 0
  try {
    const res = await rateApi.history({ ...params, entity_type: 'group', changes_only: true, page: 1, page_size: HISTORY_PAGE_SIZE })
    if (seq !== historySeq) return
    historyItems.value = res.items
    historyTotal.value = res.total
  } catch (e) {
    if (seq === historySeq) app.showError(errorMessage(e))
  } finally {
    if (seq === historySeq) historyLoading.value = false
  }
}

function openLocalHistory(g: LocalGroupRate) {
  openHistory(g.name, { scope: 'local', entity_id: String(g.group_id) })
}

function openUpstreamHistory(s: SupplierGroupRate) {
  // 实体 id 由后端从快照带出：它是上游的原始分组名，可能与展示用的（去过首尾空白的）分组名不完全相同
  openHistory(`${s.provider_name} / ${s.upstream_group}`, { scope: 'upstream', provider_id: s.provider_id, entity_id: s.history_entity_id })
}

onMounted(() => load())
</script>
