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

// 同一 (站点, 类型, 快照) 重复写入只落一条：每次同步重算最近 2 天必须幂等。
func TestRechargeRepoInsertEventIdempotent(t *testing.T) {
	repo, providers := newRechargeTestDB(t)
	ctx := context.Background()
	p := mustSite(t, providers, "对账站", false)
	now := time.Now().UTC().Truncate(time.Second)

	ev := BalanceEvent{ProviderID: p.ID, Kind: BalanceEventDeduction, Amount: 20,
		BalanceBefore: 100, BalanceAfter: 80, ConsumedBefore: 5, ConsumedAfter: 5,
		FromAt: now.Add(-10 * time.Minute), ToAt: now, ToSnapshotID: 42}
	id, inserted, err := repo.InsertEvent(ctx, ev)
	if err != nil || !inserted || id == 0 {
		t.Fatalf("首次写入: id=%d inserted=%v err=%v", id, inserted, err)
	}
	if _, inserted, err = repo.InsertEvent(ctx, ev); err != nil || inserted {
		t.Fatalf("重复写入应被忽略: inserted=%v err=%v", inserted, err)
	}

	// 改容差后同一台阶可能被判成另一类型：只保留首次结论，不能重复落库
	reset := ev
	reset.Kind = BalanceEventStatsReset
	if _, inserted, err = repo.InsertEvent(ctx, reset); err != nil || inserted {
		t.Fatalf("同快照换类型也应被忽略: inserted=%v err=%v", inserted, err)
	}
	other := ev
	other.Kind = BalanceEventCredit
	other.ToSnapshotID = 43
	if _, inserted, err = repo.InsertEvent(ctx, other); err != nil || !inserted {
		t.Fatalf("另一快照的入账应能写入: inserted=%v err=%v", inserted, err)
	}

	counts, err := repo.OpenAnomalyCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts[p.ID] != 1 {
		t.Errorf("未确认异常 = %d, want 1（入账不计）", counts[p.ID])
	}

	if err := repo.AckEvent(ctx, id, "已核实"); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetEvent(ctx, id)
	if err != nil || got.Status != BalanceEventAcked || got.Note != "已核实" {
		t.Fatalf("确认后: %+v err=%v", got, err)
	}
	if counts, _ = repo.OpenAnomalyCounts(ctx); counts[p.ID] != 0 {
		t.Errorf("确认后未确认异常 = %d, want 0", counts[p.ID])
	}
	if !got.FromAt.Equal(ev.FromAt) || !got.ToAt.Equal(ev.ToAt) {
		t.Errorf("时间往返不一致: %v~%v want %v~%v", got.FromAt, got.ToAt, ev.FromAt, ev.ToAt)
	}
}

func TestRechargeRepoCRUDAndCascade(t *testing.T) {
	repo, providers := newRechargeTestDB(t)
	ctx := context.Background()
	p := mustSite(t, providers, "充值站", false)
	at := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)

	r, err := repo.CreateRecharge(ctx, p.ID, RechargeParams{PaidCNY: 100, CreditedExpected: 1000, OccurredAt: at, Note: "支付宝", Operator: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.OccurredAt.Equal(at) || r.CreditedExpected != 1000 || r.AlertedAt != nil {
		t.Fatalf("新建结果不符: %+v", r)
	}
	if ok, err := repo.ClaimRechargeAlert(ctx, r.ID, r.UpdatedAt); err != nil || !ok {
		t.Fatalf("首次抢占告警锁存应成功: ok=%v err=%v", ok, err)
	}
	if ok, _ := repo.ClaimRechargeAlert(ctx, r.ID, r.UpdatedAt); ok {
		t.Fatal("并发的第二次抢占必须失败，否则会重复推送")
	}
	upd, err := repo.UpdateRecharge(ctx, r.ID, RechargeParams{PaidCNY: 100, CreditedExpected: 900, OccurredAt: at, Note: "改"})
	if err != nil {
		t.Fatal(err)
	}
	if upd.CreditedExpected != 900 || upd.AlertedAt != nil || upd.Operator != "admin" {
		t.Errorf("修改应清告警锁存且保留记账人: %+v", upd)
	}
	if ok, _ := repo.ClaimRechargeAlert(ctx, r.ID, r.UpdatedAt); ok {
		t.Error("按修改前的版本抢占锁存必须失败")
	}

	if _, _, err := repo.InsertEvent(ctx, BalanceEvent{ProviderID: p.ID, Kind: BalanceEventCredit, Amount: 900,
		FromAt: at, ToAt: at.Add(10 * time.Minute), ToSnapshotID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := providers.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := repo.ListRecharges(ctx, p.ID); len(list) != 0 {
		t.Errorf("删除站点后充值应级联删除，剩 %d", len(list))
	}
	if list, _ := repo.ListEvents(ctx, p.ID, ""); len(list) != 0 {
		t.Errorf("删除站点后异动应级联删除，剩 %d", len(list))
	}
	if err := repo.DeleteRecharge(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("删除不存在的充值应返回 ErrNotFound，got %v", err)
	}
}
