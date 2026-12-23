package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sub2api-account-monitor/internal/notify"
	"sub2api-account-monitor/internal/pkg/secretbox"
	"sub2api-account-monitor/internal/repository"
)

// reconcileFixture 隔离库 + 一个站点 + 捕获推送的假飞书 webhook。
type reconcileFixture struct {
	store     *repository.Store
	svc       *ReconcileService
	providers *repository.ProviderRepo
	balances  *repository.BalanceRepo
	recharges *repository.RechargeRepo
	settings  *SettingsService
	p         *repository.Provider
	pushes    chan string
}

func newReconcileFixture(t *testing.T, now time.Time) *reconcileFixture {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	f := &reconcileFixture{
		store:     store,
		providers: repository.NewProviderRepo(store, &secretbox.Box{}),
		balances:  repository.NewBalanceRepo(store),
		recharges: repository.NewRechargeRepo(store),
		pushes:    make(chan string, 10),
	}
	var err error
	if f.settings, err = NewSettingsService(repository.NewSettingsRepo(store)); err != nil {
		t.Fatal(err)
	}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.pushes <- string(body)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	t.Cleanup(hook.Close)
	notifier := notify.NewManager(notify.ChannelConfig{Feishu: notify.FeishuConfig{Enabled: true, Webhook: hook.URL}})

	if f.p, err = f.providers.Create(ctx, repository.CreateParams{Name: "对账站", BalanceType: "sub2api", RechargeRate: 1}); err != nil {
		t.Fatal(err)
	}
	f.svc = NewReconcileService(f.providers, f.balances, f.recharges, f.settings, notifier, time.UTC)
	f.svc.now = func() time.Time { return now }
	return f
}

// snap 写入一条自动采集快照并改写时刻。
func (f *reconcileFixture) snap(t *testing.T, at time.Time, bal, total, today float64) {
	t.Helper()
	ctx := context.Background()
	metrics := fmt.Sprintf(`{"total_actual_cost":%v,"today_actual_cost":%v}`, total, today)
	s := &repository.BalanceSnapshot{ProviderID: f.p.ID, Balance: &bal, Currency: "USD", Source: "auto", Metrics: &metrics}
	if err := f.balances.InsertSnapshot(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DB().ExecContext(ctx, `UPDATE balance_snapshots SET created_at = ? WHERE id = ?`, at, s.ID); err != nil {
		t.Fatal(err)
	}
}

func (f *reconcileFixture) sync() {
	f.svc.HandleSyncOutcome(SyncOutcome{Provider: f.p, Snapshot: &repository.BalanceSnapshot{}})
}

// 端到端：用户的例子（100 + 到账 10010 = 10110）→ 每 3 小时对账 → 中途偷扣 20 → 第二笔充值少到 200
// → 次日 09:00 日报合成一条，只推一次。期间上游跨日 today 归零、total 被清理不影响结果。
func TestReconcileServiceEndToEnd(t *testing.T) {
	day := time.Now().UTC().Truncate(24 * time.Hour) // D 日 00:00
	yesterday := day.AddDate(0, 0, -1)
	now := day.Add(9 * time.Hour)
	f := newReconcileFixture(t, now)
	ctx := context.Background()

	r1, err := f.recharges.CreateRecharge(ctx, f.p.ID, repository.RechargeParams{PaidCNY: 1000, CreditedExpected: 10000, OccurredAt: yesterday.Add(2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := f.recharges.CreateRecharge(ctx, f.p.ID, repository.RechargeParams{PaidCNY: 200, CreditedExpected: 2000, OccurredAt: yesterday.Add(18 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}

	// 每 10 分钟一条快照，每条消耗 1；上游每 6 小时清一次旧日志（total 回落 50），D 日 0 点 today 归零
	bal, total, today := 100.0, 500.0, 0.0
	for at := yesterday; at.Before(now); at = at.Add(10 * time.Minute) {
		if at.Equal(day) {
			today = 0
		}
		switch {
		case at.Equal(yesterday.Add(2*time.Hour + 10*time.Minute)):
			bal += 10010 // 第一笔实到 10010（应到 10000）
		case at.Equal(yesterday.Add(12 * time.Hour)):
			bal -= 20 // 记录外扣款
		case at.Equal(yesterday.Add(18*time.Hour + 10*time.Minute)):
			bal += 1800 // 第二笔只到 1800（应到 2000）
		}
		if at.Minute() == 0 && at.Hour()%6 == 3 {
			total -= 50 // 清理旧日志
		}
		f.snap(t, at, bal, total, today)
		bal, total, today = bal-1, total+1, today+1
	}

	f.sync()
	f.sync() // 幂等

	view, err := f.svc.View(ctx, f.p.ID)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]RechargeView{}
	for _, rv := range view.Recharges {
		byID[rv.Recharge.ID] = rv
	}
	v1, v2 := byID[r1.ID], byID[r2.ID]
	if a := v1.Recharge.Arrival; a == nil || !near(a.CreditedActual, 10010) || !near(a.BalanceBefore, 100-12) || !near(a.AnchorBalance, a.BalanceBefore+10010-1) {
		t.Fatalf("第一笔到账 = %+v", v1.Recharge.Arrival)
	}
	if v1.Status != RechargeStatusOver || v2.Status != RechargeStatusShort || !near(v2.Shortfall, 200) {
		t.Fatalf("到账状态 = %s / %s(%v)", v1.Status, v2.Status, v2.Shortfall)
	}
	if v1.Stats.OpenDeductions != 1 || !near(v1.Stats.DeductionTotal, 20) {
		t.Errorf("第一笔对账汇总 = %+v", v1.Stats)
	}
	if v2.Stats.Total < 4 || v2.Stats.OpenDeductions != 0 {
		t.Errorf("第二笔应跨日正常对账: %+v", v2.Stats)
	}
	checks, err := f.svc.Checks(ctx, f.p.ID, r1.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		if !c.CheckpointAt.Before(yesterday.Add(18 * time.Hour)) {
			t.Errorf("第一笔的对账应止于第二笔到账前: %v", c.CheckpointAt)
		}
	}

	// 日报：一条推送，含扣减与到账不足；再跑一次不重复
	sent, err := f.svc.DailyDigest(ctx)
	if err != nil || len(sent) != 1 {
		t.Fatalf("日报推送站点 = %v err=%v", sent, err)
	}
	select {
	case body := <-f.pushes:
		for _, want := range []string{"不明扣减 1 次", "20.0000", "到账不足", "200.0000"} {
			if !strings.Contains(body, want) {
				t.Errorf("日报缺少 %q: %s", want, body)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("没有收到日报推送")
	}
	if sent, _ = f.svc.DailyDigest(ctx); len(sent) != 0 {
		t.Errorf("重复日报不应再推: %v", sent)
	}
	counts, _ := f.svc.OpenAnomalyCounts(ctx)
	if counts[f.p.ID] != 2 { // 未确认扣减 1 + 到账不足 1
		t.Errorf("角标 = %d, want 2", counts[f.p.ID])
	}

	// 修改第二笔：到账结果与对账记录清空，下一轮按新金额重算为足额
	if _, err := f.svc.UpdateRecharge(ctx, f.p.ID, r2.ID, repository.RechargeParams{PaidCNY: 180, CreditedExpected: 1800, OccurredAt: r2.OccurredAt}); err != nil {
		t.Fatal(err)
	}
	f.sync()
	view, _ = f.svc.View(ctx, f.p.ID)
	for _, rv := range view.Recharges {
		if rv.Recharge.ID == r2.ID && (rv.Status != RechargeStatusOK || rv.Stats.Total == 0) {
			t.Errorf("修改后应重算为足额并重新对账: %s %+v", rv.Status, rv.Stats)
		}
	}
}

// 关闭对账：同步不对账，日报不推送；间隔可配置。
func TestReconcileServiceSettings(t *testing.T) {
	day := time.Now().UTC().Truncate(24 * time.Hour)
	now := day.Add(9 * time.Hour)
	f := newReconcileFixture(t, now)
	ctx := context.Background()
	start := day.Add(-6 * time.Hour)
	if _, err := f.recharges.CreateRecharge(ctx, f.p.ID, repository.RechargeParams{PaidCNY: 100, CreditedExpected: 1000, OccurredAt: start}); err != nil {
		t.Fatal(err)
	}
	bal := 0.0
	for at := start.Add(-time.Hour); at.Before(now); at = at.Add(10 * time.Minute) {
		if at.Equal(start.Add(10 * time.Minute)) {
			bal += 1000
		}
		f.snap(t, at, bal, 0, 0)
	}

	st := f.settings.Strategy()
	st.ReconcileEnabled = false
	if _, err := f.settings.SaveStrategy(ctx, st); err != nil {
		t.Fatal(err)
	}
	f.sync()
	if view, _ := f.svc.View(ctx, f.p.ID); view.Recharges[0].Recharge.Arrival != nil {
		t.Fatal("关闭对账后不应识别到账")
	}
	if sent, _ := f.svc.DailyDigest(ctx); len(sent) != 0 {
		t.Fatal("关闭对账后不应推送日报")
	}

	st.ReconcileEnabled, st.ReconcileIntervalHours = true, 1
	if _, err := f.settings.SaveStrategy(ctx, st); err != nil {
		t.Fatal(err)
	}
	f.sync()
	view, _ := f.svc.View(ctx, f.p.ID)
	rv := view.Recharges[0]
	// 起算 start+10min，截至 09:00：对账点 start+1h10m … 08:10（08:10 已过 30 分钟），共 14 个
	if rv.Recharge.Arrival == nil || rv.Stats.Total != 14 {
		t.Errorf("间隔 1 小时的对账数 = %d（到账 %+v）", rv.Stats.Total, rv.Recharge.Arrival)
	}
}

// 升级前登记的 / 改过金额的旧充值（已超过 48h）也要能识别到账，不能被当成「未到账」推进日报。
func TestReconcileServiceOldRecharge(t *testing.T) {
	day := time.Now().UTC().Truncate(24 * time.Hour)
	now := day.Add(9 * time.Hour)
	f := newReconcileFixture(t, now)
	ctx := context.Background()
	start := day.AddDate(0, 0, -5)
	r, err := f.recharges.CreateRecharge(ctx, f.p.ID, repository.RechargeParams{PaidCNY: 100, CreditedExpected: 1000, OccurredAt: start.Add(2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	bal := 50.0
	for at := start; at.Before(now); at = at.Add(30 * time.Minute) {
		if at.Equal(start.Add(2*time.Hour + 30*time.Minute)) {
			bal += 1000
		}
		f.snap(t, at, bal, 0, 0)
	}

	f.sync()
	view, err := f.svc.View(ctx, f.p.ID)
	if err != nil {
		t.Fatal(err)
	}
	rv := view.Recharges[0]
	if rv.Recharge.Arrival == nil || rv.Status != RechargeStatusOK || rv.Stats.Total == 0 {
		t.Fatalf("5 天前的充值应识别到账并补齐对账: status=%s arrival=%+v stats=%+v", rv.Status, rv.Recharge.Arrival, rv.Stats)
	}
	if sent, _ := f.svc.DailyDigest(ctx); len(sent) != 0 {
		t.Errorf("足额的旧充值不应进日报: %v", sent)
	}

	// 只改备注：到账与对账记录保留；改应到额度：清空后下一轮按新金额重算（仍超过 48h）
	before := rv.Stats.Total
	if _, err := f.svc.UpdateRecharge(ctx, f.p.ID, r.ID, repository.RechargeParams{PaidCNY: 100, CreditedExpected: 1000, OccurredAt: r.OccurredAt, Note: "补备注"}); err != nil {
		t.Fatal(err)
	}
	view, _ = f.svc.View(ctx, f.p.ID)
	if view.Recharges[0].Recharge.Arrival == nil || view.Recharges[0].Stats.Total != before {
		t.Errorf("只改备注不应清空: %+v", view.Recharges[0].Stats)
	}
	if _, err := f.svc.UpdateRecharge(ctx, f.p.ID, r.ID, repository.RechargeParams{PaidCNY: 120, CreditedExpected: 1200, OccurredAt: r.OccurredAt}); err != nil {
		t.Fatal(err)
	}
	f.sync()
	view, _ = f.svc.View(ctx, f.p.ID)
	if rv := view.Recharges[0]; rv.Recharge.Arrival == nil || rv.Status != RechargeStatusShort || !near(rv.Shortfall, 200) || rv.Stats.Total == 0 {
		t.Errorf("改金额后应重新识别为少到 200 并重新对账: %s %v %+v", rv.Status, rv.Shortfall, rv.Stats)
	}
}

// 确认只对异常记录有意义：不明扣减、未登记入账可确认；正常 / 数据中断的记录拒绝，跨站点的当作不存在。
func TestAckCheckOnlyAnomalies(t *testing.T) {
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	f := newReconcileFixture(t, at.Add(24*time.Hour))
	ctx := context.Background()
	r, err := f.recharges.CreateRecharge(ctx, f.p.ID, repository.RechargeParams{PaidCNY: 100, CreditedExpected: 1000, OccurredAt: at})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(h int, status string, change float64) repository.RechargeCheck {
		cp := at.Add(time.Duration(h) * time.Hour)
		return repository.RechargeCheck{CheckpointAt: cp, SnapshotID: int64(h), SnapshotAt: cp, Theoretical: 900, Actual: 900 + change,
			Diff: change, PeriodChange: change, Status: status}
	}
	if err := f.recharges.InsertChecks(ctx, r.ID, r.UpdatedAt, []repository.RechargeCheck{
		mk(3, repository.CheckStatusOK, 0), mk(6, repository.CheckStatusUnrecordedCredit, 50),
		mk(9, repository.CheckStatusDeduction, -20), mk(12, repository.CheckStatusGap, 0),
	}); err != nil {
		t.Fatal(err)
	}
	checks, err := f.svc.Checks(ctx, f.p.ID, r.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		err := f.svc.AckCheck(ctx, f.p.ID, c.ID, "备注")
		ackable := c.Status == repository.CheckStatusUnrecordedCredit || c.Status == repository.CheckStatusDeduction
		if ackable && err != nil {
			t.Errorf("%s 应可确认: %v", c.Status, err)
		}
		if !ackable && !errors.Is(err, ErrCheckNotAckable) {
			t.Errorf("%s 不应可确认, got %v", c.Status, err)
		}
		if err := f.svc.AckCheck(ctx, f.p.ID+999, c.ID, ""); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("跨站点确认应返回 ErrNotFound, got %v", err)
		}
	}
	// 重复确认不覆盖第一次写的备注
	checks, _ = f.svc.Checks(ctx, f.p.ID, r.ID, 50)
	for _, c := range checks {
		if c.Status != repository.CheckStatusUnrecordedCredit {
			continue
		}
		if err := f.svc.AckCheck(ctx, f.p.ID, c.ID, ""); err != nil {
			t.Fatalf("重复确认应幂等成功: %v", err)
		}
		if again, _ := f.recharges.GetCheck(ctx, c.ID); !again.Acked || again.Note != "备注" {
			t.Errorf("重复确认后 = acked %v note %q", again.Acked, again.Note)
		}
	}
	view, err := f.svc.View(ctx, f.p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := view.Recharges[0].Stats; s.OpenUnrecorded != 0 || s.OpenDeductions != 0 || !near(s.UnrecordedCredit, 50) {
		t.Errorf("确认后汇总 = %+v", s)
	}
}
