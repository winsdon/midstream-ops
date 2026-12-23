package service

import (
	"math"
	"testing"
	"time"

	"sub2api-account-monitor/internal/repository"
)

func closeTo(got *float64, want float64) bool {
	return got != nil && math.Abs(*got-want) < 1e-9
}

// 本站分组 → 进货渠道：按账号归属聚合，成本倍率 = 上游倍率 × 结算倍率 × 充值倍率，利润按本站倍率算。
func TestBuildRateOverview(t *testing.T) {
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	snap := func(scope string, provider int64, id string, rate float64, prev *float64, deleted bool) *repository.RateSnapshot {
		return &repository.RateSnapshot{Scope: scope, ProviderID: provider, EntityType: "group", EntityID: id, Name: id,
			Rate: rate, PrevRate: prev, FirstSeenAt: since, Deleted: deleted}
	}
	in := rateOverviewInput{
		groups: []repository.PGGroup{
			{ID: 2, Name: "CCMax 特价", Platform: "anthropic", Status: "active", RateMultiplier: 1.0},
			{ID: 1, Name: "上游调过价", Platform: "openai", Status: "active", RateMultiplier: 0.5},
			{ID: 4, Name: "空分组", Platform: "openai", Status: "active", RateMultiplier: 0.5},
			{ID: 3, Name: "刚改价", Platform: "openai", Status: "active", RateMultiplier: 0.3},
		},
		members: map[int64][]int64{2: {101, 102, 103, 104, 105, 106}, 3: {101}, 1: {107}},
		links: []repository.AccountUpstreamGroup{
			{AccountID: 101, ProviderID: 10, GroupName: "ccmax"},
			{AccountID: 102, ProviderID: 10, GroupName: "ccmax", KeyRate: fptr(0.55), KeyRateAt: since.Add(time.Hour)}, // key 专属价
			{AccountID: 107, ProviderID: 13, GroupName: "调价", KeyRate: fptr(1.0), KeyRateAt: since.Add(-time.Hour)},    // 读到 key 倍率后分组调过价
			{AccountID: 103, ProviderID: 11, GroupName: "max"},                                                         // 1R:10U + 结算倍率
			{AccountID: 104, ProviderID: 12, GroupName: "自营组"},                                                         // 自营站
			{AccountID: 105, ProviderID: 10, GroupName: ""},                                                            // 分组未知
			{AccountID: 106, ProviderID: 99, GroupName: "已删供应商"},                                                       // 供应商不存在
			{AccountID: 999, ProviderID: 10, GroupName: "别的分组"},                                                        // 不在任何本站分组
		},
		snapshots: []*repository.RateSnapshot{
			snap("local", 0, "2", 1.0, fptr(0.9), false),
			snap("local", 0, "3", 0.25, fptr(0.2), false),        // 线上已是 0.3，快照还没跟上
			snap("upstream", 10, "ccmax", 0.6, fptr(0.6), false), // 原价复活：不算调整
			snap("upstream", 11, "max", 8, fptr(7), true),
			snap("upstream", 12, "自营组", 0.4, nil, false),
			snap("upstream", 13, "调价", 1.5, fptr(1.0), false),
		},
		providers: []*repository.Provider{
			{ID: 10, Name: "甲站", RechargeRate: 1},
			{ID: 11, Name: "乙站", RechargeRate: 0.1},
			{ID: 12, Name: "丙自营", RechargeRate: 0, SelfOperated: true},
			{ID: 13, Name: "丁站", RechargeRate: 1},
		},
		settlements: map[int64]map[string]float64{11: {"max": 0.5}},
	}

	got := buildRateOverview(in)
	if len(got) != 4 || got[0].GroupID != 2 || got[1].GroupID != 1 || got[2].GroupID != 4 || got[3].GroupID != 3 {
		t.Fatalf("分组顺序应跟随输入: %+v", got)
	}
	if empty := got[2]; len(empty.Suppliers) != 0 || empty.AccountCount != 0 || empty.PrevRate != nil || empty.RateSince != nil {
		t.Errorf("空分组 = %+v", empty)
	}
	g := got[0]
	if g.AccountCount != 6 || !closeTo(g.PrevRate, 0.9) || g.RateSince == nil || !g.RateSince.Equal(since) {
		t.Errorf("本站分组 = %+v", g)
	}
	if len(g.Suppliers) != 4 {
		t.Fatalf("进货渠道应为 4 个（已删供应商不算），实际 %d: %+v", len(g.Suppliers), g.Suppliers)
	}
	// 按供应商名、上游分组排序：丙自营 / 乙站 / 甲站("") / 甲站(ccmax)
	self, yi, unknown, jia := g.Suppliers[0], g.Suppliers[1], g.Suppliers[2], g.Suppliers[3]

	if jia.ProviderName != "甲站" || jia.UpstreamGroup != "ccmax" || jia.AccountCount != 2 {
		t.Fatalf("甲站渠道 = %+v", jia)
	}
	// key 专属价 0.55 优先于分组公开价 0.6；原价复活不显示上次倍率
	if !closeTo(jia.UpstreamRate, 0.55) || !closeTo(jia.GroupRate, 0.6) || jia.PrevRate != nil || jia.HistoryEntityID != "ccmax" {
		t.Errorf("甲站倍率 = %v / %v prev=%v", *jia.UpstreamRate, *jia.GroupRate, jia.PrevRate)
	}
	if !closeTo(jia.CostRate, 0.55) || !closeTo(jia.Profit, 0.45) || !closeTo(jia.Margin, 0.45) {
		t.Errorf("甲站利润 = %v / %v / %v", *jia.CostRate, *jia.Profit, *jia.Margin)
	}
	// 乙站：8 × 结算 0.5 × 充值 0.1 = 0.4；上游已下架仍展示
	if !closeTo(yi.CostRate, 0.4) || !closeTo(yi.Profit, 0.6) || !closeTo(yi.Margin, 0.6) || !closeTo(yi.PrevRate, 7) || !yi.Deleted {
		t.Errorf("乙站渠道 = %+v", yi)
	}
	if yi.SettlementRate != 0.5 || yi.RechargeRate != 0.1 {
		t.Errorf("乙站结算 / 充值倍率 = %v / %v", yi.SettlementRate, yi.RechargeRate)
	}
	// 自营站：有倍率但不算成本与利润；充值倍率非正兜底为 1
	if !self.SelfOperated || !closeTo(self.UpstreamRate, 0.4) || self.CostRate != nil || self.Profit != nil || self.RechargeRate != 1 {
		t.Errorf("自营渠道 = %+v", self)
	}
	// 分组未知：没有倍率，也就没有利润
	if unknown.UpstreamGroup != "" || unknown.UpstreamRate != nil || unknown.Profit != nil || unknown.HistoryEntityID != "" || unknown.AccountCount != 1 {
		t.Errorf("分组未知渠道 = %+v", unknown)
	}

	// 成本同步落后：key 倍率 1.0 是调价前读到的，分组已调到 1.5 → 按现价算成本，不能继续按旧进价报利润
	repriced := got[1]
	if repriced.PrevRate != nil || repriced.RateSince != nil || len(repriced.Suppliers) != 1 {
		t.Fatalf("没有快照的分组 = %+v", repriced)
	}
	if s := repriced.Suppliers[0]; !closeTo(s.UpstreamRate, 1.5) || !closeTo(s.CostRate, 1.5) || !closeTo(s.Profit, -1.0) {
		t.Errorf("调价后的渠道应按分组现价算: rate=%v cost=%v profit=%v", *s.UpstreamRate, *s.CostRate, *s.Profit)
	}
	// 快照落后于线上现值时不显示上次倍率；利润按线上现值 0.3 算：0.3 − 0.6 < 0
	stale := got[3]
	if stale.PrevRate != nil || stale.RateSince != nil {
		t.Errorf("快照未跟上时不应显示上次倍率: %+v", stale)
	}
	if s := stale.Suppliers[0]; !closeTo(s.Profit, -0.3) || !closeTo(s.Margin, -1) {
		t.Errorf("亏损渠道 = %v / %v", *s.Profit, *s.Margin)
	}
}

// 本站倍率为 0（免费分组）时利润率无意义，不返回；利润照算。
func TestApplyProfitZeroLocalRate(t *testing.T) {
	sup := &SupplierGroupRate{UpstreamRate: fptr(0.5), SettlementRate: 1, RechargeRate: 1}
	applyProfit(sup, 0)
	if !closeTo(sup.Profit, -0.5) || sup.Margin != nil {
		t.Errorf("免费分组 = profit %v margin %v", sup.Profit, sup.Margin)
	}
}
