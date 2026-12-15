<template>
  <BaseDialog :show="show" :title="t('provider.viewGroups')" width="wide" @close="emit('close')">
    <p class="mb-3 text-sm text-gray-500 dark:text-dark-400">{{ provider?.name }}</p>
    <p v-if="matchHint" class="mb-3 text-xs" :class="matchHintTone">{{ matchHint }}</p>
    <LoadingState v-if="loading" />
    <EmptyState v-else-if="!displayGroups.length" icon="sort" :title="t('provider.noGroups')" />
    <div v-else class="max-h-[60vh] space-y-5 overflow-y-auto">
      <div v-for="sec in groupedGroups" :key="sec.platform" class="space-y-2">
        <h4
          v-if="showPlatformSections"
          class="flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-gray-400 dark:text-dark-400"
        >
          <span class="h-1.5 w-1.5 rounded-full bg-primary-500"></span>
          {{ sec.label }}
          <span class="font-normal normal-case tracking-normal">({{ sec.groups.length }})</span>
        </h4>
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div
            v-for="g in sec.groups" :key="g.entity_name"
            class="rounded-xl border p-3 text-left dark:border-dark-700"
            :class="cardClass(g)"
          >
            <div class="flex items-start gap-2">
              <input
                type="checkbox"
                class="checkbox mt-1"
                :checked="selected.has(g.entity_name)"
                :disabled="!canSelect(g)"
                @change="toggle(g)"
              />
              <div class="min-w-0 flex-1">
                <p class="truncate text-sm font-medium text-gray-900 dark:text-white" :title="g.entity_name">
                  {{ g.entity_name }}
                </p>
                <div class="mt-1 flex flex-wrap items-center gap-1.5">
                  <span
                    v-if="!g.synthetic"
                    class="inline-block rounded-md bg-primary-50 px-2 py-0.5 text-xs font-semibold text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
                  >
                    ×{{ formatRate(g.rate) }}
                  </span>
                  <button
                    v-if="editingGroup !== g.entity_name"
                    type="button"
                    class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-xs transition-colors"
                    :class="settlementOf(g.entity_name) !== 1
                      ? 'border-amber-300 bg-amber-50 font-semibold text-amber-700 hover:bg-amber-100 dark:border-amber-700/60 dark:bg-amber-900/30 dark:text-amber-300'
                      : 'border-gray-200 bg-gray-50 text-gray-500 hover:border-primary-300 hover:text-primary-600 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-400'"
                    :title="t('provider.settlementRateHint')"
                    @click="startEditSettlement(g.entity_name)"
                  >
                    <span>{{ t('provider.settlementRateBadge', { rate: formatRate(settlementOf(g.entity_name)) }) }}</span>
                    <Icon name="edit" size="xs" />
                  </button>
                  <button
                    type="button"
                    class="ml-1 text-xs"
                    :class="matched(g).length ? 'text-primary-600 hover:underline dark:text-primary-400' : 'text-gray-400'"
                    @click="toggleExpand(g.entity_name)"
                  >
                    {{ matched(g).length
                      ? t('provider.groupAccounts', { n: matched(g).length })
                      : t('provider.groupNoAccounts') }}
                  </button>
                </div>

                <!-- 行内编辑结算倍率 -->
                <div
                  v-if="editingGroup === g.entity_name"
                  class="mt-2 flex flex-wrap items-center gap-1.5 rounded-lg border border-amber-200 bg-amber-50/50 px-2 py-1.5 dark:border-amber-800/50 dark:bg-amber-900/10"
                >
                  <span class="text-xs text-gray-600 dark:text-dark-300">{{ t('provider.settlementRate') }}</span>
                  <input
                    v-model="editingRate"
                    type="number"
                    step="any"
                    min="0.0001"
                    max="10000"
                    class="input !w-20 !px-2 !py-0.5 text-xs"
                    :disabled="savingGroup === g.entity_name"
                    @keydown.enter.prevent="saveSettlement(g.entity_name)"
                    @keydown.esc.prevent="cancelEditSettlement"
                  />
                  <button
                    type="button"
                    class="btn btn-primary !px-2 !py-0.5 text-xs"
                    :disabled="savingGroup === g.entity_name"
                    @click="saveSettlement(g.entity_name)"
                  >{{ t('common.save') }}</button>
                  <button
                    v-if="settlementOf(g.entity_name) !== 1"
                    type="button"
                    class="btn btn-secondary !px-2 !py-0.5 text-xs"
                    :disabled="savingGroup === g.entity_name"
                    @click="resetSettlement(g.entity_name)"
                  >{{ t('provider.resetSettlementRate') }}</button>
                  <button
                    type="button"
                    class="text-xs text-gray-400 hover:text-gray-600 dark:hover:text-dark-200"
                    :disabled="savingGroup === g.entity_name"
                    @click="cancelEditSettlement"
                  >{{ t('common.cancel') }}</button>
                </div>
              </div>
            </div>
            <ul
              v-if="expanded === g.entity_name"
              class="mt-2 space-y-1 border-t border-gray-100 pt-2 dark:border-dark-800"
            >
              <li v-if="!matched(g).length" class="text-xs text-gray-400">{{ t('provider.noMatchedAccounts') }}</li>
              <li
                v-for="a in matched(g)" :key="a.id"
                class="flex items-center justify-between gap-2 text-xs"
              >
                <span class="truncate text-gray-800 dark:text-dark-200">{{ a.name }}</span>
                <span class="shrink-0 text-gray-400">
                  {{ a.status || '-' }}
                  <span v-if="a.rate_multiplier != null"> · ×{{ formatRate(a.rate_multiplier) }}</span>
                  <span v-if="a.groups?.length"> · {{ a.groups.join(', ') }}</span>
                </span>
              </li>
            </ul>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <span class="mr-auto text-xs text-gray-400">{{ t('provider.selectedCount', { n: selected.size }) }}</span>
      <button type="button" class="btn btn-secondary" @click="emit('close')">{{ t('common.close') }}</button>
      <button
        type="button"
        class="btn btn-primary"
        :disabled="!selected.size"
        @click="openProvision"
      >
        {{ t('provider.createSelected') }}
      </button>
    </template>
  </BaseDialog>

  <ProviderProvisionDialog
    :show="showProvision"
    :provider="provider"
    :groups="selectedGroups"
    :accounts="accounts"
    @close="showProvision = false"
    @done="onProvisionDone"
  />
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { providerApi, provisionApi, rateApi } from '@/api'
import { errorMessage } from '@/api/client'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import LoadingState from '@/components/common/LoadingState.vue'
import Icon from '@/components/icons/Icon.vue'
import ProviderProvisionDialog from '@/components/provider/ProviderProvisionDialog.vue'
import { platformLabel } from '@/utils/plazaModel'
import { formatRate, matchAccountsToGroup } from '@/utils/provisionModel'
import type { GroupLinkedAccount, Provider, ProviderAccount, RateSnapshotItem, UpstreamConnection } from '@/types'

interface DisplayGroup extends RateSnapshotItem {
  /** 仅来自 key 映射 / 连接记录 / 结算配置但无公开倍率快照的分组：可查账号与配结算倍率，不可勾选自动建号 */
  synthetic?: boolean
}

const props = defineProps<{
  show: boolean
  provider: Provider | null
}>()

const emit = defineEmits<{
  close: []
  created: []
}>()

const { t } = useI18n()
const app = useAppStore()

const loading = ref(false)
const upstreamGroups = ref<RateSnapshotItem[]>([])
const accounts = ref<ProviderAccount[]>([])
const connections = ref<UpstreamConnection[]>([])
const keyHitsByGroup = ref<Record<string, GroupLinkedAccount[]>>({})
const settlementByGroup = ref<Record<string, number>>({})
const editingGroup = ref<string | null>(null)
const editingRate = ref('1')
const savingGroup = ref<string | null>(null)
const matchSource = ref('')
const matchError = ref('')
const selected = ref<Set<string>>(new Set())
const expanded = ref<string | null>(null)
const showProvision = ref(false)

const PLATFORM_ORDER = ['anthropic', 'openai', 'gemini', 'antigravity']

const displayGroups = computed<DisplayGroup[]>(() => {
  const seen = new Set<string>()
  const list: DisplayGroup[] = []
  for (const g of upstreamGroups.value) {
    seen.add(g.entity_name)
    list.push({ ...g, synthetic: false })
  }
  const extraNames = new Set<string>([
    ...Object.keys(keyHitsByGroup.value),
    ...connections.value.map((c) => c.upstream_group).filter(Boolean),
    ...Object.keys(settlementByGroup.value)
  ])
  let syntheticId = -1
  for (const name of [...extraNames].sort((a, b) => a.localeCompare(b))) {
    if (!name || seen.has(name)) continue
    seen.add(name)
    list.push({
      id: syntheticId--,
      scope: 'upstream',
      provider_id: props.provider?.id || 0,
      entity_type: 'group',
      entity_id: name,
      entity_name: name,
      rate: 0,
      platform: '',
      first_seen_at: '',
      last_seen_at: '',
      deleted: false,
      synthetic: true
    })
  }
  return list
})

const groupedGroups = computed(() => {
  const buckets = displayGroups.value.reduce<Record<string, DisplayGroup[]>>((acc, g) => {
    const key = g.platform || ''
    ;(acc[key] ||= []).push(g)
    return acc
  }, {})
  return Object.keys(buckets)
    .sort((a, b) => {
      if (!a !== !b) return a ? -1 : 1
      const ia = PLATFORM_ORDER.indexOf(a)
      const ib = PLATFORM_ORDER.indexOf(b)
      if (ia !== ib) return (ia < 0 ? PLATFORM_ORDER.length : ia) - (ib < 0 ? PLATFORM_ORDER.length : ib)
      return a.localeCompare(b)
    })
    .map((platform) => ({
      platform,
      label: platform ? platformLabel(platform) : t('provider.uncategorizedPlatform'),
      groups: buckets[platform]
    }))
})

const showPlatformSections = computed(() => groupedGroups.value.some((s) => s.platform !== ''))

const selectedGroups = computed(() =>
  upstreamGroups.value.filter((g) => selected.value.has(g.entity_name) && canSelect(g))
)

const matchHint = computed(() => {
  if (matchSource.value === 'live_keys') return t('provider.groupMatchLive')
  if (matchSource.value === 'stored_map' && matchError.value) {
    return t('provider.groupMatchStored', { error: matchError.value })
  }
  if (matchSource.value === 'stored_map') return t('provider.groupMatchStoredOk')
  return ''
})
const matchHintTone = computed(() =>
  matchSource.value === 'live_keys'
    ? 'text-gray-400'
    : 'text-amber-600 dark:text-amber-400'
)

function matched(g: RateSnapshotItem) {
  return matchAccountsToGroup(
    accounts.value,
    g.entity_name,
    keyHitsByGroup.value[g.entity_name] || [],
    connections.value.map((c) => ({
      upstream_group: c.upstream_group,
      local_account_id: c.local_account_id
    }))
  )
}

function canSelect(g: DisplayGroup): boolean {
  return !g.deleted && !g.synthetic
}

function cardClass(g: DisplayGroup): string {
  if (g.deleted) return 'border-gray-200 opacity-50'
  return selected.value.has(g.entity_name)
    ? 'border-primary-300 bg-primary-50/40 dark:border-primary-800 dark:bg-primary-900/10'
    : 'border-gray-200'
}

function toggle(g: DisplayGroup) {
  if (!canSelect(g)) return
  const next = new Set(selected.value)
  if (next.has(g.entity_name)) next.delete(g.entity_name)
  else next.add(g.entity_name)
  selected.value = next
}

function settlementOf(groupName: string): number {
  const v = settlementByGroup.value[groupName]
  return v && v > 0 ? v : 1
}

function startEditSettlement(groupName: string) {
  editingGroup.value = groupName
  editingRate.value = formatRate(settlementOf(groupName))
}

function cancelEditSettlement() {
  editingGroup.value = null
}

async function commitSettlement(groupName: string, rate: number) {
  if (!props.provider) return
  if (!Number.isFinite(rate) || rate <= 0 || rate > 10000) {
    app.showError(t('provider.settlementRateInvalid'))
    return
  }
  savingGroup.value = groupName
  try {
    const res = await providerApi.saveGroupSettlement(props.provider.id, groupName, rate)
    const next = { ...settlementByGroup.value }
    if (res.settlement_rate === 1) delete next[groupName]
    else next[groupName] = res.settlement_rate
    settlementByGroup.value = next
    editingGroup.value = null
    app.showSuccess(t('provider.settlementRateSaved', { group: groupName, rate: formatRate(res.settlement_rate) }))
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    savingGroup.value = null
  }
}

function saveSettlement(groupName: string) {
  void commitSettlement(groupName, Number(editingRate.value))
}

function resetSettlement(groupName: string) {
  void commitSettlement(groupName, 1)
}

function toggleExpand(name: string) {
  expanded.value = expanded.value === name ? null : name
}

function openProvision() {
  if (!selectedGroups.value.length) return
  showProvision.value = true
}

function onProvisionDone() {
  showProvision.value = false
  emit('created')
  void load()
}

async function load() {
  if (!props.provider) return
  loading.value = true
  upstreamGroups.value = []
  accounts.value = []
  connections.value = []
  keyHitsByGroup.value = {}
  settlementByGroup.value = {}
  editingGroup.value = null
  matchSource.value = ''
  matchError.value = ''
  try {
    const [rates, accs, conns, grouped, settlements] = await Promise.allSettled([
      rateApi.current({ scope: 'upstream', provider_id: props.provider.id }),
      providerApi.accounts(props.provider.id),
      provisionApi.list(),
      providerApi.groupAccounts(props.provider.id),
      providerApi.groupSettlements(props.provider.id)
    ])
    const settleMap: Record<string, number> = {}
    if (rates.status === 'fulfilled') {
      upstreamGroups.value = rates.value.items || []
      for (const item of upstreamGroups.value) {
        if (item.settlement_rate && item.settlement_rate > 0 && item.settlement_rate !== 1) {
          settleMap[item.entity_name] = item.settlement_rate
        }
      }
    } else {
      app.showError(errorMessage(rates.reason))
    }
    if (settlements.status === 'fulfilled') {
      for (const item of settlements.value.items || []) {
        if (item.settlement_rate > 0 && item.settlement_rate !== 1) {
          settleMap[item.group_name] = item.settlement_rate
        }
      }
    }
    settlementByGroup.value = settleMap
    if (accs.status === 'fulfilled') {
      accounts.value = accs.value.items || []
    }
    if (conns.status === 'fulfilled') {
      connections.value = (conns.value.items || []).filter((c) => c.provider_id === props.provider!.id)
    }
    if (grouped.status === 'fulfilled') {
      matchSource.value = grouped.value.source || ''
      matchError.value = grouped.value.error || ''
      const next: Record<string, GroupLinkedAccount[]> = {}
      for (const b of grouped.value.items || []) {
        next[b.group] = b.accounts || []
      }
      keyHitsByGroup.value = next
    } else {
      matchError.value = errorMessage(grouped.reason)
    }
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.show, props.provider?.id] as const,
  ([show]) => {
    if (!show) {
      selected.value = new Set()
      expanded.value = null
      editingGroup.value = null
      showProvision.value = false
      return
    }
    void load()
  }
)
</script>
