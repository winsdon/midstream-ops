package repository

import (
	"context"
	"database/sql"
	"time"
)

// RateSnapshot 一行倍率快照：每行代表一次「真实的倍率状态」。
// first_seen_at = 该倍率首次出现（变化时刻）；last_seen_at = 最后一次确认。
type RateSnapshot struct {
	ID         int64   `json:"id"`
	Scope      string  `json:"scope"`       // local | upstream
	ProviderID int64   `json:"provider_id"` // upstream 时有效
	EntityType string  `json:"entity_type"` // group | account
	EntityID   string  `json:"entity_id"`
	Name       string  `json:"name"`
	Rate       float64 `json:"rate"`
	// Platform 分组所属平台（anthropic|openai|gemini|...），空串表示上游未提供。
	// 仅作展示分类用，不参与变化判定（见 RateService.Reconcile）。
	Platform    string    `json:"platform"`
	FirstSeenAt time.Time `json:"first_seen_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	Deleted     bool      `json:"deleted"`

	// PrevRate 上一次不同的倍率（查询时由 LAG 推导，非表列）。
	PrevRate *float64 `json:"prev_rate,omitempty"`
}

// RateRepo 倍率快照存储（变更驱动：insert-on-change + touch-on-same + mark-deleted）。
type RateRepo struct {
	db *DB
}

// NewRateRepo 创建 RateRepo。
func NewRateRepo(s *Store) *RateRepo { return &RateRepo{db: s.DB()} }

// CurrentRow 某实体的最新一行（diff 基准）。
type CurrentRow struct {
	ID      int64
	Name    string
	Rate    float64
	Deleted bool
}

// CurrentRows 返回 (scope, provider, entityType) 下每个实体的最新一行。
// key = entity_type + ":" + entity_id。
//
// 必须按 entityType 过滤：group 与 account 分两次 Reconcile，若返回全类型行，
// 另一类型会被误判为「本轮未出现」而标记 deleted，下一轮又「复活」插新行，
// 两者每轮互踩导致快照表疯长。
func (r *RateRepo) CurrentRows(ctx context.Context, scope string, providerID int64, entityType string) (map[string]CurrentRow, error) {
	// 每实体按 first_seen_at 最大取一行（id 最大兜底同刻并列）
	rows, err := r.db.QueryContext(ctx, `
		SELECT entity_type, entity_id, id, name, rate, deleted FROM rate_snapshots rs
		WHERE scope=? AND provider_id=? AND entity_type=? AND id = (
			SELECT id FROM rate_snapshots
			WHERE scope=rs.scope AND provider_id=rs.provider_id
			  AND entity_type=rs.entity_type AND entity_id=rs.entity_id
			ORDER BY first_seen_at DESC, id DESC LIMIT 1
		)`, scope, providerID, entityType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]CurrentRow)
	for rows.Next() {
		var et, eid string
		var row CurrentRow
		if err := rows.Scan(&et, &eid, &row.ID, &row.Name, &row.Rate, &row.Deleted); err != nil {
			return nil, err
		}
		out[et+":"+eid] = row
	}
	return out, rows.Err()
}

// Insert 插入新快照行（新实体 / 倍率变化 / 删除后复活）。
func (r *RateRepo) Insert(ctx context.Context, scope string, providerID int64, entityType, entityID, name string, rate float64, platform string) error {
	now := nowUTC()
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO rate_snapshots (scope, provider_id, entity_type, entity_id, name, rate, platform, first_seen_at, last_seen_at, deleted)
		VALUES (?,?,?,?,?,?,?,?,?,false)`,
		scope, providerID, entityType, entityID, name, rate, platform, now, now)
	return err
}

// Touch 倍率未变：延长 last_seen_at（顺带同步名称与平台）。
//
// platform 与 name 一样是「随行描述」，上游改标签时就地更新即可；
// 若让它触发插行，历史时间线会出现 1.0 → 1.0 的假变化。
func (r *RateRepo) Touch(ctx context.Context, id int64, name, platform string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE rate_snapshots SET last_seen_at=?, name=?, platform=? WHERE id=?`, nowUTC(), name, platform, id)
	return err
}

// MarkDeleted 标记实体已从上游消失。
func (r *RateRepo) MarkDeleted(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `UPDATE rate_snapshots SET deleted=true, last_seen_at=? WHERE id=?`, nowUTC(), id)
	return err
}

// SnapshotFilter 快照查询过滤。
type SnapshotFilter struct {
	Scope      string // local | upstream | ""（全部）
	ProviderID *int64
	EntityType string
	EntityID   string
	// ChangesOnly 只要真正的调整：有上一次倍率且与之不同。
	// 首次建档行（无 prev）与「消失后原价复活」的行（prev = rate）都不算调整。
	ChangesOnly bool
	Page        int
	PageSize    int
}

// rateChangedCond 「这一行是一次真实调整」的判定（配合 LAG 推导出的 prev_rate 使用）。
// 容差与 service.rateEpsilon 一致。
const rateChangedCond = `prev_rate IS NOT NULL AND abs(rate - prev_rate) > 1e-9`

// History 分页查询倍率变化历史（新行即变化；LAG 推导 prev_rate）。
// 默认每实体首行（prev 为 NULL）也返回；ChangesOnly 时只返回真实调整，total 同口径。
func (r *RateRepo) History(ctx context.Context, f SnapshotFilter) ([]*RateSnapshot, int64, error) {
	where := "1=1"
	args := []any{}
	if f.Scope != "" {
		where += " AND scope = ?"
		args = append(args, f.Scope)
	}
	if f.ProviderID != nil {
		where += " AND provider_id = ?"
		args = append(args, *f.ProviderID)
	}
	if f.EntityType != "" {
		where += " AND entity_type = ?"
		args = append(args, f.EntityType)
	}
	if f.EntityID != "" {
		where += " AND entity_id = ?"
		args = append(args, f.EntityID)
	}

	// LAG 按实体分区推导上一次倍率。过滤条件必须作用在窗口函数之后：
	// 先按「有调整」筛行再算 LAG，上一次倍率就会错接到更早的调整上。
	lagged := `
		SELECT rs.*, LAG(rate) OVER (
			PARTITION BY scope, provider_id, entity_type, entity_id ORDER BY first_seen_at, id
		) AS prev_rate
		FROM rate_snapshots rs WHERE ` + where
	outer := "TRUE"
	if f.ChangesOnly {
		outer = rateChangedCond
	}

	var total int64
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM (`+lagged+`) AS t WHERE `+outer, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 1000 {
		f.PageSize = 20
	}
	offset := (f.Page - 1) * f.PageSize

	query := `
		SELECT id, scope, provider_id, entity_type, entity_id, name, rate, platform, first_seen_at, last_seen_at, deleted, prev_rate
		FROM (` + lagged + `) AS t WHERE ` + outer + ` ORDER BY first_seen_at DESC, id DESC LIMIT ? OFFSET ?`
	args = append(args, f.PageSize, offset)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*RateSnapshot
	for rows.Next() {
		s, err := scanRateSnapshot(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

// CurrentFilter 当前生效倍率的查询过滤（零值字段 = 不限）。
type CurrentFilter struct {
	Scope          string // local | upstream | ""（全部）
	ProviderID     *int64
	EntityType     string // group | account | ""（全部）
	IncludeDeleted bool
}

// CurrentList 返回每个实体当前生效的倍率（含 prev_rate 与生效时长）。
func (r *RateRepo) CurrentList(ctx context.Context, f CurrentFilter) ([]*RateSnapshot, error) {
	where := "TRUE"
	args := []any{}
	if f.Scope != "" {
		where += " AND scope = ?"
		args = append(args, f.Scope)
	}
	if f.ProviderID != nil {
		where += " AND provider_id = ?"
		args = append(args, *f.ProviderID)
	}
	if f.EntityType != "" {
		where += " AND entity_type = ?"
		args = append(args, f.EntityType)
	}
	delCond := ""
	if !f.IncludeDeleted {
		delCond = " AND NOT deleted"
	}
	// 取每实体最新行 + LAG 推导 prev
	query := `
		SELECT id, scope, provider_id, entity_type, entity_id, name, rate, platform, first_seen_at, last_seen_at, deleted, prev_rate FROM (
			SELECT rs.*,
				LAG(rate) OVER (PARTITION BY scope, provider_id, entity_type, entity_id ORDER BY first_seen_at, id) AS prev_rate,
				ROW_NUMBER() OVER (PARTITION BY scope, provider_id, entity_type, entity_id ORDER BY first_seen_at DESC, id DESC) AS rn
			FROM rate_snapshots rs WHERE ` + where + `
		) AS t WHERE rn = 1` + delCond + ` ORDER BY scope, provider_id, entity_type, lower(name)`

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*RateSnapshot
	for rows.Next() {
		s, err := scanRateSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanRateSnapshot(rows *sql.Rows) (*RateSnapshot, error) {
	var s RateSnapshot
	var prev sql.NullFloat64
	if err := rows.Scan(&s.ID, &s.Scope, &s.ProviderID, &s.EntityType, &s.EntityID, &s.Name, &s.Rate, &s.Platform,
		&s.FirstSeenAt, &s.LastSeenAt, &s.Deleted, &prev); err != nil {
		return nil, err
	}
	if prev.Valid {
		v := prev.Float64
		s.PrevRate = &v
	}
	return &s, nil
}

// DeleteOlderThan 清理 retention 之前的「已封存」历史行。
// 保护每实体的当前行（最新一行）不被删，即使它很老 —— 当前倍率必须始终可查。
func (r *RateRepo) DeleteOlderThan(ctx context.Context, before time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx, `
		DELETE FROM rate_snapshots WHERE last_seen_at < ? AND id NOT IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (
					PARTITION BY scope, provider_id, entity_type, entity_id ORDER BY first_seen_at DESC, id DESC
				) AS rn FROM rate_snapshots
			) AS t WHERE rn = 1
		)`, before.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteByProvider 供应商删除时清理其上游快照。
func (r *RateRepo) DeleteByProvider(ctx context.Context, providerID int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM rate_snapshots WHERE scope='upstream' AND provider_id=?`, providerID)
	return err
}
