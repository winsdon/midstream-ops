package service

import (
	"encoding/json"
	"math"
	"sort"
	"time"

	"sub2api-account-monitor/internal/repository"
)

// 上游充值对账的纯逻辑（无 IO，表驱动测试见 reconcile_test.go）。
//
// 只对登记过的充值对账：
//  1. 到账核对：在充值时刻附近找「余额 + 期间消耗」的上涨台阶，得到实际到账与起算余额；
//  2. 按间隔对账：理论余额 = 起算余额 − 之后的上游消耗，与实际余额比，看差额的「本期变化」。
//
// 消耗不直接用上游的 total_actual_cost：上游会清理旧使用日志，total 只是留存日志的合计，
// 会回退（实测闲置账号每 6 小时降一截）。改为逐段自算（见 spendBetween）。

const (
	rechargeLeadWindow   = 2 * time.Hour    // 登记时间可能晚于实际充值：到账早于登记 2h 内也认
	rechargeArriveWindow = 48 * time.Hour   // 超过 48h 仍未识别到到账 → 未到账
	arrivalMinRatio      = 0.1              // 到账台阶至少为应到额度的 10%，避免把读数抖动当到账
	checkReadingWindow   = 30 * time.Minute // 对账点后 30 分钟内的读数取中位数，吸收单点抖动
)

// 充值到账状态。
const (
	RechargeStatusOK      = "ok"      // 足额
	RechargeStatusOver    = "over"    // 多到账（提示）
	RechargeStatusShort   = "short"   // 到账不足
	RechargeStatusPending = "pending" // 待到账
	RechargeStatusMissing = "missing" // 48h 未到账
	RechargeStatusUnknown = "unknown" // 早于监控数据，无法核对
)

// ReconcilePoint 一个可对账的快照点（上游计价单位）。
type ReconcilePoint struct {
	SnapshotID int64
	At         time.Time
	Balance    float64
	Consumed   float64  // 上游 total_actual_cost（可能因清理日志回退）
	Today      *float64 // 上游 today_actual_cost（上游日界归零）
}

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
			Today:      m.TodayActualCost,
		})
	}
	return out
}

// purgeSlack 同一上游日内 Δtotal 比 Δtoday 少超过该值，视为上游清理了旧日志（改用 Δtoday）。
// 线上 walk 实测两者逐点差在 ±5.6 以内，取 6 留余量。
const purgeSlack = 6.0

// spendBetween 相邻两点之间的上游消耗；ok=false 表示无法可信地算出（数据中断）。
//
// 优先用 Δtotal：线上实测 3 小时窗口内，用 total 算出的「余额 + 消耗」残差标准差约 1.5，
// 用 today 约 4.8 且有 −30 的离群值；而对两者取 max 会逐点累积正偏差（每 3 小时约 +5～+13），
// 把正常时段误判成「未登记入账」。
//
//   - today 未回落（同一上游日）：Δtotal ≥ 0 且不比 Δtoday 少 purgeSlack 以上时用 Δtotal；
//     否则说明上游清理了旧日志（total 回退或偏小），改用 Δtoday。
//   - today 回落（上游跨日）：Δtotal ≥ today_after 才自洽，用 Δtotal；否则 total 也被清理过，算不出。
//   - 缺 today：Δtotal ≥ 0 时用它（new-api 的 used_quota 是真计数器）。
func spendBetween(a, b ReconcilePoint) (float64, bool) {
	dTotal := b.Consumed - a.Consumed
	if a.Today == nil || b.Today == nil {
		return dTotal, dTotal >= 0
	}
	if *b.Today >= *a.Today {
		dToday := *b.Today - *a.Today
		if dTotal >= 0 && dToday-dTotal <= purgeSlack {
			return dTotal, true
		}
		return dToday, true
	}
	if dTotal >= *b.Today {
		return dTotal, true
	}
	return 0, false
}

// findArrival 在 [充值时刻−2h, hi] 内找第一个到账台阶：Δ余额 + 期间消耗 > max(容差, 应到 10%)。
// hi 由调用方给出（充值后 48h，且不越过下一笔充值的时间窗）；claimed 为其他充值已认领的台阶，跳过。
func findArrival(points []ReconcilePoint, r repository.UpstreamRecharge, tol float64, hi time.Time, claimed []repository.RechargeArrival) *repository.RechargeArrival {
	lo := r.OccurredAt.Add(-rechargeLeadWindow)
	threshold := math.Max(tol, r.CreditedExpected*arrivalMinRatio)
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if b.At.Before(lo) || b.At.After(hi) || isClaimed(claimed, a, b) {
			continue
		}
		spend, ok := spendBetween(a, b)
		if !ok {
			continue
		}
		if credited := b.Balance - a.Balance + spend; credited > threshold {
			return &repository.RechargeArrival{
				BeforeAt: a.At, BalanceBefore: a.Balance, CreditedActual: credited,
				ArrivedAt: b.At, AnchorBalance: b.Balance, AnchorSnapshotID: b.SnapshotID,
			}
		}
	}
	return nil
}

// MatchedArrival 一笔待到账充值匹配到的到账台阶（Index 为输入 recharges 切片下标）。
type MatchedArrival struct {
	Index   int
	Arrival repository.RechargeArrival
}

// matchArrivals 按时间顺序扫描快照台阶，为所有待到账充值识别到账。
//
// 除兼容常规单笔到账外，支持「同步连续失败形成长断档、断档内发生多笔充值」的场景：
//   - 若某笔待到账充值落于标准窗口 [occurred-2h, arrivalUntil]，按常规规则参与匹配；
//   - 若多笔待到账充值共同落在一个同步断档台阶 a→b 内（a 早于各笔 occurred+2h，
//     期间无任何有效快照），则按累计应到最贴近实到增量的连续前缀统一合并核对，
//     并将实到额度顺序分摊到同批各笔（误差落在同批最后一笔），保持总额守恒；
//     后续定期对账由同批最后一笔接替起算。
func matchArrivals(points []ReconcilePoint, recharges []repository.UpstreamRecharge, tol float64, now time.Time) []MatchedArrival {
	if len(points) < 2 || len(recharges) == 0 {
		return nil
	}
	claimed := make([]repository.RechargeArrival, 0, len(recharges))
	matched := make(map[int]bool, len(recharges))
	for i, r := range recharges {
		if r.Arrival != nil {
			claimed = append(claimed, *r.Arrival)
			matched[i] = true
		} else if now.Sub(r.OccurredAt) > arrivalSearchMaxAge {
			matched[i] = true
		}
	}

	var out []MatchedArrival
	for j := 1; j < len(points); j++ {
		a, b := points[j-1], points[j]
		if isClaimed(claimed, a, b) {
			continue
		}
		spend, ok := spendBetween(a, b)
		if !ok {
			continue
		}
		credited := b.Balance - a.Balance + spend
		if credited <= tol {
			continue
		}

		var eligible []int
		for i, r := range recharges {
			if matched[i] {
				continue
			}
			lo := r.OccurredAt.Add(-rechargeLeadWindow)
			maxHi := r.OccurredAt.Add(rechargeArriveWindow)
			if b.At.Before(lo) || b.At.After(maxHi) {
				continue
			}
			inStandard := !b.At.After(arrivalUntil(recharges, i))
			inGap := a.At.Before(r.OccurredAt.Add(rechargeLeadWindow)) && !hasLaterArrivedBy(recharges, i, a.At)
			if !inStandard && !inGap {
				continue
			}
			eligible = append(eligible, i)
		}
		if len(eligible) == 0 {
			continue
		}

		start := -1
		for pos, idx := range eligible {
			threshold := math.Max(tol, recharges[idx].CreditedExpected*arrivalMinRatio)
			if credited > threshold {
				start = pos
				break
			}
		}
		if start < 0 {
			continue
		}

		sum := recharges[eligible[start]].CreditedExpected
		bestEnd := start + 1
		bestErr := math.Abs(credited - sum)
		for pos := start + 1; pos < len(eligible); pos++ {
			prevIdx, curIdx := eligible[pos-1], eligible[pos]
			if hasArrivedBetween(recharges, prevIdx, curIdx) {
				break
			}
			nextSum := sum + recharges[curIdx].CreditedExpected
			nextErr := math.Abs(credited - nextSum)
			if nextErr < bestErr {
				bestErr = nextErr
				bestEnd = pos + 1
				sum = nextSum
			} else {
				break
			}
		}

		batch := eligible[start:bestEnd]
		rem := credited
		for pos, idx := range batch {
			var alloc float64
			if pos == len(batch)-1 {
				alloc = rem
			} else {
				exp := recharges[idx].CreditedExpected
				if rem >= exp {
					alloc = exp
				} else if rem > 0 {
					alloc = rem
				}
				rem -= alloc
			}
			arr := repository.RechargeArrival{
				BeforeAt:         a.At,
				BalanceBefore:    a.Balance,
				CreditedActual:   alloc,
				ArrivedAt:        b.At,
				AnchorBalance:    b.Balance,
				AnchorSnapshotID: b.SnapshotID,
			}
			out = append(out, MatchedArrival{Index: idx, Arrival: arr})
			matched[idx] = true
		}
		claimed = append(claimed, repository.RechargeArrival{
			BeforeAt: a.At, ArrivedAt: b.At, AnchorSnapshotID: b.SnapshotID,
		})
	}
	return out
}

// hasLaterArrivedBy 第 i 笔之后是否存在已到账充值且其到账时刻不晚于 at。
func hasLaterArrivedBy(recharges []repository.UpstreamRecharge, i int, at time.Time) bool {
	for _, next := range recharges[i+1:] {
		if next.Arrival != nil && !next.Arrival.ArrivedAt.After(at) {
			return true
		}
	}
	return false
}

// hasArrivedBetween 下标 prevIdx 与 curIdx 之间是否存在已到账充值。
func hasArrivedBetween(recharges []repository.UpstreamRecharge, prevIdx, curIdx int) bool {
	for k := prevIdx + 1; k < curIdx; k++ {
		if recharges[k].Arrival != nil {
			return true
		}
	}
	return false
}

// isClaimed 台阶 a→b 是否已被其他充值认领。
func isClaimed(claimed []repository.RechargeArrival, a, b ReconcilePoint) bool {
	for _, c := range claimed {
		if c.AnchorSnapshotID == b.SnapshotID || (c.BeforeAt.Equal(a.At) && c.ArrivedAt.Equal(b.At)) {
			return true
		}
	}
	return false
}

// judgeRecharge 到账结论。coverage 为监控最早的成功快照时刻（nil = 没有数据）。
func judgeRecharge(r repository.UpstreamRecharge, tol float64, now time.Time, coverage *time.Time) (status string, shortfall float64) {
	if a := r.Arrival; a != nil {
		diff := a.CreditedActual - r.CreditedExpected
		switch {
		case diff < -tol:
			return RechargeStatusShort, -diff
		case diff > tol:
			return RechargeStatusOver, 0
		default:
			return RechargeStatusOK, 0
		}
	}
	switch {
	case coverage == nil || coverage.After(r.OccurredAt):
		return RechargeStatusUnknown, 0
	case now.Sub(r.OccurredAt) < rechargeArriveWindow:
		return RechargeStatusPending, 0
	default:
		return RechargeStatusMissing, r.CreditedExpected
	}
}

// CheckState 对账续算的起点：上一次取值的快照、当时的理论余额与差额、下一个对账点。
type CheckState struct {
	Point       ReconcilePoint
	Theoretical float64
	Diff        float64
	Next        time.Time
}

// runChecks 从 state 起按间隔生成对账记录，直到对账点超过 end（下一笔充值的台阶前点）或尚未可评估。
//
// points 为 state.Point 之后的点（升序，不含 state.Point）。对账点 cp 只在 cp+30min ≤ now 后评估，
// 取 [cp, cp+30min] 内的读数（没有则取本期内第一条）按差额取下中位数。
func runChecks(state CheckState, points []ReconcilePoint, interval time.Duration, tol float64, end, now time.Time) []repository.RechargeCheck {
	if interval <= 0 {
		return nil
	}
	seq := append([]ReconcilePoint{state.Point}, points...)
	prefix := make([]float64, len(seq)) // 自 seq[0] 起的累计消耗（中断段计 0）
	gaps := make([]int, len(seq))       // 自 seq[0] 起的中断次数
	for i := 1; i < len(seq); i++ {
		spend, ok := spendBetween(seq[i-1], seq[i])
		prefix[i], gaps[i] = prefix[i-1], gaps[i-1]
		if ok {
			prefix[i] += spend
		} else {
			gaps[i]++
		}
	}

	var out []repository.RechargeCheck
	k, curTheo, curDiff := 0, state.Theoretical, state.Diff
	for cp := state.Next; cp.Before(end) && !cp.Add(checkReadingWindow).After(now); cp = cp.Add(interval) {
		readings := readingsFor(seq, k, cp, interval, end)
		if len(readings) == 0 {
			continue // 本期没有数据：跳过，下一期与上一次取值比较
		}
		var clean []int
		for _, j := range readings {
			if gaps[j] == gaps[k] {
				clean = append(clean, j)
			}
		}
		c := repository.RechargeCheck{CheckpointAt: cp}
		var j int
		if len(clean) == 0 {
			// 数据中断：从本点重新起算，差额保持不变（不判异常）
			j = readings[0]
			c.Theoretical = seq[j].Balance - curDiff
			c.Diff = curDiff
			c.Status = repository.CheckStatusGap
		} else {
			diffOf := func(j int) float64 { return seq[j].Balance - (curTheo - (prefix[j] - prefix[k])) }
			sort.SliceStable(clean, func(a, b int) bool { return diffOf(clean[a]) < diffOf(clean[b]) })
			j = clean[(len(clean)-1)/2]
			c.Theoretical = curTheo - (prefix[j] - prefix[k])
			c.Diff = diffOf(j)
			c.PeriodChange = c.Diff - curDiff
			switch {
			case c.PeriodChange < -tol:
				c.Status = repository.CheckStatusDeduction
			case c.PeriodChange > tol:
				c.Status = repository.CheckStatusUnrecordedCredit
			default:
				c.Status = repository.CheckStatusOK
			}
		}
		c.SnapshotID, c.SnapshotAt = seq[j].SnapshotID, seq[j].At
		c.Actual = seq[j].Balance
		c.PeriodSpend = prefix[j] - prefix[k]
		out = append(out, c)
		k, curTheo, curDiff = j, c.Theoretical, c.Diff
	}
	return out
}

// readingsFor 对账点 cp 的读数下标：[cp, cp+30min] 内的点；没有则取本期（cp 起一个间隔内）第一条。
// 只取 k 之后、end 之前的点。
func readingsFor(seq []ReconcilePoint, k int, cp time.Time, interval time.Duration, end time.Time) []int {
	var in []int
	first := -1
	for j := k + 1; j < len(seq); j++ {
		at := seq[j].At
		if at.Before(cp) {
			continue
		}
		if !at.Before(end) || !at.Before(cp.Add(interval)) {
			break
		}
		if first < 0 {
			first = j
		}
		if !at.After(cp.Add(checkReadingWindow)) {
			in = append(in, j)
		}
	}
	if len(in) == 0 && first >= 0 {
		return []int{first}
	}
	return in
}

// reconcileTolerance 把人民币容差折成上游计价单位（rate = 1 上游单位折多少 CNY）。
func reconcileTolerance(tolCNY, rechargeRate float64) float64 {
	return tolCNY / effectiveRate(rechargeRate)
}

// effectiveRate 充值倍率兜底（≤0 视为 1）。
func effectiveRate(rate float64) float64 {
	if rate <= 0 {
		return 1
	}
	return rate
}
