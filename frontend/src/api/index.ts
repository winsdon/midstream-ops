import { http, unwrap } from './client'
import type {
  ApiResponse,
  BalanceHistoryItem,
  CostSyncState,
  DashboardSummary,
  HealthEventItem,
  HealthStateItem,
  KeyCostRow,
  LocalGroupOption,
  OperatingCost,
  OperatingCostCategory,
  ReconcileResult,
  RechargeCheck,
  LoginResult,
  NotifyChannels,
  NotifyChannelsPayload,
  PaginatedData,
  PassiveRow,
  ProbeResult,
  ProbeSummaryRow,
  Provider,
  ProviderAccount,
  RateSnapshotItem,
  LocalGroupRate,
  ScanItem,
  URLGroupItem,
  GroupAccountsResult,
  GroupSettlementItem,
  ProviderLink,
  ImportItem,
  SelfInfo,
  UpstreamConnection,
  StatsGroupRow,
  StatsProviderRow,
  StatsUserRow,
  StatusPushInfo,
  StatusPushResultItem,
  StatusPushSettings,
  StrategySettings,
  StrategySettingsResult,
  TrendPoint
} from '@/types'
import type {
  DetectAccount,
  DetectCheckMeta,
  DetectHistoryDetail,
  DetectHistoryItem,
  DetectJob,
  DetectPreset,
  DetectBaselinePayload,
  DetectRetryPayload,
  DetectRunPayload,
  DetectRunResult
} from '@/types/detect'

// ---- Auth ----
export const authApi = {
  login: (username: string, password: string) =>
    unwrap<LoginResult>(http.post<ApiResponse<LoginResult>>('/auth/login', { username, password })),
  refresh: (refreshToken: string) =>
    unwrap<LoginResult>(http.post<ApiResponse<LoginResult>>('/auth/refresh', { refresh_token: refreshToken })),
  logout: (refreshToken?: string) =>
    unwrap<{ message: string }>(http.post<ApiResponse<{ message: string }>>('/auth/logout', { refresh_token: refreshToken || '' })),
  me: () => unwrap<{ username: string }>(http.get<ApiResponse<{ username: string }>>('/auth/me'))
}

// ---- Dashboard ----
export interface TrendResult {
  days?: number
  start?: string
  end?: string
  points: TrendPoint[]
}

export const dashboardApi = {
  summary: (start?: string, end?: string) =>
    unwrap<DashboardSummary>(
      http.get<ApiResponse<DashboardSummary>>('/dashboard/summary', { params: { start, end } })
    ),
  trend: (days = 7) =>
    unwrap<TrendResult>(http.get<ApiResponse<TrendResult>>('/dashboard/trend', { params: { days } })),
  // 按日期区间取趋势，与 summary 共用口径
  trendRange: (start: string, end: string) =>
    unwrap<TrendResult>(http.get<ApiResponse<TrendResult>>('/dashboard/trend', { params: { start, end } }))
}

// ---- Providers ----
export interface ProviderPayload {
  name: string
  note?: string
  balance_type: string
  platform?: string
  auth_mode?: string
  base_url?: string
  login_email?: string
  login_password?: string | null
  access_token?: string | null
  refresh_token?: string | null
  upstream_user_id?: string
  low_balance_threshold?: number
  recharge_rate?: number
  /** new-api 成本同步限流；0 表示使用系统默认 */
  cost_max_concurrency?: number
  cost_interval_ms?: number
  cost_sync_paused?: boolean
  probe_enabled?: boolean
  probe_model?: string | null
  ignore_balance_alert?: boolean
  /** 自营站：上游实扣不计入成本，改记运营成本。省略等同 false，会清除已有标记 */
  self_operated?: boolean
  /** 本站告警渠道。省略 = 新建用默认飞书、编辑保持原值；[] = 跟随全局 */
  notify_channels?: string[]
}

export interface TestConnectionPayload {
  platform: string
  auth_mode: string
  base_url: string
  email?: string
  password?: string
  access_token?: string
  user_id?: string
}

export const providerApi = {
  list: (page = 1, pageSize = 100) =>
    unwrap<PaginatedData<Provider>>(
      http.get<ApiResponse<PaginatedData<Provider>>>('/providers', { params: { page, page_size: pageSize } })
    ),
  create: (payload: ProviderPayload) =>
    unwrap<Provider>(http.post<ApiResponse<Provider>>('/providers', payload)),
  update: (id: number, payload: ProviderPayload) =>
    unwrap<Provider>(http.put<ApiResponse<Provider>>(`/providers/${id}`, payload)),
  remove: (id: number) => unwrap<null>(http.delete<ApiResponse<null>>(`/providers/${id}`)),
  testConnection: (payload: TestConnectionPayload) =>
    unwrap<{ ok?: boolean; balance?: number | null; error?: string }>(
      http.post<ApiResponse<{ ok?: boolean; balance?: number | null; error?: string }>>(
        '/providers/test-connection',
        payload
      )
    ),
  scan: () =>
    unwrap<{ items: ScanItem[] }>(http.get<ApiResponse<{ items: ScanItem[] }>>('/providers/scan')),
  /** 按账号 base_url 归组（不依赖【】命名习惯的发现方式） */
  scanUrls: () =>
    unwrap<{ items: URLGroupItem[] }>(
      http.get<ApiResponse<{ items: URLGroupItem[] }>>('/providers/scan-urls')
    ),
  /** 批量建站并顺带写入账号关联；站点已存在时只跳过建站，关联照写 */
  import: (items: ImportItem[]) =>
    unwrap<{ created: string[]; skipped: string[]; linked: number }>(
      http.post<ApiResponse<{ created: string[]; skipped: string[]; linked: number }>>(
        '/providers/import',
        { items }
      )
    ),
  /** 该供应商已关联的账号（只读本地库，PG 挂了也能看） */
  links: (id: number) =>
    unwrap<{ items: ProviderLink[]; total: number }>(
      http.get<ApiResponse<{ items: ProviderLink[]; total: number }>>(`/providers/${id}/links`)
    ),
  /** 全量替换关联集合；勾中别的站已关联的账号会把它抢过来 */
  saveLinks: (id: number, accountIds: number[]) =>
    unwrap<{ linked: number }>(
      http.put<ApiResponse<{ linked: number }>>(`/providers/${id}/links`, { account_ids: accountIds })
    ),
  accounts: (id: number) =>
    unwrap<{ items: ProviderAccount[]; provider: string; total: number }>(
      http.get<ApiResponse<{ items: ProviderAccount[]; provider: string; total: number }>>(`/providers/${id}/accounts`)
    ),
  /** 按成本明细同一套 key 指纹，归集每个上游分组对应的本站账号 */
  groupAccounts: (id: number) =>
    unwrap<GroupAccountsResult>(http.get<ApiResponse<GroupAccountsResult>>(`/providers/${id}/group-accounts`)),
  /** 该供应商各上游分组已配置的跑付结算倍率 */
  groupSettlements: (id: number) =>
    unwrap<{ items: GroupSettlementItem[]; total: number }>(
      http.get<ApiResponse<{ items: GroupSettlementItem[]; total: number }>>(`/providers/${id}/group-settlements`)
    ),
  /** 设置或重置（传 1）某上游分组的跑付结算倍率 */
  saveGroupSettlement: (id: number, groupName: string, settlementRate: number) =>
    unwrap<{ group_name: string; settlement_rate: number }>(
      http.put<ApiResponse<{ group_name: string; settlement_rate: number }>>(`/providers/${id}/group-settlements`, {
        group_name: groupName,
        settlement_rate: settlementRate
      })
    ),
  refreshBalance: (id: number) => unwrap<Provider>(http.post<ApiResponse<Provider>>(`/providers/${id}/balance/refresh`)),
  // 一键刷新全部上游站点；后端并发受限，登录冷却中的站点跳过。
  // 单独放宽超时：N 个站点分批采集，总耗时远超默认 120s，超时会让前端误报失败而后端仍在跑。
  refreshAll: () =>
    unwrap<RefreshAllResult>(
      http.post<ApiResponse<RefreshAllResult>>('/providers/balance/refresh-all', null, {
        timeout: 15 * 60 * 1000
      })
    ),
  manualBalance: (id: number, balance: number) =>
    unwrap<Provider>(http.put<ApiResponse<Provider>>(`/providers/${id}/balance`, { balance })),
  balanceHistory: (id: number, page = 1, pageSize = 50) =>
    unwrap<PaginatedData<BalanceHistoryItem>>(
      http.get<ApiResponse<PaginatedData<BalanceHistoryItem>>>(`/providers/${id}/balance/history`, {
        params: { page, page_size: pageSize }
      })
    ),
  // per-key 上游实扣明细（只读本地库，不打上游）
  keyCosts: (id: number, start?: string, end?: string) =>
    unwrap<KeyCostsResult>(
      http.get<ApiResponse<KeyCostsResult>>(`/providers/${id}/costs`, { params: { start, end } })
    ),
  // 手动触发成本同步；backfill=true 会回补历史，耗时较长
  syncCost: (id: number, backfill = false) =>
    unwrap<{ synced: boolean; backfill: boolean; sync_state: CostSyncState }>(
      http.post<ApiResponse<{ synced: boolean; backfill: boolean; sync_state: CostSyncState }>>(
        `/providers/${id}/costs/sync`,
        null,
        { params: { backfill: backfill ? 'true' : undefined } }
      )
    )
}

export interface KeyCostsResult {
  provider: string
  start: string
  end: string
  items: KeyCostRow[] | null
  total: number
  actual_cost: number
  official_cost: number
  /** 收益合计；线上库不可用时为 null，原因见 revenue_error */
  revenue: number | null
  revenue_error: string
  sync_state: CostSyncState
}

export interface OperatingCostPayload {
  category: OperatingCostCategory
  amount: number
  /** YYYY-MM-DD，留空取今天（后端按配置时区判定） */
  occurred_on?: string
  note?: string
}

export interface OperatingCostsResult {
  items: OperatingCost[] | null
  /** 区间内合计（USD） */
  total: number
  start: string
  end: string
}

/** 自营站运营成本：买号/订阅/服务器等站外支出。仅自营站可写入，否则后端返回 400。 */
export const operatingCostApi = {
  /** 区间缺省为本月至今 */
  list: (providerId: number, start?: string, end?: string) =>
    unwrap<OperatingCostsResult>(
      http.get<ApiResponse<OperatingCostsResult>>(`/providers/${providerId}/operating-costs`, {
        params: { start, end }
      })
    ),
  create: (providerId: number, payload: OperatingCostPayload) =>
    unwrap<OperatingCost>(
      http.post<ApiResponse<OperatingCost>>(`/providers/${providerId}/operating-costs`, payload)
    ),
  remove: (id: number) =>
    unwrap<{ deleted: number }>(http.delete<ApiResponse<{ deleted: number }>>(`/operating-costs/${id}`))
}

export interface RechargePayload {
  paid_cny: number
  credited_expected: number
  /** RFC3339（带时区偏移） */
  occurred_at: string
  note?: string
}

/** 上游充值记账 + 对账（只对登记的充值：到账核对 + 按间隔比对理论余额） */
export const reconcileApi = {
  get: (providerId: number) =>
    unwrap<ReconcileResult>(http.get<ApiResponse<ReconcileResult>>(`/providers/${providerId}/reconcile`)),
  createRecharge: (providerId: number, payload: RechargePayload) =>
    unwrap<{ id: number }>(http.post<ApiResponse<{ id: number }>>(`/providers/${providerId}/recharges`, payload)),
  updateRecharge: (providerId: number, id: number, payload: RechargePayload) =>
    unwrap<{ id: number }>(http.put<ApiResponse<{ id: number }>>(`/providers/${providerId}/recharges/${id}`, payload)),
  removeRecharge: (providerId: number, id: number) =>
    unwrap<null>(http.delete<ApiResponse<null>>(`/providers/${providerId}/recharges/${id}`)),
  /** 一笔充值最近 50 条对账记录（展开明细时按需取） */
  checks: (providerId: number, rechargeId: number) =>
    unwrap<{ items: RechargeCheck[] }>(
      http.get<ApiResponse<{ items: RechargeCheck[] }>>(`/providers/${providerId}/recharges/${rechargeId}/checks`)
    ),
  ackCheck: (providerId: number, id: number, note: string) =>
    unwrap<null>(http.post<ApiResponse<null>>(`/providers/${providerId}/recharge-checks/${id}/ack`, { note }))
}

/** 全量刷新结果：total 不含被跳过的站点 */
export interface RefreshAllResult {
  total: number
  succeeded: number
  failed: number
  /** 因登录冷却未刷新的站点数 */
  skipped: number
  failures: RefreshAllFailure[] | null
}

export interface RefreshAllFailure {
  provider_id: number
  name: string
  error: string
}

// ---- Stats ----
export const statsApi = {
  byProvider: (start?: string, end?: string) =>
    unwrap<{ start: string; end: string; items: StatsProviderRow[] }>(
      http.get<ApiResponse<{ start: string; end: string; items: StatsProviderRow[] }>>(
        '/stats/providers',
        { params: { start, end } }
      )
    ),
  byGroup: (start?: string, end?: string) =>
    unwrap<{ start: string; end: string; items: StatsGroupRow[] }>(
      http.get<ApiResponse<{ start: string; end: string; items: StatsGroupRow[] }>>(
        '/stats/groups',
        { params: { start, end } }
      )
    ),
  byUser: (start?: string, end?: string) =>
    unwrap<{ start: string; end: string; items: StatsUserRow[] }>(
      http.get<ApiResponse<{ start: string; end: string; items: StatsUserRow[] }>>(
        '/stats/users',
        { params: { start, end } }
      )
    )
}

// ---- Rates ----
export const rateApi = {
  history: (params: {
    scope?: string
    provider_id?: number
    entity_type?: string
    entity_id?: string
    changes_only?: boolean
    page?: number
    page_size?: number
  }) =>
    unwrap<PaginatedData<RateSnapshotItem>>(
      http.get<ApiResponse<PaginatedData<RateSnapshotItem>>>('/rates/history', {
        params: { ...params, changes_only: params.changes_only ? 'true' : undefined }
      })
    ),
  /** 分组倍率页主列表：本站分组 + 各供应商对应的上游分组倍率与利润 */
  groups: () =>
    unwrap<{ items: LocalGroupRate[]; total: number }>(
      http.get<ApiResponse<{ items: LocalGroupRate[]; total: number }>>('/rates/groups')
    ),
  current: (params: { scope: string; provider_id?: number; include_deleted?: boolean }) =>
    unwrap<{ items: RateSnapshotItem[]; total: number }>(
      http.get<ApiResponse<{ items: RateSnapshotItem[]; total: number }>>('/rates/current', {
        params: { ...params, include_deleted: params.include_deleted ? 'true' : undefined }
      })
    )
}

// ---- Settings ----
export const settingsApi = {
  getStrategy: () =>
    unwrap<StrategySettingsResult>(http.get<ApiResponse<StrategySettingsResult>>('/settings/strategy')),
  saveStrategy: (payload: StrategySettings) =>
    unwrap<StrategySettings>(http.put<ApiResponse<StrategySettings>>('/settings/strategy', payload)),
  getNotify: () => unwrap<NotifyChannels>(http.get<ApiResponse<NotifyChannels>>('/settings/notify')),
  saveNotify: (payload: NotifyChannelsPayload) =>
    unwrap<{ saved: boolean }>(http.put<ApiResponse<{ saved: boolean }>>('/settings/notify', payload)),
  testNotify: (channel: string) =>
    unwrap<{ ok: boolean; error?: string }>(
      http.post<ApiResponse<{ ok: boolean; error?: string }>>('/settings/notify/test', { channel })
    ),
  getStatusPush: () =>
    unwrap<StatusPushInfo>(http.get<ApiResponse<StatusPushInfo>>('/settings/status-push')),
  // 后端会对 settings 做 normalize（去重、排序、补默认值），前端必须用返回值覆盖本地态
  saveStatusPush: (payload: StatusPushSettings) =>
    unwrap<StatusPushSettings>(http.put<ApiResponse<StatusPushSettings>>('/settings/status-push', payload)),
  // 预览接口直接吐 image/png，没有 {code,message,data} envelope，因此不走 unwrap；
  // Authorization 由 client.ts 的请求拦截器加在同一个 http 实例上。
  //
  // windowMinutes / includedGroupIds / mockData 传的是**表单当前值**（可能还没保存）：
  // 改了窗口不保存就点预览，看到的必须是刚选的那个窗口，否则会被当成「改了没生效」。
  statusPushPreview: async (params?: {
    windowMinutes?: number
    includedGroupIds?: number[]
    mockData?: boolean
  }): Promise<Blob> => {
    const resp = await http.get<Blob>('/settings/status-push/preview', {
      responseType: 'blob',
      params: {
        window_minutes: params?.windowMinutes,
        // 空数组要传成空串（「本次一个分组都不选」），不能省成 undefined，
        // 否则后端会回落到已保存的勾选集，预览与表单又不一致
        included_group_ids: params?.includedGroupIds?.join(','),
        mock_data: params?.mockData
      }
    })
    return resp.data
  },
  // 单个 chat 失败不影响 HTTP 状态码，成功与否看 results[].ok
  testStatusPush: () =>
    unwrap<{ results: StatusPushResultItem[] }>(
      http.post<ApiResponse<{ results: StatusPushResultItem[] }>>('/settings/status-push/test')
    )
}

// ---- 本站连接（自动建号经由本站 admin API）----
export const selfApi = {
  get: () => unwrap<SelfInfo>(http.get<ApiResponse<SelfInfo>>('/self')),
  save: (base_url: string, email: string, password?: string | null) =>
    unwrap<{ ok: boolean; error?: string }>(
      http.put<ApiResponse<{ ok: boolean; error?: string }>>('/self', { base_url, email, password })
    ),
  localGroups: () =>
    unwrap<{ items: LocalGroupOption[] }>(http.get<ApiResponse<{ items: LocalGroupOption[] }>>('/self/local-groups'))
}

export interface ProvisionConnectPayload {
  platform?: string
  provider_id: number
  upstream_group: string
  local_group_ids: number[]
  operation_id?: string
  key_name?: string
  account_name?: string
  base_url?: string
}

export interface ProvisionConnectResult {
  ok: boolean
  error?: string
  connection?: UpstreamConnection
}

export const provisionApi = {
  list: (includeFailed = false) =>
    unwrap<{ items: UpstreamConnection[] | null; total: number }>(
      http.get<ApiResponse<{ items: UpstreamConnection[] | null; total: number }>>('/provision/connections', {
        params: { include_failed: includeFailed ? 'true' : undefined }
      })
    ),
  connect: (payload: ProvisionConnectPayload) =>
    unwrap<ProvisionConnectResult>(http.post<ApiResponse<ProvisionConnectResult>>('/provision/connect', payload))
}

// ---- Stability ----
// 窗口参数统一用 minutes：稳定性页档位下探到 5 分钟，整数小时表达不了。
export const stabilityApi = {
  // excludeStatus 直接透传成 exclude_status：'' 表示显式不排除（关掉开关），
  // undefined 走后端默认集合。参数拼接见 stabilityModel.excludeStatusParam。
  passive: (minutes = 1440, excludeStatus?: string) =>
    unwrap<{
      minutes: number
      generated_at?: string
      items: PassiveRow[]
      excluded_status_codes?: number[]
      note?: string
    }>(
      http.get<
        ApiResponse<{
          minutes: number
          generated_at?: string
          items: PassiveRow[]
          excluded_status_codes?: number[]
          note?: string
        }>
      >('/stability/passive', { params: { minutes, exclude_status: excludeStatus } })
    ),
  probes: (params: { account_id?: number; page?: number; page_size?: number }) =>
    unwrap<PaginatedData<ProbeResult>>(http.get<ApiResponse<PaginatedData<ProbeResult>>>('/stability/probes', { params })),
  probeSummary: (minutes = 1440) =>
    unwrap<{ minutes: number; items: ProbeSummaryRow[] }>(
      http.get<ApiResponse<{ minutes: number; items: ProbeSummaryRow[] }>>('/stability/probes/summary', { params: { minutes } })
    ),
  probeTrend: (accountId: number, minutes = 1440) =>
    unwrap<{ account_id: number; minutes: number; items: ProbeResult[] }>(
      http.get<ApiResponse<{ account_id: number; minutes: number; items: ProbeResult[] }>>('/stability/probes/trend', {
        params: { account_id: accountId, minutes }
      })
    ),
  runProbe: (payload: { account_id?: number; provider_id?: number }) =>
    unwrap<ProbeResult | { queued: boolean; provider: string }>(
      http.post<ApiResponse<ProbeResult | { queued: boolean; provider: string }>>('/stability/probe/run', payload)
    ),
  healthStates: () =>
    unwrap<{ items: HealthStateItem[]; total: number; budget_used: number }>(
      http.get<ApiResponse<{ items: HealthStateItem[]; total: number; budget_used: number }>>('/stability/health')
    ),
  healthEvents: (accountId: number, limit = 50) =>
    unwrap<{ items: HealthEventItem[]; total: number }>(
      http.get<ApiResponse<{ items: HealthEventItem[]; total: number }>>('/stability/health/events', {
        params: { account_id: accountId, limit }
      })
    ),
  setHealthDisabled: (accountId: number, disabled: boolean) =>
    unwrap<{ account_id: number; disabled: boolean }>(
      http.put<ApiResponse<{ account_id: number; disabled: boolean }>>(`/stability/health/${accountId}/disabled`, {
        disabled
      })
    )
}

// ---- 模型检测（上游 Claude 渠道指纹）----
// 检测会真实消耗上游额度，所有请求都由用户在页面上显式发起，前端不做任何自动轮询之外的调用。
export const detectApi = {
	models: () => unwrap<{ items: string[] }>(http.get<ApiResponse<{ items: string[] }>>('/detect/models')),
	addModel: (model: string) => unwrap<{ items: string[] }>(http.post<ApiResponse<{ items: string[] }>>('/detect/models', { model })),
  removeModel: (model: string) => unwrap<{ items: string[] }>(http.delete<ApiResponse<{ items: string[] }>>('/detect/models', { params: { model } })),
  checks: () =>
    unwrap<{ items: DetectCheckMeta[]; defaults: string[]; presets: DetectPreset[] }>(
      http.get<ApiResponse<{ items: DetectCheckMeta[]; defaults: string[]; presets: DetectPreset[] }>>(
        '/detect/checks'
      )
    ),
  /** 可检测的 anthropic 账号；后端只返回展示字段，密钥不出后端 */
  baseline: () => unwrap<{ baseline: import('@/types/detect').DetectBaseline | null }>(http.get<ApiResponse<{ baseline: import('@/types/detect').DetectBaseline | null }>>('/detect/baseline')),
  createBaseline: (payload: DetectBaselinePayload) =>
    unwrap<import('@/types/detect').DetectBaseline>(
      http.post<ApiResponse<import('@/types/detect').DetectBaseline>>('/detect/baseline', payload)
    ),
  accounts: () =>
    unwrap<{ items: DetectAccount[]; total: number }>(
      http.get<ApiResponse<{ items: DetectAccount[]; total: number }>>('/detect/accounts')
    ),
  run: (payload: DetectRunPayload) =>
    unwrap<DetectRunResult>(http.post<ApiResponse<DetectRunResult>>('/detect/run', payload)),
  job: (jobId: string) => unwrap<DetectJob>(http.get<ApiResponse<DetectJob>>(`/detect/jobs/${jobId}`)),
  cancel: (jobId: string) =>
    unwrap<{ cancelled: boolean }>(
      http.post<ApiResponse<{ cancelled: boolean }>>(`/detect/jobs/${jobId}/cancel`)
    ),
  retry: (jobId: string, payload: DetectRetryPayload = {}) =>
    unwrap<{ retried: number }>(http.post<ApiResponse<{ retried: number }>>(`/detect/jobs/${jobId}/retry`, payload)),
  history: (params: { account_id?: number; target_fp?: string; label?: string; page?: number; page_size?: number }) =>
    unwrap<PaginatedData<DetectHistoryItem>>(
      http.get<ApiResponse<PaginatedData<DetectHistoryItem>>>('/detect/history', { params })
    ),
  historyDetail: (id: number) =>
    unwrap<DetectHistoryDetail>(http.get<ApiResponse<DetectHistoryDetail>>(`/detect/history/${id}`)),
  deleteHistory: (id: number) =>
    unwrap<{ deleted: number }>(http.delete<ApiResponse<{ deleted: number }>>(`/detect/history/${id}`))
}
