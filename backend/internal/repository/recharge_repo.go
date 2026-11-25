package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// UpstreamRecharge 人工登记的一笔上游充值，附到账核对结果（对账任务回填）。
type UpstreamRecharge struct {
	ID               int64
	ProviderID       int64
	PaidCNY          float64   // 实付人民币
	CreditedExpected float64   // 上游承诺到账额度（上游计价单位）
	OccurredAt       time.Time // 充值时刻
	Note             string
	Operator         string
	AlertedAt        *time.Time // 到账异常已进入每日汇总
	CreatedAt        time.Time
	UpdatedAt        time.Time

	Arrival *RechargeArrival // nil = 尚未识别到到账
}

// RechargeArrival 到账台阶：Before 为台阶前一点，Anchor 为台阶后一点（理论余额起算点）。
type RechargeArrival struct {
	BeforeAt         time.Time
	BalanceBefore    float64
	CreditedActual   float64 // Δ余额 + 期间消耗
	ArrivedAt        time.Time
	AnchorBalance    float64
	AnchorSnapshotID int64
}

// RechargeParams 新建/修改充值参数（校验在 handler 边界完成）。
type RechargeParams struct {
	PaidCNY          float64
	CreditedExpected float64
	OccurredAt       time.Time
	Note             string
	Operator         string
}

// RechargeRepo 上游充值与对账记录存储。
type RechargeRepo struct {
	db *DB
}

// NewRechargeRepo 创建 RechargeRepo。
func NewRechargeRepo(s *Store) *RechargeRepo { return &RechargeRepo{db: s.DB()} }

const rechargeCols = `id, provider_id, paid_cny, credited_expected, occurred_at, note, operator, alerted_at, created_at, updated_at,
	before_at, balance_before, credited_actual, arrived_at, anchor_balance, anchor_snapshot_id`

func scanRecharge(row interface{ Scan(...any) error }) (*UpstreamRecharge, error) {
	var r UpstreamRecharge
	var alerted, beforeAt, arrivedAt sql.NullTime
	var balBefore, credited, anchorBal sql.NullFloat64
	var anchorID sql.NullInt64
	if err := row.Scan(&r.ID, &r.ProviderID, &r.PaidCNY, &r.CreditedExpected, &r.OccurredAt,
		&r.Note, &r.Operator, &alerted, &r.CreatedAt, &r.UpdatedAt,
		&beforeAt, &balBefore, &credited, &arrivedAt, &anchorBal, &anchorID); err != nil {
		return nil, err
	}
	if alerted.Valid {
		t := alerted.Time
		r.AlertedAt = &t
	}
	if arrivedAt.Valid && anchorID.Valid {
		r.Arrival = &RechargeArrival{
			BeforeAt: beforeAt.Time, BalanceBefore: balBefore.Float64, CreditedActual: credited.Float64,
			ArrivedAt: arrivedAt.Time, AnchorBalance: anchorBal.Float64, AnchorSnapshotID: anchorID.Int64,
		}
	}
	return &r, nil
}

func (r *RechargeRepo) queryRecharges(ctx context.Context, where string, args ...any) ([]UpstreamRecharge, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+rechargeCols+` FROM upstream_recharges `+where+` ORDER BY occurred_at ASC, id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UpstreamRecharge
	for rows.Next() {
		rc, err := scanRecharge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rc)
	}
	return out, rows.Err()
}

// ListRecharges 返回站点全部充值（按充值时间升序，对账依赖此顺序）。
func (r *RechargeRepo) ListRecharges(ctx context.Context, providerID int64) ([]UpstreamRecharge, error) {
	return r.queryRecharges(ctx, `WHERE provider_id = ?`, providerID)
}

// ListAllRecharges 返回全部站点的充值（列表角标统计用，表很小）。
func (r *RechargeRepo) ListAllRecharges(ctx context.Context) ([]UpstreamRecharge, error) {
	return r.queryRecharges(ctx, ``)
}

// GetRecharge 按 ID 查询。
func (r *RechargeRepo) GetRecharge(ctx context.Context, id int64) (*UpstreamRecharge, error) {
	rc, err := scanRecharge(r.db.QueryRowContext(ctx, `SELECT `+rechargeCols+` FROM upstream_recharges WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return rc, err
}

// CreateRecharge 登记一笔充值。
func (r *RechargeRepo) CreateRecharge(ctx context.Context, providerID int64, p RechargeParams) (*UpstreamRecharge, error) {
	var id int64
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO upstream_recharges (provider_id, paid_cny, credited_expected, occurred_at, note, operator)
		VALUES (?,?,?,?,?,?) RETURNING id`,
		providerID, p.PaidCNY, p.CreditedExpected, p.OccurredAt.UTC(), p.Note, p.Operator).Scan(&id)
	if err != nil {
		return nil, err
	}
	return r.GetRecharge(ctx, id)
}

// UpdateRecharge 修改一笔充值。
//
// 只有应到额度或充值时间变了，到账结论才会变：此时同一事务里清空到账结果、告警锁存并删除对账记录，
// 下一轮对账重算（到账识别不限 48h，旧充值也能重新识别）。只改付款额 / 备注时保留到账与对账记录。
func (r *RechargeRepo) UpdateRecharge(ctx context.Context, id int64, p RechargeParams) (*UpstreamRecharge, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var expected float64
	var occurred time.Time
	err = tx.QueryRowContext(ctx, `SELECT credited_expected, occurred_at FROM upstream_recharges WHERE id = ? FOR UPDATE`, id).
		Scan(&expected, &occurred)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	at := p.OccurredAt.UTC().Truncate(time.Microsecond) // PG TIMESTAMPTZ 精度为微秒
	if expected == p.CreditedExpected && occurred.Equal(at) {
		if _, err := tx.ExecContext(ctx, `UPDATE upstream_recharges SET paid_cny = ?, note = ?, updated_at = ? WHERE id = ?`,
			p.PaidCNY, p.Note, nowUTC(), id); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return r.GetRecharge(ctx, id)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE upstream_recharges
		SET paid_cny = ?, credited_expected = ?, occurred_at = ?, note = ?, alerted_at = NULL, updated_at = ?,
			before_at = NULL, balance_before = NULL, credited_actual = NULL, arrived_at = NULL,
			anchor_balance = NULL, anchor_snapshot_id = NULL
		WHERE id = ?`,
		p.PaidCNY, p.CreditedExpected, at, p.Note, nowUTC(), id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM upstream_recharge_checks WHERE recharge_id = ?`, id); err != nil {
		return nil, fmt.Errorf("清空对账记录: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetRecharge(ctx, id)
}

// DeleteRecharge 删除一笔充值（对账记录级联删除）。
func (r *RechargeRepo) DeleteRecharge(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM upstream_recharges WHERE id = ?`, id)
	return affectedOne(res, err)
}

// SetArrival 回填到账结果（比较并交换）：识别期间用户改了这笔充值（updated_at 变化）则放弃，返回 false。
func (r *RechargeRepo) SetArrival(ctx context.Context, id int64, seenUpdatedAt time.Time, a RechargeArrival) (bool, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE upstream_recharges
		SET before_at = ?, balance_before = ?, credited_actual = ?, arrived_at = ?, anchor_balance = ?, anchor_snapshot_id = ?
		WHERE id = ? AND updated_at = ? AND arrived_at IS NULL`,
		a.BeforeAt.UTC(), a.BalanceBefore, a.CreditedActual, a.ArrivedAt.UTC(), a.AnchorBalance, a.AnchorSnapshotID,
		id, seenUpdatedAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ClaimRechargeAlert 抢占到账异常的汇总锁存（比较并交换），返回 true 才应写进汇总。
//
// 条件含 alerted_at IS NULL：两轮汇总并发时只有一方计入；
// 条件含 updated_at：判定之后用户改了这笔充值（会清空锁存），旧结论不能占住新版本的锁存。
func (r *RechargeRepo) ClaimRechargeAlert(ctx context.Context, id int64, seenUpdatedAt time.Time) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE upstream_recharges SET alerted_at = ?
		WHERE id = ? AND alerted_at IS NULL AND updated_at = ?`, nowUTC(), id, seenUpdatedAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ProvidersWithRecharges 返回登记过充值的站点 ID（每日汇总只看这些站点）。
func (r *RechargeRepo) ProvidersWithRecharges(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT provider_id FROM upstream_recharges ORDER BY provider_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// affectedOne 把「影响 0 行」转成 ErrNotFound，让调用方回 404 而非静默成功。
func affectedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
