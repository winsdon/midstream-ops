package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"sub2api-account-monitor/internal/pkg/secretbox"
)

func newRechargeTestDB(t *testing.T) (*RechargeRepo, *ProviderRepo) {
	t.Helper()
	s := newTestStore(t)
	return NewRechargeRepo(s), NewProviderRepo(s, &secretbox.Box{})
}

func TestRechargeRepoArrivalAndUpdate(t *testing.T) {
	repo, providers := newRechargeTestDB(t)
	ctx := context.Background()
	p := mustSite(t, providers, "充值站", false)
	at := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)

	r, err := repo.CreateRecharge(ctx, p.ID, RechargeParams{PaidCNY: 100, CreditedExpected: 1000, OccurredAt: at, Note: "支付宝", Operator: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.OccurredAt.Equal(at) || r.Arrival != nil || r.AlertedAt != nil {
		t.Fatalf("新建结果不符: %+v", r)
	}

	arr := RechargeArrival{BeforeAt: at, BalanceBefore: 100, CreditedActual: 1010, ArrivedAt: at.Add(10 * time.Minute), AnchorBalance: 1110, AnchorSnapshotID: 7}
	if ok, err := repo.SetArrival(ctx, r.ID, r.UpdatedAt, arr); err != nil || !ok {
		t.Fatalf("回填到账: ok=%v err=%v", ok, err)
	}
	if ok, _ := repo.SetArrival(ctx, r.ID, r.UpdatedAt, arr); ok {
		t.Fatal("已回填的到账不应被覆盖")
	}
	got, _ := repo.GetRecharge(ctx, r.ID)
	if got.Arrival == nil || got.Arrival.CreditedActual != 1010 || got.Arrival.AnchorSnapshotID != 7 || !got.Arrival.ArrivedAt.Equal(arr.ArrivedAt) {
		t.Fatalf("到账回读: %+v", got.Arrival)
	}

	if err := repo.InsertChecks(ctx, r.ID, got.UpdatedAt, []RechargeCheck{
		{CheckpointAt: at.Add(3 * time.Hour), SnapshotID: 8, SnapshotAt: at.Add(3 * time.Hour), Theoretical: 1000, Actual: 980, Diff: -20, PeriodChange: -20, Status: CheckStatusDeduction},
	}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := repo.ClaimRechargeAlert(ctx, r.ID, got.UpdatedAt); !ok {
		t.Fatal("首次抢占告警锁存应成功")
	}
	if ok, _ := repo.ClaimRechargeAlert(ctx, r.ID, got.UpdatedAt); ok {
		t.Fatal("并发的第二次抢占必须失败")
	}

	// 只改付款额 / 备注：到账结果与对账记录保留
	kept, err := repo.UpdateRecharge(ctx, r.ID, RechargeParams{PaidCNY: 120, CreditedExpected: 1000, OccurredAt: at, Note: "只改备注"})
	if err != nil {
		t.Fatal(err)
	}
	if kept.Arrival == nil || kept.AlertedAt == nil || kept.PaidCNY != 120 {
		t.Errorf("只改备注应保留到账与锁存: %+v", kept)
	}
	if checks, _ := repo.ListChecks(ctx, r.ID, 10); len(checks) != 1 {
		t.Errorf("只改备注应保留对账记录，剩 %d", len(checks))
	}
	// 按修改前的版本写对账记录必须失败（计算期间充值被改过）
	if err := repo.InsertChecks(ctx, r.ID, got.UpdatedAt, []RechargeCheck{
		{CheckpointAt: at.Add(6 * time.Hour), SnapshotID: 9, SnapshotAt: at.Add(6 * time.Hour), Status: CheckStatusOK},
	}); err != nil {
		t.Fatal(err)
	}
	if checks, _ := repo.ListChecks(ctx, r.ID, 10); len(checks) != 1 {
		t.Errorf("旧版本的对账记录不应写入，现有 %d 条", len(checks))
	}

	// 改应到额度：到账结果、告警锁存、对账记录全部清空；按旧版本回填到账必须失败
	upd, err := repo.UpdateRecharge(ctx, r.ID, RechargeParams{PaidCNY: 100, CreditedExpected: 900, OccurredAt: at, Note: "改"})
	if err != nil {
		t.Fatal(err)
	}
	if upd.Arrival != nil || upd.AlertedAt != nil || upd.Operator != "admin" || upd.CreditedExpected != 900 {
		t.Errorf("修改后应清空到账与锁存、保留记账人: %+v", upd)
	}
	if checks, _ := repo.ListChecks(ctx, r.ID, 10); len(checks) != 0 {
		t.Errorf("修改后对账记录应清空，剩 %d", len(checks))
	}
	if ok, _ := repo.SetArrival(ctx, r.ID, r.UpdatedAt, arr); ok {
		t.Error("按修改前的版本回填到账必须失败")
	}

	if err := providers.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := repo.ListRecharges(ctx, p.ID); len(list) != 0 {
		t.Errorf("删除站点后充值应级联删除，剩 %d", len(list))
	}
	if err := repo.DeleteRecharge(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("删除不存在的充值应返回 ErrNotFound，got %v", err)
	}
}

func TestRechargeRepoChecks(t *testing.T) {
	repo, providers := newRechargeTestDB(t)
	ctx := context.Background()
	p := mustSite(t, providers, "对账站", false)
	at := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	r, err := repo.CreateRecharge(ctx, p.ID, RechargeParams{PaidCNY: 100, CreditedExpected: 1000, OccurredAt: at})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(h int, status string, change float64) RechargeCheck {
		cp := at.Add(time.Duration(h) * time.Hour)
		return RechargeCheck{CheckpointAt: cp, SnapshotID: int64(h), SnapshotAt: cp.Add(5 * time.Minute), Theoretical: 900, Actual: 900 + change,
			Diff: change, PeriodChange: change, Status: status}
	}
	checks := []RechargeCheck{mk(3, CheckStatusOK, 0), mk(6, CheckStatusDeduction, -20), mk(9, CheckStatusUnrecordedCredit, 6700), mk(12, CheckStatusDeduction, -5)}
	if err := repo.InsertChecks(ctx, r.ID, r.UpdatedAt, checks); err != nil {
		t.Fatal(err)
	}
	// 同一对账点重复写入保留首次结论
	dup := mk(6, CheckStatusOK, 0)
	if err := repo.InsertChecks(ctx, r.ID, r.UpdatedAt, []RechargeCheck{dup}); err != nil {
		t.Fatal(err)
	}

	last, err := repo.LastCheck(ctx, r.ID)
	if err != nil || last == nil || last.SnapshotID != 12 || last.ProviderID != p.ID {
		t.Fatalf("最新对账 = %+v err=%v", last, err)
	}
	stats, err := repo.CheckStatsByRecharge(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := stats[r.ID]; s.Total != 4 || s.OpenDeductions != 2 || s.DeductionTotal != 25 || s.UnrecordedCredit != 6700 || s.OpenUnrecorded != 1 {
		t.Errorf("汇总 = %+v", s)
	}
	// 未登记入账确认入账后不再计入待确认，累计金额保留
	credit := mustCheckByStatus(t, repo, r.ID, CheckStatusUnrecordedCredit)
	if err := repo.AckCheck(ctx, credit.ID, "上游补偿"); err != nil {
		t.Fatal(err)
	}
	stats, _ = repo.CheckStatsByRecharge(ctx, p.ID)
	if s := stats[r.ID]; s.OpenUnrecorded != 0 || s.UnrecordedCredit != 6700 || s.OpenDeductions != 2 {
		t.Errorf("确认入账后汇总 = %+v", s)
	}

	deds, err := repo.UnnotifiedDeductions(ctx, p.ID, at.Add(10*time.Hour))
	if err != nil || len(deds) != 1 || deds[0].PeriodChange != -20 {
		t.Fatalf("10 点前未推送的扣减 = %+v err=%v", deds, err)
	}
	if ok, _ := repo.ClaimCheckNotified(ctx, deds[0].ID); !ok {
		t.Fatal("首次抢占汇总锁存应成功")
	}
	if ok, _ := repo.ClaimCheckNotified(ctx, deds[0].ID); ok {
		t.Fatal("重复抢占必须失败")
	}
	if deds, _ = repo.UnnotifiedDeductions(ctx, p.ID, at.Add(24*time.Hour)); len(deds) != 1 || deds[0].SnapshotID != 12 {
		t.Errorf("已推送的不应再出现: %+v", deds)
	}

	if err := repo.AckCheck(ctx, deds[0].ID, "已核实"); err != nil {
		t.Fatal(err)
	}
	if deds, _ = repo.UnnotifiedDeductions(ctx, p.ID, at.Add(24*time.Hour)); len(deds) != 0 {
		t.Errorf("已确认的扣减不应进日报: %+v", deds)
	}
	counts, _ := repo.OpenDeductionCounts(ctx)
	if counts[p.ID] != 1 {
		t.Errorf("未确认扣减 = %d, want 1", counts[p.ID])
	}
	if ids, _ := repo.ProvidersWithRecharges(ctx); len(ids) != 1 || ids[0] != p.ID {
		t.Errorf("登记充值的站点 = %v", ids)
	}

	// 补登一笔更晚的充值、识别出台阶后：更早充值越过台阶的对账记录删除，台阶前的保留
	later, err := repo.CreateRecharge(ctx, p.ID, RechargeParams{PaidCNY: 50, CreditedExpected: 500, OccurredAt: at.Add(7 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteChecksAfter(ctx, p.ID, later.OccurredAt, at.Add(7*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if left, _ := repo.ListChecks(ctx, r.ID, 10); len(left) != 2 {
		t.Errorf("台阶后的对账应删除，剩 %d 条（want 2）", len(left))
	}
}

// mustCheckByStatus 取一笔充值下指定状态的第一条对账记录。
func mustCheckByStatus(t *testing.T, repo *RechargeRepo, rechargeID int64, status string) RechargeCheck {
	t.Helper()
	list, err := repo.ListChecks(context.Background(), rechargeID, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Status == status {
			return c
		}
	}
	t.Fatalf("没有状态为 %s 的对账记录", status)
	return RechargeCheck{}
}
