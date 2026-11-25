package service

import (
	"encoding/json"
	"sort"
	"time"

	"sub2api-account-monitor/internal/repository"
)

// 上游余额对账的纯逻辑（无 IO，表驱动测试见 reconcile_test.go）。
//
// 口径：I = 余额 + 上游累计消耗。消费与失败退款不改变 I，只有入账让 I 上涨；
// I 下降即「使用记录之外的扣款」。两个数取自同一次同步，读取时刻相差数秒，
// 会带来单点抖动——用 3 点中位数滤波消除（见 detectSteps）。

// 充值到账判定的时间窗。
const (
	rechargeLeadWindow   = 2 * time.Hour  // 登记时间可能晚于实际充值：入账早于登记 2h 内也认
	rechargeArriveWindow = 48 * time.Hour // 超过 48h 仍无入账 → 未到账
	rechargeShortGrace   = 2 * time.Hour  // 部分到账后再等 2h（可能分笔到账），之后才判不足
)

// 充值到账状态。
const (
	RechargeStatusOK      = "ok"      // 足额
	RechargeStatusPending = "pending" // 待到账
	RechargeStatusShort   = "short"   // 到账不足
	RechargeStatusMissing = "missing" // 未到账
)

// ReconcilePoint 一个可对账的快照点（上游计价单位）。
type ReconcilePoint struct {
	SnapshotID int64
	At         time.Time
	Balance    float64
	Consumed   float64
}

// Implied 隐含累计入账 I = 余额 + 累计消耗。
func (p ReconcilePoint) Implied() float64 { return p.Balance + p.Consumed }

// pointsFromSnapshots 从快照中筛出可对账的点（保持输入顺序，调用方传升序）。
// 跳过：采集失败、手动记账、缺余额、缺累计消耗（sub2api 仪表盘失败时 metrics 为空）。
func pointsFromSnapshots(snaps []*repository.BalanceSnapshot) []ReconcilePoint {
	out := make([]ReconcilePoint, 0, len(snaps))
	for _, s := range snaps {
		if s == nil || s.Error != nil || s.Source != "auto" || s.Balance == nil || s.Metrics == nil {
			continue
		}
		var m DashboardStats
		if err := json.Unmarshal([]byte(*s.Metrics), &m); err != nil || m.TotalActualCost == nil {
			continue
		}
		out = append(out, ReconcilePoint{
			SnapshotID: s.ID,
			At:         s.CreatedAt,
			Balance:    *s.Balance,
			Consumed:   *m.TotalActualCost,
		})
	}
	return out
}

// medianRep 返回三点中 I 居中的那个点（中位数滤波的代表点）。
func medianRep(a, b, c ReconcilePoint) ReconcilePoint {
	pts := []ReconcilePoint{a, b, c}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].Implied() < pts[j].Implied() })
	return pts[1]
}

// detectSteps 在 I 序列上检测超过容差 tol 的台阶，返回异动（ProviderID 由调用方填）。
//
// 先做 3 点中位数滤波：单点抖动（读余额与读消耗的时间差）被抹掉，真实台阶保留；
// 且滤波后各台阶之和 ≈ 首尾净变化，不会因「抖动判定」漏掉真实的钱。
// 第 k 个滤波值需要 k+1 点，因此最新一步要等下一次同步才评估（延迟一个同步周期）。
//
// 幂等键取原始第 k 点的快照 ID：同一批点重复评估得到同样的事件。
func detectSteps(points []ReconcilePoint, tol float64) []repository.BalanceEvent {
	if len(points) < 4 {
		return nil
	}
	reps := make([]ReconcilePoint, len(points)) // reps[k] 仅对 1..n-2 有效
	for k := 1; k < len(points)-1; k++ {
		reps[k] = medianRep(points[k-1], points[k], points[k+1])
	}
	var out []repository.BalanceEvent
	for k := 2; k < len(points)-1; k++ {
		before, after := reps[k-1], reps[k]
		delta := after.Implied() - before.Implied()
		var kind string
		switch {
		case delta > tol:
			kind = repository.BalanceEventCredit
		case delta < -tol && after.Consumed < before.Consumed-tol:
			kind = repository.BalanceEventStatsReset
		case delta < -tol:
			kind = repository.BalanceEventDeduction
		default:
			continue
		}
		amount := delta
		if amount < 0 {
			amount = -amount
		}
		// 金额与类型取滤波值（抗抖动）；时间窗与前后读数取原始相邻两点——台阶就发生在这两次采集之间，
		// 比代表点跨出的窗口更窄，也更好对照上游后台。
		from, to := points[k-1], points[k]
		out = append(out, repository.BalanceEvent{
			Kind:           kind,
			Amount:         amount,
			BalanceBefore:  from.Balance,
			BalanceAfter:   to.Balance,
			ConsumedBefore: from.Consumed,
			ConsumedAfter:  to.Consumed,
			FromAt:         from.At,
			ToAt:           to.At,
			ToSnapshotID:   to.SnapshotID,
		})
	}
	return out
}

// RechargeMatch 一笔充值的到账核对结果（上游计价单位）。
type RechargeMatch struct {
	Credited  float64 // 实际认领到的入账
	Shortfall float64 // 应到 − 实到（≤0 记 0）
	Status    string
}

// allocateRecharges 把入账事件分配给登记的充值，返回每笔充值的结论与各入账事件未被认领的余量。
//
// 充值按时间先后，从时间窗 [充值时刻−2h, 充值时刻+48h] 内的入账池里按时间顺序累计取额，
// 因此合并到账（两笔充值一次入账）与分笔到账（一笔充值多次入账）都能对上。
// recharges 与 credits 无需预排序。
func allocateRecharges(recharges []repository.UpstreamRecharge, credits []repository.BalanceEvent, tol float64, now time.Time) (map[int64]RechargeMatch, map[int64]float64) {
	rs := append([]repository.UpstreamRecharge(nil), recharges...)
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].OccurredAt.Before(rs[j].OccurredAt) })
	cs := append([]repository.BalanceEvent(nil), credits...)
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].ToAt.Before(cs[j].ToAt) })

	remaining := make(map[int64]float64, len(cs))
	for _, c := range cs {
		remaining[c.ID] = c.Amount
	}

	matches := make(map[int64]RechargeMatch, len(rs))
	for _, r := range rs {
		lo := r.OccurredAt.Add(-rechargeLeadWindow)
		hi := r.OccurredAt.Add(rechargeArriveWindow)
		need := r.CreditedExpected
		credited := 0.0
		for _, c := range cs {
			if need <= tol {
				break
			}
			// 入账发生在 (FromAt, ToAt] 之间：与时间窗有交集即可认领
			if c.ToAt.Before(lo) || c.FromAt.After(hi) || remaining[c.ID] <= 0 {
				continue
			}
			take := remaining[c.ID]
			if take > need {
				take = need
			}
			remaining[c.ID] -= take
			need -= take
			credited += take
		}
		matches[r.ID] = judgeRecharge(r, credited, tol, now)
	}

	unclaimed := make(map[int64]float64)
	for id, left := range remaining {
		if left > tol {
			unclaimed[id] = left
		}
	}
	return matches, unclaimed
}

// judgeRecharge 根据实到额与经过的时间给出到账结论。
func judgeRecharge(r repository.UpstreamRecharge, credited, tol float64, now time.Time) RechargeMatch {
	shortfall := r.CreditedExpected - credited
	if shortfall < 0 {
		shortfall = 0
	}
	m := RechargeMatch{Credited: credited, Shortfall: shortfall}
	elapsed := now.Sub(r.OccurredAt)
	switch {
	case shortfall <= tol:
		m.Status = RechargeStatusOK
	case elapsed < rechargeShortGrace:
		m.Status = RechargeStatusPending
	case credited > tol:
		m.Status = RechargeStatusShort
	case elapsed < rechargeArriveWindow:
		m.Status = RechargeStatusPending
	default:
		m.Status = RechargeStatusMissing
	}
	return m
}

// reconcileTolerance 把人民币容差折成上游计价单位（rate = 1 上游单位折多少 CNY）。
func reconcileTolerance(tolCNY, rechargeRate float64) float64 {
	return tolCNY / effectiveRate(rechargeRate)
}
