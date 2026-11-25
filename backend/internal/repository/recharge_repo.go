package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// 余额异动类型（upstream_balance_events.kind）。
const (
	BalanceEventCredit     = "credit"      // 入账：I 上涨
	BalanceEventDeduction  = "deduction"   // 不明扣减：I 下降且累计消耗未回退
	BalanceEventStatsReset = "stats_reset" // 上游累计消耗回退（统计被清），提示性
)

// 余额异动状态。
const (
	BalanceEventOpen  = "open"
	BalanceEventAcked = "acked"
)

// UpstreamRecharge 人工登记的一笔上游充值。
type UpstreamRecharge struct {
	ID               int64
	ProviderID       int64
	PaidCNY          float64   // 实付人民币
	CreditedExpected float64   // 上游承诺到账额度（上游计价单位）
	OccurredAt       time.Time // 充值时刻
	Note             string
	Operator         string
	AlertedAt        *time.Time // 到账异常告警锁存
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// RechargeParams 新建/修改充值参数（校验在 handler 边界完成）。
type RechargeParams struct {
	PaidCNY          float64
	CreditedExpected float64
	OccurredAt       time.Time
	Note             string
	Operator         string
}

// BalanceEvent 从快照序列检测出的一次余额异动。金额与前后值均为上游计价单位。
type BalanceEvent struct {
	ID             int64
	ProviderID     int64
	Kind           string
	Amount         float64 // 恒为正
	BalanceBefore  float64
	BalanceAfter   float64
	ConsumedBefore float64
	ConsumedAfter  float64
	FromAt         time.Time
	ToAt           time.Time
	ToSnapshotID   int64
	Status         string
	Note           string
	NotifiedAt     *time.Time
	CreatedAt      time.Time
}

// RechargeRepo 上游充值与余额异动存储。
type RechargeRepo struct {
	db *DB
}

// NewRechargeRepo 创建 RechargeRepo。
func NewRechargeRepo(s *Store) *RechargeRepo { return &RechargeRepo{db: s.DB()} }

// ---- 充值 ----

const rechargeCols = `id, provider_id, paid_cny, credited_expected, occurred_at, note, operator, alerted_at, created_at, updated_at`

func scanRecharge(row interface{ Scan(...any) error }) (*UpstreamRecharge, error) {
	var r UpstreamRecharge
	var alerted sql.NullTime
	if err := row.Scan(&r.ID, &r.ProviderID, &r.PaidCNY, &r.CreditedExpected, &r.OccurredAt,
		&r.Note, &r.Operator, &alerted, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	if alerted.Valid {
		t := alerted.Time
		r.AlertedAt = &t
	}
	return &r, nil
}

// ListRecharges 返回站点全部充值（按充值时间升序，匹配算法依赖此顺序）。
func (r *RechargeRepo) ListRecharges(ctx context.Context, providerID int64) ([]UpstreamRecharge, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+rechargeCols+` FROM upstream_recharges
		WHERE provider_id = ? ORDER BY occurred_at ASC, id ASC`, providerID)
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

// UpdateRecharge 修改一笔充值。金额/时间变了，到账结论随之变化，因此清掉告警锁存重新判定。
func (r *RechargeRepo) UpdateRecharge(ctx context.Context, id int64, p RechargeParams) (*UpstreamRecharge, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE upstream_recharges
		SET paid_cny = ?, credited_expected = ?, occurred_at = ?, note = ?, alerted_at = NULL, updated_at = ?
		WHERE id = ?`,
		p.PaidCNY, p.CreditedExpected, p.OccurredAt.UTC(), p.Note, nowUTC(), id)
	if err := affectedOne(res, err); err != nil {
		return nil, err
	}
	return r.GetRecharge(ctx, id)
}

// DeleteRecharge 删除一笔充值（自己给自己记的账，记错直接删，不做冲正）。
func (r *RechargeRepo) DeleteRecharge(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM upstream_recharges WHERE id = ?`, id)
	return affectedOne(res, err)
}

// ClaimRechargeAlert 抢占到账异常告警锁存（比较并交换），返回 true 才应发送。
//
// 条件含 alerted_at IS NULL：定时同步与手动刷新可能同时跑同一站点，只有先写成功的一方发；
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

// ---- 余额异动 ----

const balanceEventCols = `id, provider_id, kind, amount, balance_before, balance_after, consumed_before, consumed_after,
	from_at, to_at, to_snapshot_id, status, note, notified_at, created_at`

func scanBalanceEvent(row interface{ Scan(...any) error }) (*BalanceEvent, error) {
	var e BalanceEvent
	var notified sql.NullTime
	if err := row.Scan(&e.ID, &e.ProviderID, &e.Kind, &e.Amount, &e.BalanceBefore, &e.BalanceAfter,
		&e.ConsumedBefore, &e.ConsumedAfter, &e.FromAt, &e.ToAt, &e.ToSnapshotID,
		&e.Status, &e.Note, &notified, &e.CreatedAt); err != nil {
		return nil, err
	}
	if notified.Valid {
		t := notified.Time
		e.NotifiedAt = &t
	}
	return &e, nil
}

// InsertEvent 幂等写入一条异动；同一 (站点, 快照) 已存在时返回 inserted=false。
// 幂等键不含类型：类型判定依赖容差，改容差后重算同一台阶只保留首次结论。
// 入账事件不是异常，直接以 acked 落库，不进「未确认异常」计数。
func (r *RechargeRepo) InsertEvent(ctx context.Context, e BalanceEvent) (id int64, inserted bool, err error) {
	status := BalanceEventOpen
	if e.Kind == BalanceEventCredit {
		status = BalanceEventAcked
	}
	err = r.db.QueryRowContext(ctx, `
		INSERT INTO upstream_balance_events (provider_id, kind, amount, balance_before, balance_after,
			consumed_before, consumed_after, from_at, to_at, to_snapshot_id, status)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (provider_id, to_snapshot_id) DO NOTHING
		RETURNING id`,
		e.ProviderID, e.Kind, e.Amount, e.BalanceBefore, e.BalanceAfter,
		e.ConsumedBefore, e.ConsumedAfter, e.FromAt.UTC(), e.ToAt.UTC(), e.ToSnapshotID, status).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// ListEvents 返回站点异动（按时间倒序）。kind 为空表示全部类型。
func (r *RechargeRepo) ListEvents(ctx context.Context, providerID int64, kind string) ([]BalanceEvent, error) {
	query := `SELECT ` + balanceEventCols + ` FROM upstream_balance_events WHERE provider_id = ?`
	args := []any{providerID}
	if kind != "" {
		query += ` AND kind = ?`
		args = append(args, kind)
	}
	query += ` ORDER BY to_at DESC, id DESC`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BalanceEvent
	for rows.Next() {
		e, err := scanBalanceEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// GetEvent 按 ID 查询。
func (r *RechargeRepo) GetEvent(ctx context.Context, id int64) (*BalanceEvent, error) {
	e, err := scanBalanceEvent(r.db.QueryRowContext(ctx, `SELECT `+balanceEventCols+` FROM upstream_balance_events WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// AckEvent 确认一条异动（附备注）。
func (r *RechargeRepo) AckEvent(ctx context.Context, id int64, note string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE upstream_balance_events SET status = ?, note = ? WHERE id = ?`,
		BalanceEventAcked, note, id)
	return affectedOne(res, err)
}

// MarkEventNotified 记录异动告警已发出。
func (r *RechargeRepo) MarkEventNotified(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `UPDATE upstream_balance_events SET notified_at = ? WHERE id = ?`, nowUTC(), id)
	return err
}

// OpenAnomalyCounts 返回 provider_id → 未确认异常数（入账事件不计）。
func (r *RechargeRepo) OpenAnomalyCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT provider_id, COUNT(*) FROM upstream_balance_events
		WHERE status = ? AND kind <> ?
		GROUP BY provider_id`, BalanceEventOpen, BalanceEventCredit)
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
