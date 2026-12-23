package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"sub2api-account-monitor/internal/notify"
	"sub2api-account-monitor/internal/repository"
)

const (
	reconcileTimeout = 30 * time.Second // AfterSync 链路上的总超时
	// arrivalSearchMaxAge 到账识别最多回看的充值时长，与快照默认保留期一致；更早的快照已清理。
	arrivalSearchMaxAge = 90 * 24 * time.Hour
	// rechargeActiveTail 被下一笔充值接替后，旧充值还继续补算的时长：
	// 覆盖停机期间漏掉的最后几个对账点，之后视为已结束、不再每轮查询。
	rechargeActiveTail = 48 * time.Hour
	// anomalyBadgeWindow 到账不足 / 未到账在列表角标上保留的时长（充值没有「确认」操作）。
	anomalyBadgeWindow = 7 * 24 * time.Hour
)

// farFuture 没有下一笔充值时的对账截止时刻。
var farFuture = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// ReconcileService 上游充值对账：到账核对、按间隔比对理论余额、异常每日汇总推送。
type ReconcileService struct {
	providers *repository.ProviderRepo
	balances  *repository.BalanceRepo
	repo      *repository.RechargeRepo
	settings  *SettingsService
	notifier  *notify.Manager
	location  *time.Location
	now       func() time.Time
}

// NewReconcileService 创建 ReconcileService。
func NewReconcileService(providers *repository.ProviderRepo, balances *repository.BalanceRepo, repo *repository.RechargeRepo,
	settings *SettingsService, notifier *notify.Manager, location *time.Location) *ReconcileService {
	if location == nil {
		location = time.Local
	}
	return &ReconcileService{providers: providers, balances: balances, repo: repo, settings: settings,
		notifier: notifier, location: location, now: time.Now}
}

// reconcileParams 当前设置下的对账参数。
type reconcileParams struct {
	enabled  bool
	tol      float64 // 上游单位
	interval time.Duration
}

func (s *ReconcileService) params(p *repository.Provider) reconcileParams {
	st := s.settings.Strategy()
	return reconcileParams{
		enabled:  st.ReconcileEnabled,
		tol:      reconcileTolerance(st.ReconcileToleranceCNY, p.RechargeRate),
		interval: time.Duration(st.ReconcileIntervalHours) * time.Hour,
	}
}

// HandleSyncOutcome AfterSync 钩子：同步成功后对该站点做一轮对账（只落库，不推送）。出错只记日志。
func (s *ReconcileService) HandleSyncOutcome(o SyncOutcome) {
	if o.Provider == nil || o.Snapshot == nil || o.Snapshot.Error != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), reconcileTimeout)
	defer cancel()
	if err := s.reconcile(ctx, o.Provider); err != nil {
		log.Printf("[reconcile] %s 对账失败: %v", o.Provider.Name, err)
	}
}

// reconcile 对一个站点的登记充值做到账识别与按间隔对账，幂等落库。
func (s *ReconcileService) reconcile(ctx context.Context, p *repository.Provider) error {
	prm := s.params(p)
	if !prm.enabled {
		return nil
	}
	recharges, err := s.repo.ListRecharges(ctx, p.ID)
	if err != nil || len(recharges) == 0 {
		return err
	}
	now := s.now()
	newly, err := s.detectArrivals(ctx, p.ID, recharges, prm.tol, now)
	if err != nil {
		return err
	}
	for i, r := range recharges {
		if r.Arrival == nil {
			continue
		}
		end := checkEnd(recharges, i)
		if !newly[r.ID] && end.Before(now.Add(-rechargeActiveTail)) {
			continue // 早已被下一笔充值接替
		}
		if err := s.checkRecharge(ctx, p.ID, r, end, prm, now); err != nil {
			return err
		}
	}
	return nil
}

type timeWindow struct {
	lo, hi time.Time
}

// unarrivedWindows 把所有检索期内的待到账充值合并为互不重叠的时间窗，
// 避免存在很久之前的未到账记录时每次拉取整段 90 天快照。
func unarrivedWindows(recharges []repository.UpstreamRecharge, now time.Time) []timeWindow {
	var wins []timeWindow
	for _, r := range recharges {
		if r.Arrival != nil || now.Sub(r.OccurredAt) > arrivalSearchMaxAge {
			continue
		}
		lo := r.OccurredAt.Add(-rechargeLeadWindow)
		hi := r.OccurredAt.Add(rechargeArriveWindow)
		if hi.After(now) {
			hi = now
		}
		if hi.Before(lo) {
			hi = lo
		}
		if len(wins) > 0 && !lo.After(wins[len(wins)-1].hi) {
			if hi.After(wins[len(wins)-1].hi) {
				wins[len(wins)-1].hi = hi
			}
			continue
		}
		wins = append(wins, timeWindow{lo: lo, hi: hi})
	}
	return wins
}

// detectArrivals 为尚未到账的充值识别到账台阶，回填成功的记入 newly。
//
// 按重叠窗口分簇拉取快照，并在每簇起点前额外取最近一条有效快照（LatestReconcilableBefore）：
//   - 即使上游连续失败十几个小时，断档前最后一条快照与恢复后第一条快照仍能构成完整台阶；
//   - 同一断档内若有多笔充值，由 matchArrivals 合并核对并一并回填；
//   - 不限「充值后 48h 内」：升级前登记的、或改过金额/时间的旧充值同样能重新识别。
func (s *ReconcileService) detectArrivals(ctx context.Context, providerID int64, recharges []repository.UpstreamRecharge, tol float64, now time.Time) (map[int64]bool, error) {
	newly := make(map[int64]bool)
	for _, w := range unarrivedWindows(recharges, now) {
		prev, err := s.balances.LatestReconcilableBefore(ctx, providerID, w.lo)
		if err != nil {
			return nil, fmt.Errorf("读取前置余额快照: %w", err)
		}
		snaps, err := s.balances.ReconcilableBetween(ctx, providerID, w.lo, w.hi)
		if err != nil {
			return nil, fmt.Errorf("读取余额快照: %w", err)
		}
		if prev != nil {
			snaps = append([]*repository.BalanceSnapshot{prev}, snaps...)
		}
		matches := matchArrivals(pointsFromSnapshots(snaps), recharges, tol, now)
		for _, m := range matches {
			r := &recharges[m.Index]
			ok, err := s.repo.SetArrival(ctx, r.ID, r.UpdatedAt, m.Arrival)
			if err != nil {
				return nil, fmt.Errorf("回填到账结果: %w", err)
			}
			if !ok {
				continue // 识别期间这笔充值被改过：下一轮按新版本重算
			}
			a := m.Arrival
			r.Arrival = &a
			newly[r.ID] = true
			// 补登 / 改时间 / 断档恢复后识别出的台阶落在更早充值的对账区间里：越过台阶的旧对账记录作废
			if err := s.repo.DeleteChecksAfter(ctx, providerID, r.OccurredAt, a.BeforeAt); err != nil {
				return nil, fmt.Errorf("清理越界对账记录: %w", err)
			}
		}
	}
	return newly, nil
}

// checkRecharge 从最近一次对账（或到账起算点）续算到截止点，幂等落库。
func (s *ReconcileService) checkRecharge(ctx context.Context, providerID int64, r repository.UpstreamRecharge, end time.Time, prm reconcileParams, now time.Time) error {
	last, err := s.repo.LastCheck(ctx, r.ID)
	if err != nil {
		return fmt.Errorf("读取对账记录: %w", err)
	}
	if last != nil && !last.CheckpointAt.Add(prm.interval).Before(end) {
		return nil // 已对到下一笔充值为止
	}
	from := r.Arrival.ArrivedAt
	if last != nil {
		from = last.SnapshotAt
	}
	snaps, err := s.balances.ReconcilableSince(ctx, providerID, from)
	if err != nil {
		return fmt.Errorf("读取余额快照: %w", err)
	}
	points := pointsFromSnapshots(snaps)
	state, ok := checkState(r, last, points, prm.interval)
	if !ok {
		return nil
	}
	checks := runChecks(state, pointsAfter(points, state.Point.At), prm.interval, prm.tol, end, now)
	if err := s.repo.InsertChecks(ctx, r.ID, r.UpdatedAt, checks); err != nil {
		return fmt.Errorf("写入对账记录: %w", err)
	}
	return nil
}

// checkState 求一笔充值的续算起点：有对账记录从最近一条续算，否则从到账起算点开始。
// 取值快照已被保留期清理时，从其后第一条重新起算（差额延续），避免这笔充值从此停止对账。
func checkState(r repository.UpstreamRecharge, last *repository.RechargeCheck, points []ReconcilePoint, interval time.Duration) (CheckState, bool) {
	if last == nil {
		if p, ok := pointByID(points, r.Arrival.AnchorSnapshotID); ok {
			return CheckState{Point: p, Theoretical: r.Arrival.AnchorBalance, Next: r.Arrival.ArrivedAt.Add(interval)}, true
		}
		if len(points) == 0 {
			return CheckState{}, false
		}
		return CheckState{Point: points[0], Theoretical: points[0].Balance, Next: r.Arrival.ArrivedAt.Add(interval)}, true
	}
	if p, ok := pointByID(points, last.SnapshotID); ok {
		return CheckState{Point: p, Theoretical: last.Theoretical, Diff: last.Diff, Next: last.CheckpointAt.Add(interval)}, true
	}
	after := pointsAfter(points, last.SnapshotAt)
	if len(after) == 0 {
		return CheckState{}, false
	}
	p := after[0]
	return CheckState{Point: p, Theoretical: p.Balance - last.Diff, Diff: last.Diff, Next: last.CheckpointAt.Add(interval)}, true
}

// arrivalUntil 第 i 笔充值到账识别的标准截止：充值后 48h，且不越过下一笔充值的时间窗起点
// （那之后的台阶更可能属于下一笔，避免未到账的前一笔抢走后一笔的到账）。
// 两笔充值相隔不足 2h 时不收窄，由 matchArrivals 按台阶先后与金额拟合分配。
func arrivalUntil(recharges []repository.UpstreamRecharge, i int) time.Time {
	r := recharges[i]
	hi := r.OccurredAt.Add(rechargeArriveWindow)
	if i+1 < len(recharges) {
		if nextLo := recharges[i+1].OccurredAt.Add(-rechargeLeadWindow); nextLo.After(r.OccurredAt) && nextLo.Before(hi) {
			hi = nextLo
		}
	}
	return hi
}

// checkEnd 第 i 笔充值的对账截止：其后第一笔已到账充值的台阶前点；没有则不截止。
func checkEnd(recharges []repository.UpstreamRecharge, i int) time.Time {
	for _, next := range recharges[i+1:] {
		if next.Arrival != nil {
			return next.Arrival.BeforeAt
		}
	}
	return farFuture
}

func pointsAfter(points []ReconcilePoint, t time.Time) []ReconcilePoint {
	for i, p := range points {
		if p.At.After(t) {
			return points[i:]
		}
	}
	return nil
}

func pointByID(points []ReconcilePoint, id int64) (ReconcilePoint, bool) {
	for _, p := range points {
		if p.SnapshotID == id {
			return p, true
		}
	}
	return ReconcilePoint{}, false
}

// ---- 查询（handler 入口） ----

// RechargeView 一笔充值的对账全貌。
type RechargeView struct {
	Recharge  repository.UpstreamRecharge
	Status    string
	Shortfall float64
	Stats     repository.RechargeCheckStats
}

// ReconcileView 一个站点的对账全貌。
type ReconcileView struct {
	Provider      *repository.Provider
	Recharges     []RechargeView // 按充值时间升序
	Tolerance     float64        // 上游单位
	IntervalHours int
	Enabled       bool
}

// View 汇总站点对账全貌（对账明细按需另取，见 Checks）。
func (s *ReconcileService) View(ctx context.Context, providerID int64) (*ReconcileView, error) {
	p, err := s.providers.GetByID(ctx, providerID)
	if err != nil {
		return nil, err
	}
	recharges, err := s.repo.ListRecharges(ctx, providerID)
	if err != nil {
		return nil, fmt.Errorf("读取充值记录: %w", err)
	}
	stats, err := s.repo.CheckStatsByRecharge(ctx, providerID)
	if err != nil {
		return nil, fmt.Errorf("读取对账汇总: %w", err)
	}
	coverage, err := s.balances.EarliestAutoSnapshotAt(ctx, providerID)
	if err != nil {
		return nil, fmt.Errorf("读取对账覆盖起点: %w", err)
	}
	prm := s.params(p)
	st := s.settings.Strategy()
	view := &ReconcileView{Provider: p, Tolerance: prm.tol, IntervalHours: st.ReconcileIntervalHours, Enabled: prm.enabled}
	now := s.now()
	for _, r := range recharges {
		status, shortfall := judgeRecharge(r, prm.tol, now, coverage)
		view.Recharges = append(view.Recharges, RechargeView{Recharge: r, Status: status, Shortfall: shortfall, Stats: stats[r.ID]})
	}
	return view, nil
}

// Checks 一笔充值最近 limit 条对账记录（校验归属）。
func (s *ReconcileService) Checks(ctx context.Context, providerID, rechargeID int64, limit int) ([]repository.RechargeCheck, error) {
	if err := s.ownRecharge(ctx, providerID, rechargeID); err != nil {
		return nil, err
	}
	return s.repo.ListChecks(ctx, rechargeID, limit)
}

// OpenAnomalyCounts 各站点异常数（列表角标）：未确认的不明扣减 + 近 7 天到账不足 / 未到账的充值。
func (s *ReconcileService) OpenAnomalyCounts(ctx context.Context) (map[int64]int, error) {
	counts, err := s.repo.OpenDeductionCounts(ctx)
	if err != nil {
		return nil, err
	}
	recharges, err := s.repo.ListAllRecharges(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	tolCNY := s.settings.Strategy().ReconcileToleranceCNY
	coverage := make(map[int64]*time.Time)
	for _, r := range recharges {
		if now.Sub(r.OccurredAt) > anomalyBadgeWindow {
			continue
		}
		p, err := s.providers.GetByID(ctx, r.ProviderID)
		if err != nil {
			continue
		}
		cov, seen := coverage[r.ProviderID]
		if !seen {
			if cov, err = s.balances.EarliestAutoSnapshotAt(ctx, r.ProviderID); err != nil {
				return nil, err
			}
			coverage[r.ProviderID] = cov
		}
		if status, _ := judgeRecharge(r, reconcileTolerance(tolCNY, p.RechargeRate), now, cov); status == RechargeStatusShort || status == RechargeStatusMissing {
			counts[r.ProviderID]++
		}
	}
	return counts, nil
}

// ---- 充值登记与对账确认（入参格式已在 handler 边界校验） ----

// CreateRecharge 登记一笔充值。
func (s *ReconcileService) CreateRecharge(ctx context.Context, providerID int64, p repository.RechargeParams) (*repository.UpstreamRecharge, error) {
	if _, err := s.providers.GetByID(ctx, providerID); err != nil {
		return nil, err
	}
	return s.repo.CreateRecharge(ctx, providerID, p)
}

// UpdateRecharge 修改一笔充值（校验归属；到账结果与对账记录清空重算）。
func (s *ReconcileService) UpdateRecharge(ctx context.Context, providerID, id int64, p repository.RechargeParams) (*repository.UpstreamRecharge, error) {
	if err := s.ownRecharge(ctx, providerID, id); err != nil {
		return nil, err
	}
	return s.repo.UpdateRecharge(ctx, id, p)
}

// DeleteRecharge 删除一笔充值。
func (s *ReconcileService) DeleteRecharge(ctx context.Context, providerID, id int64) error {
	if err := s.ownRecharge(ctx, providerID, id); err != nil {
		return err
	}
	return s.repo.DeleteRecharge(ctx, id)
}

// ErrCheckNotAckable 对账记录不是异常（正常 / 数据中断），没有可确认的内容。
var ErrCheckNotAckable = errors.New("该对账记录无需确认")

// AckCheck 确认一条异常对账记录：不明扣减 = 已核实，未登记入账 = 确认入账（校验归属）。
func (s *ReconcileService) AckCheck(ctx context.Context, providerID, id int64, note string) error {
	c, err := s.repo.GetCheck(ctx, id)
	if err != nil {
		return err
	}
	if c.ProviderID != providerID {
		return repository.ErrNotFound
	}
	if c.Status != repository.CheckStatusDeduction && c.Status != repository.CheckStatusUnrecordedCredit {
		return ErrCheckNotAckable
	}
	if c.Acked {
		return nil // 已确认：幂等返回，不让重复提交（另一个标签页、重放）覆盖第一次写的备注
	}
	return s.repo.AckCheck(ctx, id, note)
}

func (s *ReconcileService) ownRecharge(ctx context.Context, providerID, id int64) error {
	r, err := s.repo.GetRecharge(ctx, id)
	if err != nil {
		return err
	}
	if r.ProviderID != providerID {
		return repository.ErrNotFound
	}
	return nil
}
