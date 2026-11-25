package service

import (
	"fmt"
	"math"
	"testing"
	"time"

	"sub2api-account-monitor/internal/repository"
)

var reconcileT0 = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)

// series 用 (余额, 累计消耗) 序列构造点，每 10 分钟一个。
func series(pairs ...[2]float64) []ReconcilePoint {
	out := make([]ReconcilePoint, len(pairs))
	for i, p := range pairs {
		out[i] = ReconcilePoint{
			SnapshotID: int64(i + 1),
			At:         reconcileT0.Add(time.Duration(i) * 10 * time.Minute),
			Balance:    p[0],
			Consumed:   p[1],
		}
	}
	return out
}

func TestReconcileDetectSteps(t *testing.T) {
	type want struct {
		kind   string
		amount float64
		toSnap int64
	}
	cases := []struct {
		name   string
		points []ReconcilePoint
		want   []want
	}{
		{
			name:   "正常消费 I 不变",
			points: series([2]float64{100, 0}, [2]float64{90, 10}, [2]float64{70, 30}, [2]float64{65, 35}, [2]float64{50, 50}),
		},
		{
			name: "单点抖动被中位数滤掉",
			// 第 3 点余额读得晚，I 瞬时少 3
			points: series([2]float64{100, 0}, [2]float64{90, 10}, [2]float64{77, 20}, [2]float64{70, 30}, [2]float64{60, 40}),
		},
		{
			name:   "偷扣 20",
			points: series([2]float64{100, 0}, [2]float64{90, 10}, [2]float64{60, 20}, [2]float64{55, 25}, [2]float64{50, 30}),
			want:   []want{{repository.BalanceEventDeduction, 20, 3}},
		},
		{
			name:   "上游累计消耗被清零 → stats_reset",
			points: series([2]float64{100, 50}, [2]float64{90, 60}, [2]float64{90, 0}, [2]float64{85, 5}, [2]float64{80, 10}),
			want:   []want{{repository.BalanceEventStatsReset, 60, 3}},
		},
		{
			name:   "充值入账 100",
			points: series([2]float64{50, 0}, [2]float64{40, 10}, [2]float64{140, 10}, [2]float64{130, 20}, [2]float64{120, 30}),
			want:   []want{{repository.BalanceEventCredit, 100, 3}},
		},
		{
			name: "最新一步需要下一个点确认",
			// 第 4 点刚掉 20，后面还没有点
			points: series([2]float64{100, 0}, [2]float64{90, 10}, [2]float64{80, 20}, [2]float64{50, 30}),
		},
		{
			name:   "点数不足",
			points: series([2]float64{100, 0}, [2]float64{60, 0}, [2]float64{60, 0}),
		},
		{
			name: "偷扣后紧接着充值：净额保留为入账 50（充值核对会显示不足）",
			points: series([2]float64{100, 0}, [2]float64{100, 0}, [2]float64{50, 0},
				[2]float64{150, 0}, [2]float64{150, 0}, [2]float64{150, 0}),
			want: []want{{repository.BalanceEventCredit, 50, 4}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectSteps(tc.points, 1)
			if len(got) != len(tc.want) {
				t.Fatalf("事件数 = %d, want %d: %+v", len(got), len(tc.want), got)
			}
			for i, w := range tc.want {
				g := got[i]
				if g.Kind != w.kind || math.Abs(g.Amount-w.amount) > 1e-9 || g.ToSnapshotID != w.toSnap {
					t.Errorf("事件 %d = {%s %v snap=%d}, want {%s %v snap=%d}",
						i, g.Kind, g.Amount, g.ToSnapshotID, w.kind, w.amount, w.toSnap)
				}
			}
		})
	}
}

// 滤波后各台阶之和必须等于首尾净变化（中间点），保证钱不会在判定里丢失。
func TestReconcileDetectStepsConservesNet(t *testing.T) {
	pts := series([2]float64{100, 0}, [2]float64{100, 0}, [2]float64{70, 0}, [2]float64{70, 0},
		[2]float64{170, 0}, [2]float64{165, 5}, [2]float64{140, 5}, [2]float64{140, 5})
	sum := 0.0
	for _, e := range detectSteps(pts, 1) {
		if e.Kind == repository.BalanceEventCredit {
			sum += e.Amount
		} else {
			sum -= e.Amount
		}
	}
	if math.Abs(sum-45) > 1e-9 { // 100 → 145（-30 +100 -25）
		t.Errorf("台阶之和 = %v, want 45", sum)
	}
}

func TestReconcilePointsFromSnapshots(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	s := func(v string) *string { return &v }
	snaps := []*repository.BalanceSnapshot{
		{ID: 1, Source: "auto", Balance: f(10), Metrics: s(`{"total_actual_cost":5}`)},
		{ID: 2, Source: "auto", Balance: f(10), Metrics: nil},                            // 仪表盘失败
		{ID: 3, Source: "auto", Error: s("登录失败")},                                        // 采集失败
		{ID: 4, Source: "manual", Balance: f(10), Metrics: s(`{"total_actual_cost":5}`)}, // 手动记账
		{ID: 5, Source: "auto", Balance: f(10), Metrics: s(`{"today_actual_cost":1}`)},   // 缺累计
		{ID: 6, Source: "auto", Balance: f(8), Metrics: s(`{"total_actual_cost":7}`)},
	}
	got := pointsFromSnapshots(snaps)
	if len(got) != 2 || got[0].SnapshotID != 1 || got[1].SnapshotID != 6 {
		t.Fatalf("points = %+v, want 快照 1 与 6", got)
	}
	if got[1].Implied() != 15 {
		t.Errorf("I = %v, want 15", got[1].Implied())
	}
}

func credit(id int64, at time.Time, amount float64) repository.BalanceEvent {
	return repository.BalanceEvent{ID: id, Kind: repository.BalanceEventCredit, Amount: amount,
		FromAt: at.Add(-10 * time.Minute), ToAt: at}
}

func recharge(id int64, at time.Time, expected float64) repository.UpstreamRecharge {
	return repository.UpstreamRecharge{ID: id, OccurredAt: at, CreditedExpected: expected}
}

func TestReconcileAllocateRecharges(t *testing.T) {
	h := time.Hour
	cases := []struct {
		name          string
		recharges     []repository.UpstreamRecharge
		credits       []repository.BalanceEvent
		now           time.Time
		wantStatus    map[int64]string
		wantCredited  map[int64]float64
		wantUnclaimed map[int64]float64
	}{
		{
			name:         "足额到账",
			recharges:    []repository.UpstreamRecharge{recharge(1, reconcileT0, 100)},
			credits:      []repository.BalanceEvent{credit(10, reconcileT0.Add(5*time.Minute), 100)},
			now:          reconcileT0.Add(3 * h),
			wantStatus:   map[int64]string{1: RechargeStatusOK},
			wantCredited: map[int64]float64{1: 100},
		},
		{
			name:         "少加 → 到账不足",
			recharges:    []repository.UpstreamRecharge{recharge(1, reconcileT0, 100)},
			credits:      []repository.BalanceEvent{credit(10, reconcileT0.Add(5*time.Minute), 80)},
			now:          reconcileT0.Add(3 * h),
			wantStatus:   map[int64]string{1: RechargeStatusShort},
			wantCredited: map[int64]float64{1: 80},
		},
		{
			name:       "部分到账但仍在宽限期 → 待到账",
			recharges:  []repository.UpstreamRecharge{recharge(1, reconcileT0, 100)},
			credits:    []repository.BalanceEvent{credit(10, reconcileT0.Add(5*time.Minute), 80)},
			now:        reconcileT0.Add(30 * time.Minute),
			wantStatus: map[int64]string{1: RechargeStatusPending},
		},
		{
			name:       "48h 内无入账 → 待到账",
			recharges:  []repository.UpstreamRecharge{recharge(1, reconcileT0, 100)},
			now:        reconcileT0.Add(24 * h),
			wantStatus: map[int64]string{1: RechargeStatusPending},
		},
		{
			name:       "超 48h 无入账 → 未到账",
			recharges:  []repository.UpstreamRecharge{recharge(1, reconcileT0, 100)},
			now:        reconcileT0.Add(49 * h),
			wantStatus: map[int64]string{1: RechargeStatusMissing},
		},
		{
			name:         "两笔充值合并一次入账",
			recharges:    []repository.UpstreamRecharge{recharge(1, reconcileT0, 100), recharge(2, reconcileT0.Add(time.Minute), 50)},
			credits:      []repository.BalanceEvent{credit(10, reconcileT0.Add(10*time.Minute), 150)},
			now:          reconcileT0.Add(3 * h),
			wantStatus:   map[int64]string{1: RechargeStatusOK, 2: RechargeStatusOK},
			wantCredited: map[int64]float64{1: 100, 2: 50},
		},
		{
			name:         "一笔充值分两次入账",
			recharges:    []repository.UpstreamRecharge{recharge(1, reconcileT0, 100)},
			credits:      []repository.BalanceEvent{credit(10, reconcileT0.Add(10*time.Minute), 60), credit(11, reconcileT0.Add(5*h), 40)},
			now:          reconcileT0.Add(6 * h),
			wantStatus:   map[int64]string{1: RechargeStatusOK},
			wantCredited: map[int64]float64{1: 100},
		},
		{
			name:          "登记晚于实际入账 1h 仍能匹配；多出的部分为未登记入账",
			recharges:     []repository.UpstreamRecharge{recharge(1, reconcileT0.Add(h), 100)},
			credits:       []repository.BalanceEvent{credit(10, reconcileT0, 130)},
			now:           reconcileT0.Add(4 * h),
			wantStatus:    map[int64]string{1: RechargeStatusOK},
			wantUnclaimed: map[int64]float64{10: 30},
		},
		{
			name:          "时间窗外的入账不认领",
			recharges:     []repository.UpstreamRecharge{recharge(1, reconcileT0.Add(10*h), 100)},
			credits:       []repository.BalanceEvent{credit(10, reconcileT0, 100)},
			now:           reconcileT0.Add(11 * h),
			wantStatus:    map[int64]string{1: RechargeStatusPending},
			wantUnclaimed: map[int64]float64{10: 100},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matches, unclaimed := allocateRecharges(tc.recharges, tc.credits, 1, tc.now)
			for id, st := range tc.wantStatus {
				if matches[id].Status != st {
					t.Errorf("充值 %d 状态 = %s, want %s（%+v）", id, matches[id].Status, st, matches[id])
				}
			}
			for id, c := range tc.wantCredited {
				if math.Abs(matches[id].Credited-c) > 1e-9 {
					t.Errorf("充值 %d 实到 = %v, want %v", id, matches[id].Credited, c)
				}
			}
			if tc.wantUnclaimed != nil && fmt.Sprint(unclaimed) != fmt.Sprint(tc.wantUnclaimed) {
				t.Errorf("未认领 = %v, want %v", unclaimed, tc.wantUnclaimed)
			}
		})
	}
}

func TestReconcileTolerance(t *testing.T) {
	if got := reconcileTolerance(1, 0.1); math.Abs(got-10) > 1e-9 {
		t.Errorf("¥1 @0.1 = %v U, want 10", got)
	}
	if got := reconcileTolerance(1, 0); got != 1 {
		t.Errorf("rate≤0 回退 1，got %v", got)
	}
}
