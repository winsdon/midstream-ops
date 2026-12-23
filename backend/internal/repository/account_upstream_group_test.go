package repository

import (
	"context"
	"testing"
	"time"

	"sub2api-account-monitor/internal/pkg/secretbox"
)

// 账号 → 上游分组的三个来源按可信度补位：key 映射 > 对接记录 > 仅知归属；上游已删的 key 不再算数。
func TestAccountUpstreamGroups(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	providers := NewProviderRepo(s, &secretbox.Box{})
	costs := NewUpstreamCostRepo(s)
	a, b := mustSite(t, providers, "甲站", false), mustSite(t, providers, "乙站", false)
	dup := mustSite(t, providers, "甲站-重复登记", false)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	acc := func(id int64) *int64 { return &id }
	rate := 0.6
	if err := costs.UpsertMappings(ctx, []UpstreamKeyMapping{
		{ProviderID: a.ID, UpstreamKeyID: 1, AccountID: acc(101), GroupName: " ccmax ", RateMultiplier: &rate},
		{ProviderID: a.ID, UpstreamKeyID: 2, AccountID: acc(102), GroupName: "旧分组"}, // 下面改成两天前：上游已删
		{ProviderID: a.ID, UpstreamKeyID: 3, GroupName: "没匹配到账号"},
		{ProviderID: a.ID, UpstreamKeyID: 4, AccountID: acc(104)}, // 没有分组名
		// 同一站点登记了两次：101 归属甲站 → 重复那家的不算；301 归属甲站但 key 只在重复那家匹配到 → 保留匹配到的
		{ProviderID: dup.ID, UpstreamKeyID: 1, AccountID: acc(101), GroupName: "ccmax"},
		{ProviderID: dup.ID, UpstreamKeyID: 5, AccountID: acc(301), GroupName: "gpt"},
	}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE upstream_key_map SET updated_at = ? WHERE upstream_key_id = 2`, time.Now().Add(-48*time.Hour))
	// 对接记录：101 已有 key 映射 → 不重复；102 的 key 已失效 → 由对接记录补位；failed 的不算
	exec(`INSERT INTO upstream_connections (provider_id, upstream_group, local_account_id, status) VALUES
		(?, 'ccmax-别名', 101, 'active'), (?, 'awsb', 102, 'active'), (?, 'gpt', 103, 'failed')`, a.ID, a.ID, a.ID)
	// 仅知归属：104（key 映射没分组名）与 201 归到「分组未知」；101 已知分组不再补
	exec(`INSERT INTO provider_accounts (provider_id, account_id) VALUES (?, 101), (?, 104), (?, 201), (?, 301)`, a.ID, a.ID, b.ID, a.ID)

	got, err := costs.AccountUpstreamGroups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		acc, provider int64
		group         string
	}
	want := []row{{101, a.ID, "ccmax"}, {102, a.ID, "awsb"}, {104, a.ID, ""}, {201, b.ID, ""}, {301, dup.ID, "gpt"}}
	if len(got) != len(want) {
		t.Fatalf("关系数 = %d, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if g := got[i]; g.AccountID != w.acc || g.ProviderID != w.provider || g.GroupName != w.group {
			t.Errorf("第 %d 行 = %+v, want %+v", i, g, w)
		}
	}
	if got[0].KeyRate == nil || *got[0].KeyRate != 0.6 || time.Since(got[0].KeyRateAt) > time.Minute {
		t.Errorf("key 映射应带出 key 的倍率与读到它的时刻: %v @ %v", got[0].KeyRate, got[0].KeyRateAt)
	}
	if got[1].KeyRate != nil {
		t.Errorf("对接记录没有 key 倍率: %v", *got[1].KeyRate)
	}
}
