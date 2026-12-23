package repository

import (
	"context"
	"database/sql"
	"time"
)

// AccountUpstreamGroup 本站账号在某供应商下走的上游分组。
type AccountUpstreamGroup struct {
	AccountID  int64
	ProviderID int64
	// GroupName 上游分组名；空串 = 账号已关联该供应商，但还不知道它走哪个分组。
	GroupName string
	// KeyRate 成本同步时读到的上游 key 计费倍率（含上游给的专属倍率；没有专属价时就是当时的分组倍率）；
	// nil = 成本同步没拿到。KeyRateAt 是读到它的时刻：分组在那之后调过价时，这个倍率已经过期。
	KeyRate   *float64
	KeyRateAt time.Time
}

// keyMapFreshness 同一供应商下，比最新一行旧这么多的 key 映射视为已失效。
// 成本同步每轮把当前全部 key 重写一遍 updated_at，上游已删除的 key 不会再被写到，
// 它留下的「账号 → 分组」是过期关系；按供应商各自的最新时刻比较，暂停同步的站点不受影响。
const keyMapFreshness = `INTERVAL '1 day'`

// AccountUpstreamGroups 返回「本站账号 → 供应商 + 上游分组」的全部关系（分组倍率总览用）。
//
// 口径与成本归组（canonicalCostsSQL）一致，三个来源按可信度依次补位：
//  1. upstream_key_map：成本同步按 key 指纹匹配出的账号与分组，带 key 的实际倍率；
//  2. upstream_connections：自动建号 / 关联已有资源时登记的对接记录，仅在 1 没有该账号时补位
//     （key 在上游被挪过分组时，以 key 的现状为准）；
//  3. provider_accounts：只知道账号归属哪个供应商，分组未知（GroupName 为空），仅在前两者都没有该账号时补位。
//
// 同一个上游站点被登记成两个供应商时，同一把 key 会在两边都匹配到同一个账号。
// 与成本归并同理，以 provider_accounts 的显式归属为准：归属方有记录就只留归属方的，
// 否则保留匹配到的那一方——不能让一个账号在两家供应商下各算一次。
func (r *UpstreamCostRepo) AccountUpstreamGroups(ctx context.Context) ([]AccountUpstreamGroup, error) {
	rows, err := r.db.QueryContext(ctx, `
		WITH fresh_keys AS (
			SELECT m.account_id, m.provider_id, BTRIM(m.group_name) AS group_name, m.rate_multiplier, m.updated_at
			FROM upstream_key_map m
			WHERE m.account_id IS NOT NULL AND BTRIM(COALESCE(m.group_name, '')) <> ''
			  AND m.updated_at >= (SELECT MAX(x.updated_at) FROM upstream_key_map x WHERE x.provider_id = m.provider_id) - `+keyMapFreshness+`
		), known AS (
			SELECT account_id, provider_id, group_name, MAX(rate_multiplier) AS key_rate, MAX(updated_at) AS key_rate_at
			FROM fresh_keys GROUP BY account_id, provider_id, group_name
			UNION ALL
			SELECT DISTINCT uc.local_account_id, uc.provider_id, BTRIM(uc.upstream_group), NULL::double precision, NULL::timestamptz
			FROM upstream_connections uc
			WHERE uc.status = 'active' AND uc.local_account_id > 0 AND BTRIM(uc.upstream_group) <> ''
			  AND NOT EXISTS (SELECT 1 FROM fresh_keys k
			      WHERE k.account_id = uc.local_account_id AND k.provider_id = uc.provider_id)
		)
		SELECT k.account_id, k.provider_id, k.group_name, k.key_rate, k.key_rate_at
		FROM known k
		LEFT JOIN provider_accounts pa ON pa.account_id = k.account_id
		WHERE pa.provider_id IS NULL OR pa.provider_id = k.provider_id
		   OR NOT EXISTS (SELECT 1 FROM known o WHERE o.account_id = k.account_id AND o.provider_id = pa.provider_id)
		UNION ALL
		SELECT pa.account_id, pa.provider_id, '', NULL::double precision, NULL::timestamptz
		FROM provider_accounts pa
		WHERE NOT EXISTS (SELECT 1 FROM known k WHERE k.account_id = pa.account_id)
		ORDER BY 1, 2, 3`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccountUpstreamGroup
	for rows.Next() {
		var a AccountUpstreamGroup
		var rate sql.NullFloat64
		var rateAt sql.NullTime
		if err := rows.Scan(&a.AccountID, &a.ProviderID, &a.GroupName, &rate, &rateAt); err != nil {
			return nil, err
		}
		if rate.Valid && rate.Float64 > 0 && rateAt.Valid {
			v := rate.Float64
			a.KeyRate, a.KeyRateAt = &v, rateAt.Time
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
