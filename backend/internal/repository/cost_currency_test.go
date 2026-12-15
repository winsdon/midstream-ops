package repository

import (
	"context"
	"testing"
)

// mustRatedSite 建带充值倍率的站点。
func mustRatedSite(t *testing.T, r *ProviderRepo, name string, rate float64, selfOperated bool) *Provider {
	t.Helper()
	p, err := r.Create(context.Background(), CreateParams{
		Name: name, BalanceType: "none", RechargeRate: rate, SelfOperated: selfOperated,
	})
	if err != nil {
		t.Fatalf("建站点 %s 失败: %v", name, err)
	}
	if p.RechargeRate != rate {
		t.Fatalf("站点 %s recharge_rate = %v, want %v", name, p.RechargeRate, rate)
	}
	return p
}

// 上游实扣以各站自己的计价单位入库，收益（usage_logs）恒为 CNY。
// 三个聚合必须按 recharge_rate 折算成 CNY，否则 Profit = Revenue − Cost 在混算币种。
//
// 用 0.1 这个真实场景值（上游 1R:10U）：不折算会让成本虚高 10 倍，利润符号翻转。
func TestCostAggregatesConvertToCNY(t *testing.T) {
	costRepo, _, providerRepo := newCostTestDB(t)
	ctx := context.Background()

	uPriced := mustRatedSite(t, providerRepo, "U计价站", 0.1, false) // 1 U = 0.1 元
	cnyPriced := mustRatedSite(t, providerRepo, "CNY站", 1, false) // 本就是人民币
	selfRun := mustRatedSite(t, providerRepo, "自营站", 0.1, true)   // 实扣恒 0，倍率不该救活它

	uAcct, cnyAcct, selfAcct := int64(101), int64(202), int64(303)
	if err := costRepo.UpsertCosts(ctx, []UpstreamKeyCost{
		{ProviderID: uPriced.ID, UpstreamKeyID: 1, AccountID: &uAcct,
			UsageDate: "2026-08-21", ActualCost: 21226.35, OfficialCost: 30000, Requests: 10},
		{ProviderID: cnyPriced.ID, UpstreamKeyID: 2, AccountID: &cnyAcct,
			UsageDate: "2026-08-21", ActualCost: 3272.17, OfficialCost: 4000, Requests: 20},
		{ProviderID: selfRun.ID, UpstreamKeyID: 3, AccountID: &selfAcct,
			UsageDate: "2026-08-21", ActualCost: 500, OfficialCost: 700, Requests: 5},
	}); err != nil {
		t.Fatalf("写入成本失败: %v", err)
	}

	const eps = 0.005
	near := func(got, want float64) bool { return got-want < eps && want-got < eps }

	t.Run("CostByAccount", func(t *testing.T) {
		costs, err := costRepo.CostByAccount(ctx, "2026-08-01", "2026-08-31")
		if err != nil {
			t.Fatalf("查询失败: %v", err)
		}
		// 21226.35 U × 0.1 = 2122.635 元
		if got := costs[uAcct].ActualCost; !near(got, 2122.635) {
			t.Errorf("U计价站账号实扣 = %v, want 2122.635（21226.35 × 0.1）", got)
		}
		if got := costs[cnyAcct].ActualCost; !near(got, 3272.17) {
			t.Errorf("CNY站账号实扣 = %v, want 3272.17（rate=1 不变）", got)
		}
		if got := costs[selfAcct].ActualCost; got != 0 {
			t.Errorf("自营站账号实扣 = %v, want 0（先置零，倍率不参与）", got)
		}
		// 官价是对照口径，同样以上游单位入库，须一并折算才能与实扣同轴比较
		if got := costs[uAcct].OfficialCost; !near(got, 3000) {
			t.Errorf("U计价站官价 = %v, want 3000（30000 × 0.1）", got)
		}
	})

	t.Run("CostByProvider", func(t *testing.T) {
		byProv, err := costRepo.CostByProvider(ctx, "2026-08-01", "2026-08-31")
		if err != nil {
			t.Fatalf("查询失败: %v", err)
		}
		if got := byProv[uPriced.ID].ActualCost; !near(got, 2122.635) {
			t.Errorf("U计价站实扣 = %v, want 2122.635", got)
		}
		if got := byProv[selfRun.ID].ActualCost; got != 0 {
			t.Errorf("自营站实扣 = %v, want 0", got)
		}
	})

	t.Run("CostByDay", func(t *testing.T) {
		byDay, err := costRepo.CostByDay(ctx, "2026-08-01", "2026-08-31")
		if err != nil {
			t.Fatalf("查询失败: %v", err)
		}
		// 跨站点合并后仍须各按自己倍率折算：2122.635 + 3272.17 + 0（自营）
		if got := byDay["2026-08-21"].ActualCost; !near(got, 5394.805) {
			t.Errorf("当日实扣 = %v, want 5394.805（各站按自己倍率折算后相加）", got)
		}
	})
}

// 倍率为 0 / 负数时不能把成本抹成 0 —— 那会让利润凭空变好看。
// Create/Update 已把非正值兜底为 1，这里守住「即使库里被手工改坏也按 1 处理」。
func TestCostAggregatesGuardNonPositiveRate(t *testing.T) {
	costRepo, _, providerRepo := newCostTestDB(t)
	ctx := context.Background()

	site := mustRatedSite(t, providerRepo, "站点", 1, false)
	// 绕过 Create 的兜底，直接把倍率写坏
	if _, err := providerRepo.db.ExecContext(ctx,
		`UPDATE providers SET recharge_rate = 0 WHERE id = ?`, site.ID); err != nil {
		t.Fatalf("改坏倍率失败: %v", err)
	}

	acct := int64(101)
	if err := costRepo.UpsertCosts(ctx, []UpstreamKeyCost{
		{ProviderID: site.ID, UpstreamKeyID: 1, AccountID: &acct,
			UsageDate: "2026-08-21", ActualCost: 100, OfficialCost: 150},
	}); err != nil {
		t.Fatalf("写入成本失败: %v", err)
	}

	costs, err := costRepo.CostByAccount(ctx, "2026-08-01", "2026-08-31")
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if got := costs[acct].ActualCost; got != 100 {
		t.Errorf("倍率为 0 时实扣 = %v, want 100（按 1 兜底，不能抹成 0）", got)
	}
}

// 跑付结算场景：上游站后台分组倍率为 1:1，线下约定分组结算倍率（如 awsb-all-DK 为 3），
// 实扣在查询时按 actual_cost × settlement_rate × recharge_rate 叠乘，官价对照不乘结算倍率，自营站仍为 0。
func TestGroupSettlementRateMultipliesActualCost(t *testing.T) {
	costRepo, _, providerRepo := newCostTestDB(t)
	ctx := context.Background()
	connRepo := &ConnectionRepo{db: costRepo.db}

	postPaid := mustRatedSite(t, providerRepo, "k", 0.5, false)
	selfRun := mustRatedSite(t, providerRepo, "self-k", 1, true)

	acctDK := int64(501)   // 通过 upstream_key_map.group_name 命中 awsb-all-DK（结算倍率 3）
	acctConn := int64(502) // key_map 无 group_name，通过 upstream_connections 回退命中（结算倍率 3）
	acct1x := int64(503)   // 普通分组 default（未配置结算倍率，默认 1）
	acctSelf := int64(504) // 自营站（即使配了结算倍率仍恒 0）

	if err := costRepo.UpsertMappings(ctx, []UpstreamKeyMapping{
		{ProviderID: postPaid.ID, UpstreamKeyID: 11, AccountID: &acctDK, AccountName: "【k】awsb-all-DK-1", GroupName: "awsb-all-DK", KeyFingerprint: "fp-11"},
		{ProviderID: postPaid.ID, UpstreamKeyID: 12, AccountID: &acctConn, AccountName: "【k】conn-fallback-1", GroupName: "", KeyFingerprint: "fp-12"},
		{ProviderID: postPaid.ID, UpstreamKeyID: 13, AccountID: &acct1x, AccountName: "【k】default-1", GroupName: "default", KeyFingerprint: "fp-13"},
		{ProviderID: selfRun.ID, UpstreamKeyID: 21, AccountID: &acctSelf, AccountName: "【self-k】awsb-all-DK-1", GroupName: "awsb-all-DK", KeyFingerprint: "fp-21"},
	}); err != nil {
		t.Fatalf("写入 key 映射失败: %v", err)
	}

	// 同一账号/分组存在多条 active 对接记录时，回退子查询必须 LIMIT 1，不能扇出翻倍。
	for _, op := range []string{"op-conn-1", "op-conn-2"} {
		if _, err := connRepo.BindExisting(ctx, ConnectionParams{
			ProviderID: postPaid.ID, UpstreamGroup: "awsb-all-DK", OperationID: op,
		}, 12, "key-12", acctConn, "【k】conn-fallback-1"); err != nil {
			t.Fatalf("写入连接失败: %v", err)
		}
	}

	if err := costRepo.UpsertCosts(ctx, []UpstreamKeyCost{
		{ProviderID: postPaid.ID, UpstreamKeyID: 11, KeyName: "dk-key", AccountID: &acctDK, UsageDate: "2026-12-15", ActualCost: 100, OfficialCost: 100, Requests: 10},
		{ProviderID: postPaid.ID, UpstreamKeyID: 12, KeyName: "conn-key", AccountID: &acctConn, UsageDate: "2026-12-15", ActualCost: 40, OfficialCost: 40, Requests: 4},
		{ProviderID: postPaid.ID, UpstreamKeyID: 13, KeyName: "def-key", AccountID: &acct1x, UsageDate: "2026-12-15", ActualCost: 20, OfficialCost: 20, Requests: 2},
		{ProviderID: selfRun.ID, UpstreamKeyID: 21, KeyName: "self-key", AccountID: &acctSelf, UsageDate: "2026-12-15", ActualCost: 80, OfficialCost: 80, Requests: 8},
	}); err != nil {
		t.Fatalf("写入成本失败: %v", err)
	}

	if err := costRepo.SetGroupSettlementRate(ctx, postPaid.ID, " awsb-all-DK ", 3); err != nil {
		t.Fatalf("设置结算倍率失败: %v", err)
	}
	if err := costRepo.SetGroupSettlementRate(ctx, selfRun.ID, "awsb-all-DK", 3); err != nil {
		t.Fatalf("设置自营站结算倍率失败: %v", err)
	}

	const eps = 1e-6
	near := func(got, want float64) bool { return got-want < eps && want-got < eps }

	byAcct, err := costRepo.CostByAccount(ctx, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("CostByAccount 失败: %v", err)
	}
	// acctDK: 100 × 3 (settlement) × 0.5 (recharge) = 150；官价 100 × 0.5 = 50
	if !near(byAcct[acctDK].ActualCost, 150) || !near(byAcct[acctDK].OfficialCost, 50) {
		t.Fatalf("acctDK = %+v, want actual=150 official=50", byAcct[acctDK])
	}
	// acctConn: 40 × 3 × 0.5 = 60（两条连接不翻倍）
	if !near(byAcct[acctConn].ActualCost, 60) {
		t.Fatalf("acctConn = %+v, want actual=60", byAcct[acctConn])
	}
	// acct1x: 20 × 1 × 0.5 = 10
	if !near(byAcct[acct1x].ActualCost, 10) {
		t.Fatalf("acct1x = %+v, want actual=10", byAcct[acct1x])
	}
	// 自营站恒 0
	if byAcct[acctSelf].ActualCost != 0 {
		t.Fatalf("acctSelf = %+v, want actual=0", byAcct[acctSelf])
	}

	// CostByProvider / CostByDay / KeyCosts 四处口径必须严格一致：150 + 60 + 10 = 220
	byProv, err := costRepo.CostByProvider(ctx, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("CostByProvider 失败: %v", err)
	}
	if !near(byProv[postPaid.ID].ActualCost, 220) || !near(byProv[postPaid.ID].OfficialCost, 80) {
		t.Fatalf("byProv[postPaid] = %+v, want actual=220 official=80", byProv[postPaid.ID])
	}

	byDay, err := costRepo.CostByDay(ctx, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("CostByDay 失败: %v", err)
	}
	if !near(byDay["2026-12-15"].ActualCost, 220) {
		t.Fatalf("byDay = %+v, want actual=220", byDay["2026-12-15"])
	}

	keys, err := costRepo.KeyCosts(ctx, postPaid.ID, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("KeyCosts 失败: %v", err)
	}
	var keySum float64
	for _, k := range keys {
		keySum += k.ActualCost
		if k.UpstreamKeyID == 11 && (k.GroupName != "awsb-all-DK" || !near(k.SettlementRate, 3)) {
			t.Fatalf("key 11 分组/结算倍率错误: %+v", k)
		}
	}
	if !near(keySum, 220) {
		t.Fatalf("KeyCosts 合计 = %v, want 220", keySum)
	}

	// 手工把库里结算倍率改坏为 0：按 1 兜底，不能把成本抹成 0
	if _, err := costRepo.db.ExecContext(ctx,
		`UPDATE upstream_group_settlements SET settlement_rate = 0 WHERE provider_id = ? AND group_name = 'awsb-all-DK'`,
		postPaid.ID); err != nil {
		t.Fatalf("改坏结算倍率失败: %v", err)
	}
	byAcct, err = costRepo.CostByAccount(ctx, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("CostByAccount 失败: %v", err)
	}
	if !near(byAcct[acctDK].ActualCost, 50) {
		t.Fatalf("结算倍率为 0 时实扣 = %v, want 50（100 × 1 × 0.5）", byAcct[acctDK].ActualCost)
	}

	// 重置为 1 应清理覆盖记录
	if err := costRepo.SetGroupSettlementRate(ctx, postPaid.ID, "awsb-all-DK", 1); err != nil {
		t.Fatalf("重置结算倍率失败: %v", err)
	}
	list, err := costRepo.ProviderGroupSettlements(ctx, postPaid.ID)
	if err != nil {
		t.Fatalf("ProviderGroupSettlements 失败: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("重置为 1 后应无覆盖记录, got %+v", list)
	}
}
