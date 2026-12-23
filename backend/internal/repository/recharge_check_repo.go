package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// 对账记录状态（upstream_recharge_checks.status）。
const (
	CheckStatusOK               = "ok"
	CheckStatusDeduction        = "deduction"         // 本期变化 < −容差：不明扣减
	CheckStatusUnrecordedCredit = "unrecorded_credit" // 本期变化 > +容差：未登记入账（提示）
	CheckStatusGap              = "gap"               // 数据中断，从本点重新起算
)

// RechargeCheck 一次按间隔的对账（金额为上游计价单位）。
type RechargeCheck struct {
	ID           int64
	RechargeID   int64
	ProviderID   int64 // 只读：经 upstream_recharges 关联得到
	CheckpointAt time.Time
	SnapshotID   int64     // 本次取值的快照，下次从它续算
	SnapshotAt   time.Time // 该快照的时刻
	Theoretical  float64
	Actual       float64
	PeriodSpend  float64
	Diff         float64 // 实际 − 理论（自起算点累计）
	PeriodChange float64 // 本次差额 − 上次差额
	Status       string
	Acked        bool
	Note         string
	NotifiedAt   *time.Time
}

// RechargeCheckStats 一笔充值的对账汇总。
type RechargeCheckStats struct {
	Total            int
	OpenDeductions   int     // 未确认的不明扣减次数
	DeductionTotal   float64 // 不明扣减合计（正数）
	UnrecordedCredit float64 // 未登记入账合计
	OpenUnrecorded   int     // 未确认入账的未登记入账次数
}

const checkCols = `c.id, c.recharge_id, r.provider_id, c.checkpoint_at, c.snapshot_id, c.snapshot_at, c.theoretical_balance,
	c.actual_balance, c.period_spend, c.diff, c.period_change, c.status, c.acked, c.note, c.notified_at`

const checkFrom = ` FROM upstream_recharge_checks c JOIN upstream_recharges r ON r.id = c.recharge_id `

func scanCheck(row interface{ Scan(...any) error }) (*RechargeCheck, error) {
	var c RechargeCheck
	var notified sql.NullTime
	if err := row.Scan(&c.ID, &c.RechargeID, &c.ProviderID, &c.CheckpointAt, &c.SnapshotID, &c.SnapshotAt,
		&c.Theoretical, &c.Actual, &c.PeriodSpend, &c.Diff, &c.PeriodChange, &c.Status, &c.Acked, &c.Note, &notified); err != nil {
		return nil, err
	}
	if notified.Valid {
		t := notified.Time
		c.NotifiedAt = &t
	}
	return &c, nil
}

func (r *RechargeRepo) queryChecks(ctx context.Context, tail string, args ...any) ([]RechargeCheck, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+checkCols+checkFrom+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RechargeCheck
	for rows.Next() {
		c, err := scanCheck(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// InsertChecks 幂等写入对账记录（同一充值同一对账点只保留首次结论）。
//
// 带 updated_at 条件：计算期间用户改了这笔充值（会清空到账结果与对账记录），
// 按旧起算点算出的记录不能写进新版本；写不进去的下一轮按新版本重算。
func (r *RechargeRepo) InsertChecks(ctx context.Context, rechargeID int64, seenUpdatedAt time.Time, checks []RechargeCheck) error {
	for _, c := range checks {
		if _, err := r.db.ExecContext(ctx, `
			INSERT INTO upstream_recharge_checks (recharge_id, checkpoint_at, snapshot_id, snapshot_at, theoretical_balance,
				actual_balance, period_spend, diff, period_change, status)
			SELECT ?,?,?,?,?,?,?,?,?,?
			WHERE EXISTS (SELECT 1 FROM upstream_recharges WHERE id = ? AND updated_at = ?)
			ON CONFLICT (recharge_id, checkpoint_at) DO NOTHING`,
			rechargeID, c.CheckpointAt.UTC(), c.SnapshotID, c.SnapshotAt.UTC(), c.Theoretical,
			c.Actual, c.PeriodSpend, c.Diff, c.PeriodChange, c.Status, rechargeID, seenUpdatedAt); err != nil {
			return err
		}
	}
	return nil
}

// DeleteChecksAfter 删除站点内早于 occurredBefore 的充值、取值快照晚于 after 的对账记录：
// 补登或改时间后识别出新台阶，更早那笔充值越过台阶的对账已不成立。
func (r *RechargeRepo) DeleteChecksAfter(ctx context.Context, providerID int64, occurredBefore, after time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		DELETE FROM upstream_recharge_checks c
		USING upstream_recharges r
		WHERE r.id = c.recharge_id AND r.provider_id = ? AND r.occurred_at < ? AND c.snapshot_at > ?`,
		providerID, occurredBefore.UTC(), after.UTC())
	return err
}

// LastCheck 返回一笔充值最新的对账记录；没有时返回 nil。
func (r *RechargeRepo) LastCheck(ctx context.Context, rechargeID int64) (*RechargeCheck, error) {
	list, err := r.queryChecks(ctx, `WHERE c.recharge_id = ? ORDER BY c.checkpoint_at DESC LIMIT 1`, rechargeID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// ListChecks 返回一笔充值最近 limit 条对账记录（新的在前）。
func (r *RechargeRepo) ListChecks(ctx context.Context, rechargeID int64, limit int) ([]RechargeCheck, error) {
	return r.queryChecks(ctx, `WHERE c.recharge_id = ? ORDER BY c.checkpoint_at DESC LIMIT ?`, rechargeID, limit)
}

// CheckStatsByRecharge 返回站点各笔充值的对账汇总。
func (r *RechargeRepo) CheckStatsByRecharge(ctx context.Context, providerID int64) (map[int64]RechargeCheckStats, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT c.recharge_id, COUNT(*),
			COUNT(*) FILTER (WHERE c.status = ? AND NOT c.acked),
			COALESCE(SUM(-c.period_change) FILTER (WHERE c.status = ?), 0),
			COALESCE(SUM(c.period_change) FILTER (WHERE c.status = ?), 0),
			COUNT(*) FILTER (WHERE c.status = ? AND NOT c.acked)
		`+checkFrom+` WHERE r.provider_id = ? GROUP BY c.recharge_id`,
		CheckStatusDeduction, CheckStatusDeduction, CheckStatusUnrecordedCredit, CheckStatusUnrecordedCredit, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]RechargeCheckStats)
	for rows.Next() {
		var id int64
		var s RechargeCheckStats
		if err := rows.Scan(&id, &s.Total, &s.OpenDeductions, &s.DeductionTotal, &s.UnrecordedCredit, &s.OpenUnrecorded); err != nil {
			return nil, err
		}
		out[id] = s
	}
	return out, rows.Err()
}

// OpenDeductionCounts 返回 provider_id → 未确认的不明扣减次数（列表角标）。
func (r *RechargeRepo) OpenDeductionCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT r.provider_id, COUNT(*)`+checkFrom+`
		WHERE c.status = ? AND NOT c.acked GROUP BY r.provider_id`, CheckStatusDeduction)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]int)
	for rows.Next() {
		var pid int64
		var n int
		if err := rows.Scan(&pid, &n); err != nil {
			return nil, err
		}
		out[pid] = n
	}
	return out, rows.Err()
}

// UnnotifiedDeductions 返回站点在 before 之前、尚未进入汇总且未被确认的不明扣减（按时间升序）。
func (r *RechargeRepo) UnnotifiedDeductions(ctx context.Context, providerID int64, before time.Time) ([]RechargeCheck, error) {
	return r.queryChecks(ctx, `WHERE r.provider_id = ? AND c.status = ? AND NOT c.acked AND c.notified_at IS NULL AND c.checkpoint_at < ?
		ORDER BY c.checkpoint_at ASC`, providerID, CheckStatusDeduction, before.UTC())
}

// ClaimCheckNotified 抢占对账记录的汇总锁存（比较并交换），返回 true 才应写进汇总。
func (r *RechargeRepo) ClaimCheckNotified(ctx context.Context, id int64) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE upstream_recharge_checks SET notified_at = ? WHERE id = ? AND notified_at IS NULL`,
		nowUTC(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// GetCheck 按 ID 查询（带所属站点）。
func (r *RechargeRepo) GetCheck(ctx context.Context, id int64) (*RechargeCheck, error) {
	c, err := scanCheck(r.db.QueryRowContext(ctx, `SELECT `+checkCols+checkFrom+`WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// AckCheck 确认一条对账记录（附备注）：不明扣减 = 已核实，未登记入账 = 确认入账。
func (r *RechargeRepo) AckCheck(ctx context.Context, id int64, note string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE upstream_recharge_checks SET acked = TRUE, note = ? WHERE id = ?`, note, id)
	return affectedOne(res, err)
}
