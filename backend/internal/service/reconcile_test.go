package service

import (
	"math"
	"testing"
	"time"

	"sub2api-account-monitor/internal/repository"
)

var reconcileT0 = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)

// pt 构造一个点：第 m 分钟，余额，上游 total，上游 today。
func pt(id int64, m int, bal, total, today float64) ReconcilePoint {
	td := today
	return ReconcilePoint{SnapshotID: id, At: reconcileT0.Add(time.Duration(m) * time.Minute), Balance: bal, Consumed: total, Today: &td}
}

// steady 从 start 起每 10 分钟一个点，每点消耗 spend，余额同步扣减（无异常）。
func steady(firstID int64, startMin, n int, bal, total, today, spend float64) []ReconcilePoint {
	out := make([]ReconcilePoint, n)
	for i := 0; i < n; i++ {
		out[i] = pt(firstID+int64(i), startMin+10*i, bal-spend*float64(i), total+spend*float64(i), today+spend*float64(i))
	}
	return out
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestReconcileSpendBetween(t *testing.T) {
	cases := []struct {
		name string
		a, b ReconcilePoint
		want float64
		ok   bool
	}{
		{"同日正常", pt(1, 0, 100, 50, 5), pt(2, 10, 90, 60, 15), 10, true},
		{"上游清旧日志：total 回退、today 正常", pt(1, 0, 100, 500, 5), pt(2, 10, 90, 380, 15), 10, true},
		{"闲置站清日志：total 回退、today 不动", pt(1, 0, 100, 500, 0), pt(2, 10, 100, 480, 0), 0, true},
		{"上游跨日：today 归零，total 自洽", pt(1, 0, 100, 500, 80), pt(2, 10, 90, 510, 3), 10, true},
		{"跨日且 total 也被清理：算不出", pt(1, 0, 100, 500, 80), pt(2, 10, 90, 400, 3), 0, false},
		{"漏判跨日：today 偏小，取 total", pt(1, 0, 100, 500, 1), pt(2, 10, 70, 530, 2), 30, true},
		{"读数微差：优先 total（实测更准）", pt(1, 0, 100, 500, 5), pt(2, 10, 89, 511, 18), 11, true},
		{"清日志但 total 仍在涨：比 today 少太多，改用 today", pt(1, 0, 100, 500, 5), pt(2, 10, 0, 560, 105), 100, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := spendBetween(tc.a, tc.b)
			if ok != tc.ok || (ok && !near(got, tc.want)) {
				t.Errorf("spend = %v,%v want %v,%v", got, ok, tc.want, tc.ok)
			}
		})
	}
	// 缺 today（new-api 今日统计失败）：用 total
	a, b := pt(1, 0, 100, 50, 0), pt(2, 10, 90, 60, 0)
	a.Today, b.Today = nil, nil
	if got, ok := spendBetween(a, b); !ok || !near(got, 10) {
		t.Errorf("缺 today: %v,%v", got, ok)
	}
}

func recharge(at time.Time, expected float64) repository.UpstreamRecharge {
	return repository.UpstreamRecharge{ID: 1, OccurredAt: at, CreditedExpected: expected}
}

// fa 按默认 48h 窗口、无已认领台阶识别到账。
func fa(pts []ReconcilePoint, r repository.UpstreamRecharge) *repository.RechargeArrival {
	return findArrival(pts, r, 5, r.OccurredAt.Add(rechargeArriveWindow), nil)
}

func TestReconcileFindArrival(t *testing.T) {
	// 用户的例子：余额 100，充值 10000，实际到账 10010 → 起算 10110（期间消耗 0）
	pts := []ReconcilePoint{pt(1, 0, 100, 0, 0), pt(2, 10, 100, 0, 0), pt(3, 20, 10110, 0, 0), pt(4, 30, 10110, 0, 0)}
	a := fa(pts, recharge(reconcileT0.Add(15*time.Minute), 10000))
	if a == nil || !near(a.CreditedActual, 10010) || !near(a.BalanceBefore, 100) || !near(a.AnchorBalance, 10110) || a.AnchorSnapshotID != 3 {
		t.Fatalf("到账 = %+v", a)
	}

	// 到账期间有消耗：余额 100 → 9990，期间消耗 20 → 实到 9910
	pts = []ReconcilePoint{pt(1, 0, 100, 0, 0), pt(2, 10, 9990, 20, 20)}
	if a = fa(pts, recharge(reconcileT0, 10000)); a == nil || !near(a.CreditedActual, 9910) {
		t.Fatalf("含消耗的到账 = %+v", a)
	}

	// 登记时间比实际晚 1 小时：仍在 −2h 窗口内
	pts = []ReconcilePoint{pt(1, 0, 100, 0, 0), pt(2, 10, 1100, 0, 0)}
	if a = fa(pts, recharge(reconcileT0.Add(70*time.Minute), 1000)); a == nil {
		t.Fatal("登记偏晚 1h 应仍能识别到账")
	}

	// 读数抖动（+3）不是到账；台阶不足应到 10% 也不算
	pts = []ReconcilePoint{pt(1, 0, 100, 0, 0), pt(2, 10, 103, 0, 0), pt(3, 20, 160, 0, 0)}
	if a = fa(pts, recharge(reconcileT0, 1000)); a != nil {
		t.Fatalf("抖动与小额上涨不应认作到账: %+v", a)
	}

	// 窗口外的上涨不认
	pts = []ReconcilePoint{pt(1, 0, 100, 0, 0), pt(2, 10, 1100, 0, 0)}
	if a = fa(pts, recharge(reconcileT0.Add(5*time.Hour), 1000)); a != nil {
		t.Fatalf("窗口外不应识别: %+v", a)
	}

	// 已被其他充值认领的台阶跳过，取下一个（两笔充值落在相邻两次同步之间）
	pts = []ReconcilePoint{pt(1, 0, 100, 0, 0), pt(2, 10, 1100, 0, 0), pt(3, 20, 1600, 0, 0)}
	claimed := []repository.RechargeArrival{{BeforeAt: pts[0].At, ArrivedAt: pts[1].At, AnchorSnapshotID: 2}}
	r := recharge(reconcileT0, 500)
	if a = findArrival(pts, r, 5, r.OccurredAt.Add(rechargeArriveWindow), claimed); a == nil || a.AnchorSnapshotID != 3 || !near(a.CreditedActual, 500) {
		t.Fatalf("应跳过已认领台阶、认领 2→3: %+v", a)
	}

	// 截止点之后的台阶不认（属于下一笔充值）
	if a = findArrival(pts, r, 5, reconcileT0.Add(5*time.Minute), nil); a != nil {
		t.Fatalf("截止后不应识别: %+v", a)
	}
}

func TestReconcileArrivalUntil(t *testing.T) {
	rs := []repository.UpstreamRecharge{recharge(reconcileT0, 1000), recharge(reconcileT0.Add(10*time.Hour), 1000), recharge(reconcileT0.Add(10*time.Hour+30*time.Minute), 500)}
	if got := arrivalUntil(rs, 0); !got.Equal(reconcileT0.Add(8 * time.Hour)) {
		t.Errorf("前一笔的识别截止应为下一笔窗口起点 8h，got %v", got.Sub(reconcileT0))
	}
	if got := arrivalUntil(rs, 1); !got.Equal(rs[1].OccurredAt.Add(rechargeArriveWindow)) {
		t.Errorf("相隔不足 2h 不收窄，got %v", got.Sub(reconcileT0))
	}
	if got := arrivalUntil(rs, 2); !got.Equal(rs[2].OccurredAt.Add(rechargeArriveWindow)) {
		t.Errorf("最后一笔为 +48h，got %v", got.Sub(reconcileT0))
	}
}

func TestReconcileJudgeRecharge(t *testing.T) {
	cov := reconcileT0.Add(-24 * time.Hour)
	arrived := func(credited float64) repository.UpstreamRecharge {
		r := recharge(reconcileT0, 1000)
		r.Arrival = &repository.RechargeArrival{CreditedActual: credited}
		return r
	}
	cases := []struct {
		name      string
		r         repository.UpstreamRecharge
		now       time.Time
		coverage  *time.Time
		want      string
		shortfall float64
	}{
		{"足额", arrived(1002), reconcileT0.Add(time.Hour), &cov, RechargeStatusOK, 0},
		{"多到账（提示）", arrived(1010), reconcileT0.Add(time.Hour), &cov, RechargeStatusOver, 0},
		{"到账不足", arrived(810), reconcileT0.Add(time.Hour), &cov, RechargeStatusShort, 190},
		{"48h 内未到账 → 待到账", recharge(reconcileT0, 1000), reconcileT0.Add(24 * time.Hour), &cov, RechargeStatusPending, 0},
		{"超 48h 未到账", recharge(reconcileT0, 1000), reconcileT0.Add(49 * time.Hour), &cov, RechargeStatusMissing, 1000},
		{"早于监控数据 → 无法核对", recharge(reconcileT0, 1000), reconcileT0.Add(49 * time.Hour), timePtr(reconcileT0.Add(time.Hour)), RechargeStatusUnknown, 0},
		{"没有任何数据 → 无法核对", recharge(reconcileT0, 1000), reconcileT0.Add(49 * time.Hour), nil, RechargeStatusUnknown, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, sf := judgeRecharge(tc.r, 5, tc.now, tc.coverage)
			if got != tc.want || !near(sf, tc.shortfall) {
				t.Errorf("= %s,%v want %s,%v", got, sf, tc.want, tc.shortfall)
			}
		})
	}
}

func timePtr(t time.Time) *time.Time { return &t }

// startState 从第一个点起算（理论 = 实际，差额 0），首个对账点在 interval 之后。
func startState(points []ReconcilePoint, interval time.Duration) CheckState {
	return CheckState{Point: points[0], Theoretical: points[0].Balance, Next: points[0].At.Add(interval)}
}

func statuses(checks []repository.RechargeCheck) []string {
	out := make([]string, len(checks))
	for i, c := range checks {
		out[i] = c.Status
	}
	return out
}

func TestReconcileRunChecks(t *testing.T) {
	const tol = 5.0
	interval := time.Hour
	end := farFuture

	t.Run("正常消耗：每次对账都 ok，理论余额随消耗递减", func(t *testing.T) {
		pts := steady(1, 0, 19, 10110, 0, 0, 10) // 3 小时，每 10 分钟消耗 10
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[18].At)
		if len(checks) != 2 { // 60、120 分钟两个对账点可评估（180 分钟的还没过 30 分钟）
			t.Fatalf("对账数 = %d: %+v", len(checks), checks)
		}
		for _, c := range checks {
			if c.Status != repository.CheckStatusOK || !near(c.Diff, 0) || !near(c.Theoretical, c.Actual) {
				t.Errorf("对账 = %+v", c)
			}
		}
		// 取值点是对账点后 30 分钟内读数的中位数，本期消耗 = 起算余额 − 取值点余额
		if !near(checks[0].PeriodSpend, 10110-checks[0].Actual) || checks[0].SnapshotAt.Before(checks[0].CheckpointAt) {
			t.Errorf("第一期 = %+v", checks[0])
		}
	})

	t.Run("偷扣 20：下一个对账点报 deduction，本期变化 −20", func(t *testing.T) {
		pts := steady(1, 0, 19, 10000, 0, 0, 10)
		for i := 9; i < len(pts); i++ { // 第 90 分钟起余额额外少 20
			pts[i].Balance -= 20
		}
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[18].At)
		if got := statuses(checks); len(got) != 2 || got[0] != "ok" || got[1] != "deduction" {
			t.Fatalf("状态 = %v", got)
		}
		if !near(checks[1].PeriodChange, -20) || !near(checks[1].Diff, -20) {
			t.Errorf("扣减对账 = %+v", checks[1])
		}
	})

	t.Run("读数抖动（连续 2 点下凹 3）不报", func(t *testing.T) {
		pts := steady(1, 0, 19, 10000, 0, 0, 10)
		pts[6].Balance -= 3 // 60 分钟对账点的读数
		pts[7].Balance -= 3
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[18].At)
		for _, c := range checks {
			if c.Status != repository.CheckStatusOK {
				t.Errorf("抖动被误报: %+v", c)
			}
		}
	})

	t.Run("闲置站上游清日志：total 每期下降，不报", func(t *testing.T) {
		var pts []ReconcilePoint
		for i := 0; i < 19; i++ {
			pts = append(pts, pt(int64(i+1), 10*i, 1764, 1448-float64(i)*3, 0))
		}
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[18].At)
		for _, c := range checks {
			if c.Status != repository.CheckStatusOK || !near(c.PeriodSpend, 0) {
				t.Errorf("清日志被误报: %+v", c)
			}
		}
	})

	t.Run("上游跨日 today 归零：正常衔接", func(t *testing.T) {
		pts := steady(1, 0, 7, 1000, 500, 90, 10)
		pts = append(pts, steady(8, 70, 12, 930, 570, 0, 10)...) // 70 分钟时上游跨日，today 从 0 起
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[len(pts)-1].At)
		for _, c := range checks {
			if c.Status != repository.CheckStatusOK {
				t.Errorf("跨日误报: %+v", c)
			}
		}
	})

	t.Run("跨日且 total 被清理：标 gap 并重新起算，之后的偷扣仍能报", func(t *testing.T) {
		pts := steady(1, 0, 7, 1000, 500, 90, 10)
		pts = append(pts, steady(8, 70, 18, 930, 100, 5, 10)...) // total 从 560 掉到 100：算不出
		for i := 15; i < len(pts); i++ {                         // 150 分钟起偷扣 30
			pts[i].Balance -= 30
		}
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[len(pts)-1].At)
		if got := statuses(checks); len(got) < 3 || got[0] != "ok" || got[1] != "gap" || got[2] != "deduction" {
			t.Fatalf("状态 = %v", got)
		}
	})

	t.Run("未登记入账 +6700 只提示，之后的偷扣仍能报", func(t *testing.T) {
		pts := steady(1, 0, 25, 1000, 0, 0, 10)
		for i := 8; i < len(pts); i++ { // 80 分钟入账 6700
			pts[i].Balance += 6700
		}
		for i := 16; i < len(pts); i++ { // 160 分钟偷扣 25
			pts[i].Balance -= 25
		}
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[24].At)
		if got := statuses(checks); len(got) != 3 || got[0] != "ok" || got[1] != "unrecorded_credit" || got[2] != "deduction" {
			t.Fatalf("状态 = %v", got)
		}
		if !near(checks[2].PeriodChange, -25) {
			t.Errorf("扣减变化 = %v", checks[2].PeriodChange)
		}
	})

	t.Run("对账截止到下一笔充值的台阶前点", func(t *testing.T) {
		pts := steady(1, 0, 25, 1000, 0, 0, 10)
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, reconcileT0.Add(130*time.Minute), pts[24].At)
		if len(checks) != 2 {
			t.Fatalf("截止后不应再对账: %d", len(checks))
		}
	})

	t.Run("续算：从上次取值点接着算，结果与一次算完一致", func(t *testing.T) {
		pts := steady(1, 0, 25, 1000, 0, 0, 10)
		pts[20].Balance -= 40
		pts[21].Balance -= 40
		pts[22].Balance -= 40
		pts[23].Balance -= 40
		pts[24].Balance -= 40
		all := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[24].At)
		first := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[12].At)
		last := first[len(first)-1]
		var cur ReconcilePoint
		var rest []ReconcilePoint
		for i, p := range pts {
			if p.SnapshotID == last.SnapshotID {
				cur, rest = p, pts[i+1:]
			}
		}
		more := runChecks(CheckState{Point: cur, Theoretical: last.Theoretical, Diff: last.Diff, Next: last.CheckpointAt.Add(interval)},
			rest, interval, tol, end, pts[24].At)
		got := append(first, more...)
		if len(got) != len(all) {
			t.Fatalf("续算条数 %d != 一次算完 %d", len(got), len(all))
		}
		for i := range all {
			if got[i].Status != all[i].Status || !near(got[i].Diff, all[i].Diff) || got[i].SnapshotID != all[i].SnapshotID {
				t.Errorf("第 %d 条不一致: %+v vs %+v", i, got[i], all[i])
			}
		}
	})

	t.Run("本期没有数据：跳过，下一期与上次取值比较", func(t *testing.T) {
		pts := steady(1, 0, 7, 1000, 0, 0, 10)                          // 0～60 分钟
		pts = append(pts, steady(8, 180, 7, 1000-180, 180, 180, 10)...) // 停机到 180 分钟
		checks := runChecks(startState(pts, interval), pts[1:], interval, tol, end, pts[len(pts)-1].At)
		var cps []int
		for _, c := range checks {
			cps = append(cps, int(c.CheckpointAt.Sub(reconcileT0).Minutes()))
			if c.Status != repository.CheckStatusOK {
				t.Errorf("停机期间误报: %+v", c)
			}
		}
		if len(cps) != 2 || cps[0] != 60 || cps[1] != 180 {
			t.Errorf("对账点 = %v, want [60 180]", cps)
		}
	})
}

func TestReconcileTolerance(t *testing.T) {
	if got := reconcileTolerance(5, 0.1); !near(got, 50) {
		t.Errorf("¥5 @0.1 = %v U, want 50", got)
	}
	if got := reconcileTolerance(5, 0); got != 5 {
		t.Errorf("rate≤0 回退 1，got %v", got)
	}
}

func TestMatchArrivalsOutageMergesBatchAndPreservesEarlier(t *testing.T) {
	// 复现 walk 真实断档：12-01 09:04 之后同步持续超时，直到 12-02 00:10 恢复；
	// 期间跨日且发生 4 笔充值（6700×3 + 13400 = 33500），恢复台阶 Δ余额+消耗 = 33503.25。
	loc := time.FixedZone("CST", 8*3600)
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, loc) }
	nov30 := func(h, m int) time.Time { return time.Date(2026, 11, 30, h, m, 0, 0, loc) }

	prevArrived := &repository.RechargeArrival{
		BeforeAt:         nov30(17, 50),
		BalanceBefore:    3768.36,
		CreditedActual:   13400.92,
		ArrivedAt:        nov30(18, 4),
		AnchorBalance:    16420.54,
		AnchorSnapshotID: 100,
	}
	recharges := []repository.UpstreamRecharge{
		{ID: 1, OccurredAt: nov30(14, 30), CreditedExpected: 6690},                           // 早于已到账的 #2，不应被卷入 12-01 断档
		{ID: 2, OccurredAt: nov30(17, 51), CreditedExpected: 13400, Arrival: prevArrived},     // 已到账
		{ID: 3, OccurredAt: at(1, 11, 23), CreditedExpected: 6700},                           // 断档内第 1 笔
		{ID: 4, OccurredAt: at(1, 16, 5), CreditedExpected: 6700},                            // 断档内第 2 笔
		{ID: 5, OccurredAt: at(1, 17, 20), CreditedExpected: 6700},                           // 断档内第 3 笔
		{ID: 6, OccurredAt: at(2, 0, 2), CreditedExpected: 13400},                            // 断档内第 4 笔
	}

	td1, td2 := 10000.0, 120.0
	points := []ReconcilePoint{
		{SnapshotID: 200, At: at(1, 9, 4), Balance: 5014.82, Consumed: 200000.0, Today: &td1},
		{SnapshotID: 201, At: at(2, 0, 10), Balance: 16363.31, Consumed: 222154.76, Today: &td2},
	}

	got := matchArrivals(points, recharges, 10, at(2, 9, 40))
	if len(got) != 4 {
		t.Fatalf("匹配笔数 = %d, want 4: %+v", len(got), got)
	}
	wantIdx := []int{2, 3, 4, 5}
	wantCred := []float64{6700, 6700, 6700, 13403.25}
	cov := nov30(0, 0)
	for i, m := range got {
		if m.Index != wantIdx[i] {
			t.Fatalf("第 %d 笔下标 = %d, want %d", i, m.Index, wantIdx[i])
		}
		if math.Abs(m.Arrival.CreditedActual-wantCred[i]) > 1e-2 {
			t.Errorf("第 %d 笔实到 = %.4f, want %.4f", i, m.Arrival.CreditedActual, wantCred[i])
		}
		if m.Arrival.AnchorSnapshotID != 201 || !m.Arrival.BeforeAt.Equal(at(1, 9, 4)) {
			t.Errorf("第 %d 笔起算台阶错误: %+v", i, m.Arrival)
		}
		a := m.Arrival
		recharges[m.Index].Arrival = &a
		status, sf := judgeRecharge(recharges[m.Index], 10, at(2, 9, 40), &cov)
		if status != RechargeStatusOK || sf != 0 {
			t.Errorf("第 %d 笔状态 = %s (shortfall=%v), want ok", i, status, sf)
		}
	}

	// 同批前 3 笔被下一笔接替，只有最后 1 笔（#6）负责后续定期对账；#2 止于断档前快照 09:04
	if !checkEnd(recharges, 1).Equal(at(1, 9, 4)) {
		t.Errorf("#2 对账截止 = %v, want 12-01 09:04", checkEnd(recharges, 1))
	}
	for _, idx := range []int{2, 3, 4} {
		if !checkEnd(recharges, idx).Equal(at(1, 9, 4)) {
			t.Errorf("#%d 应由同批下一笔接替", idx+1)
		}
	}
	if !checkEnd(recharges, 5).Equal(farFuture) {
		t.Errorf("#6 应接替后续定期对账, got end=%v", checkEnd(recharges, 5))
	}
}

func TestMatchArrivalsPartialAndShortfallInOutage(t *testing.T) {
	t.Run("断档内先到前 3 笔、第 4 笔在后续快照才到", func(t *testing.T) {
		rs := []repository.UpstreamRecharge{
			{ID: 1, OccurredAt: reconcileT0.Add(2 * time.Hour), CreditedExpected: 6700},
			{ID: 2, OccurredAt: reconcileT0.Add(6 * time.Hour), CreditedExpected: 6700},
			{ID: 3, OccurredAt: reconcileT0.Add(8 * time.Hour), CreditedExpected: 6700},
			{ID: 4, OccurredAt: reconcileT0.Add(14 * time.Hour), CreditedExpected: 13400},
		}
		pts := []ReconcilePoint{
			pt(1, 0, 1000, 0, 0),
			pt(2, 15*60, 21100, 0, 0),      // +20100（仅前 3 笔）
			pt(3, 15*60+20, 34500, 0, 0),   // +13400（第 4 笔）
		}
		got := matchArrivals(pts, rs, 10, reconcileT0.Add(16*time.Hour))
		if len(got) != 4 {
			t.Fatalf("匹配数 = %d, want 4: %+v", len(got), got)
		}
		for i := 0; i < 3; i++ {
			if got[i].Arrival.AnchorSnapshotID != 2 || !near(got[i].Arrival.CreditedActual, 6700) {
				t.Errorf("第 %d 笔应落快照 2 且实到 6700: %+v", i, got[i])
			}
		}
		if got[3].Index != 3 || got[3].Arrival.AnchorSnapshotID != 3 || !near(got[3].Arrival.CreditedActual, 13400) {
			t.Errorf("第 4 笔应单独落快照 3 且实到 13400: %+v", got[3])
		}
	})

	t.Run("合并到账少加 500：最后一笔报到账不足 500", func(t *testing.T) {
		rs := []repository.UpstreamRecharge{
			{ID: 1, OccurredAt: reconcileT0.Add(2 * time.Hour), CreditedExpected: 6700},
			{ID: 2, OccurredAt: reconcileT0.Add(6 * time.Hour), CreditedExpected: 6700},
			{ID: 3, OccurredAt: reconcileT0.Add(14 * time.Hour), CreditedExpected: 13400},
		}
		pts := []ReconcilePoint{
			pt(1, 0, 1000, 0, 0),
			pt(2, 15*60, 27300, 0, 0), // +26300（应到 26800，少 500）
		}
		got := matchArrivals(pts, rs, 10, reconcileT0.Add(16*time.Hour))
		if len(got) != 3 {
			t.Fatalf("匹配数 = %d, want 3", len(got))
		}
		cov := reconcileT0.Add(-time.Hour)
		last := rs[2]
		a := got[2].Arrival
		last.Arrival = &a
		st, sf := judgeRecharge(last, 10, reconcileT0.Add(16*time.Hour), &cov)
		if st != RechargeStatusShort || !near(sf, 500) {
			t.Errorf("最后一笔状态 = %s (shortfall=%v), want short(500)", st, sf)
		}
	})

	t.Run("快照正常时，旧未到账充值不得跨窗口抢走后续充值的台阶", func(t *testing.T) {
		rs := []repository.UpstreamRecharge{
			{ID: 1, OccurredAt: reconcileT0, CreditedExpected: 1000},
			{ID: 2, OccurredAt: reconcileT0.Add(10 * time.Hour), CreditedExpected: 1000},
		}
		pts := []ReconcilePoint{
			pt(1, 0, 100, 0, 0),
			pt(2, 60, 100, 0, 0),
			pt(3, 600, 100, 0, 0),
			pt(4, 610, 1100, 0, 0), // 10:10 仅第 2 笔到账
		}
		got := matchArrivals(pts, rs, 5, reconcileT0.Add(12*time.Hour))
		if len(got) != 1 || got[0].Index != 1 || got[0].Arrival.AnchorSnapshotID != 4 {
			t.Fatalf("只应匹配第 2 笔，实际: %+v", got)
		}
	})
}

func TestUnarrivedWindowsClustersOverlaps(t *testing.T) {
	now := reconcileT0.Add(60 * 24 * time.Hour)
	rs := []repository.UpstreamRecharge{
		{ID: 1, OccurredAt: now.Add(-40 * 24 * time.Hour)}, // 独立旧簇
		{ID: 2, OccurredAt: now.Add(-15 * time.Hour)},      // 近簇
		{ID: 3, OccurredAt: now.Add(-10 * time.Hour)},      // 与 #2 重叠
		{ID: 4, OccurredAt: now.Add(-2 * time.Hour)},       // 与 #3 重叠
	}
	wins := unarrivedWindows(rs, now)
	if len(wins) != 2 {
		t.Fatalf("簇数 = %d, want 2: %+v", len(wins), wins)
	}
	if !wins[1].lo.Equal(rs[1].OccurredAt.Add(-rechargeLeadWindow)) || !wins[1].hi.Equal(now) {
		t.Errorf("近簇窗口 = %+v", wins[1])
	}
}
