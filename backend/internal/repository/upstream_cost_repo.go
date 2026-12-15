package repository

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"
)

// UpstreamKeyCost 上游某 key 某一天的真实成本。
type UpstreamKeyCost struct {
	ProviderID    int64
	UpstreamKeyID int64
	KeyName       string
	AccountID     *int64
	UsageDate     string // YYYY-MM-DD
	ActualCost    float64
	OfficialCost  float64
	Requests      int64
}

// UpstreamKeyMapping 上游 key ↔ 本站账号映射。
type UpstreamKeyMapping struct {
	ProviderID     int64
	UpstreamKeyID  int64
	KeyName        string
	KeyFingerprint string
	AccountID      *int64
	AccountName    string
	RateMultiplier *float64
	Status         string
	GroupName      string
}

// CostSyncState 供应商成本同步状态。
type CostSyncState struct {
	ProviderID   int64      `json:"provider_id"`
	LastSyncedAt *time.Time `json:"last_synced_at"`
	LastError    *string    `json:"last_error"`
	KeysTotal    int64      `json:"keys_total"`
	KeysMatched  int64      `json:"keys_matched"`
	BackfilledAt *time.Time `json:"backfilled_at"`
	// FinalizedThrough 成本已用逐日接口终结到哪一天（含，YYYY-MM-DD）；nil = 从未终结。
	// 只进不退：写入时与库中旧值取较大者。
	FinalizedThrough *string `json:"finalized_through"`
}

// UpstreamCostRepo 上游真实成本存储。
type UpstreamCostRepo struct {
	db *DB
}

// NewUpstreamCostRepo 创建 UpstreamCostRepo。
func NewUpstreamCostRepo(s *Store) *UpstreamCostRepo { return &UpstreamCostRepo{db: s.DB()} }

// UpsertCosts 按 (provider_id, upstream_key_id, usage_date) 幂等写入成本。
// 同一天重复采集合并而非追加，使定时同步与历史回补可共用一张表。
//
// 数值列一律只增不减（GREATEST）：上游的今日实扣、逐日用量都是查日志算出来的，
// 上游随时可能清日志——当天清了今日值会变小甚至归零，回补一个已清掉的日期会得到 0。
// 直接覆写会把已经采到的真实成本冲掉，而成本缺失会让利润虚高，比偏高更危险。
// 代价是上游合法的下调（退款/重算）不会反映，偏差方向是成本偏高，属于保守。
// 前提：上游与本站同时区（今日值的「今天」与 usage_date 是同一天）。
func (r *UpstreamCostRepo) UpsertCosts(ctx context.Context, costs []UpstreamKeyCost) error {
	if len(costs) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO upstream_key_costs
			(provider_id, upstream_key_id, key_name, account_id, usage_date, actual_cost, official_cost, requests, synced_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(provider_id, upstream_key_id, usage_date) DO UPDATE SET
			key_name      = excluded.key_name,
			account_id    = excluded.account_id,
			actual_cost   = GREATEST(excluded.actual_cost, upstream_key_costs.actual_cost),
			official_cost = GREATEST(excluded.official_cost, upstream_key_costs.official_cost),
			requests      = GREATEST(excluded.requests, upstream_key_costs.requests),
			synced_at     = excluded.synced_at`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()

	now := nowUTC()
	for _, c := range costs {
		if _, err := stmt.ExecContext(ctx, c.ProviderID, c.UpstreamKeyID, c.KeyName, c.AccountID,
			c.UsageDate, c.ActualCost, c.OfficialCost, c.Requests, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpsertMappings 幂等写入 key ↔ 账号映射。
func (r *UpstreamCostRepo) UpsertMappings(ctx context.Context, maps []UpstreamKeyMapping) error {
	if len(maps) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO upstream_key_map
			(provider_id, upstream_key_id, key_name, key_fingerprint, account_id, account_name, rate_multiplier, status, group_name, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(provider_id, upstream_key_id) DO UPDATE SET
			key_name        = excluded.key_name,
			key_fingerprint = CASE
				WHEN excluded.key_fingerprint IS NULL OR excluded.key_fingerprint = ''
				THEN upstream_key_map.key_fingerprint
				ELSE excluded.key_fingerprint
			END,
			account_id      = excluded.account_id,
			account_name    = excluded.account_name,
			rate_multiplier = excluded.rate_multiplier,
			status          = excluded.status,
			group_name      = excluded.group_name,
			updated_at      = excluded.updated_at`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()

	now := nowUTC()
	for _, m := range maps {
		if _, err := stmt.ExecContext(ctx, m.ProviderID, m.UpstreamKeyID, m.KeyName, m.KeyFingerprint,
			m.AccountID, m.AccountName, m.RateMultiplier, m.Status, m.GroupName, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// rateExpr 折 CNY 的倍率，非正值兜底为 1。
//
// 上游实扣以各站自己的计价单位入库（有的站 1R:10U，有的直接就是人民币），
// 而收益取自 usage_logs 恒为 CNY。不折算就是拿两种币种直接相减 —— 一个
// 1R:10U 的站会让成本虚高 10 倍，利润符号都能翻转。
//
// 兜底不用 COALESCE：列是 NOT NULL DEFAULT 1，真正的风险是被手工改成 0 或负数，
// 那会把成本整个抹平、利润凭空变好看，比报错更危险。
const rateExpr = `CASE WHEN p.recharge_rate > 0 THEN p.recharge_rate ELSE 1 END`

// settlementRateExpr 上游分组线下结算倍率（跑付结算覆盖），非正值兜底为 1。
const settlementRateExpr = `CASE WHEN c.settlement_rate > 0 THEN c.settlement_rate ELSE 1 END`

// actualCostExpr 自营站剔除 + 折 CNY 后的实扣求和表达式（三个聚合函数共用，口径必须一致）。
//
// 自营站的上游实扣是左手倒右手，不是真实支出，故置 0。用 CASE 置零而非 WHERE
// 过滤行：过滤会让账号从结果 map 里消失，StatsService 随即判成 CostMatched=false，
// 触发前端「成本不完整、利润被高估 ⚠」告警。自营站成本为 0 是有意为之，不是数据缺失。
const actualCostExpr = `COALESCE(SUM(CASE WHEN p.self_operated THEN 0
	ELSE c.actual_cost * (` + settlementRateExpr + `) * (` + rateExpr + `) END),0)`

// officialCostExpr 折 CNY 后的官价求和表达式。
//
// 官价不做自营剔除（它是对照口径，与「钱付给了谁」无关），但必须与实扣同币种
// 折算——两者要在同一张图上比较，混着单位画出来的「省了多少」是假的。
const officialCostExpr = `COALESCE(SUM(c.official_cost * (` + rateExpr + `)),0)`

// canonicalCostsSQL counts a real upstream key/day once across duplicate providers.
// Raw observations remain available for audit. Require matching site, platform,
// key ID, nonempty fingerprint and account mapping; missing identities stay separate.
// Attribute to the explicitly linked provider, retaining the largest observations
// so a stale collector or upstream log deletion cannot reduce recorded spending.
// Monitoring status never excludes historical costs.
const canonicalCostsSQL = `WITH observed_costs AS (
	SELECT c.*, p.platform AS identity_platform, RTRIM(p.base_url, '/') AS identity_site,
		CASE WHEN COALESCE(m.key_fingerprint, '') <> '' AND p.base_url <> ''
			THEN m.key_fingerprint ELSE 'row:' || c.id::text END AS identity_key,
		CASE WHEN pa.provider_id = c.provider_id THEN 0 ELSE 1 END AS ownership_rank
	FROM upstream_key_costs c
	JOIN providers p ON p.id = c.provider_id
	LEFT JOIN upstream_key_map m ON m.provider_id = c.provider_id
		AND m.upstream_key_id = c.upstream_key_id
		AND m.account_id IS NOT DISTINCT FROM c.account_id
	LEFT JOIN provider_accounts pa ON pa.account_id = c.account_id
	WHERE c.usage_date >= ? AND c.usage_date <= ?
), ranked_costs AS (
	SELECT *,
		MAX(actual_cost) OVER identity_window AS retained_actual_cost,
		MAX(official_cost) OVER identity_window AS retained_official_cost,
		MAX(requests) OVER identity_window AS retained_requests,
		ROW_NUMBER() OVER (PARTITION BY identity_platform, identity_site, identity_key,
			upstream_key_id, account_id, usage_date
			ORDER BY ownership_rank, actual_cost DESC, provider_id) AS copy_rank
	FROM observed_costs
	WINDOW identity_window AS (PARTITION BY identity_platform, identity_site, identity_key,
		upstream_key_id, account_id, usage_date)
), canonical_costs AS (
	SELECT rc.id, rc.provider_id, rc.upstream_key_id, rc.key_name, rc.account_id, rc.usage_date,
		rc.retained_actual_cost AS actual_cost, rc.retained_official_cost AS official_cost,
		rc.retained_requests AS requests, rc.synced_at,
		cg.group_name,
		CASE WHEN gs.settlement_rate > 0 THEN gs.settlement_rate ELSE 1 END AS settlement_rate
	FROM ranked_costs rc
	LEFT JOIN upstream_key_map km
		ON km.provider_id = rc.provider_id AND km.upstream_key_id = rc.upstream_key_id
	CROSS JOIN LATERAL (
		SELECT COALESCE(
			NULLIF(BTRIM(km.group_name), ''),
			(SELECT BTRIM(uc.upstream_group) FROM upstream_connections uc
			 WHERE uc.provider_id = rc.provider_id
			   AND uc.status = 'active'
			   AND BTRIM(uc.upstream_group) <> ''
			   AND (
			       (rc.upstream_key_id > 0 AND uc.upstream_key_id = rc.upstream_key_id)
			       OR (COALESCE(rc.account_id, km.account_id) IS NOT NULL AND uc.local_account_id = COALESCE(rc.account_id, km.account_id))
			   )
			 ORDER BY CASE WHEN uc.upstream_key_id = rc.upstream_key_id THEN 0 ELSE 1 END, uc.id DESC
			 LIMIT 1),
			''
		) AS group_name
	) cg
	LEFT JOIN upstream_group_settlements gs
		ON gs.provider_id = rc.provider_id AND gs.group_name = cg.group_name
	WHERE rc.copy_rank = 1
)
`

// AccountCost 账号在查询区间内的真实成本汇总。
type AccountCost struct {
	AccountID    int64
	ActualCost   float64
	OfficialCost float64
}

// CostByAccount 返回 [startDate, endDate] 内按本站账号汇总的真实成本（仅已匹配账号）。
// 日期为闭区间的 YYYY-MM-DD。自营站实扣计 0，见 actualCostExpr。
func (r *UpstreamCostRepo) CostByAccount(ctx context.Context, startDate, endDate string) (map[int64]AccountCost, error) {
	// JOIN 而非 LEFT JOIN：provider_id 有 FK CASCADE，孤儿行不存在
	rows, err := r.db.QueryContext(ctx, canonicalCostsSQL+`
		SELECT c.account_id, `+actualCostExpr+`, `+officialCostExpr+`
		FROM canonical_costs c
		JOIN providers p ON p.id = c.provider_id
		WHERE c.account_id IS NOT NULL
		GROUP BY c.account_id`, startDate, endDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]AccountCost)
	for rows.Next() {
		var c AccountCost
		if err := rows.Scan(&c.AccountID, &c.ActualCost, &c.OfficialCost); err != nil {
			return nil, err
		}
		out[c.AccountID] = c
	}
	return out, rows.Err()
}

// DailyCost 某一天的真实成本汇总。
type DailyCost struct {
	UsageDate    string
	ActualCost   float64
	OfficialCost float64
}

// CostByDay 返回 [startDate, endDate] 内按天汇总的真实成本（全部 key，含未匹配）。
// 自营站实扣计 0，见 actualCostExpr。
func (r *UpstreamCostRepo) CostByDay(ctx context.Context, startDate, endDate string) (map[string]DailyCost, error) {
	rows, err := r.db.QueryContext(ctx, canonicalCostsSQL+`
		SELECT c.usage_date, `+actualCostExpr+`, `+officialCostExpr+`
		FROM canonical_costs c
		JOIN providers p ON p.id = c.provider_id
		GROUP BY c.usage_date`, startDate, endDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]DailyCost)
	for rows.Next() {
		var d DailyCost
		// usage_date 是 DATE，pgx 返回 time.Time；对外仍是 YYYY-MM-DD 字符串。
		var usageDate time.Time
		if err := rows.Scan(&usageDate, &d.ActualCost, &d.OfficialCost); err != nil {
			return nil, err
		}
		d.UsageDate = usageDate.Format(dateLayout)
		out[d.UsageDate] = d
	}
	return out, rows.Err()
}

// ProviderCost 供应商在区间内的真实成本汇总。
type ProviderCost struct {
	ProviderID   int64
	ActualCost   float64
	OfficialCost float64
}

// CostByProvider 返回 [startDate, endDate] 内按供应商汇总的真实成本。
// 含未匹配到本站账号的 key，故供应商总额不等于其账号明细之和。
// 自营站实扣计 0，见 actualCostExpr。
func (r *UpstreamCostRepo) CostByProvider(ctx context.Context, startDate, endDate string) (map[int64]ProviderCost, error) {
	rows, err := r.db.QueryContext(ctx, canonicalCostsSQL+`
		SELECT c.provider_id, `+actualCostExpr+`, `+officialCostExpr+`
		FROM canonical_costs c
		JOIN providers p ON p.id = c.provider_id
		GROUP BY c.provider_id`, startDate, endDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]ProviderCost)
	for rows.Next() {
		var c ProviderCost
		if err := rows.Scan(&c.ProviderID, &c.ActualCost, &c.OfficialCost); err != nil {
			return nil, err
		}
		out[c.ProviderID] = c
	}
	return out, rows.Err()
}

// KeyCostRow 上游 key 成本明细（供应商详情展示）。
type KeyCostRow struct {
	UpstreamKeyID  int64    `json:"upstream_key_id"`
	KeyName        string   `json:"key_name"`
	GroupName      string   `json:"group_name"`
	AccountID      *int64   `json:"account_id"`
	AccountName    string   `json:"account_name"`
	RateMultiplier *float64 `json:"rate_multiplier"`
	SettlementRate float64  `json:"settlement_rate"`
	ActualCost     float64  `json:"actual_cost"`
	OfficialCost   float64  `json:"official_cost"`
	Matched        bool     `json:"matched"`
	// Revenue 本站经该 key 对应账号收到的钱，由服务层挂上；未匹配账号时为 nil。
	Revenue *float64 `json:"revenue"`
}

// KeyCosts 返回某供应商在区间内的 per-key 成本明细（按实扣降序）。
//
// 同样乘分组结算倍率并折 CNY：明细之和要能对上统计页的站点合计，两处口径必须一致。
// 这里不做自营剔除——本视图是「这个站的 key 各花了多少」，自营站也要看得见明细。
func (r *UpstreamCostRepo) KeyCosts(ctx context.Context, providerID int64, startDate, endDate string) ([]KeyCostRow, error) {
	rows, err := r.db.QueryContext(ctx, canonicalCostsSQL+`
		SELECT c.upstream_key_id, c.key_name, c.group_name, c.account_id,
		       COALESCE(m.account_name,''), m.rate_multiplier, c.settlement_rate,
		       COALESCE(SUM(c.actual_cost * (`+settlementRateExpr+`) * (`+rateExpr+`)),0) AS actual_cost_cny,
		       `+officialCostExpr+`
		FROM canonical_costs c
		JOIN providers p ON p.id = c.provider_id
		LEFT JOIN upstream_key_map m
		       ON m.provider_id = c.provider_id AND m.upstream_key_id = c.upstream_key_id
		WHERE c.provider_id = ?
		GROUP BY c.upstream_key_id, c.key_name, c.group_name, c.account_id, m.account_name, m.rate_multiplier, c.settlement_rate
		ORDER BY actual_cost_cny DESC`, startDate, endDate, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KeyCostRow
	for rows.Next() {
		var k KeyCostRow
		var accID sql.NullInt64
		var rate sql.NullFloat64
		if err := rows.Scan(&k.UpstreamKeyID, &k.KeyName, &k.GroupName, &accID, &k.AccountName, &rate,
			&k.SettlementRate, &k.ActualCost, &k.OfficialCost); err != nil {
			return nil, err
		}
		if accID.Valid {
			id := accID.Int64
			k.AccountID = &id
			k.Matched = true
		}
		if rate.Valid {
			v := rate.Float64
			k.RateMultiplier = &v
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// GroupSettlement 上游分组线下结算倍率配置行。
type GroupSettlement struct {
	ProviderID     int64     `json:"provider_id"`
	GroupName      string    `json:"group_name"`
	SettlementRate float64   `json:"settlement_rate"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// SetGroupSettlementRate 设置某上游站点某分组的结算倍率。
// rate 为 1（±1e-9）时删除覆盖记录回到默认 1，避免表内堆积无意义行。
func (r *UpstreamCostRepo) SetGroupSettlementRate(ctx context.Context, providerID int64, groupName string, rate float64) error {
	groupName = strings.TrimSpace(groupName)
	if groupName == "" {
		return fmt.Errorf("group_name 不能为空")
	}
	if !(rate > 0) || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return fmt.Errorf("settlement_rate 须为正数")
	}
	if math.Abs(rate-1) <= 1e-9 {
		_, err := r.db.ExecContext(ctx,
			`DELETE FROM upstream_group_settlements WHERE provider_id = ? AND group_name = ?`,
			providerID, groupName)
		return err
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO upstream_group_settlements (provider_id, group_name, settlement_rate, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(provider_id, group_name) DO UPDATE SET
			settlement_rate = excluded.settlement_rate,
			updated_at      = excluded.updated_at`,
		providerID, groupName, rate, nowUTC())
	return err
}

// ProviderGroupSettlements 返回指定供应商下全部已配置的分组结算倍率。
func (r *UpstreamCostRepo) ProviderGroupSettlements(ctx context.Context, providerID int64) ([]GroupSettlement, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT provider_id, group_name, settlement_rate, updated_at
		FROM upstream_group_settlements
		WHERE provider_id = ?
		ORDER BY lower(group_name), group_name`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]GroupSettlement, 0)
	for rows.Next() {
		var item GroupSettlement
		if err := rows.Scan(&item.ProviderID, &item.GroupName, &item.SettlementRate, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if item.SettlementRate <= 0 {
			item.SettlementRate = 1
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GroupSettlementRates 返回 provider_id → group_name → settlement_rate 映射（providerID 为 nil 时查全表）。
func (r *UpstreamCostRepo) GroupSettlementRates(ctx context.Context, providerID *int64) (map[int64]map[string]float64, error) {
	query := `SELECT provider_id, group_name, settlement_rate FROM upstream_group_settlements`
	var args []any
	if providerID != nil {
		query += ` WHERE provider_id = ?`
		args = append(args, *providerID)
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]map[string]float64)
	for rows.Next() {
		var pid int64
		var group string
		var rate float64
		if err := rows.Scan(&pid, &group, &rate); err != nil {
			return nil, err
		}
		if rate <= 0 {
			continue
		}
		if out[pid] == nil {
			out[pid] = make(map[string]float64)
		}
		out[pid][group] = rate
	}
	return out, rows.Err()
}

// MappedGroupHit 成本映射里「已匹配到本站账号」的一行。
type MappedGroupHit struct {
	AccountID   int64
	AccountName string
}

// MappedAccountsByGroup 上次成本同步留下的「上游分组 → 本站账号」。
// 只认有 group_name 且已匹配到账号的行；旧数据没分组名的不会出现。
func (r *UpstreamCostRepo) MappedAccountsByGroup(ctx context.Context, providerID int64) (map[string][]MappedGroupHit, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT group_name, account_id, COALESCE(account_name,'')
		FROM upstream_key_map
		WHERE provider_id = ? AND account_id IS NOT NULL AND COALESCE(group_name,'') <> ''
		ORDER BY group_name, account_id`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]MappedGroupHit{}
	seen := map[string]map[int64]struct{}{}
	for rows.Next() {
		var group string
		var accID int64
		var accName string
		if err := rows.Scan(&group, &accID, &accName); err != nil {
			return nil, err
		}
		if seen[group] == nil {
			seen[group] = map[int64]struct{}{}
		}
		if _, ok := seen[group][accID]; ok {
			continue
		}
		seen[group][accID] = struct{}{}
		out[group] = append(out[group], MappedGroupHit{AccountID: accID, AccountName: accName})
	}
	return out, rows.Err()
}

// KeyFingerprints 返回该供应商已落库的 upstream_key_id → sha256 指纹。
// 成本同步用它跳过已揭过的 token，避免每轮 POST /api/token/{id}/key 撞限流。
func (r *UpstreamCostRepo) KeyFingerprints(ctx context.Context, providerID int64) (map[int64]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT upstream_key_id, key_fingerprint
		FROM upstream_key_map
		WHERE provider_id = ? AND COALESCE(key_fingerprint,'') <> ''`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var fp string
		if err := rows.Scan(&id, &fp); err != nil {
			return nil, err
		}
		out[id] = fp
	}
	return out, rows.Err()
}

func (r *UpstreamCostRepo) SaveSyncState(ctx context.Context, st CostSyncState) error {
	var syncedAt any
	if st.LastSyncedAt != nil {
		syncedAt = st.LastSyncedAt.UTC().Format(time.RFC3339)
	}
	var backfilledAt any
	if st.BackfilledAt != nil {
		backfilledAt = st.BackfilledAt.UTC().Format(time.RFC3339)
	}
	var finalized any
	if st.FinalizedThrough != nil && *st.FinalizedThrough != "" {
		finalized = *st.FinalizedThrough
	}
	// finalized_through 用 GREATEST 只进不退（PG 的 GREATEST 忽略 NULL）
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO cost_sync_state
			(provider_id, last_synced_at, last_error, keys_total, keys_matched, backfilled_at, finalized_through, updated_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(provider_id) DO UPDATE SET
			last_synced_at    = excluded.last_synced_at,
			last_error        = excluded.last_error,
			keys_total        = excluded.keys_total,
			keys_matched      = excluded.keys_matched,
			backfilled_at     = COALESCE(excluded.backfilled_at, cost_sync_state.backfilled_at),
			finalized_through = GREATEST(excluded.finalized_through, cost_sync_state.finalized_through),
			updated_at        = excluded.updated_at`,
		st.ProviderID, syncedAt, st.LastError, st.KeysTotal, st.KeysMatched, backfilledAt, finalized, nowUTC())
	return err
}

// AdvanceFinalized 把已终结日期推进到 date（只进不退），供逐日回补记断点：
// 回补被超时打断时，下一轮从断点继续，而不是每轮从窗口起点重来、永远补不完。
func (r *UpstreamCostRepo) AdvanceFinalized(ctx context.Context, providerID int64, date string) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO cost_sync_state (provider_id, finalized_through, updated_at)
		VALUES (?,?,?)
		ON CONFLICT(provider_id) DO UPDATE SET
			finalized_through = GREATEST(excluded.finalized_through, cost_sync_state.finalized_through),
			updated_at        = excluded.updated_at`,
		providerID, date, nowUTC())
	return err
}

// SyncStates 返回所有供应商的同步状态。
func (r *UpstreamCostRepo) SyncStates(ctx context.Context) (map[int64]CostSyncState, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT provider_id, last_synced_at, last_error, keys_total, keys_matched, backfilled_at, finalized_through
		FROM cost_sync_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]CostSyncState)
	for rows.Next() {
		var st CostSyncState
		var syncedAt, backfilledAt, finalized sql.NullTime
		var errStr sql.NullString
		if err := rows.Scan(&st.ProviderID, &syncedAt, &errStr, &st.KeysTotal, &st.KeysMatched, &backfilledAt, &finalized); err != nil {
			return nil, err
		}
		if finalized.Valid {
			d := finalized.Time.Format(dateLayout)
			st.FinalizedThrough = &d
		}
		st.LastSyncedAt = timePtr(syncedAt)
		if errStr.Valid {
			e := errStr.String
			st.LastError = &e
		}
		st.BackfilledAt = timePtr(backfilledAt)
		out[st.ProviderID] = st
	}
	return out, rows.Err()
}

// NeedsBackfill 返回尚未完成历史回补的供应商 id 集合。
func (r *UpstreamCostRepo) NeedsBackfill(ctx context.Context, providerIDs []int64) (map[int64]bool, error) {
	out := make(map[int64]bool, len(providerIDs))
	for _, id := range providerIDs {
		out[id] = true
	}
	if len(providerIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(providerIDs))
	args := make([]any, len(providerIDs))
	for i, id := range providerIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(
		`SELECT provider_id FROM cost_sync_state WHERE backfilled_at IS NOT NULL AND provider_id IN (%s)`,
		strings.Join(placeholders, ","))
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = false
	}
	return out, rows.Err()
}

// DeleteOlderThan 清理 date 之前的成本记录，返回删除行数。
func (r *UpstreamCostRepo) DeleteOlderThan(ctx context.Context, beforeDate string) (int64, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM upstream_key_costs WHERE usage_date < ?`, beforeDate)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
