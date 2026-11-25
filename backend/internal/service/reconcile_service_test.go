package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"sub2api-account-monitor/internal/pkg/secretbox"
	"sub2api-account-monitor/internal/repository"
)

// 端到端：真实快照（metrics JSON）→ AfterSync 检测 → 异动落库 + 告警锁存 → 充值核对。
func TestReconcileServiceEndToEnd(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	providers := repository.NewProviderRepo(store, &secretbox.Box{})
	balances := repository.NewBalanceRepo(store)
	recharges := repository.NewRechargeRepo(store)
	settings, err := NewSettingsService(repository.NewSettingsRepo(store))
	if err != nil {
		t.Fatal(err)
	}
	// rate 0.1（1 元充 10U）+ 默认容差 ¥1 → 容差 10U
	p, err := providers.Create(ctx, repository.CreateParams{Name: "对账端到端", BalanceType: "sub2api", RechargeRate: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	svc := NewReconcileService(providers, balances, recharges, settings, nil, time.UTC, 90)
	svc.now = func() time.Time { return now }

	// (余额, 累计消耗)，每小时一个点：第 3 点被记录外扣 190，第 5 点入账 1010
	series := [][2]float64{{1000, 0}, {990, 10}, {790, 20}, {780, 30}, {1780, 40}, {1770, 50}}
	var last *repository.BalanceSnapshot
	var creditAt time.Time
	for i, v := range series {
		bal := v[0]
		metrics := fmt.Sprintf(`{"total_actual_cost":%v}`, v[1])
		snap := &repository.BalanceSnapshot{ProviderID: p.ID, Balance: &bal, Currency: "USD", Source: "auto", Metrics: &metrics}
		if err := balances.InsertSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
		at := now.Add(-time.Duration(len(series)-i) * time.Hour)
		if _, err := store.DB().ExecContext(ctx, `UPDATE balance_snapshots SET created_at = ? WHERE id = ?`, at, snap.ID); err != nil {
			t.Fatal(err)
		}
		if i == 4 {
			creditAt = at
		}
		last = snap
	}

	// 应到 1200、实到 1010 → 到账不足 190；一笔 30 天前的充值早于监控数据 → 无法核对
	short, err := recharges.CreateRecharge(ctx, p.ID, repository.RechargeParams{PaidCNY: 120, CreditedExpected: 1200, OccurredAt: creditAt.Add(-5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	old, err := recharges.CreateRecharge(ctx, p.ID, repository.RechargeParams{PaidCNY: 10, CreditedExpected: 100, OccurredAt: now.AddDate(0, 0, -30)})
	if err != nil {
		t.Fatal(err)
	}

	p, _ = providers.GetByID(ctx, p.ID)
	svc.HandleSyncOutcome(SyncOutcome{Provider: p, Snapshot: last})
	svc.HandleSyncOutcome(SyncOutcome{Provider: p, Snapshot: last}) // 重复同步必须幂等

	view, err := svc.View(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Events) != 2 {
		t.Fatalf("异动数 = %d, want 2: %+v", len(view.Events), view.Events)
	}
	kinds := map[string]repository.BalanceEvent{}
	for _, e := range view.Events {
		kinds[e.Kind] = e
	}
	if d := kinds[repository.BalanceEventDeduction]; d.Amount != 190 || d.NotifiedAt == nil {
		t.Errorf("不明扣减 = %+v，want 190 且已锁存告警", d)
	}
	if c := kinds[repository.BalanceEventCredit]; c.Amount != 1010 {
		t.Errorf("入账 = %+v，want 1010", c)
	}
	if m := view.Matches[short.ID]; m.Status != RechargeStatusShort || m.Shortfall != 190 {
		t.Errorf("充值核对 = %+v，want short 差 190", m)
	}
	if m := view.Matches[old.ID]; m.Status != RechargeStatusUnknown {
		t.Errorf("早于监控数据的充值 = %+v，want unknown", m)
	}
	if got, _ := recharges.GetRecharge(ctx, short.ID); got.AlertedAt == nil {
		t.Error("到账不足的充值应写入告警锁存")
	}
	if got, _ := recharges.GetRecharge(ctx, old.ID); got.AlertedAt != nil {
		t.Error("无法核对的旧充值不应告警")
	}

	// 回扫不产生重复
	added, err := svc.Rescan(ctx, p.ID)
	if err != nil || added != 0 {
		t.Errorf("回扫新增 = %d err=%v, want 0", added, err)
	}
}

// 有效点相隔数天（采集中断 / 仪表盘持续失败）时，同步后的增量检测仍要评估到台阶。
func TestReconcileServiceSparsePoints(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	providers := repository.NewProviderRepo(store, &secretbox.Box{})
	balances := repository.NewBalanceRepo(store)
	settings, err := NewSettingsService(repository.NewSettingsRepo(store))
	if err != nil {
		t.Fatal(err)
	}
	p, err := providers.Create(ctx, repository.CreateParams{Name: "稀疏站", BalanceType: "sub2api", RechargeRate: 1})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewReconcileService(providers, balances, repository.NewRechargeRepo(store), settings, nil, time.UTC, 90)

	now := time.Now().UTC()
	var last *repository.BalanceSnapshot
	for i, v := range [][2]float64{{100, 0}, {100, 0}, {60, 0}, {60, 0}} { // 第 3 点偷扣 40
		bal := v[0]
		metrics := fmt.Sprintf(`{"total_actual_cost":%v}`, v[1])
		snap := &repository.BalanceSnapshot{ProviderID: p.ID, Balance: &bal, Currency: "USD", Source: "auto", Metrics: &metrics}
		if err := balances.InsertSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
		at := now.AddDate(0, 0, -3*(4-i)) // 每 3 天一个点，跨度远超 2 天
		if _, err := store.DB().ExecContext(ctx, `UPDATE balance_snapshots SET created_at = ? WHERE id = ?`, at, snap.ID); err != nil {
			t.Fatal(err)
		}
		last = snap
	}
	svc.HandleSyncOutcome(SyncOutcome{Provider: p, Snapshot: last})

	view, err := svc.View(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Events) != 1 || view.Events[0].Kind != repository.BalanceEventDeduction || view.Events[0].Amount != 40 {
		t.Fatalf("稀疏点应检出扣减 40，got %+v", view.Events)
	}
}
