// 与后端对应的 API 类型定义。

export interface ApiResponse<T = unknown> {
  code: number
  message: string
  data?: T
}

export interface PaginatedData<T = unknown> {
  items: T[]
  total: number
  page: number
  page_size: number
  pages: number
}

export interface LoginResult {
  token: string
  refresh_token: string
  expires_in: number
  expires_at: string
  username: string
}

export interface Provider {
  id: number
  name: string
  note: string
  balance_type: string
  platform: string
  auth_mode: string
  base_url: string
  login_email: string
  has_password: boolean
  has_access_token: boolean
  has_refresh_token: boolean
  upstream_user_id: string
  low_balance_threshold: number
  recharge_rate: number
  /** new-api 成本同步限流；0 表示使用系统默认 */
  cost_max_concurrency?: number
  cost_interval_ms?: number
  /** 暂停自动成本同步；余额采集继续 */
  cost_sync_paused?: boolean
  /** 凭据是否齐备。false 时不进采集队列，健康点显示「待配置凭据」而非采集异常 */
  credentials_ready: boolean
  probe_enabled: boolean
  probe_model?: string | null
  /** 站点级静音：不推余额告警（余额采集照常） */
  ignore_balance_alert: boolean
  /** 自营站：上游实扣是左手倒右手，不计入成本；真实支出改记运营成本 */
  self_operated: boolean
  /** 本站告警渠道（feishu|dingtalk|telegram|email）；空 = 跟随全局 */
  notify_channels: string[]
  last_balance?: number | null
  last_balance_at?: string | null
  last_balance_error?: string | null
  login_cooldown_until?: string | null
  account_count: number
  created_at: string
  sync_state?: ProviderSyncState | null
  /** 成本同步错误。余额成功时站点仍算已连接，卡片单独提示这条。 */
  cost_last_error?: string | null
  // 上游站点指标（USD 原值，前端按 recharge_rate 折 CNY）
  today_cost?: number | null
  total_cost?: number | null
  today_reqs?: number | null
  /** 充值对账异常数（未确认的不明扣减 + 近 7 天到账不足 / 未到账） */
  open_anomalies?: number
}

/** 充值到账状态：足额 / 多到账 / 到账不足 / 待到账 / 48h 未到账 / 早于监控数据无法核对 */
export type RechargeStatus = 'ok' | 'over' | 'short' | 'pending' | 'missing' | 'unknown'

/** 上游充值登记 + 到账核对 + 对账汇总（额度为上游计价单位，paid_cny 为人民币） */
export interface UpstreamRecharge {
  id: number
  paid_cny: number
  credited_expected: number
  occurred_at: string
  /** RFC3339（带时区），编辑回填用 */
  occurred_at_iso: string
  note: string
  operator: string
  created_at: string
  status: RechargeStatus
  shortfall: number
  /** 付款 ÷ 应到账 = 1 上游单位实付多少元 */
  actual_rate: number
  rate_mismatch: boolean
  /** 到账核对；未识别到到账时为 null */
  balance_before: number | null
  credited_actual: number | null
  /** 起算余额 = 充值前余额 + 实到 − 期间消耗 */
  anchor_balance: number | null
  arrived_at: string | null
  check_count: number
  open_deductions: number
  deduction_total: number
  unrecorded_credit: number
  /** 待确认入账的未登记入账次数 */
  open_unrecorded: number
}

/** 对账状态：正常 / 不明扣减 / 未登记入账 / 数据中断（重新起算） */
export type RechargeCheckStatus = 'ok' | 'deduction' | 'unrecorded_credit' | 'gap'

/** 一次按间隔的对账：理论余额 = 起算余额 − 之后的上游消耗 */
export interface RechargeCheck {
  id: number
  checkpoint_at: string
  snapshot_at: string
  theoretical: number
  actual: number
  period_spend: number
  /** 实际 − 理论（自起算点累计） */
  diff: number
  /** 本次差额 − 上次差额 */
  period_change: number
  status: RechargeCheckStatus
  acked: boolean
  note: string
  notified: boolean
}

export interface ReconcileSummary {
  enabled: boolean
  recharge_rate: number
  /** 对账容差（上游单位） */
  tolerance: number
  interval_hours: number
  open_anomalies: number
  deduction_total: number
  shortfall_total: number
  unrecorded_credit: number
  /** 待确认入账的未登记入账次数（提示，不计入异常） */
  open_unrecorded: number
}

export interface ReconcileResult {
  summary: ReconcileSummary
  recharges: UpstreamRecharge[]
}

// ProviderSyncState 供应商采集健康（collector_state）。
export interface ProviderSyncState {
  last_run_at?: string | null
  last_success_at?: string | null
  last_error?: string | null
  consecutive_failures: number
  next_eligible_at?: string | null
  last_duration_ms?: number | null
}

// ---- 本站连接（自动建号用）----

export interface SelfInfo {
  configured: boolean
  base_url: string
  login_email: string
}

export interface LocalGroupOption {
  id: number
  name: string
  rate: number
  platform?: string
}

export interface GroupLinkedAccount {
  id: number
  name: string
  platform: string
  status: string
  rate_multiplier: number
  groups?: string[] | null
}

export interface GroupAccountBucket {
  group: string
  accounts: GroupLinkedAccount[]
}

export interface GroupAccountsResult {
  items: GroupAccountBucket[]
  source: 'live_keys' | 'stored_map' | string
  error?: string
}

/** 上游 key ↔ 本站账号的对接记录（/provision/connections）。 */
export interface UpstreamConnection {
  id: number
  provider_id: number
  upstream_group: string
  upstream_group_id: number
  upstream_key_id: number
  upstream_key_name: string
  local_account_id: number
  local_account_name: string
  local_group_ids: number[]
  group_platform: string
  mode: string
  operation_id: string
  status: string
  error?: string | null
  created_at: string
  updated_at: string
}

// ---- 系统设置 ----

export interface StrategySettings {
  refresh_enabled: boolean
  refresh_interval_seconds: number
  balance_alert_enabled: boolean
  default_balance_threshold: number
  balance_notify_channels: string[]
  balance_template: string
  rate_alert_enabled: boolean
  rate_notify_channels: string[]
  rate_template: string
  credit_alert_enabled: boolean
  credit_notify_channels: string[]
  credit_template: string
  user_balance_alert_enabled: boolean
  default_user_balance_threshold: number
  user_balance_notify_channels: string[]
  user_balance_template: string
  /** 余额跌破后仍偏低的提醒间隔（小时）；0 = 只在跌破时发一次 */
  balance_remind_hours: number
  /** 上游充值对账：总开关 / 容差（CNY）/ 对账间隔（小时，1～24） */
  reconcile_enabled: boolean
  reconcile_tolerance_cny: number
  reconcile_interval_hours: number
  /** 监控后台访问地址，通知卡片里「在监控后台查看」按钮用；空 = 不出按钮 */
  console_url: string
}

// GET /settings/strategy 的响应：策略本体 + 后端下发的默认模板与可用渠道
export interface StrategySettingsResult {
  strategy: StrategySettings
  default_balance_template: string
  default_rate_template: string
  default_credit_template: string
  default_user_balance_template: string
  available_channels: string[]
}

export interface NotifyChannels {
  dingtalk: { enabled: boolean; webhook: string; has_secret: boolean }
  feishu: { enabled: boolean; webhook: string; has_secret: boolean }
  telegram: { enabled: boolean; chat_id: string; has_bot_token: boolean }
  email: EmailChannelConfig & { has_password: boolean }
}

/** SMTP 邮件渠道（收件人是全局的；对象级只选是否发邮件） */
export interface EmailChannelConfig {
  enabled: boolean
  host: string
  port: number
  security: 'ssl' | 'starttls' | 'none' | ''
  username: string
  from: string
  to: string[]
}

// 保存请求：secret/bot_token/password 为 null 时后端保留原值
export interface NotifyChannelsPayload {
  dingtalk: { enabled: boolean; webhook: string; secret?: string | null }
  feishu: { enabled: boolean; webhook: string; secret?: string | null }
  telegram: { enabled: boolean; bot_token?: string | null; chat_id: string }
  email: EmailChannelConfig & { password?: string | null }
}

// ---- 渠道状态图定时推送（Telegram）----

export interface StatusPushSettings {
  enabled: boolean
  interval_minutes: number
  window_minutes: number
  chat_ids: string[]
  /** 推送哪些分组（勾选了才推）；老配置为 null，以 StatusPushInfo.included_group_ids 为准 */
  included_group_ids: number[] | null
  title: string
  /** 所选分组全部正常时的底部文案 */
  footer_ok: string
  /** 有异常时的底部文案 */
  footer_degraded: string
  /** 模拟数据开关：打开后状态用后端生成的模拟值（约 90% 正常、10% 延迟），分组仍是真实的 */
  mock_data: boolean
}

/** 可推送的分组选项；后端已按 sort_order 排好，前端不再重排 */
export interface StatusPushGroupOption {
  id: number
  name: string
  rate_multiplier: number
  status: string
}

export interface StatusPushResultItem {
  chat_id: string
  ok: boolean
  error?: string | null
}

/** 最近一次推送留痕；at 为 RFC3339，可能为空（还没推过） */
export interface StatusPushLastPush {
  at?: string | null
  ok: boolean
  error?: string | null
  sent: number
  failed: number
  results?: StatusPushResultItem[] | null
  /** 这次推送用的是否为模拟数据 */
  mock?: boolean
}

/** GET /settings/status-push 的响应：设置本体 + 渲染/推送所需的派生信息 */
export interface StatusPushInfo {
  settings: StatusPushSettings
  target_chat_ids: string[]
  available_groups: StatusPushGroupOption[]
  /** 当前推送范围（老配置由后端按排除集换算），表单以它为准 */
  included_group_ids: number[]
  telegram_bot_token_set: boolean
  last_push: StatusPushLastPush | null
  interval_options: number[]
  window_options: number[]
}

export interface ProviderAccount {
  id: number
  name: string
  platform: string
  type: string
  status: string
  schedulable: boolean
  rate_multiplier: number
  groups?: string[] | null
  /** 转发地址，不是密钥 */
  base_url?: string
}

export interface ScanItem {
  // 后端字段名是 prefix（accounts.name 的【】前缀），导入时作为供应商名提交。
  // 前缀已不决定归属（那是 provider_accounts 表的职责），仅作批量建站的便利入口。
  prefix: string
  account_count: number
  exists: boolean
  /** 该前缀下的账号 id，导入时一并写入关联表 */
  account_ids: number[]
  /** 该前缀下账号连的站点地址（组内地址不唯一时任取其一），作为导入表单预填值 */
  base_url: string
  /** 该前缀下出现过的不同站点地址数；> 1 时须提示用户核对预填地址 */
  url_count: number
}

/** 按 base_url 归组里的单个账号。 */
export interface GroupedAccount {
  id: number
  name: string
  platform: string
  status: string
  /** 已关联到的供应商名（空 = 未关联）。勾选它等于把它从原供应商抢过来 */
  linked_to: string
}

/** 按账号 base_url 归组的结果（扫描弹窗「按站点地址」页签）。 */
export interface URLGroupItem {
  /** 规范化后的站点身份（去路径、去尾斜杠、host 小写） */
  base_url: string
  /** 组内首个原始 URL，便于人工核对 */
  sample_url: string
  account_count: number
  accounts: GroupedAccount[]
  /** 建议的供应商名：优先取【】前缀，无则回退 host。仅作预填，可改 */
  suggested_name: string
  /** 该 URL 已对应的供应商名（空 = 尚未建站） */
  existing_provider: string
}

/** 供应商已关联的账号。 */
export interface ProviderLink {
  account_id: number
  /** 关联时的账号名快照；远端改名后不会自动更新 */
  account_name: string
  note: string
}

/** 批量建站 + 关联的一项。 */
export interface ImportItem {
  name: string
  base_url?: string
  /** 余额获取方式；仅对新建站点生效，已存在的站点不改其采集方式 */
  balance_type?: string
  account_ids?: number[]
}

// cost = 上游实扣（倍率折后，真实付出）。
// cost_complete=false 表示有账号有流量但没匹配到上游 key，此时成本偏低、利润偏高。
export interface DashboardSummary {
  date: string
  start?: string
  end?: string
  revenue: number
  cost: number
  /** 自营站运营成本（买号/订阅/服务器），与上游实扣同为真实成本 */
  operating_cost: number
  profit: number
  requests: number
  /** 区间内注册的用户数（含已软删）；统计失败为 null */
  new_users: number | null
  /** 区间内有请求的去重用户数；统计失败为 null */
  active_users: number | null
  cost_complete: boolean
  accounts_missing: number
  // 分组贡献：Top6 分组与 Top3 集中度（%）
  groups?: DashboardGroupRow[] | null
  group_total?: number
  group_concentration?: number
}

export interface DashboardGroupRow {
  group_id: number
  group_name: string
  revenue: number
  requests: number
}

export interface TrendPoint {
  day: string
  revenue: number
  cost: number
  official_cost: number
  /** 当天发生的自营站运营成本，全额计入发生日（不摊销），故单日可能出现尖刺 */
  operating_cost: number
  profit: number
  requests: number
  cost_complete: boolean
}

export interface StatsAccountRow {
  account_id: number
  account_name: string
  requests: number
  revenue: number
  cost: number
  profit: number
  cost_matched: boolean
}

export interface StatsProviderRow {
  provider: string
  /** 自营站：成本取运营成本，前端显示「自营」标签而非「成本不完整」告警 */
  self_operated: boolean
  revenue: number
  cost: number
  /** 站点级运营成本，不摊到 accounts 明细，故子账号利润之和会大于本行利润 */
  operating_cost: number
  profit: number
  requests: number
  cost_complete: boolean
  accounts_missing: number
  accounts?: StatsAccountRow[] | null
}

// 分组成本为分摊值：上游按 key（≈账号）计一笔实扣，一个账号可服务多个分组，
// 故按各分组在该账号内的原始用量占比拆分实扣与运营成本。
// 分摊不产生也不吞掉成本，分组合计与「按供应商」维度的合计严格一致。
export interface StatsGroupRow {
  group_id: number
  group_name: string
  rate_multiplier: number
  revenue: number
  cost: number
  /** 按该站点账号用量占比摊到分组；当期零流量站点记在「(无流量)」行 */
  operating_cost: number
  profit: number
  requests: number
  cost_complete: boolean
  accounts_missing: number
  accounts?: StatsAccountRow[] | null
}

export interface StatsUserGroupRow {
  group_id: number
  group_name: string
  rate_multiplier: number
  requests: number
  revenue: number
  cost: number
  profit: number
  cost_matched: boolean
}

export interface StatsUserRow {
  user_id: number
  user_name: string
  revenue: number
  cost: number
  /** 按该站点账号用量占比摊到用户；当期零流量站点记在「(无流量)」行 */
  operating_cost: number
  profit: number
  requests: number
  cost_complete: boolean
  accounts_missing: number
  groups?: StatsUserGroupRow[] | null
}

// ---- 自营站运营成本 ----

/** 运营成本类别（与后端 service 枚举一致） */
export type OperatingCostCategory = 'account' | 'subscription' | 'server' | 'other'

export interface OperatingCost {
  id: number
  provider_id: number
  category: OperatingCostCategory
  amount: number
  currency: string
  /** YYYY-MM-DD（发生日，全额计入当天，不摊销） */
  occurred_on: string
  note: string
  operator: string
  created_at: string
}

export interface GroupSettlementItem {
  group_name: string
  settlement_rate: number
  updated_at: string
}

export interface KeyCostRow {
  upstream_key_id: number
  key_name: string
  group_name?: string
  account_id?: number | null
  account_name: string
  rate_multiplier?: number | null
  settlement_rate?: number
  actual_cost: number
  official_cost: number
  matched: boolean
  /** 本站经对应账号收到的钱；未匹配账号或收益不可用时为 null */
  revenue?: number | null
}

export interface CostSyncState {
  provider_id: number
  last_synced_at?: string | null
  last_error?: string | null
  keys_total: number
  keys_matched: number
  backfilled_at?: string | null
}

export interface RateHistoryItem {
  id: number
  entity_type: string
  entity_id: number
  entity_name: string
  old_rate: number
  new_rate: number
  observed_at: string
}

// RateSnapshotItem 变更驱动倍率快照行（/rates/current 与 /rates/history）。
export interface RateSnapshotItem {
  id: number
  scope: string
  provider_id: number
  entity_type: string
  entity_id: string
  entity_name: string
  rate: number
  /** 上游分组线下结算倍率（跑付结算覆盖，默认 1） */
  settlement_rate?: number
  /** 分组所属平台（anthropic|openai|gemini|...）；空串表示上游未提供，前端归「未分类」 */
  platform: string
  prev_rate?: number | null
  first_seen_at: string
  last_seen_at: string
  deleted: boolean
}

/** 本站分组的一个进货渠道：某供应商的某个上游分组（/rates/groups）。 */
export interface SupplierGroupRate {
  provider_id: number
  provider_name: string
  /** 空串 = 账号已关联该供应商，但不知道走哪个分组 */
  upstream_group: string
  /** 实际计费倍率（上游 key 的专属价优先，否则为分组公开倍率）；未知为 null */
  upstream_rate: number | null
  /** 分组公开倍率（倍率快照）；快照里没有该分组为 null */
  group_rate: number | null
  prev_rate: number | null
  rate_since: string | null
  /** 上游已下架该分组 */
  deleted: boolean
  /** 查调整历史用的快照实体 id；空串 = 倍率快照里没有这个分组 */
  history_entity_id: string
  settlement_rate: number
  /** 充值倍率：1 上游单位折多少 CNY */
  recharge_rate: number
  self_operated: boolean
  /** 成本倍率 = 上游倍率 × 结算倍率 × 充值倍率；自营站或倍率未知为 null */
  cost_rate: number | null
  /** 利润 = 本站倍率 − 成本倍率 */
  profit: number | null
  /** 利润率（0~1 比值）= 利润 ÷ 本站倍率 */
  margin: number | null
  account_count: number
}

/** 本站分组当前倍率 + 各进货渠道（/rates/groups）。 */
export interface LocalGroupRate {
  group_id: number
  name: string
  platform: string
  status: string
  rate: number
  prev_rate: number | null
  rate_since: string | null
  account_count: number
  suppliers: SupplierGroupRate[]
}

export interface PassiveRow {
  account_id: number
  account_name: string
  platform: string
  /** 归属供应商，0 = 未关联（后端按 provider_accounts 现值解析） */
  provider_id: number
  /** 归属供应商名，'' = 未关联，前端渲染成「未归属」 */
  provider_name: string
  /** 本站分组名。空数组 = 未分组 */
  groups: string[]
  /** 窗口内成功请求数（usage_logs）；失败不计入，失败走 error_count */
  requests: number
  /** 成功请求数（usage_logs）；SLA 分子 */
  success_count: number
  /** SLA 口径失败数（已排除业务限制） */
  error_count: number
  /** 0–100；窗口内无样本为 null */
  sla: number | null
  duration_avg: number | null
  duration_p50: number | null
  duration_p90: number | null
  first_token_avg: number | null
  first_token_p50: number | null
  first_token_p90: number | null
  /** 输出吞吐；无耗时样本为 null */
  tokens_per_second: number | null
  /** 缓存命中率 0–100；无 token 样本为 null */
  cache_rate: number | null
  /** 窗口内有流量的时间桶；空桶不发，前端左补齐到 60 */
  timeline?: TimelinePoint[]
}

export interface TimelinePoint {
  t: string
  ok: number
  err: number
  duration_avg?: number | null
  duration_p50?: number | null
  duration_p90?: number | null
  first_token_avg?: number | null
  first_token_p50?: number | null
  first_token_p90?: number | null
  output_tokens?: number
  duration_ms_sum?: number
  input_tokens?: number
  cache_read_tokens?: number
  cache_creation_tokens?: number
}

export interface ProbeResult {
  id: number
  provider_id?: number | null
  account_id: number
  account_name: string
  platform: string
  model: string
  base_url: string
  source: string
  success: boolean
  status_code?: number | null
  ttft_ms?: number | null
  total_ms?: number | null
  error?: string | null
  created_at: string
}

export interface ProbeSummaryRow {
  account_id: number
  account_name: string
  platform: string
  /** 归属供应商，0 = 未关联 */
  provider_id: number
  /** 归属供应商名，'' = 未关联 */
  provider_name: string
  /** 本站分组名。空数组 = 未分组 */
  groups: string[]
  total: number
  success_count: number
  success_rate: number
  avg_ttft_ms?: number | null
  avg_total_ms?: number | null
  last_success?: boolean | null
  last_at?: string | null
}

// ---- 分组健康 ----

export interface HealthStateItem {
  account_id: number
  account_name: string
  provider_id?: number | null
  /** 归属供应商名，'' = 未关联 */
  provider_name?: string
  state: string // healthy|degraded|suspended|observing|recovering|disabled
  consecutive_failures: number
  consecutive_successes: number
  weight_percent: number
  cooldown_until?: string | null
  last_probe_at?: string | null
}

export interface HealthEventItem {
  id: number
  from_state: string
  to_state: string
  reason: string
  detail?: string | null
  created_at: string
}

export interface BalanceHistoryItem {
  id: number
  balance?: number | null
  today_cost?: number | null
  today_requests?: number | null
  today_tokens?: number | null
  rpm?: number | null
  tpm?: number | null
  source: string
  error?: string | null
  created_at: string
}
