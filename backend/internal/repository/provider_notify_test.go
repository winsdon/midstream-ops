package repository

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestProviderNotifyChannelsRoundTrip(t *testing.T) {
	r := newTestProviderRepo(t)
	ctx := context.Background()

	p, err := r.Create(ctx, CreateParams{Name: "默认渠道", BalanceType: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.NotifyChannels, []string{"feishu"}) {
		t.Fatalf("新上游默认应为飞书，得到 %v", p.NotifyChannels)
	}

	list := []string{"email", "telegram"}
	p, err = r.Update(ctx, p.ID, UpdateParams{Name: p.Name, BalanceType: "none", NotifyChannels: &list})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.NotifyChannels, list) {
		t.Fatalf("更新后应为 %v，得到 %v", list, p.NotifyChannels)
	}

	// 不传渠道（nil）= 不修改：另一个编辑入口漏传也不能把渠道清空
	p, err = r.Update(ctx, p.ID, UpdateParams{Name: p.Name, BalanceType: "none", Note: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.NotifyChannels, list) {
		t.Fatalf("nil 不应修改渠道，得到 %v", p.NotifyChannels)
	}
}

func TestSwapBalanceAlertAt(t *testing.T) {
	r := newTestProviderRepo(t)
	ctx := context.Background()
	p, err := r.Create(ctx, CreateParams{Name: "锁存", BalanceType: "none"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	ok, err := r.SwapBalanceAlertAt(ctx, p.ID, nil, &now)
	if err != nil || !ok {
		t.Fatalf("首次写入应成功: ok=%v err=%v", ok, err)
	}
	// 并发的另一轮同步仍拿着旧值 nil：必须失败，避免重复发通知
	if ok, _ := r.SwapBalanceAlertAt(ctx, p.ID, nil, &now); ok {
		t.Fatal("旧值不匹配时 CAS 不应成功")
	}

	got, err := r.GetByID(ctx, p.ID)
	if err != nil || got.BalanceAlertAt == nil {
		t.Fatalf("应读回锁存时间: %v %v", got, err)
	}
	// 用读回的值做 prev（与 SyncOne 的真实路径一致），精度必须逐位相等
	later := now.Add(25 * time.Hour)
	if ok, err := r.SwapBalanceAlertAt(ctx, p.ID, got.BalanceAlertAt, &later); err != nil || !ok {
		t.Fatalf("用读回值做 prev 应成功: ok=%v err=%v", ok, err)
	}
	got, _ = r.GetByID(ctx, p.ID)
	if ok, err := r.SwapBalanceAlertAt(ctx, p.ID, got.BalanceAlertAt, nil); err != nil || !ok {
		t.Fatalf("复位应成功: ok=%v err=%v", ok, err)
	}
	got, _ = r.GetByID(ctx, p.ID)
	if got.BalanceAlertAt != nil {
		t.Fatal("复位后应为 NULL")
	}
}

func TestCustomerNotifyChannelsRoundTrip(t *testing.T) {
	r := newTestCreditRepo(t)
	ctx := context.Background()
	c := mustCustomer(t, r, "u-notify", 100)
	if len(c.NotifyChannels) != 0 {
		t.Fatalf("客户默认应跟随全局（空），得到 %v", c.NotifyChannels)
	}
	list := []string{"email"}
	c, err := r.UpdateCustomer(ctx, c.ID, CustomerParams{Sub2apiUserID: c.Sub2apiUserID, CreditLimit: 100, NotifyChannels: &list})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.NotifyChannels, list) {
		t.Fatalf("更新后应为 %v，得到 %v", list, c.NotifyChannels)
	}
	c, err = r.UpdateCustomer(ctx, c.ID, CustomerParams{Sub2apiUserID: c.Sub2apiUserID, CreditLimit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.NotifyChannels, list) {
		t.Fatalf("nil 不应修改渠道，得到 %v", c.NotifyChannels)
	}
}
